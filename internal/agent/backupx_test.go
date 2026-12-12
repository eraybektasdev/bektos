package agent

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// bxHost extends bkHost with what the scoped backup / single-file restore code asks the machine.
type bxHost struct {
	*bkHost
	keepFile  string // content of <backup dir>/.keep
	suspended bool
	symlink   bool // the extracted member is a symlink
	dir       bool // the extracted member is a directory
	noSite    bool // /srv/sites/<domain> does not exist
}

func (b *bxHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	switch {
	case name == "cat" && strings.HasSuffix(c, "/.keep"):
		b.rec(c)
		if b.keepFile == "" {
			return "", errNo
		}
		return b.keepFile, nil
	case name == "cat" && strings.Contains(c, suspendDir) && b.suspended:
		b.rec(c)
		return `{"at":"2026-01-01","kind":"wordpress"}`, nil
	case name == "test" && len(args) > 0 && args[0] == "-L":
		b.rec(c)
		if b.symlink {
			return "", nil
		}
		return "", errNo
	case name == "test" && len(args) > 0 && args[0] == "-d" && strings.Contains(c, "/.restore-path-"):
		b.rec(c)
		if b.dir {
			return "", nil
		}
		return "", errNo
	case name == "test" && len(args) > 0 && args[0] == "-d" && b.noSite:
		b.rec(c)
		return "", errNo
	}
	return b.bkHost.Run(ctx, stdin, name, args...)
}

func newBX(wp bool, listing string) *bxHost {
	return &bxHost{bkHost: &bkHost{fakeHost: newFake(), wp: wp, archives: "20200101000000.tar.gz", listing: listing}}
}

const wpListing = "db.sql\nextra-shop.sql\npublic/\npublic/wp-config.php\npublic/index.php\npublic/wp-content/\npublic/wp-content/uploads/\npublic/wp-content/uploads/a.jpg\npublic/wp-content/uploads/2024/\npublic/wp-content/uploads/2024/b.jpg\npublic/wp-content/themes/t/style.css"

func TestBackupScopeFilesOnlySkipsDatabase(t *testing.T) {
	h := &bkHost{fakeHost: newFake(), wp: true}
	b, err := (&Linux{H: h}).BackupAdmin("ornek.com", sites.BackupOp{Op: "create", Scope: "files"})
	if err != nil || b.Backup == nil {
		t.Fatalf("%v %v", b, err)
	}
	if !strings.HasSuffix(b.Backup.Name, "-files.tar.gz") || b.Backup.Scope != "files" || !sites.ValidBackupName(b.Backup.Name) {
		t.Fatalf("name/scope: %+v", b.Backup)
	}
	if h.has("mysqldump") || h.has(".stage") {
		t.Fatalf("files-only must not dump the database: %v", h.cmds)
	}
	tar := h.cmds[idx(h.fakeHost, "tar --acls -czf")]
	if !strings.Contains(tar, "-C "+sitesRoot+"/ornek.com public") || strings.Contains(tar, "db.sql") {
		t.Fatalf("tar: %s", tar)
	}
}

func TestBackupScopeDBOnlySkipsFiles(t *testing.T) {
	h := &bkHost{fakeHost: newFake(), wp: true}
	b, err := (&Linux{H: h}).BackupAdmin("ornek.com", sites.BackupOp{Op: "create", Scope: "db"})
	if err != nil || b.Backup == nil || !strings.HasSuffix(b.Backup.Name, "-db.tar.gz") || b.Backup.Scope != "db" {
		t.Fatalf("%+v %v", b, err)
	}
	tar := h.cmds[idx(h.fakeHost, "tar --acls -czf")]
	if !strings.Contains(tar, "db.sql") || strings.Contains(tar, " public") {
		t.Fatalf("db-only tar must hold only dumps: %s", tar)
	}
}

func TestBackupScopeDBRefusedForApps(t *testing.T) {
	h := &bkHost{fakeHost: newFake(), app: true}
	if _, err := (&Linux{H: h}).BackupAdmin("ornek.com", sites.BackupOp{Op: "create", Scope: "db"}); err == nil {
		t.Fatal("an app has no database to back up")
	}
	if h.has("tar ") {
		t.Fatal("nothing may be archived")
	}
	if _, err := (&Linux{H: h}).BackupAdmin("ornek.com", sites.BackupOp{Op: "create", Scope: "x; rm -rf /"}); err == nil {
		t.Fatal("unknown scope accepted")
	}
}

