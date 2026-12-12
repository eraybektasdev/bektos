package agent

import (
	"context"
	"strings"
	"testing"
	"time"
)

// bkHost simulates a site's disk: which paths exist, what ls shows, what an archive contains.
type bkHost struct {
	*fakeHost
	wp       bool
	app      bool
	archives string // output of `ls -1` for the backup dir
	listing  string // output of `tar -tzf`
	statOut  string // output of `stat` (default 1234)
}

func (b *bkHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	switch {
	case name == "test" && strings.Contains(c, "wp-config.php"):
		b.rec(c)
		if b.wp {
			return "", nil
		}
		return "", errNo
	case name == "test" && strings.Contains(c, "/releases"):
		b.rec(c)
		if b.app {
			return "", nil
		}
		return "", errNo
	case name == "ls" && strings.Contains(c, backupRoot):
		b.rec(c)
		return b.archives, nil
	case name == "tar" && strings.Contains(c, "-tzf"):
		b.rec(c)
		return b.listing, nil
	case name == "runuser" && strings.Contains(c, "bektos-ok") && (b.failOn == "" || !strings.Contains(c, b.failOn)):
		b.rec(c)
		return "bektos-ok", nil
	case name == "stat":
		b.rec(c)
		if b.statOut != "" {
			return b.statOut, nil
		}
		return "1234", nil
	}
	return b.fakeHost.Run(ctx, stdin, name, args...)
}

func (b *bkHost) rec(c string) {
	b.fakeHost.cmds = append(b.fakeHost.cmds, c)
	b.fakeHost.stdins = append(b.fakeHost.stdins, "")
}

type errString string

func (e errString) Error() string { return string(e) }

const errNo = errString("no")

func idx(h *fakeHost, sub string) int {
	for i, c := range h.cmds {
		if strings.Contains(c, sub) {
			return i
		}
	}
	return -1
}

func TestBackupWordPress(t *testing.T) {
	h := &bkHost{fakeHost: newFake(), wp: true}
	b, err := (&Linux{H: h}).Backup("ornek.com")
	if err != nil {
		t.Fatal(err)
	}
	if !ValidBackupName(b.Name) || b.Size != 1234 {
		t.Fatalf("bad info %+v", b)
	}
	dump, tar, mv := idx(h.fakeHost, "mysqldump"), idx(h.fakeHost, "tar --acls -czf"), idx(h.fakeHost, "mv -- ")
	if dump < 0 || tar < dump || mv < tar {
		t.Fatalf("wrong order dump=%d tar=%d mv=%d: %v", dump, tar, mv, h.cmds)
	}
	if !h.has("install -d -m 0700 -o root -g root "+backupRoot) || !h.has("chmod 0600") {
		t.Fatal("backup dir/archive must be root-only")
	}
	if !strings.Contains(h.cmds[tar], ".part") {
		t.Fatal("must write to .part first and rename")
	}
}

func TestBackupFailureLeavesNoPartial(t *testing.T) {
	h := &bkHost{fakeHost: newFake(), wp: true}
	h.failOn = "tar --acls"
	if _, err := (&Linux{H: h}).Backup("ornek.com"); err == nil {
		t.Fatal("expected error")
	}
	if !h.has("rm -f -- ") || !h.has(".part") {
		t.Fatal("partial archive must be removed")
	}
	if h.has("mv -- ") {
		t.Fatal("must not publish a failed archive")
	}
}

func TestBackupNothingToBackUp(t *testing.T) {
	h := &bkHost{fakeHost: newFake()}
	if _, err := (&Linux{H: h}).Backup("ornek.com"); err == nil {
		t.Fatal("expected error")
	}
}

func TestBackupPrunesOldest(t *testing.T) {
	var names []string
	for i := 1; i <= 9; i++ {
		names = append(names, "2020010"+string(rune('0'+i))+"000000.tar.gz")
	}
	h := &bkHost{fakeHost: newFake(), app: true, archives: strings.Join(names, "\n")}
	if _, err := (&Linux{H: h}).Backup("ornek.com"); err != nil {
		t.Fatal(err)
	}
	if !h.has("rm -f -- "+backupRoot+"/ornek.com/20200101000000.tar.gz") || !h.has("20200102000000.tar.gz") {
		t.Fatalf("two oldest should go: %v", h.cmds)
	}
	if h.has("rm -f -- " + backupRoot + "/ornek.com/20200109000000.tar.gz") {
		t.Fatal("newest must stay")
	}
}

func TestBackupsListNewestFirst(t *testing.T) {
	h := &bkHost{fakeHost: newFake(), archives: "20200101000000.tar.gz\n20200103000000.tar.gz\nstray.txt"}
	l, err := (&Linux{H: h}).Backups("ornek.com")
	if err != nil || len(l) != 2 || l[0].Name != "20200103000000.tar.gz" {
		t.Fatalf("%v %v", l, err)
	}
}

