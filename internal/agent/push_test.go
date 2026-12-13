package agent

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// pushHost: both sites are WordPress; wp-config prefixes and live blog_public are configurable.
type pushHost struct {
	*cloneHost
	srcPrefix, dstPrefix string
	liveVisible          string
	stagingLinks         map[string]bool // staging wp-content/<dir> names that are symbolic links
}

func (p *pushHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	cmd := name + " " + strings.Join(args, " ")
	if (name == "cat" || (name == "runuser" && len(args) == 6 && args[3] == "cat")) && strings.Contains(cmd, "wp-config.php") {
		p.rec(cmd)
		pf := p.dstPrefix
		if strings.Contains(cmd, "/src.com/") {
			pf = p.srcPrefix
		}
		return "<?php\n$table_prefix = '" + pf + "';\n", nil
	}
	if name == "runuser" && len(args) == 6 && args[2] == "--" && args[3] == "test" && args[4] == "-L" { // is it a link?
		p.rec(cmd)
		for d := range p.stagingLinks {
			if strings.HasSuffix(args[5], "/src.com/public/wp-content/"+d) {
				return "", nil
			}
		}
		return "", errNo
	}
	if name == "runuser" && len(args) == 6 && args[2] == "--" && args[3] == "test" && args[4] == "-d" { // staging/live probe as the site user
		p.rec(cmd)
		if strings.HasSuffix(args[5], "/mu-plugins") && strings.Contains(args[5], "/src.com/") {
			return "", errNo // staging has no mu-plugins
		}
		return "", nil
	}
	if name == "runuser" && strings.Contains(cmd, "option get blog_public") {
		p.rec(cmd)
		return p.liveVisible, nil
	}
	return p.cloneHost.Run(ctx, stdin, name, args...)
}

func newPush() *pushHost {
	return &pushHost{cloneHost: newClone(), srcPrefix: "wp_", dstPrefix: "wp_", liveVisible: "1"}
}

func TestPushAllOrderAndProtections(t *testing.T) {
	h := newPush()
	res, err := (&Linux{H: h}).Push("src.com", "dst.com", "all")
	if err != nil {
		t.Fatal(err)
	}
	backup := idx(h.fakeHost, "mysqldump --single-transaction --quick --result-file=/var/backups/bektos/dst.com/")
	codeCp := idx(h.fakeHost, "push-copy "+ident("src.com")+" /srv/sites/src.com/public/wp-content themes "+ident("dst.com")+" /srv/sites/dst.com/public/wp-content/themes.bektos-new")
	dump := idx(h.fakeHost, "mysqldump --single-transaction --quick --result-file=/var/backups/bektos/.push-")
	imp := idx(h.fakeHost, "--defaults-extra-file")
	sr := idx(h.fakeHost, "search-replace https://src.com https://dst.com")
	vis := idx(h.fakeHost, "option update blog_public 1")
	check := idx(h.fakeHost, "eval echo 'bektos-ok';")
	if !(backup >= 0 && codeCp > backup && dump > codeCp && imp > dump && sr > imp && vis > sr && check > vis) {
		t.Fatalf("wrong order backup=%d code=%d dump=%d import=%d replace=%d vis=%d check=%d\n%v", backup, codeCp, dump, imp, sr, vis, check, h.cmds)
	}
	if h.has("themes.bektos-old") && !h.has("-- mv -- /srv/sites/dst.com/public/wp-content/themes /srv/sites/dst.com/public/wp-content/themes.bektos-old") {
		t.Fatal("old directory must be moved aside, not deleted first")
	}
	if h.has("src.com/public/wp-content/mu-plugins") && h.has("push-copy "+ident("src.com")+" /srv/sites/src.com/public/wp-content mu-plugins") {
		t.Fatal("must skip directories staging does not have")
	}
	if h.has("wp-content/uploads") || h.has("wp-config.php /srv/sites/dst.com") || h.files["/srv/sites/dst.com/public/wp-config.php"] != "" {
		t.Fatal("uploads and the live wp-config.php must never be touched")
	}
	if len(res.Steps) < 5 {
		t.Fatalf("steps %v", res.Steps)
	}
}

func TestPushKeepsLiveSearchVisibility(t *testing.T) {
	h := newPush()
	h.liveVisible = "0" // the live site chose to hide itself; staging says 0 too: either way live's own value wins
	if _, err := (&Linux{H: h}).Push("src.com", "dst.com", "db"); err != nil || !h.has("option update blog_public 0") {
		t.Fatalf("live visibility must be restored: %v", err)
	}
	h = newPush()
	h.liveVisible = "garbage; rm -rf"
	if _, err := (&Linux{H: h}).Push("src.com", "dst.com", "db"); err != nil || !h.has("option update blog_public 1") {
		t.Fatal("an unexpected value must fall back to visible, never be passed on")
	}
}