func TestBackupAdminValidatesEverything(t *testing.T) {
	l := &Linux{H: newBX(true, wpListing)}
	for _, op := range []sites.BackupOp{
		{Op: "nope"}, {Op: "entries", Name: "../x.tar.gz"}, {Op: "entries", Name: "20200101000000.tar.gz", Path: "../etc"},
		{Op: "restore_path", Name: "20200101000000.tar.gz", Path: ""}, {Op: "restore_path", Name: "20200101000000.tar.gz", Path: "a/../../b"},
		{Op: "restore_path", Name: "20200101000000.tar.gz", Path: "/etc/passwd"}, {Op: "restore_path", Name: "20200101000000.tar.gz", Path: "a/*"},
		{Op: "restore_path", Name: "20200101000000.tar.gz", Path: "a\nb"}, {Op: "set_keep", Keep: 0}, {Op: "set_keep", Keep: 61}, {Op: "set_keep", Keep: -3},
	} {
		if _, err := l.BackupAdmin("ornek.com", op); err == nil {
			t.Errorf("accepted %+v", op)
		}
	}
	if _, err := l.BackupAdmin("../x", sites.BackupOp{Op: "get_keep"}); err == nil {
		t.Error("bad domain accepted")
	}
}

func TestSetKeepWritesRetentionAndPruneUsesIt(t *testing.T) {
	h := newBX(true, wpListing)
	l := &Linux{H: h}
	if res, err := l.BackupAdmin("ornek.com", sites.BackupOp{Op: "set_keep", Keep: 3}); err != nil || res.Keep != 3 {
		t.Fatalf("%v %v", res, err)
	}
	if got := h.files[backupRoot+"/ornek.com/.keep"]; got != "3\n" || h.modes[backupRoot+"/ornek.com/.keep"] != 0o600 {
		t.Fatalf("keep file %q %v", got, h.modes)
	}
	if !h.has("install -d -m 0700 -o root -g root " + backupRoot) {
		t.Fatal("dir must be root-only")
	}
	// a missing site gets no directory
	h2 := newBX(true, "")
	h2.noSite = true
	if _, err := (&Linux{H: h2}).BackupAdmin("yok.com", sites.BackupOp{Op: "set_keep", Keep: 5}); err == nil || h2.has("install -d") {
		t.Fatal("must refuse for unknown sites")
	}
	// pruning follows the stored number
	h3 := newBX(false, "")
	h3.app = true
	h3.keepFile = "2\n"
	h3.archives = "20200101000000.tar.gz\n20200102000000.tar.gz\n20200103000000.tar.gz\n20200104000000.tar.gz"
	if _, err := (&Linux{H: h3}).Backup("ornek.com"); err != nil {
		t.Fatal(err)
	}
	rm := func(n string) bool { return h3.has("rm -f -- " + backupRoot + "/ornek.com/" + n) }
	if !rm("20200101000000.tar.gz") || !rm("20200102000000.tar.gz") || rm("20200103000000.tar.gz") || rm("20200104000000.tar.gz") {
		t.Fatalf("prune to 2: %v", h3.cmds)
	}
	// nonsense in the file means the default, never "keep nothing"
	h4 := newBX(false, "")
	h4.keepFile = "0"
	if k := (&Linux{H: h4}).keepFor(context.Background(), backupRoot+"/x"); k != sites.DefaultBackupKeep {
		t.Fatalf("keep %d", k)
	}
	h4.keepFile = "abc"
	if k := (&Linux{H: h4}).keepFor(context.Background(), backupRoot+"/x"); k != sites.DefaultBackupKeep {
		t.Fatalf("keep %d", k)
	}
}

