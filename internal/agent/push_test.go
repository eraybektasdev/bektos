package agent

import (
	"context"
	"strings"
	"testing"
)

// pushHost: both sites are WordPress; wp-config prefixes and live blog_public are configurable.
type pushHost struct {
	*cloneHost
	srcPrefix, dstPrefix string
	liveVisible          string
}

func (p *pushHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	cmd := name + " " + strings.Join(args, " ")
	if name == "cat" && strings.Contains(cmd, "wp-config.php") {
		p.rec(cmd)
		pf := p.dstPrefix
		if strings.Contains(cmd, "/src.com/") {
			pf = p.srcPrefix
		}
		return "<?php\n$table_prefix = '" + pf + "';\n", nil
	}
	if name == "test" && len(args) == 2 && args[0] == "-d" {
		p.rec(cmd)
		if strings.HasSuffix(args[1], "/mu-plugins") && strings.Contains(args[1], "/src.com/") {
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
	codeCp := idx(h.fakeHost, "cp -a /srv/sites/src.com/public/wp-content/themes /srv/sites/dst.com/public/wp-content/themes.bektos-new")
	dump := idx(h.fakeHost, "mysqldump --single-transaction --quick --result-file=/var/backups/bektos/.push-")
	imp := idx(h.fakeHost, "mysql "+ident("dst.com"))
	sr := idx(h.fakeHost, "search-replace https://src.com https://dst.com")
	vis := idx(h.fakeHost, "option update blog_public 1")
	check := idx(h.fakeHost, "eval echo 'bektos-ok';")
	if !(backup >= 0 && codeCp > backup && dump > codeCp && imp > dump && sr > imp && vis > sr && check > vis) {
		t.Fatalf("wrong order backup=%d code=%d dump=%d import=%d replace=%d vis=%d check=%d\n%v", backup, codeCp, dump, imp, sr, vis, check, h.cmds)
	}
	if h.has("themes.bektos-old") && !h.has("mv -- /srv/sites/dst.com/public/wp-content/themes /srv/sites/dst.com/public/wp-content/themes.bektos-old") {
		t.Fatal("old directory must be moved aside, not deleted first")
	}
	if h.has("src.com/public/wp-content/mu-plugins") && h.has("cp -a /srv/sites/src.com/public/wp-content/mu-plugins") {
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
	if h.has("search-replace") || h.has("mysql "+ident("dst.com")) || h.has("result-file=/var/backups/bektos/.push-") {
		t.Fatal("code push must not touch the database")
	}
}

func TestPushDBOnlyLeavesCodeAlone(t *testing.T) {
	h := newPush()
	if _, err := (&Linux{H: h}).Push("src.com", "dst.com", "db"); err != nil {
		t.Fatal(err)
	}
	if h.has("cp -a /srv/sites/src.com") {
		t.Fatal("db push must not copy files")
	}
}

func TestPushRollsBackLiveOnFailure(t *testing.T) {
	for _, fail := range []string{"bektos-ok", "search-replace", "cp -a /srv/sites/src.com"} {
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
		if !h.has("--same-owner") {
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
	if h.has("cp -a") || h.has("search-replace") {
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
