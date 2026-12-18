package agent

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

const (
	backupRoot  = "/var/backups/bektos"   // root-only: archives hold DB passwords and .env files
	keepBackups = sites.DefaultBackupKeep // newest N per site unless set_keep says otherwise; older ones are pruned after each backup
)

func ValidBackupName(n string) bool { return sites.ValidBackupName(n) }

// Backup archives a site (files, plus a database dump for WordPress) and prunes old archives.
func (l *Linux) Backup(domain string) (sites.BackupInfo, error) {
	domain, err := sites.ValidateDomain(domain)
	if err != nil {
		return sites.BackupInfo{}, err
	}
	return l.backupRun(domain, nil)
}

// backupRun takes a backup under the agent lock. The operation's clock (backupOpCtx) starts only once the lock is
// held: it used to start before, so a backup queued behind a long restore or another site's backup spent its own
// 3 hours waiting and could be cut before it had done any work. started, when set, is called as the work begins.
func (l *Linux) backupRun(domain string, started func()) (sites.BackupInfo, error) {
	defer l.lockSite(domain)()
	ctx, cancel := backupOpCtx()
	defer cancel()
	if started != nil {
		started()
	}
	return l.backupLocked(ctx, domain, true)
}

// backupOpLimit bounds one backup, restore or remote-copy operation as a whole (the panel's connection waits a little
// longer, see backupCallLimit). Without it the commands got the 10 minute default and the connection 15 minutes: a
// multi-GB site could neither be archived nor restored, and the agent kept working after the panel had given up.
const backupOpLimit = 3 * time.Hour

// backupOpCtx is the context of a backup/restore operation: cancelled after backupOpLimit, its commands may run that long.
func backupOpCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(longCtx(context.Background()), backupOpLimit)
}

// tarCreate archives live site files. GNU tar exits 1 when a file changed (or vanished) while it was read: a log, cache or
// upload written during the run. The archive is complete and valid then, so only status 2 and up (and failures to run
// at all) count as errors.
func (l *Linux) tarCreate(ctx context.Context, args ...string) error {
	_, err := l.H.Run(ctx, "", "tar", args...)
	if err != nil && exitCode(err) == 1 {
		return nil
	}
	return err
}

func (l *Linux) backupLocked(ctx context.Context, domain string, prune bool) (info sites.BackupInfo, err error) {
	return l.backupScoped(ctx, domain, sites.BackupScopeAll, prune)
}