func TestRestoreScopedArchives(t *testing.T) {
	// database-only archive: only the database is restored, files stay untouched, safety copy is database-only
	h := newBX(true, "db.sql\nextra-shop.sql")
	h.archives = "20200101000000-db.tar.gz"
	res, err := (&Linux{H: h}).Restore("ornek.com", "20200101000000-db.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	if !h.has("--defaults-extra-file") || h.has("/.public.old") || h.has("chown -R") {
		t.Fatalf("db-only restore must not swap files: %v", h.cmds)
	}
	if !strings.Contains(strings.Join(res.Steps, "|"), "veritabanı geri yüklendi") || strings.Contains(strings.Join(res.Steps, "|"), "dosyalar geri yüklendi") {
		t.Fatalf("steps: %v", res.Steps)
	}
	if tar := h.cmds[idx(h.fakeHost, "tar --acls -czf")]; strings.Contains(tar, " public") || !strings.Contains(tar, "-db.tar.gz.part") {
		t.Fatalf("safety backup should be database-only: %s", tar)
	}

	// files-only archive: no database restore, files swapped, safety copy is files-only
	h = newBX(true, "public/\npublic/wp-config.php\npublic/index.php")
	h.archives = "20200101000000-files.tar.gz"
	if _, err := (&Linux{H: h}).Restore("ornek.com", "20200101000000-files.tar.gz"); err != nil {
		t.Fatal(err)
	}
	if h.has("--defaults-extra-file") || !h.has("/.public.old") {
		t.Fatalf("files-only restore: %v", h.cmds)
	}
	if h.has("mysqldump") {
		t.Fatalf("safety backup of a files restore must not dump the database: %v", h.cmds)
	}

	// a files archive without wp-config.php is not a WordPress site's files
	h = newBX(true, "public/\npublic/index.php")
	if _, err := (&Linux{H: h}).Restore("ornek.com", "20200101000000.tar.gz"); err == nil {
		t.Fatal("incompatible archive accepted")
	}
	// a database dump is not what a static site needs
	h = newBX(false, "db.sql")
	h.static = true
	if _, err := (&Linux{H: h}).Restore("ornek.com", "20200101000000.tar.gz"); err == nil {
		t.Fatal("static site restored from a db-only archive")
	}
}

func TestListingHelpersAreExact(t *testing.T) {
	if listingHas("public/wp-content/foo-db.sql\n", "db.sql") {
		t.Fatal("a nested file must not count as the dump")
	}
	if !listingHas("./db.sql\n", "db.sql") || !listingPrefix("./public/a\n", "public/") {
		t.Fatal("leading ./ must be ignored")
	}
}

func TestBackupEntriesBrowsesOneLevel(t *testing.T) {
	h := newBX(true, wpListing)
	l := &Linux{H: h}
	root, err := l.BackupAdmin("ornek.com", sites.BackupOp{Op: "entries", Name: "20200101000000.tar.gz"})
	if err != nil {
		t.Fatal(err)
	}
	if root.Scope != "all" || len(root.Entries) != 3 || root.Entries[0].Name != "wp-content" || !root.Entries[0].Dir || root.Entries[1].Name != "index.php" && root.Entries[2].Name != "index.php" {
		t.Fatalf("root: %+v", root)
	}
	sub, _ := l.BackupAdmin("ornek.com", sites.BackupOp{Op: "entries", Name: "20200101000000.tar.gz", Path: "wp-content/uploads"})
	if len(sub.Entries) != 2 || sub.Entries[0].Name != "2024" || !sub.Entries[0].Dir || sub.Entries[1].Name != "a.jpg" || sub.Entries[1].Dir {
		t.Fatalf("uploads: %+v", sub)
	}
	if !h.has("tar -tzf " + backupRoot + "/ornek.com/20200101000000.tar.gz") {
		t.Fatal("must read the archive listing")
	}
	// a folder name that only shares a prefix must not leak in
	if got, _ := childrenOf("public/wp/a\npublic/wp-content/b\n", "public/", "wp"); len(got) != 1 || got[0].Name != "a" {
		t.Fatalf("prefix leak: %v", got)
	}
	// database-only archive has no file tree
	hd := newBX(true, "db.sql")
	d, _ := (&Linux{H: hd}).BackupAdmin("ornek.com", sites.BackupOp{Op: "entries", Name: "20200101000000-db.tar.gz"})
	if d.Scope != "db" || len(d.Entries) != 1 {
		t.Fatalf("db archive: %+v", d) // the dump itself shows at the archive root
	}
}

func TestChildrenOfCapsLargeFolders(t *testing.T) {
	var b strings.Builder
	for i := 0; i < sites.MaxBackupEntries+50; i++ {
		b.WriteString("public/f" + strings.Repeat("x", i%5) + string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) + string(rune('a'+(i/676)%26)) + "\n")
	}
	got, trunc := childrenOf(b.String(), "public/", "")
	if len(got) > sites.MaxBackupEntries || (len(got) == sites.MaxBackupEntries) != trunc {
		t.Fatalf("len %d trunc %v", len(got), trunc)
	}
}

