package agent

import (
	"context"
	"strings"
	"testing"
)

type dbHost struct {
	*bkHost
	postIDs string
	failOn2 string
}

func (d *dbHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "runuser" && len(args) > 4 && args[3] == "wp" {
		c := strings.Join(args, " ")
		d.bkHost.fakeHost.cmds = append(d.bkHost.fakeHost.cmds, "runuser "+c)
		d.bkHost.fakeHost.stdins = append(d.bkHost.fakeHost.stdins, stdin)
		if d.failOn2 != "" && strings.Contains(c, d.failOn2) {
			return "", errNo
		}
		switch {
		case strings.Contains(c, "db prefix"):
			return "wp_", nil
		case strings.Contains(c, "information_schema") || strings.Contains(stdin, "information_schema"):
			return "wp_posts\t5000\t1200\nwp_options\t800\t300\nbroken line", nil
		case strings.Contains(stdin, "COUNT(*)"):
			return "40\t7\t2\t90\t1500", nil
		case strings.Contains(c, "post list"), strings.Contains(c, "comment list"):
			return d.postIDs, nil
		}
		return "Success: done", nil
	}
	return d.bkHost.Run(ctx, stdin, name, args...)
}

func newDB(ids string) *dbHost {
	return &dbHost{bkHost: &bkHost{fakeHost: newFake(), wp: true}, postIDs: ids}
}

func TestDBInfo(t *testing.T) {
	h := newDB("")
	res, err := (&Linux{H: h}).DB("ornek.com", "info")
	if err != nil || res.Info == nil {
		t.Fatal(err)
	}
	i := res.Info
	if i.SizeKB != 5800 || len(i.Tables) != 2 || i.Tables[0].Name != "wp_posts" || i.Revisions != 40 || i.SpamComments != 7 ||
		i.TrashComments != 2 || i.Transients != 90 || i.AutoloadKB != 1500 {
		t.Fatalf("%+v", i)
	}
	if h.has("mysqldump") {
		t.Fatal("info must not take a backup")
	}
}

func TestDBCleanupBacksUpAndChunks(t *testing.T) {
	var ids []string
	for i := 1; i <= 250; i++ {
		ids = append(ids, strings.Repeat("1", 1)+string(rune('0'+i%10))+"7")
	}
	h := newDB(strings.Join(ids, " ") + " ; rm -rf / $(x)")
	res, err := (&Linux{H: h}).DB("ornek.com", "revisions")
	if err != nil {
		t.Fatal(err)
	}
	dump, del := idx(h.fakeHost, "mysqldump"), idx(h.fakeHost, "post delete")
	if dump < 0 || del < dump {
		t.Fatalf("backup must precede deletion: %v", h.cmds)
	}
	n := 0
	for _, c := range h.cmds {
		if strings.Contains(c, "post delete") {
			n++
			if !strings.HasSuffix(c, "--force") || strings.ContainsAny(c, ";$(") {
				t.Fatalf("unsafe argv: %s", c)
			}
		}
	}
	if n != 3 { // 250 ids in chunks of 100; the injected junk tokens are dropped
		t.Fatalf("want 3 chunks, got %d", n)
	}
	if !strings.Contains(strings.Join(res.Steps, "|"), "250 eski sürüm") {
		t.Fatalf("steps %v", res.Steps)
	}
}

func TestDBCleanupNeedsBackup(t *testing.T) {
	h := newDB("1 2 3")
	h.bkHost.failOn = "mysqldump"
	if _, err := (&Linux{H: h}).DB("ornek.com", "spam"); err == nil {
		t.Fatal("expected error")
	}
	if h.has("comment delete") {
		t.Fatal("deleted without a backup")
	}
}

func TestDBSafeOpsSkipBackup(t *testing.T) {
	for _, op := range []string{"optimize", "transients"} {
		h := newDB("")
		if _, err := (&Linux{H: h}).DB("ornek.com", op); err != nil {
			t.Fatal(err)
		}
		if h.has("mysqldump") {
			t.Fatalf("%s should not need a backup", op)
		}
	}
	h := newDB("")
	if _, err := (&Linux{H: h}).DB("ornek.com", "transients"); err != nil || !h.has("transient delete --expired") {
		t.Fatal("must only delete EXPIRED transients")
	}
}

func TestDBValidation(t *testing.T) {
	l := &Linux{H: newDB("")}
	for _, op := range []string{"drop", "query", "", "info;x"} {
		if _, err := l.DB("ornek.com", op); err == nil {
			t.Errorf("accepted %q", op)
		}
	}
	if _, err := l.DB("../x", "info"); err == nil {
		t.Error("bad domain")
	}
	app := &Linux{H: &dbHost{bkHost: &bkHost{fakeHost: newFake(), app: true}}}
	if _, err := app.DB("ornek.com", "info"); err == nil {
		t.Error("app site accepted")
	}
}

func TestDBRejectsWeirdPrefix(t *testing.T) {
	h := newDB("")
	h2 := &prefixHost{dbHost: h}
	if _, err := (&Linux{H: h2}).DB("ornek.com", "info"); err == nil {
		t.Fatal("a prefix with SQL metacharacters must be refused")
	}
}

type prefixHost struct{ *dbHost }

func (p *prefixHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "runuser" && strings.Contains(strings.Join(args, " "), "db prefix") {
		return "wp_`; DROP TABLE x;--", nil
	}
	return p.dbHost.Run(ctx, stdin, name, args...)
}
