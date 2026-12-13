package agent

import "testing"

func TestWPUpdateBacksUpFirstThenUpdatesThenChecks(t *testing.T) {
	h := &bkHost{fakeHost: newFake(), wp: true}
	res, err := (&Linux{H: h}).WPUpdate("ornek.com", "all", "")
	if err != nil {
		t.Fatal(err)
	}
	dump := idx(h.fakeHost, "mysqldump")
	core := idx(h.fakeHost, "wp --path=/srv/sites/ornek.com/public --skip-plugins --skip-themes core update")
	plug := idx(h.fakeHost, "plugin update --all")
	theme := idx(h.fakeHost, "theme update --all")
	check := idx(h.fakeHost, "eval echo 'bektos-ok';")
	if dump < 0 || core < dump || plug < core || theme < plug || check < theme {
		t.Fatalf("wrong order %d %d %d %d %d: %v", dump, core, plug, theme, check, h.cmds)
	}
	if h.has("--skip-themes eval") {
		t.Fatal("health check must load plugins and themes")
	}
	if len(res.Steps) < 5 {
		t.Fatalf("steps %v", res.Steps)
	}
}

func TestWPUpdateRollsBackWhenSiteBreaks(t *testing.T) {
	h := &bkHost{fakeHost: newFake(), wp: true, archives: "20200101000000.tar.gz", listing: "db.sql\npublic/wp-config.php"}
	h.failOn = "bektos-ok"
	res, err := (&Linux{H: h}).WPUpdate("ornek.com", "plugin", "")
	if err == nil || !contains(err.Error(), "geri yüklendi") {
		t.Fatalf("want rollback error, got %v", err)
	}
	chk, restore := idx(h.fakeHost, "bektos-ok"), idx(h.fakeHost, "tar --acls --no-same-owner -xzf")
	if restore < chk {
		t.Fatalf("restore must follow the failed check: %v", h.cmds)
	}
	if len(res.Steps) == 0 {
		t.Fatal("steps should still be reported")
	}
}

func TestWPUpdateStopsAfterFailedStepAndRestores(t *testing.T) {
	h := &bkHost{fakeHost: newFake(), wp: true, archives: "20200101000000.tar.gz", listing: "db.sql\npublic/wp-config.php"}
	h.failOn = "plugin update"
	_, err := (&Linux{H: h}).WPUpdate("ornek.com", "all", "")
	if err == nil {
		t.Fatal("expected error")
	}
	if h.has("theme update") {
		t.Fatal("must not continue after a failed step")
	}
	if !h.has("tar --acls --no-same-owner -xzf") {
		t.Fatal("must restore")
	}
}

func TestWPUpdateNoBackupNoChange(t *testing.T) {
	h := &bkHost{fakeHost: newFake(), wp: true}
	h.failOn = "mysqldump"
	if _, err := (&Linux{H: h}).WPUpdate("ornek.com", "core", ""); err == nil {
		t.Fatal("expected error")
	}
	if h.has("core update") {
		t.Fatal("nothing may change without a backup")
	}
}

func TestWPUpdateValidation(t *testing.T) {
	l := &Linux{H: &bkHost{fakeHost: newFake(), wp: true}}
	for _, c := range [][3]string{{"../x", "core", ""}, {"ornek.com", "evil", ""}, {"ornek.com", "plugin", "a b"},
		{"ornek.com", "plugin", "--all"}, {"ornek.com", "plugin", "x;rm"}, {"ornek.com", "core", "x"}} {
		if _, err := l.WPUpdate(c[0], c[1], c[2]); err == nil {
			t.Errorf("accepted %v", c)
		}
	}
	app := &Linux{H: &bkHost{fakeHost: newFake(), app: true}}
	if _, err := app.WPUpdate("ornek.com", "core", ""); err == nil {
		t.Error("app site accepted")
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool { return indexOf(s, sub) >= 0 })()
}
func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