func TestPushCodeOnlyLeavesDatabaseAlone(t *testing.T) {
	h := newPush()
	if _, err := (&Linux{H: h}).Push("src.com", "dst.com", "code"); err != nil {
		t.Fatal(err)
	}
	if h.has("search-replace") || h.has("--defaults-extra-file") || h.has("result-file=/var/backups/bektos/.push-") {
		t.Fatal("code push must not touch the database")
	}
}

func TestPushDBOnlyLeavesCodeAlone(t *testing.T) {
	h := newPush()
	if _, err := (&Linux{H: h}).Push("src.com", "dst.com", "db"); err != nil {
		t.Fatal(err)
	}
	if h.has("push-copy") {
		t.Fatal("db push must not copy files")
	}
}

func TestPushRollsBackLiveOnFailure(t *testing.T) {
	for _, fail := range []string{"bektos-ok", "search-replace", "push-copy"} {
		h := newPush()
		h.failOn = fail
		h.bkHost.archives = "20200101000000.tar.gz" // what the (faked) safety backup left
		h.bkHost.listing = "db.sql\npublic/wp-config.php"
		_, err := (&Linux{H: h}).Push("src.com", "dst.com", "all")
		if err == nil {
			t.Fatalf("%s: expected error", fail)
		}
		if !strings.Contains(err.Error(), "geri yüklendi") && !strings.Contains(err.Error(), "DÖNDÜRÜLEMEDİ") {
			t.Fatalf("%s: unexpected error %v", fail, err)
		}
		if !h.has("tar --acls --no-same-owner -xzf") {
			t.Fatalf("%s: live site must be restored from the safety backup: %v", fail, h.cmds)
		}
		if h.has("userdel") {
			t.Fatal("push must never remove users")
		}
	}
}

func TestPushNoBackupNoChange(t *testing.T) {
	h := newPush()
	h.failOn = "mysqldump --single-transaction --quick --result-file=/var/backups/bektos/dst.com/"
	if _, err := (&Linux{H: h}).Push("src.com", "dst.com", "all"); err == nil {
		t.Fatal("expected error")
	}
	if h.has("push-copy") || h.has("search-replace") {
		t.Fatal("nothing may change without a backup of the live site")
	}
}

func TestPushValidation(t *testing.T) {
	for _, c := range [][3]string{{"src.com", "src.com", "all"}, {"src.com", "dst.com", "uploads"}, {"src.com", "dst.com", ""}, {"../x", "dst.com", "all"}, {"src.com", "../d", "all"}} {
		if _, err := (&Linux{H: newPush()}).Push(c[0], c[1], c[2]); err == nil {
			t.Errorf("accepted %v", c)
		}
	}
	h := newPush()
	h.dstPrefix = "xy_"
	if _, err := (&Linux{H: h}).Push("src.com", "dst.com", "all"); err == nil || h.has("mysqldump") {
		t.Error("different table prefixes must be refused before anything happens")
	}
	if _, err := (&Linux{H: h}).Push("src.com", "dst.com", "code"); err != nil {
		t.Errorf("a code-only push does not care about the prefix: %v", err)
	}
	app := &pushHost{cloneHost: &cloneHost{bkHost: &bkHost{fakeHost: newFake(), app: true}, exists: map[string]bool{}}, srcPrefix: "wp_", dstPrefix: "wp_"}
	if _, err := (&Linux{H: app}).Push("src.com", "dst.com", "all"); err == nil {
		t.Error("app site accepted")
	}
}

// The wp-content trees belong to the site users (a link anywhere in them is theirs to plant): every command that
// reads or changes them must run as the staging / live site user, never as root, or a link could point root at a
// victim site or a system file.
func TestPushNeverTouchesWpContentAsRoot(t *testing.T) {
	h := newPush()
	if _, err := (&Linux{H: h}).Push("src.com", "dst.com", "code"); err != nil {
		t.Fatal(err)
	}
	sid, did := ident("src.com"), ident("dst.com")
	for _, c := range h.cmds {
		if !strings.Contains(c, "/wp-content") || strings.HasPrefix(c, "runuser -u "+did+" -- ") || strings.HasPrefix(c, "runuser -u "+sid+" -- ") {
			continue
		}
		if strings.HasPrefix(c, "bash -c") && strings.Contains(c, `runuser -u "$1"`) && strings.Contains(c, `runuser -u "$4"`) {
			continue // the copy pipe: read as staging user, written as live user
		}
		t.Errorf("root command on a tenant-controlled tree: %s", c)
	}
	for _, bad := range []string{" chown ", " cp -a "} {
		if h.has(bad) {
			t.Errorf("unexpected root command %q", bad)
		}
	}
}

