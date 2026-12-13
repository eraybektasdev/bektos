package agent

import (
	"context"
	"strings"
	"testing"
)

type cloneHost struct {
	*bkHost
	exists map[string]bool // paths for which `test -e` succeeds
	idUsed bool
}

func (c *cloneHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	cmd := name + " " + strings.Join(args, " ")
	switch {
	case name == "test" && len(args) == 2 && args[0] == "-e":
		c.rec(cmd)
		if c.exists[args[1]] {
			return "", nil
		}
		return "", errNo
	case name == "id":
		c.rec(cmd)
		if c.idUsed {
			return "uid=1", nil
		}
		return "", errNo
	case name == "cat" || (name == "runuser" && len(args) == 6 && args[2] == "--" && args[3] == "cat"):
		c.rec(cmd)
		return "<?php\n$table_prefix = 'xy_';\n", nil
	case name == "test" && len(args) == 2 && args[0] == "-f" && strings.HasPrefix(args[1], backupRoot): // backup archive exists
		c.rec(cmd)
		return "", nil
	case name == "tar" && strings.Contains(cmd, "-tzf"):
		c.rec(cmd)
		return c.bkHost.listing, nil
	}
	return c.bkHost.Run(ctx, stdin, name, args...)
}

func newClone() *cloneHost {
	return &cloneHost{bkHost: &bkHost{fakeHost: newFake(), wp: true, listing: "db.sql\npublic/wp-config.php"}, exists: map[string]bool{}}
}

func TestCloneLiveOrder(t *testing.T) {
	h := newClone()
	res, err := (&Linux{H: h}).Clone("src.com", "dst.com", "", false)
	if err != nil {
		t.Fatal(err)
	}
	order := []string{"mysqldump", "useradd", "CREATE DATABASE", "clone-copy", "--defaults-extra-file", "search-replace https://src.com https://dst.com"}
	last := -1
	for _, o := range order {
		i := -1
		for k, c := range h.cmds {
			if strings.Contains(c, o) || (strings.Contains(h.stdins[k], o)) {
				i = k
				break
			}
		}
		if i < 0 || i < last {
			t.Fatalf("step %q out of order (%d after %d): %v", o, i, last, h.cmds)
		}
		last = i
	}
	if !h.has("search-replace http://src.com https://dst.com") || !h.has("search-replace //src.com //dst.com") {
		t.Fatal("all three address forms must be replaced")
	}
	if h.has("blog_public") {
		t.Fatal("a plain clone must not touch search-engine visibility")
	}
	if res.Credentials["login_url"] != "https://dst.com/wp-admin/" || res.Credentials["staging_password"] != "" {
		t.Fatalf("creds %v", res.Credentials)
	}
}

func TestCloneWpConfigIsNewAndKeepsPrefix(t *testing.T) {
	h := newClone()
	if _, err := (&Linux{H: h}).Clone("src.com", "dst.com", "", false); err != nil {
		t.Fatal(err)
	}
	cfg := h.files["/srv/sites/dst.com/public/wp-config.php"]
	did, sid := ident("dst.com"), ident("src.com")
	if !strings.Contains(cfg, "'DB_NAME', '"+did+"'") || strings.Contains(cfg, sid) {
		t.Fatalf("clone must use its own database credentials:\n%s", cfg)
	}
	if !strings.Contains(cfg, "$table_prefix = 'xy_';") {
		t.Fatalf("table prefix lost:\n%s", cfg)
	}
	if h.modes["/srv/sites/dst.com/public/wp-config.php"] != 0o640 || !h.has("runuser -u "+ident("dst.com")+" -- setfacl -P -x u:caddy /srv/sites/dst.com/public/wp-config.php") {
		t.Fatal("wp-config must be 0640 without web server access")
	}
}

func TestCloneStaging(t *testing.T) {
	h := newClone()
	res, err := (&Linux{H: h}).Clone("src.com", "stg.src2.com", "", true)
	if err != nil {
		t.Fatal(err)
	}
	conf := h.files["/etc/caddy/sites/stg.src2.com.caddy"]
	pw := res.Credentials["staging_password"]
	if pw == "" || !strings.Contains(conf, "basicauth") || !strings.Contains(conf, "noindex") || strings.Contains(conf, pw) {
		t.Fatalf("staging must be protected and store only a hash:\n%s", conf)
	}
	if !strings.Contains(conf, "$2a$") {
		t.Fatal("expected a bcrypt hash")
	}
	if !h.has("blog_public 0") {
		t.Fatal("staging must disable search-engine indexing")
	}
	for _, c := range h.cmds {
		if strings.Contains(c, pw) {
			t.Fatalf("password leaked into a command line: %s", c)
		}
	}
}