// backupScoped takes a backup of the given scope: all (files + database), files only, or database only
// (WordPress). The scope is recorded in the archive name's suffix.
func (l *Linux) backupScoped(ctx context.Context, domain, scope string, prune bool) (info sites.BackupInfo, err error) {
	if !sites.ValidBackupScope(scope) {
		return info, fmt.Errorf("geçersiz yedek kapsamı")
	}
	ctx = longIfUnset(ctx)
	scope = sites.NormBackupScope(scope)
	id := ident(domain)
	home := sitesRoot + "/" + domain
	dir := backupRoot + "/" + domain
	kind, err := l.siteKind(ctx, home)
	if err != nil {
		return info, err
	}
	if scope == sites.BackupScopeDB && kind != "wordpress" {
		return info, fmt.Errorf("yalnız veritabanı yedeği yalnızca WordPress siteleri için (bu site veritabanı kullanmıyor)")
	}
	if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0700", "-o", "root", "-g", "root", backupRoot, dir); e != nil {
		return info, e
	}
	name := l.nextBackupNameScope(ctx, dir, scope)
	out := dir + "/" + name
	part := out + ".part"
	defer func() {
		if err != nil { // never leave a half-written archive that could be mistaken for a good one
			_, _ = l.H.Run(ctx, "", "rm", "-f", "--", part)
		}
	}()

	if kind == "wordpress" {
		args := []string{"--acls", "-czf", part}
		if scope != sites.BackupScopeFiles {
			stage := dir + "/.stage"
			_, _ = l.H.Run(ctx, "", "rm", "-rf", "--", stage)
			if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0700", stage); e != nil {
				return info, e
			}
			defer func() { _, _ = l.H.Run(ctx, "", "rm", "-rf", "--", stage) }()
			if _, e := l.H.Run(ctx, "", "mysqldump", "--single-transaction", "--quick", "--result-file="+stage+"/db.sql", id); e != nil {
				return info, fmt.Errorf("veritabanı dökümü alınamadı: %w", e)
			}
			files := []string{"db.sql"}
			extra, e := l.listExtraDBs(ctx, id)
			if e != nil {
				return info, e
			}
			for _, d := range extra { // additional databases travel in the same archive
				f := "extra-" + d.Name + ".sql"
				if _, e := l.H.Run(ctx, "", "mysqldump", "--single-transaction", "--quick", "--result-file="+stage+"/"+f, d.DB); e != nil {
					return info, fmt.Errorf("ek veritabanı dökümü alınamadı (%s): %w", d.Name, e)
				}
				files = append(files, f)
			}
			args = append(args, "-C", stage)
			args = append(args, files...)
		}
		if scope != sites.BackupScopeDB {
			args = append(args, "-C", home, "public")
		}
		if e := l.tarCreate(ctx, args...); e != nil {
			return info, fmt.Errorf("arşiv oluşturulamadı: %w", e)
		}
	} else if kind == "static" {
		if e := l.tarCreate(ctx, "--acls", "-czf", part, "-C", home, "public"); e != nil {
			return info, fmt.Errorf("arşiv oluşturulamadı: %w", e)
		}
	} else {
		if e := l.tarCreate(ctx, "--acls", "--exclude=.npm", "-czf", part, "-C", home, ".env", "releases", "current"); e != nil {
			return info, fmt.Errorf("arşiv oluşturulamadı: %w", e)
		}
	}
	if _, e := l.H.Run(ctx, "", "chmod", "0600", part); e != nil {
		return info, e
	}
	if _, e := l.H.Run(ctx, "", "mv", "--", part, out); e != nil {
		return info, e
	}
	if prune {
		l.pruneBackups(ctx, dir)
	}
	return l.statBackup(ctx, dir, name), nil
}

// nextBackupName returns a timestamp name that is strictly newer than every archive already
// there. Names have one-second resolution, so a backup taken right after another one (a restore's
// safety backup, for instance) would otherwise overwrite the very archive it is protecting.
func (l *Linux) nextBackupName(ctx context.Context, dir string) string {
	return l.nextBackupNameScope(ctx, dir, sites.BackupScopeAll)
}

func (l *Linux) nextBackupNameScope(ctx context.Context, dir, scope string) string {
	const layout = "20060102150405"
	t := time.Now().UTC().Truncate(time.Second) // names carry whole seconds; compare at that precision
	if names := l.backupNames(ctx, dir); len(names) > 0 {
		last := names[len(names)-1]
		if lt, err := time.Parse(layout, last[:14]); err == nil && !t.After(lt) {
			t = lt.Add(time.Second)
		}
	}
	return t.Format(layout) + sites.BackupSuffix(scope) + ".tar.gz"
}

// Backups lists a site's archives, newest first.
func (l *Linux) Backups(domain string) ([]sites.BackupInfo, error) {
	domain, err := sites.ValidateDomain(domain)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	dir := backupRoot + "/" + domain
	names := l.backupNames(ctx, dir)
	res := make([]sites.BackupInfo, 0, len(names))
	for i := len(names) - 1; i >= 0; i-- {
		res = append(res, l.statBackup(ctx, dir, names[i]))
	}
	return res, nil
}

// DeleteBackup removes one archive.
func (l *Linux) DeleteBackup(domain, name string) error {
	domain, err := sites.ValidateDomain(domain)
	if err != nil {
		return err
	}
	if !ValidBackupName(name) {
		return fmt.Errorf("geçersiz yedek adı")
	}
	_, err = l.H.Run(context.Background(), "", "rm", "-f", "--", backupRoot+"/"+domain+"/"+name)
	return err
}