func TestRestoreRejectsBadNames(t *testing.T) {
	l := &Linux{H: &bkHost{fakeHost: newFake(), wp: true}}
	for _, n := range []string{"../../etc/passwd", "x.tar.gz", "20200101000000.tar.gz/../a", "20200101000000.zip", ""} {
		if _, err := l.Restore("ornek.com", n); err == nil {
			t.Errorf("accepted %q", n)
		}
		if err := l.DeleteBackup("ornek.com", n); err == nil {
			t.Errorf("delete accepted %q", n)
		}
	}
	if _, err := l.Restore("../x", "20200101000000.tar.gz"); err == nil {
		t.Error("accepted bad domain")
	}
}

func TestRestoreWordPressTakesSafetyBackupFirst(t *testing.T) {
	h := &bkHost{fakeHost: newFake(), wp: true,
		archives: "20200101000000.tar.gz", listing: "db.sql\npublic/\npublic/wp-config.php"}
	res, err := (&Linux{H: h}).Restore("ornek.com", "20200101000000.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	safety, extract, sql, swap := idx(h.fakeHost, "mysqldump"), idx(h.fakeHost, "tar --acls --no-same-owner -xzf"), idx(h.fakeHost, "--defaults-extra-file"), idx(h.fakeHost, "/.public.old")
	if safety < 0 || extract < safety || sql < extract || swap < sql {
		t.Fatalf("wrong order safety=%d extract=%d sql=%d swap=%d: %v", safety, extract, sql, swap, h.cmds)
	}
	stage := sitesRoot + "/.restore-ornek.com"
	if !strings.HasSuffix(h.cmds[sql], " "+stage+"/db.sql "+sqlTmpPrefix+"Ab12Cd/client.cnf "+ident("ornek.com")+" plain "+ident("ornek.com")) {
		t.Fatalf("db restore must load the root-only stage's dump as the site user: %s", h.cmds[sql])
	}
	if len(res.Steps) < 3 {
		t.Fatalf("steps: %v", res.Steps)
	}
}

func TestRestoreRefusesWhenSafetyBackupFails(t *testing.T) {
	h := &bkHost{fakeHost: newFake(), wp: true, archives: "20200101000000.tar.gz", listing: "db.sql\npublic/wp-config.php"}
	h.failOn = "mysqldump"
	if _, err := (&Linux{H: h}).Restore("ornek.com", "20200101000000.tar.gz"); err == nil {
		t.Fatal("expected refusal")
	}
	if h.has("tar --acls --no-same-owner -xzf") || h.has("--defaults-extra-file") {
		t.Fatal("must not touch the site when the safety backup failed")
	}
}

func TestRestoreRejectsIncompatibleArchive(t *testing.T) {
	// a WordPress site must not be wiped for an archive that holds an app
	h := &bkHost{fakeHost: newFake(), wp: true, archives: "20200101000000.tar.gz", listing: ".env\nreleases/\ncurrent"}
	if _, err := (&Linux{H: h}).Restore("ornek.com", "20200101000000.tar.gz"); err == nil {
		t.Fatal("expected error")
	}
	if h.has("mysqldump") || h.has("tar --acls --no-same-owner -xzf") {
		t.Fatal("must check compatibility before doing anything")
	}
}

func TestRestoreAppStopsAndStarts(t *testing.T) {
	h := &bkHost{fakeHost: newFake(), app: true, archives: "20200101000000.tar.gz", listing: ".env\nreleases/20200101/\ncurrent"}
	if _, err := (&Linux{H: h}).Restore("ornek.com", "20200101000000.tar.gz"); err != nil {
		t.Fatal(err)
	}
	stop, start := idx(h.fakeHost, "systemctl stop bektos-app-"), idx(h.fakeHost, "systemctl start bektos-app-")
	if stop < 0 || start < stop {
		t.Fatalf("stop=%d start=%d %v", stop, start, h.cmds)
	}
}

func TestNextBackupNameNeverReusesAName(t *testing.T) {
	h := &bkHost{fakeHost: &fakeHost{}, archives: "29990101000000.tar.gz\n"}
	l := &Linux{H: h}
	if got := l.nextBackupName(context.Background(), backupRoot+"/a.test"); got != "29990101000001.tar.gz" {
		t.Fatalf("name must follow the newest archive, got %s", got)
	}
	// an archive made in the current second must not be reused either
	h.archives = time.Now().UTC().Format("20060102150405") + ".tar.gz\n"
	if got := l.nextBackupName(context.Background(), backupRoot+"/a.test"); got == strings.TrimSpace(h.archives) {
		t.Fatalf("same-second archive name reused: %s", got)
	}
	h.archives = ""
	if got := l.nextBackupName(context.Background(), backupRoot+"/a.test"); !strings.HasSuffix(got, ".tar.gz") || len(got) != len("20260101000000.tar.gz") {
		t.Fatalf("bad name %s", got)
	}
}