func TestRestorePathOrderAndConfinement(t *testing.T) {
	h := newBX(true, wpListing)
	res, err := (&Linux{H: h}).BackupAdmin("ornek.com", sites.BackupOp{Op: "restore_path", Name: "20200101000000.tar.gz", Path: "wp-content/uploads/a.jpg"})
	if err != nil {
		t.Fatal(err)
	}
	safety := idx(h.fakeHost, "tar --acls -czf")
	extract := idx(h.fakeHost, "--no-wildcards")
	cp := idx(h.fakeHost, "cp -aT")
	if safety < 0 || extract < safety || cp < extract {
		t.Fatalf("order safety=%d extract=%d cp=%d: %v", safety, extract, cp, h.cmds)
	}
	if h.has("mysqldump") {
		t.Fatalf("the safety copy of a file restore must not dump the database: %v", h.cmds)
	}
	ex := h.cmds[extract]
	if !strings.HasSuffix(ex, " -- public/wp-content/uploads/a.jpg") || !strings.Contains(ex, "-C "+sitesRoot+"/.restore-path-ornek.com") {
		t.Fatalf("extract: %s", ex)
	}
	// the copy into the live tree runs as the site's own user, never as root
	if c := h.cmds[cp]; !strings.HasPrefix(c, "runuser -u "+ident("ornek.com")+" -- cp -aT -- "+sitesRoot+"/.restore-path-ornek.com/public/wp-content/uploads/a.jpg "+sitesRoot+"/ornek.com/public/wp-content/uploads/a.jpg") {
		t.Fatalf("cp: %s", c)
	}
	if !h.has("runuser -u "+ident("ornek.com")+" -- mkdir -p -- "+sitesRoot+"/ornek.com/public/wp-content/uploads") || !h.has("rm -rf -- "+sitesRoot+"/.restore-path-ornek.com") {
		t.Fatalf("parent dir / cleanup: %v", h.cmds)
	}
	if len(res.Steps) != 3 || !strings.Contains(res.Steps[2], "wp-content/uploads/a.jpg") {
		t.Fatalf("steps %v", res.Steps)
	}
	// a folder is merged (mkdir of the folder itself), a trailing slash is accepted
	hd := newBX(true, wpListing)
	hd.dir = true
	if _, err := (&Linux{H: hd}).BackupAdmin("ornek.com", sites.BackupOp{Op: "restore_path", Name: "20200101000000.tar.gz", Path: "wp-content/uploads/"}); err != nil {
		t.Fatal(err)
	}
	if !hd.has("mkdir -p -- "+sitesRoot+"/ornek.com/public/wp-content/uploads") || !hd.has("cp -aT -- "+sitesRoot+"/.restore-path-ornek.com/public/wp-content/uploads "+sitesRoot+"/ornek.com/public/wp-content/uploads") {
		t.Fatalf("folder restore: %v", hd.cmds)
	}
}

func TestRestorePathRefusals(t *testing.T) {
	run := func(h *bxHost, p string) error {
		_, err := (&Linux{H: h}).BackupAdmin("ornek.com", sites.BackupOp{Op: "restore_path", Name: "20200101000000.tar.gz", Path: p})
		return err
	}
	touched := func(h *bxHost) bool { return h.has("--no-wildcards") || h.has("tar --acls -czf") || h.has("cp -aT") }

	h := newBX(true, wpListing)
	if err := run(h, "wp-config.php"); err == nil || touched(h) {
		t.Fatalf("wp-config.php alone must be refused: %v", err)
	}
	h = newBX(true, wpListing)
	if err := run(h, "wp-content/uploads/yok.jpg"); err == nil || touched(h) {
		t.Fatalf("a path that is not in the archive must be refused before anything is touched: %v", err)
	}
	// a name that only shares a prefix with a real folder is not in the archive
	h = newBX(true, wpListing)
	if err := run(h, "wp-content/upl"); err == nil || touched(h) {
		t.Fatal("prefix of a folder name accepted")
	}
	h = newBX(true, wpListing)
	h.suspended = true
	if err := run(h, "index.php"); err == nil || touched(h) {
		t.Fatalf("suspended site: %v", err)
	}
	h = newBX(false, ".env\nreleases/1/a.js\ncurrent")
	h.app = true
	if err := run(h, "releases/1/a.js"); err == nil || touched(h) {
		t.Fatalf("app sites have no single-file restore: %v", err)
	}
	h = newBX(true, wpListing)
	h.symlink = true
	if err := run(h, "index.php"); err == nil || h.has("cp -aT") {
		t.Fatalf("symlinks must not be copied into the live site: %v", err)
	}
	// safety backup failing aborts before extraction
	h = newBX(true, wpListing)
	h.failOn = "tar --acls -czf"
	if err := run(h, "index.php"); err == nil || h.has("--no-wildcards") {
		t.Fatalf("must stop when the safety copy fails: %v", err)
	}
	// a failing copy points at the safety backup
	h = newBX(true, wpListing)
	h.failOn = "cp -aT"
	if err := run(h, "index.php"); err == nil || !strings.Contains(err.Error(), "güvenlik yedeği") {
		t.Fatalf("copy failure message: %v", err)
	}
	if !h.has("rm -rf -- " + sitesRoot + "/.restore-path-ornek.com") {
		t.Fatal("stage must be cleaned up after a failure")
	}
}

