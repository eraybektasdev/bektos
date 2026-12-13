package agent

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

// openArchive opens a backup archive for download; a variable so tests need no real disk.
var openArchive = func(p string) (io.ReadCloser, error) { return os.Open(p) }

// BackupAdmin runs one typed backup-management operation (see sites.BackupOp). Every field is
// validated here again; the API layer's checks are not trusted.
func (l *Linux) BackupAdmin(domain string, op sites.BackupOp) (res sites.BackupResult, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return res, err
	}
	if err = sites.ValidateBackupOp(op); err != nil {
		return res, err
	}
	switch op.Op {
	case "create":
		b, e := l.backupScopeRun(domain, op.Scope, nil)
		if e != nil {
			return res, e
		}
		res.Backup = &b
		return res, nil
	case "restore_path":
		return l.restorePathRun(domain, op.Name, op.Path, nil)
	case "job_start":
		return l.bkJobStart(domain, op)
	case "job_status":
		return l.bkJobStatus(domain, op)
	}
	ctx, cancel := backupOpCtx() // listing a big archive (or fetching it from remote storage first) takes far longer than the 10 minute default
	defer cancel()
	dir := backupRoot + "/" + domain
	switch op.Op {
	case "get_keep":
		res.Keep = l.keepFor(ctx, dir)
		return res, nil
	case "set_keep":
		if _, e := l.H.Run(ctx, "", "test", "-d", sitesRoot+"/"+domain); e != nil {
			return res, fmt.Errorf("site bulunamadı")
		}
		if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0700", "-o", "root", "-g", "root", backupRoot, dir); e != nil {
			return res, e
		}
		if e := l.H.WriteFile(dir+"/.keep", []byte(strconv.Itoa(op.Keep)+"\n"), 0o600); e != nil {
			return res, e
		}
		res.Keep = op.Keep
		return res, nil // older archives are not deleted now; the next backup prunes down to this number
	case "entries":
		return l.backupEntries(ctx, domain, op.Name, op.Path)
	}
	return res, fmt.Errorf("bilinmeyen yedek işlemi")
}

// backupScopeRun takes a backup of a scope under the agent lock; the operation clock starts once the lock is held.
func (l *Linux) backupScopeRun(domain, scope string, started func()) (sites.BackupInfo, error) {
	defer l.lockSite(domain)()
	ctx, cancel := backupOpCtx()
	defer cancel()
	if started != nil {
		started()
	}
	return l.backupScoped(ctx, domain, scope, true)
}

// restorePathRun restores one file or folder. A remote-only archive is fetched before the agent lock is taken (a slow
// download must not hold up other sites); the clock of the locked part starts when the lock is held.
func (l *Linux) restorePathRun(domain, name, p string, started func()) (sites.BackupResult, error) {
	pctx, pcancel := backupOpCtx()
	err := l.ensureArchive(pctx, domain, name)
	pcancel()
	if err != nil {
		return sites.BackupResult{}, err
	}
	defer l.lockSite(domain)()
	ctx, cancel := backupOpCtx()
	defer cancel()
	if started != nil {
		started()
	}
	return l.restorePathLocked(ctx, domain, name, p)
}