// Restore replaces the site's files (and WordPress database) with an archive's content.
// A safety backup of the current state is taken first, so a restore can itself be undone.
func (l *Linux) Restore(domain, name string) (res sites.Result, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return res, err
	}
	if !ValidBackupName(name) {
		return res, fmt.Errorf("geçersiz yedek adı")
	}
	return l.restoreRun(domain, name, nil)
}

// restoreRun restores an archive. The slow steps that only read the archive (fetching a remote-only copy, listing its
// members, the link check) run BEFORE the agent lock is taken, so a multi-GB download or a long listing no longer holds
// up every other site's operation; the lock covers what touches the live site (safety backup, unpacking into the stage,
// database load, the swap). The operation clock of the locked part starts when the lock is held (see backupRun).
func (l *Linux) restoreRun(domain, name string, started func()) (sites.Result, error) {
	pctx, pcancel := backupOpCtx()
	prep, err := l.restorePrepare(pctx, domain, name)
	pcancel()
	if err != nil {
		return sites.Result{}, err
	}
	defer l.lockSite(domain)()
	ctx, cancel := backupOpCtx()
	defer cancel()
	if started != nil {
		started()
	}
	return l.restoreApply(ctx, domain, name, true, prep)
}

// restorePrep is what the read-only part of a restore found out about the archive.
type restorePrep struct {
	listing                  string
	hasDB, hasPublic, hasCfg bool
}

// restoreCompatible: the archive must hold what this kind of site needs, else we would delete the site and restore
// nothing. A scoped archive (files only / database only) is fine; it just restores that part. A WordPress files archive
// must still carry wp-config.php, else it is not a WordPress site's files.
func (p restorePrep) compatible(kind string) bool {
	switch {
	case kind == "wordpress":
		return p.hasDB || p.hasCfg
	case kind == "static":
		return p.hasPublic
	case kind == "app":
		return listingPrefix(p.listing, "releases/") && listingHas(p.listing, ".env") && listingHas(p.listing, "current")
	}
	return true
}

// restorePrepare is the part of a restore that only READS the archive and the site's kind: bring a remote-only copy to
// disk, list the members, check they fit the site, refuse archives with links that leave the unpack folder. It needs no
// agent lock (see restoreRun) and runs first, so a broken archive is refused before any safety backup is taken.
func (l *Linux) restorePrepare(ctx context.Context, domain, name string) (p restorePrep, err error) {
	if err = l.guardSuspended(ctx, domain); err != nil {
		return p, err
	}
	ctx = longIfUnset(ctx)
	archive := backupRoot + "/" + domain + "/" + name
	if e := l.ensureArchive(ctx, domain, name); e != nil {
		return p, e
	}
	kind, err := l.siteKind(ctx, sitesRoot+"/"+domain)
	if err != nil {
		return p, err
	}
	listing, e := l.tarNames(ctx, archive)
	if e != nil {
		return p, fmt.Errorf("yedek arşivi okunamıyor: %w", e)
	}
	p = restorePrep{listing: listing, hasDB: listingHas(listing, "db.sql"), hasPublic: listingPrefix(listing, "public/"), hasCfg: listingHas(listing, "public/wp-config.php")}
	if !p.compatible(kind) {
		return p, fmt.Errorf("yedek bu site türüyle uyumlu değil")
	}
	// The archive is unpacked later in a folder only root can enter; links that point out of it are refused now.
	if err = l.checkArchiveLinks(ctx, archive, true); err != nil {
		return p, err
	}
	return p, nil
}

func (l *Linux) restoreLocked(ctx context.Context, domain, name string, safety bool) (res sites.Result, err error) {
	prep, err := l.restorePrepare(ctx, domain, name)
	if err != nil {
		return res, err
	}
	return l.restoreApply(ctx, domain, name, safety, prep)
}

