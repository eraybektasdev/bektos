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

// siteKind detects what is installed from what is on disk; the caller is not trusted for it.
func (l *Linux) siteKind(ctx context.Context, home string) (string, error) {
	if _, e := l.H.Run(ctx, "", "test", "-f", home+"/public/wp-config.php"); e == nil {
		return "wordpress", nil
	}
	if _, e := l.H.Run(ctx, "", "test", "-f", home+"/.bektos-static"); e == nil {
		return "static", nil
	}
	if _, e := l.H.Run(ctx, "", "test", "-d", home+"/releases"); e == nil {
		return "app", nil
	}
	return "", fmt.Errorf("bu site için yedeklenecek bir şey bulunamadı")
}

// Backup archives a site (files, plus a database dump for WordPress) and prunes old archives.
func (l *Linux) Backup(domain string) (sites.BackupInfo, error) {
	domain, err := sites.ValidateDomain(domain)
	if err != nil {
		return sites.BackupInfo{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.backupLocked(context.Background(), domain, true)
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
		if _, e := l.H.Run(ctx, "", "tar", args...); e != nil {
			return info, fmt.Errorf("arşiv oluşturulamadı: %w", e)
		}
	} else if kind == "static" {
		if _, e := l.H.Run(ctx, "", "tar", "--acls", "-czf", part, "-C", home, "public"); e != nil {
			return info, fmt.Errorf("arşiv oluşturulamadı: %w", e)
		}
	} else {
		if _, e := l.H.Run(ctx, "", "tar", "--acls", "--exclude=.npm", "-czf", part, "-C", home, ".env", "releases", "current"); e != nil {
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
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.restoreLocked(context.Background(), domain, name, true)
}

func (l *Linux) restoreLocked(ctx context.Context, domain, name string, safety bool) (res sites.Result, err error) {
	if err = l.guardSuspended(ctx, domain); err != nil {
		return res, err
	}
	id := ident(domain)
	home := sitesRoot + "/" + domain
	archive := backupRoot + "/" + domain + "/" + name
	if e := l.ensureArchive(ctx, domain, name); e != nil {
		return res, e
	}
	kind, err := l.siteKind(ctx, home)
	if err != nil {
		return res, err
	}
	add := func(m string) { res.Steps = append(res.Steps, m) }
	run := func(stdin, n string, args ...string) error { _, e := l.H.Run(ctx, stdin, n, args...); return e }

	// the archive must hold what this kind of site needs, else we would delete the site and restore nothing
	listing, e := l.H.Run(ctx, "", "tar", "-tzf", archive)
	if e != nil {
		return res, fmt.Errorf("yedek arşivi okunamıyor: %w", e)
	}
	hasDB, hasPublic := listingHas(listing, "db.sql"), listingPrefix(listing, "public/")
	hasConfig := listingHas(listing, "public/wp-config.php")
	// A scoped archive (files only / database only) is fine; it just restores that part. A WordPress files archive must
	// still carry wp-config.php, else it is not a WordPress site's files.
	if kind == "wordpress" && !(hasDB || hasConfig) ||
		kind == "static" && !hasPublic ||
		kind == "app" && !listingPrefix(listing, "releases/") {
		return res, fmt.Errorf("yedek bu site türüyle uyumlu değil")
	}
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

	stage := home + "/.restore"
	_, _ = l.H.Run(ctx, "", "rm", "-rf", "--", stage)
	if err = run("", "install", "-d", "-o", id, "-g", id, "-m", "0700", stage); err != nil {
		return res, err
	}
	defer func() { _, _ = l.H.Run(ctx, "", "rm", "-rf", "--", stage) }()
	if err = run("", "tar", "--acls", "--same-owner", "-xzf", archive, "-C", stage); err != nil {
		return res, fmt.Errorf("arşiv açılamadı: %w", err)
	}
	add("arşiv açıldı")

	if kind == "wordpress" || kind == "static" {
		if hasFiles {
			if err = run("", "chown", "-R", id+":"+id, stage+"/public"); err != nil {
				return res, err
			}
		}
		if kind == "wordpress" && hasDB {
			if err = run("SOURCE "+stage+"/db.sql;\n", "mysql", id); err != nil {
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
			if err = run("", "mv", "--", stage+"/public", home+"/public"); err != nil {
				_ = run("", "mv", "--", old, home+"/public") // put the original back
				return res, err
			}
			_, _ = l.H.Run(ctx, "", "rm", "-rf", "--", old)
			add("dosyalar geri yüklendi")
		}
		l.pruneBackups(ctx, backupRoot+"/"+domain)
		return res, nil
	}

	// apps: stop, swap releases/.env/current, start
	unit := unitName(id)
	_, _ = l.H.Run(ctx, "", "systemctl", "stop", unit)
	for _, p := range []string{"releases", ".env", "current"} {
		if err = run("", "rm", "-rf", "--", home+"/"+p); err != nil {
			return res, err
		}
		if err = run("", "mv", "--", stage+"/"+p, home+"/"+p); err != nil {
			return res, err
		}
	}
	if err = run("", "chown", "-R", id+":"+id, home+"/releases", home+"/.env"); err != nil {
		return res, err
	}
	add("dosyalar geri yüklendi")
	if err = run("", "systemctl", "start", unit); err != nil {
		return res, fmt.Errorf("servis başlatılamadı: %w", err)
	}
	add("uygulama yeniden başlatıldı")
	l.pruneBackups(ctx, backupRoot+"/"+domain)
	return res, nil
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
		if _, e := l.H.Run(ctx, "SOURCE "+stage+"/"+m[0]+";\n", "mysql", id+"_"+m[1]); e != nil {
			add("ek veritabanı " + m[1] + " geri yüklenemedi: " + shortErr(e))
			continue
		}
		add("ek veritabanı " + m[1] + " geri yüklendi")
	}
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