// keepFor reads the site's retention (set_keep); anything missing or out of range means the default.
func (l *Linux) keepFor(ctx context.Context, dir string) int {
	out, err := l.H.Run(ctx, "", "cat", "--", dir+"/.keep")
	if err != nil {
		return keepBackups
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil || !sites.ValidBackupKeep(n) {
		return keepBackups
	}
	return n
}

// archiveListing returns `tar -t` of a local-or-remote archive.
func (l *Linux) archiveListing(ctx context.Context, domain, name string) (string, error) {
	if err := l.ensureArchive(ctx, domain, name); err != nil {
		return "", err
	}
	out, err := l.tarNames(ctx, backupRoot+"/"+domain+"/"+name)
	if err != nil {
		return "", fmt.Errorf("yedek arşivi okunamıyor: %w", err)
	}
	return out, nil
}

// backupEntries lists one folder level of an archive's file tree (WordPress and static archives
// are browsed under public/, i.e. the web root; app archives from their root).
func (l *Linux) backupEntries(ctx context.Context, domain, name, dirPath string) (res sites.BackupResult, err error) {
	dir, err := sites.ValidBackupDir(dirPath)
	if err != nil {
		return res, err
	}
	listing, err := l.archiveListing(ctx, domain, name)
	if err != nil {
		return res, err
	}
	hasDB, hasPublic := listingHas(listing, "db.sql"), listingPrefix(listing, "public/")
	switch {
	case hasDB && hasPublic:
		res.Scope = sites.BackupScopeAll
	case hasDB:
		res.Scope = sites.BackupScopeDB
	case hasPublic:
		res.Scope = sites.BackupScopeFiles
	default:
		res.Scope = sites.BackupScopeOf(name)
	}
	root := ""
	if hasPublic {
		root = "public/"
	}
	res.Entries, res.Truncated = childrenOf(listing, root, dir)
	return res, nil
}

// childrenOf lists the direct children of dir (below root) from a `tar -t` listing: folders first, then
// by name, at most sites.MaxBackupEntries.
func childrenOf(listing, root, dir string) ([]sites.BackupEntry, bool) {
	base := root
	if dir != "" {
		base += dir + "/"
	}
	isDir := map[string]bool{}
	for _, line := range strings.Split(listing, "\n") {
		line = strings.TrimPrefix(strings.TrimSpace(line), "./")
		if !strings.HasPrefix(line, base) || line == base {
			continue
		}
		rest := line[len(base):]
		seg, _, more := strings.Cut(rest, "/")
		if seg == "" {
			continue
		}
		isDir[seg] = isDir[seg] || more
	}
	out := make([]sites.BackupEntry, 0, len(isDir))
	for n, d := range isDir {
		out = append(out, sites.BackupEntry{Name: n, Dir: d})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > sites.MaxBackupEntries {
		return out[:sites.MaxBackupEntries], true
	}
	return out, false
}

// restorePathLocked puts one file or folder of an archive back into the live web root (WordPress and
// static sites). A safety backup of the files is taken first. Folders are merged: files in the archive
// overwrite, files that only exist now are left alone. The copy into the live tree runs as the site's own
// user, so a planted symlink cannot steer root's write outside what the site could already touch.
func (l *Linux) restorePathLocked(ctx context.Context, domain, name, p string) (res sites.BackupResult, err error) {
	p, err = sites.ValidBackupPath(p)
	if err != nil {
		return res, err
	}
	if err = l.guardSuspended(ctx, domain); err != nil {
		return res, err
	}
	id := ident(domain)
	home := sitesRoot + "/" + domain
	kind, err := l.siteKind(ctx, home)
	if err != nil {
		return res, err
	}
	if kind != "wordpress" && kind != "static" {
		return res, fmt.Errorf("tekil dosya geri yükleme yalnızca WordPress ve statik siteler için (uygulamalarda tam geri yükleme kullanın)")
	}
	if kind == "wordpress" && p == "wp-config.php" {
		return res, fmt.Errorf("wp-config.php tek başına geri yüklenmez (veritabanı parolasını içerir); tam geri yüklemeyi kullanın")
	}
	listing, err := l.archiveListing(ctx, domain, name)
	if err != nil {
		return res, err
	}
	member := "public/" + p
	found := false
	for _, line := range strings.Split(listing, "\n") {
		line = strings.TrimPrefix(strings.TrimSpace(line), "./")
		if line == member || line == member+"/" || strings.HasPrefix(line, member+"/") {
			found = true
			break
		}
	}
	if !found {
		return res, fmt.Errorf("bu yedekte böyle bir dosya veya klasör yok: %s", p)
	}
	add := func(m string) { res.Steps = append(res.Steps, m) }
	run := func(n string, args ...string) error { _, e := l.H.Run(ctx, "", n, args...); return e }
	asUser := func(n string, args ...string) error {
		return run("runuser", append([]string{"-u", id, "--", n}, args...)...)
	}

	pre, e := l.backupScoped(ctx, domain, sites.BackupScopeFiles, false) // not pruned: the source archive must survive
	if e != nil {
		return res, fmt.Errorf("geri yüklemeden önce güvenlik yedeği alınamadı, işlem iptal: %w", e)
	}
	add("mevcut dosyaların güvenlik yedeği alındı (" + pre.Name + ")")

	// Unpacked outside the site home, in a root-owned folder only the site's group may pass through (the copy below
	// runs as the site user): the tenant cannot swap the folder or anything in it while root extracts. Ownership comes
	// from the explicit chown, never from the archive.
	archive := backupRoot + "/" + domain + "/" + name
	if err = l.checkArchiveLinks(ctx, archive, true); err != nil {
		return res, err
	}
	stage, err := l.restoreStage(ctx, domain, "restore-path", id, "0710")
	if err != nil {
		return res, err
	}
	defer func() { _, _ = l.H.Run(context.Background(), "", "rm", "-rf", "--", stage) }()
	if err = run("tar", "--acls", "--no-same-owner", "--no-wildcards", "-xzf", archive, "-C", stage, "--", member); err != nil {
		return res, fmt.Errorf("yedekten çıkarılamadı: %w", err)
	}
	if err = l.refuseSpecialFiles(ctx, stage); err != nil {
		return res, err
	}
	if err = run("chown", "-R", "-h", id+":"+id, stage+"/public"); err != nil {
		return res, err
	}
	src := stage + "/" + member
	if run("test", "-L", src) == nil {
		return res, fmt.Errorf("sembolik bağlantılar tek başına geri yüklenmez")
	}
	add("yedekten çıkarıldı")

	target := home + "/public/" + p
	if run("test", "-d", src) == nil {
		if err = asUser("mkdir", "-p", "--", target); err != nil {
			return res, fmt.Errorf("hedef klasör hazırlanamadı: %w", err)
		}
	} else if err = asUser("mkdir", "-p", "--", target[:strings.LastIndex(target, "/")]); err != nil {
		return res, fmt.Errorf("hedef klasör hazırlanamadı: %w", err)
	}
	if err = asUser("cp", "-aT", "--", src, target); err != nil {
		return res, fmt.Errorf("geri yüklenemedi (güvenlik yedeği %s ile dönebilirsiniz): %w", pre.Name, err)
	}
	add("geri yüklendi: " + p)
	l.pruneBackups(ctx, backupRoot+"/"+domain)
	return res, nil
}

// BackupOpen opens a backup archive for download. A copy that only exists in remote storage is fetched first.
// The caller closes the reader.
func (l *Linux) BackupOpen(domain, name string) (io.ReadCloser, int64, error) {
	domain, err := sites.ValidateDomain(domain)
	if err != nil {
		return nil, 0, err
	}
	if !ValidBackupName(name) {
		return nil, 0, fmt.Errorf("geçersiz yedek adı")
	}
	ctx := context.Background()
	if err := l.ensureArchive(ctx, domain, name); err != nil {
		return nil, 0, err
	}
	path := backupRoot + "/" + domain + "/" + name
	out, err := l.H.Run(ctx, "", "stat", "-c", "%s", path)
	if err != nil {
		return nil, 0, fmt.Errorf("yedek bulunamadı")
	}
	size, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if err != nil || size < 0 {
		return nil, 0, fmt.Errorf("yedek boyutu okunamadı")
	}
	rc, err := openArchive(path)
	if err != nil {
		return nil, 0, fmt.Errorf("yedek açılamadı")
	}
	return rc, size, nil
}