// restoreApply is the part of a restore that changes the live site; the caller holds the agent lock. The site's state is
// read again (it may have changed since restorePrepare ran without the lock).
func (l *Linux) restoreApply(ctx context.Context, domain, name string, safety bool, prep restorePrep) (res sites.Result, err error) {
	if err = l.guardSuspended(ctx, domain); err != nil {
		return res, err
	}
	ctx = longIfUnset(ctx)
	id := ident(domain)
	home := sitesRoot + "/" + domain
	archive := backupRoot + "/" + domain + "/" + name
	// A copy fetched from remote storage in restorePrepare is old by definition and the pruning of another backup,
	// run while this restore waited for the lock, may have removed it: bring it back if so (a no-op otherwise).
	if e := l.ensureArchive(ctx, domain, name); e != nil {
		return res, e
	}
	kind, err := l.siteKind(ctx, home)
	if err != nil {
		return res, err
	}
	if !prep.compatible(kind) {
		return res, fmt.Errorf("yedek bu site türüyle uyumlu değil")
	}
	listing, hasDB, hasPublic := prep.listing, prep.hasDB, prep.hasPublic
	add := func(m string) { res.Steps = append(res.Steps, m) }
	run := func(stdin, n string, args ...string) error { _, e := l.H.Run(ctx, stdin, n, args...); return e }
	hasFiles := hasPublic

	var pre sites.BackupInfo
	if safety {
		var e error
		safetyScope := sites.BackupScopeAll // a partial restore only needs a partial safety copy
		if kind == "wordpress" && hasDB && !hasFiles {
			safetyScope = sites.BackupScopeDB
		} else if kind == "wordpress" && !hasDB {
			safetyScope = sites.BackupScopeFiles
		}
		pre, e = l.backupScoped(ctx, domain, safetyScope, false) // no pruning: the archive being restored must survive
		if e != nil {
			return res, fmt.Errorf("geri yüklemeden önce güvenlik yedeği alınamadı, işlem iptal: %w", e)
		}
		add("mevcut durumun güvenlik yedeği alındı (" + pre.Name + ")")
	}

	// The archive is unpacked in a folder only root can enter, beside (not inside) the site home: the site user owns its
	// home and could otherwise swap the folder, its files or db.sql while root works on them. Same filesystem as the
	// home, so the final moves are renames. Ownership comes from an explicit chown, never from the archive.
	stage, err := l.restoreStage(ctx, domain, "restore", "root", "0700")
	if err != nil {
		return res, err
	}
	keepStage := false // set when files of the live site were moved into the stage and could not be put back
	defer func() {
		if !keepStage {
			_, _ = l.H.Run(context.Background(), "", "rm", "-rf", "--", stage)
		}
	}()
	if err = run("", "tar", "--acls", "--no-same-owner", "-xzf", archive, "-C", stage); err != nil {
		return res, fmt.Errorf("arşiv açılamadı: %w", err)
	}
	if err = l.refuseSpecialFiles(ctx, stage); err != nil {
		return res, err
	}
	add("arşiv açıldı")

	if kind == "wordpress" || kind == "static" {
		if hasFiles {
			if err = run("", "chown", "-R", "-h", id+":"+id, stage+"/public"); err != nil {
				return res, err
			}
		}
		if kind == "wordpress" && hasDB {
			if err = l.restoreMainDB(ctx, id, home, stage+"/db.sql"); err != nil {
				return res, fmt.Errorf("veritabanı geri yüklenemedi (güvenlik yedeği %s ile dönebilirsiniz): %w", pre.Name, err)
			}
			add("veritabanı geri yüklendi")
			l.restoreExtraDBs(ctx, id, stage, listing, add)
		}
		if hasFiles {
			old := home + "/.public.old"
			_, _ = l.H.Run(ctx, "", "rm", "-rf", "--", old)
			if err = run("", "mv", "--", home+"/public", old); err != nil {
				return res, err
			}
			// -T: if something reappeared at home/public meanwhile (a link, a folder), never move into it
			if err = run("", "mv", "-T", "--", stage+"/public", home+"/public"); err != nil {
				_ = run("", "mv", "--", old, home+"/public") // put the original back
				return res, err
			}
			_, _ = l.H.Run(ctx, "", "rm", "-rf", "--", old)
			relabelTree(home + "/public") // SELinux: arşivden gelen dosyalar sahne klasörünün etiketini taşır
			add("dosyalar geri yüklendi")
		}
		l.pruneBackups(ctx, backupRoot+"/"+domain)
		return res, nil
	}

	// apps: stop, swap releases/.env/current, start. The live ones are set aside in root's stage folder first and only
	// deleted (with the stage) once the new ones are in place; any failure puts them back and starts the service again.
	unit := unitName(id)
	parts := []string{"releases", ".env", "current"}
	old := stage + "/.old"
	// owner fixed while still in root's folder, before anything reaches the tenant's home
	if err = run("", "chown", "-R", "-h", id+":"+id, stage+"/releases", stage+"/.env"); err != nil {
		return res, err
	}
	if err = run("", "install", "-d", "-o", "root", "-g", "root", "-m", "0700", old); err != nil {
		return res, err
	}
	if err = run("", "systemctl", "stop", unit); err != nil {
		return res, fmt.Errorf("servis durdurulamadı, geri yükleme yapılmadı: %w", err)
	}
	var aside, placed []string
	undo := func() { // best effort, on a fresh context: the one in use may be the reason for the failure
		bg := context.Background()
		for i := len(placed) - 1; i >= 0; i-- {
			_, _ = l.H.Run(bg, "", "rm", "-rf", "--", home+"/"+placed[i])
		}
		for i := len(aside) - 1; i >= 0; i-- {
			if _, e := l.H.Run(bg, "", "mv", "-T", "--", old+"/"+aside[i], home+"/"+aside[i]); e != nil {
				keepStage = true
			}
		}
		_, _ = l.H.Run(bg, "", "systemctl", "start", unit)
	}
	fail := func(e error) (sites.Result, error) {
		undo()
		if keepStage {
			e = fmt.Errorf("%w (siteye ait eski dosyalar geri konamadı, %s altında duruyor)", e, old)
		}
		return res, e
	}
	for _, p := range parts {
		if !l.pathPresent(ctx, home+"/"+p) {
			continue
		}
		if err = run("", "mv", "-T", "--", home+"/"+p, old+"/"+p); err != nil {
			return fail(err)
		}
		aside = append(aside, p)
	}
	for _, p := range parts {
		if err = run("", "mv", "-T", "--", stage+"/"+p, home+"/"+p); err != nil {
			return fail(err)
		}
		placed = append(placed, p)
	}
	relabelPath(home + "/.env") // systemd'nin okuyabilmesi için etc_t (bkz. selinux.go)
	relabelPath(home + "/current")
	add("dosyalar geri yüklendi")
	if err = run("", "systemctl", "start", unit); err != nil {
		return res, fmt.Errorf("servis başlatılamadı: %w", err)
	}
	add("uygulama yeniden başlatıldı")
	l.pruneBackups(ctx, backupRoot+"/"+domain)
	return res, nil
}