func TestBackupOpenStreamsAfterEnsuringArchive(t *testing.T) {
	old := openArchive
	defer func() { openArchive = old }()
	var opened string
	openArchive = func(p string) (io.ReadCloser, error) {
		opened = p
		return io.NopCloser(strings.NewReader("gzbytes")), nil
	}
	h := &bkHost{fakeHost: newFake(), statOut: "7"}
	rc, size, err := (&Linux{H: h}).BackupOpen("ornek.com", "20200101000000-files.tar.gz")
	if err != nil || size != 7 {
		t.Fatalf("%v %d", err, size)
	}
	defer rc.Close()
	if b, _ := io.ReadAll(rc); string(b) != "gzbytes" || opened != backupRoot+"/ornek.com/20200101000000-files.tar.gz" {
		t.Fatalf("%q %q", b, opened)
	}
	for _, n := range []string{"../../etc/shadow", "x.tar.gz", "20200101000000.tar.gz/../../a", ""} {
		if _, _, err := (&Linux{H: h}).BackupOpen("ornek.com", n); err == nil {
			t.Errorf("accepted %q", n)
		}
	}
	if _, _, err := (&Linux{H: h}).BackupOpen("../x", "20200101000000.tar.gz"); err == nil {
		t.Error("bad domain accepted")
	}
	h.statOut = "oops"
	if _, _, err := (&Linux{H: h}).BackupOpen("ornek.com", "20200101000000.tar.gz"); err == nil {
		t.Error("bad size accepted")
	}
}

// stubProv answers backup ops without a machine; everything else is dry-run.
type stubProv struct {
	sites.DryRun
	ops  []sites.BackupOp
	body string
}

func (s *stubProv) BackupAdmin(d string, op sites.BackupOp) (sites.BackupResult, error) {
	s.ops = append(s.ops, op)
	if op.Op == "restore_path" {
		return sites.BackupResult{}, io.ErrUnexpectedEOF
	}
	return sites.BackupResult{Keep: op.Keep, Steps: []string{"ok"}, Backup: &sites.BackupInfo{Name: "20200101000000-db.tar.gz", Scope: "db"}}, nil
}
func (s *stubProv) BackupOpen(d, n string) (io.ReadCloser, int64, error) {
	if n == "20200101000000-bad.tar.gz" || !sites.ValidBackupName(n) {
		return nil, 0, io.ErrClosedPipe
	}
	return io.NopCloser(strings.NewReader(s.body)), int64(len(s.body)), nil
}

// The agent protocol end to end over a real unix socket: a typed op, an op error, and a streamed download.
func TestProtocolBackupOpsAndDownloadStream(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "bkp") // unix socket paths are short (104 bytes on macOS); t.TempDir() can exceed it
	if err != nil {
		t.Skip("geçici dizin yok")
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "a.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("unix socket: %v", err)
	}
	defer ln.Close()
	prov := &stubProv{body: strings.Repeat("0123456789", 100000)} // 1 MB: larger than any socket buffer
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go handle(c, prov)
		}
	}()
	c := Client{Socket: sock}

	res, err := c.BackupAdmin("ornek.com", sites.BackupOp{Op: "create", Scope: "db"})
	if err != nil || res.Backup == nil || res.Backup.Name != "20200101000000-db.tar.gz" || len(prov.ops) != 1 || prov.ops[0].Scope != "db" {
		t.Fatalf("%+v %v %v", res, err, prov.ops)
	}
	if _, err := c.BackupAdmin("ornek.com", sites.BackupOp{Op: "restore_path", Name: "20200101000000.tar.gz", Path: "a"}); err == nil {
		t.Fatal("agent errors must reach the caller")
	}

	rc, size, err := c.BackupOpen("ornek.com", "20200101000000.tar.gz")
	if err != nil || size != int64(len(prov.body)) {
		t.Fatalf("%v %d", err, size)
	}
	got, err := io.ReadAll(rc)
	rc.Close()
	if err != nil || string(got) != prov.body {
		t.Fatalf("stream mismatch: %d bytes, %v", len(got), err)
	}
	if _, _, err := c.BackupOpen("ornek.com", "20200101000000-bad.tar.gz"); err == nil {
		t.Fatal("open errors must come back as an error, not as an empty stream")
	}
	// an op without its body is rejected by the agent
	if _, err := c.call(Request{Op: "backupx", Domain: "ornek.com"}); err == nil {
		t.Fatal("backupx without an op accepted")
	}
}