func TestCloneFromBackup(t *testing.T) {
	h := newClone()
	if _, err := (&Linux{H: h}).Clone("src.com", "dst.com", "20200101000000.tar.gz", false); err != nil {
		t.Fatal(err)
	}
	if h.has("mysqldump") {
		t.Fatal("cloning from a backup must not dump the live database")
	}
	if !h.has("tar --acls --no-same-owner -xzf "+backupRoot+"/src.com/20200101000000.tar.gz") || !h.has("cp -a "+backupRoot+"/.clone-") {
		t.Fatalf("must copy from the unpacked archive: %v", h.cmds)
	}
}

func TestCloneRollsBack(t *testing.T) {
	for _, fail := range []string{"search-replace", "clone-copy", "--defaults-extra-file"} {
		h := newClone()
		h.failOn = fail
		if _, err := (&Linux{H: h}).Clone("src.com", "dst.com", "", true); err == nil {
			t.Fatalf("%s: expected error", fail)
		}
		dropped := false
		for _, in := range h.stdins {
			dropped = dropped || strings.Contains(in, "DROP DATABASE IF EXISTS `"+ident("dst.com")+"`")
		}
		if !h.has("userdel --remove "+ident("dst.com")) || !dropped {
			t.Fatalf("%s: user and database must be rolled back: %v", fail, h.cmds)
		}
		if h.has("userdel --remove " + ident("src.com")) {
			t.Fatal("rollback touched the source site")
		}
		if !h.has("rm -rf -- " + backupRoot + "/.clone-") {
			t.Fatalf("%s: staging dir must be removed", fail)
		}
	}
}

func TestCloneValidation(t *testing.T) {
	cases := [][4]string{
		{"src.com", "src.com", "", ""}, {"src.com", "src.com.tr", "", ""}, {"../x", "dst.com", "", ""},
		{"src.com", "../dst", "", ""}, {"src.com", "dst.com", "../../etc", ""},
	}
	for _, c := range cases {
		if _, err := (&Linux{H: newClone()}).Clone(c[0], c[1], c[2], false); err == nil {
			t.Errorf("accepted %v", c)
		}
	}
	h := newClone()
	h.exists["/srv/sites/dst.com"] = true
	if _, err := (&Linux{H: h}).Clone("src.com", "dst.com", "", false); err == nil || h.has("useradd") {
		t.Error("must not touch an existing destination")
	}
	h = newClone()
	h.idUsed = true
	if _, err := (&Linux{H: h}).Clone("src.com", "dst.com", "", false); err == nil || h.has("useradd") {
		t.Error("existing user")
	}
	h = newClone()
	h.bkHost.listing = ".env\nreleases/"
	if _, err := (&Linux{H: h}).Clone("src.com", "dst.com", "20200101000000.tar.gz", false); err == nil || h.has("useradd") {
		t.Error("an app backup must not be cloned as WordPress")
	}
	app := &cloneHost{bkHost: &bkHost{fakeHost: newFake(), app: true}, exists: map[string]bool{}}
	if _, err := (&Linux{H: app}).Clone("src.com", "dst.com", "", false); err == nil {
		t.Error("app source accepted")
	}
}

// The live source tree belongs to the source site user (public/ itself may be a link to another site): it is read as
// that user and written as the new site's user, and its wp-config.php is read as that user too. Root never copies it.
func TestCloneLiveSourceIsNeverReadAsRoot(t *testing.T) {
	h := newClone()
	if _, err := (&Linux{H: h}).Clone("src.com", "dst.com", "", false); err != nil {
		t.Fatal(err)
	}
	sid, did := ident("src.com"), ident("dst.com")
	for _, c := range h.cmds {
		if strings.HasPrefix(c, "cp -a /srv/sites/src.com") || strings.HasPrefix(c, "cat -- /srv/sites/src.com") {
			t.Fatalf("root touches the live source tree: %s", c)
		}
	}
	if !h.has("runuser -u " + sid + " -- cat -- /srv/sites/src.com/public/wp-config.php") {
		t.Fatalf("source config not read as the source user: %v", h.cmds)
	}
	if !h.has(`runuser -u "$1" -- tar -C "$2" -cf - . | runuser -u "$3" -- tar -C "$4" -xpf - clone-copy ` + sid + " /srv/sites/src.com/public " + did + " /srv/sites/dst.com/public") {
		t.Fatalf("copy must be read as the source user and written as the new user: %v", h.cmds)
	}
}