// pathPresent reports whether path exists, a dangling symbolic link included.
func (l *Linux) pathPresent(ctx context.Context, path string) bool {
	if _, err := l.H.Run(ctx, "", "test", "-e", path); err == nil {
		return true
	}
	_, err := l.H.Run(ctx, "", "test", "-L", path)
	return err == nil
}

func (l *Linux) backupNames(ctx context.Context, dir string) []string {
	out, err := l.H.Run(ctx, "", "ls", "-1", dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, n := range strings.Fields(out) {
		if ValidBackupName(n) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names
}

func (l *Linux) pruneBackups(ctx context.Context, dir string) {
	names := l.backupNames(ctx, dir)
	keep := l.keepFor(ctx, dir)
	for len(names) > keep {
		_, _ = l.H.Run(ctx, "", "rm", "-f", "--", dir+"/"+names[0])
		names = names[1:]
	}
}

func (l *Linux) statBackup(ctx context.Context, dir, name string) sites.BackupInfo {
	bi := sites.BackupInfo{Name: name, Local: true, Scope: sites.BackupScopeOf(name)}
	if t, e := time.Parse("20060102150405", name[:14]); e == nil {
		bi.CreatedAt = t
	}
	if out, e := l.H.Run(ctx, "", "stat", "-c", "%s", dir+"/"+name); e == nil {
		bi.Size, _ = strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	}
	return bi
}

var extraDumpRe = regexp.MustCompile(`^extra-([a-z][a-z0-9]{0,15})\.sql$`)

// restoreExtraDBs loads extra-<name>.sql dumps from an archive into the additional databases that still exist.
// Archive file names are untrusted: only names matching the strict pattern are used. A deleted database is not
// recreated (that would need a new password), it is skipped and reported.
func (l *Linux) restoreExtraDBs(ctx context.Context, id, stage, listing string, add func(string)) {
	cur, err := l.listExtraDBs(ctx, id)
	if err != nil {
		add("ek veritabanları okunamadı, atlandı")
		return
	}
	have := map[string]bool{}
	for _, d := range cur {
		have[d.Name] = true
	}
	for _, line := range strings.Split(listing, "\n") {
		m := extraDumpRe.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		if !have[m[1]] {
			add("ek veritabanı " + m[1] + " atlandı (silinmiş)")
			continue
		}
		full := id + "_" + m[1]
		if e := l.withTmpLogin(ctx, full, func(login sqlLogin) error {
			return l.loadDump(ctx, id, login, full, stage+"/"+m[0], false)
		}); e != nil {
			add("ek veritabanı " + m[1] + " geri yüklenemedi: " + shortErr(e))
			continue
		}
		add("ek veritabanı " + m[1] + " geri yüklendi")
	}
}

// restoreStage makes an empty folder for unpacking an archive of domain, directly in sitesRoot (root's folder: the tenant
// can neither replace nor rename it; the leading dot keeps it out of the site list). It is root-owned; group is the
// group that may pass through it (root: nobody else), mode its permissions.
func (l *Linux) restoreStage(ctx context.Context, domain, what, group, mode string) (string, error) {
	stage := sitesRoot + "/." + what + "-" + domain
	if _, e := l.H.Run(ctx, "", "rm", "-rf", "--", stage); e != nil {
		return "", e
	}
	if _, e := l.H.Run(ctx, "", "install", "-d", "-o", "root", "-g", group, "-m", mode, stage); e != nil {
		return "", e
	}
	return stage, nil
}

// refuseSpecialFiles fails when an unpacked archive holds device nodes, fifos or sockets: a backup the panel made
// never has them, and a char device moved into a web root (and chowned to the tenant) would be a door into the server.
func (l *Linux) refuseSpecialFiles(ctx context.Context, dir string) error {
	out, err := l.H.Run(ctx, "", "find", dir, "(", "-type", "b", "-o", "-type", "c", "-o", "-type", "p", "-o", "-type", "s", ")", "-print", "-quit")
	if err != nil {
		return fmt.Errorf("arşiv içeriği denetlenemedi: %w", err)
	}
	if strings.TrimSpace(out) != "" {
		return fmt.Errorf("arşivde aygıt/özel dosya var; geri yükleme yapılmadı")
	}
	return nil
}

// restoreMainDB loads a backup's db.sql into the site's database. It logs in as the site's own MariaDB user when its
// password can be read from wp-config.php (objects in the dump keep DEFINER=<that user>), else as a throw-away user
// that only has rights on this database. Never as root; see loadDump.
func (l *Linux) restoreMainDB(ctx context.Context, id, home, dump string) error {
	if login, ok := l.siteLogin(ctx, id, home+"/public/wp-config.php"); ok {
		return l.loadDump(ctx, id, login, id, dump, false)
	}
	return l.withTmpLogin(ctx, id, func(login sqlLogin) error { return l.loadDump(ctx, id, login, id, dump, false) })
}

// listingHas reports whether a `tar -t` listing has exactly this entry (a leading "./" is ignored).
func listingHas(listing, entry string) bool {
	for _, line := range strings.Split(listing, "\n") {
		if strings.TrimPrefix(strings.TrimSpace(line), "./") == entry {
			return true
		}
	}
	return false
}

// listingPrefix reports whether any entry of a `tar -t` listing starts with prefix.
func listingPrefix(listing, prefix string) bool {
	for _, line := range strings.Split(listing, "\n") {
		if strings.HasPrefix(strings.TrimPrefix(strings.TrimSpace(line), "./"), prefix) {
			return true
		}
	}
	return false
}