// Both wp-config.php files are tenant-controlled: the table prefix is read as the owning site user, not by root.
func TestPushReadsPrefixesAsSiteUsers(t *testing.T) {
	h := newPush()
	_, _ = (&Linux{H: h}).Push("src.com", "dst.com", "db")
	for _, c := range h.cmds {
		if strings.HasPrefix(c, "cat -- ") && strings.HasSuffix(c, "/public/wp-config.php") {
			t.Fatalf("root cat of a tenant config: %s", c)
		}
	}
	if !h.has("runuser -u "+ident("src.com")+" -- cat -- /srv/sites/src.com/public/wp-config.php") || !h.has("runuser -u "+ident("dst.com")+" -- cat -- /srv/sites/dst.com/public/wp-config.php") {
		t.Fatalf("%v", h.cmds)
	}
}

// A staging themes folder that is a symlink is packed as a link member; --strip-components=1 then drops it and the live
// folder would be swapped for an EMPTY one. It must be refused before the backup, maintenance mode or any change.
func TestPushRefusesSymlinkedStagingCodeDir(t *testing.T) {
	for _, d := range pushDirs {
		h := newPush()
		h.stagingLinks = map[string]bool{d: true}
		_, err := (&Linux{H: h}).Push("src.com", "dst.com", "code")
		if err == nil || !strings.Contains(err.Error(), "sembolik bağlantı") || !strings.Contains(err.Error(), "wp-content/"+d) {
			t.Fatalf("%s: link must be refused with a clear message, got %v", d, err)
		}
		for _, bad := range []string{"push-copy", "mysqldump", "--maintenance", "maintenance", " mv -- ", " rm -rf"} {
			if h.has(bad) {
				t.Fatalf("%s: nothing may happen before the refusal (%q ran): %v", d, bad, h.cmds)
			}
		}
	}
	// a database-only push never looks at the code folders, so a link there does not matter
	h := newPush()
	h.stagingLinks = map[string]bool{"themes": true}
	if _, err := (&Linux{H: h}).Push("src.com", "dst.com", "db"); err != nil {
		t.Fatalf("db push must not care: %v", err)
	}
}

// A folder with mode 0555 inside the tree (a leftover .bektos-old, or a failed earlier push's .bektos-new) cannot be
// emptied by `rm -rf`: the live user must regain write access first, and that must happen before every removal.
func TestPushMakesTreesRemovableBeforeRm(t *testing.T) {
	h := newPush()
	if _, err := (&Linux{H: h}).Push("src.com", "dst.com", "code"); err != nil {
		t.Fatal(err)
	}
	did := ident("dst.com")
	base := "/srv/sites/dst.com/public/wp-content/themes"
	chmodNew := idx(h.fakeHost, "runuser -u "+did+" -- chmod -R u+rwX -- "+base+".bektos-new "+base+".bektos-old")
	rmNew := idx(h.fakeHost, "runuser -u "+did+" -- rm -rf -- "+base+".bektos-new "+base+".bektos-old")
	if chmodNew < 0 || rmNew < chmodNew {
		t.Fatalf("chmod must precede rm (chmod=%d rm=%d): %v", chmodNew, rmNew, h.cmds)
	}
	last := idx(h.fakeHost, "runuser -u "+did+" -- rm -rf -- "+base+".bektos-old")
	if last < 0 || idx(h.fakeHost, "runuser -u "+did+" -- chmod -R u+rwX -- "+base+".bektos-old") < 0 {
		t.Fatalf("the old tree must also be made removable before its final rm: %v", h.cmds)
	}
}

// The real tools, not a fake: a read-only (0555) subfolder defeats plain rm -rf but not the chmod+rm pair push runs.
func TestPushRmTreeRealFilesystem(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	old := dir + "/themes.bektos-old"
	if err := os.MkdirAll(old+"/vendor/lib", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old+"/vendor/lib/a.php", []byte("x"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(old+"/vendor/lib", 0o555); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(old+"/vendor", 0o555); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = exec.Command("chmod", "-R", "u+rwX", dir).Run() }()
	if err := exec.Command("rm", "-rf", "--", old).Run(); err == nil {
		if _, e := os.Stat(old); e != nil {
			t.Skip("this rm removes read-only folders anyway")
		}
	}
	if _, e := os.Stat(old); e != nil {
		t.Skip("this rm removes read-only folders anyway")
	}
	h := noRunuserHost{OSHost{}}
	l := &Linux{H: h}
	if err := l.forceRemove(context.Background(), "ignored", old); err != nil {
		t.Fatalf("forceRemove: %v", err)
	}
	if _, e := os.Stat(old); e == nil {
		t.Fatal("tree still there")
	}
}

// noRunuserHost runs `runuser -u X -- cmd args` as plain `cmd args` (the tests are not root and have no such user).
type noRunuserHost struct{ OSHost }

func (n noRunuserHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "runuser" && len(args) >= 4 && args[0] == "-u" && args[2] == "--" {
		return n.OSHost.Run(ctx, stdin, args[3], args[4:]...)
	}
	return n.OSHost.Run(ctx, stdin, name, args...)
}
