package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

const evilVerbose = `drwxr-xr-x 0/0         0 2024-01-01 00:00 public/
lrwxrwxrwx 0/0         0 2024-01-01 00:00 public/lnk -> /etc
-rw-r--r-- 0/0        12 2024-01-01 00:00 public/lnk/ld.so.preload
-rw-r--r-- 0/0        99 2024-01-01 00:00 db.sql
`

const goodVerbose = `-rw-r--r-- 0/0        99 2024-01-01 00:00 db.sql
drwxr-xr-x 0/0         0 2024-01-01 00:00 public/
lrwxrwxrwx 0/0         0 2024-01-01 00:00 public/uploads -> /mnt/uploads
-rw-r--r-- 0/0        12 2024-01-01 00:00 public/a b.php
hrw-r--r-- 0/0         0 2024-01-01 00:00 public/h link to public/a b.php
-rw-r--r-- 0/0         1 2024-01-01 00:00 public/uploads2/x.jpg
`

func TestUnsafeArchive(t *testing.T) {
	if why := unsafeArchive(evilVerbose); why == "" || !strings.Contains(why, "public/lnk/ld.so.preload") {
		t.Fatalf("member below a symlink must be refused: %q", why)
	}
	if why := unsafeArchive(goodVerbose); why != "" {
		t.Fatalf("plain archive with a symlink as a leaf must pass: %q", why)
	}
	// hard link used as a directory prefix, ./ prefixes, trailing slashes
	hl := "hrw-r--r-- 0/0 0 2024-01-01 00:00 ./a/ link to x\n-rw-r--r-- 0/0 1 2024-01-01 00:00 ./a/b\n"
	if unsafeArchive(hl) == "" {
		t.Fatal("hard link prefix must be refused")
	}
	if unsafeArchive("-rw-r--r-- 0/0 1 2024-01-01 00:00 a/../../etc/x\n") == "" {
		t.Fatal("'..' member must be refused")
	}
	if unsafeArchive("") != "" {
		t.Fatal("empty listing is fine")
	}
}

type linkHost struct {
	*bkHost
	verbose string
}

func (h *linkHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "tar" && len(args) > 0 && strings.HasPrefix(args[0], "-tv") {
		h.rec(name + " " + strings.Join(args, " "))
		return h.verbose, nil
	}
	return h.bkHost.Run(ctx, stdin, name, args...)
}

// An archive that writes below a symlink it created itself must never reach `tar -x` run as root.
func TestRestoreRefusesArchiveThroughLink(t *testing.T) {
	h := &linkHost{bkHost: &bkHost{fakeHost: newFake(), wp: true, archives: "20200101000000.tar.gz",
		listing: "db.sql\npublic/\npublic/wp-config.php"}, verbose: evilVerbose}
	if _, err := (&Linux{H: h}).Restore("ornek.com", "20200101000000.tar.gz"); err == nil {
		t.Fatal("restore of a link-traversing archive must fail")
	}
	if h.has(" -xzf") || h.has("--defaults-extra-file") {
		t.Fatalf("nothing may be extracted or loaded: %v", h.cmds)
	}
	h2 := &linkHost{bkHost: h.bkHost, verbose: goodVerbose}
	if _, err := (&Linux{H: h2}).Restore("ornek.com", "20200101000000.tar.gz"); err != nil {
		t.Fatalf("a normal archive still restores: %v", err)
	}
}

type linkBX struct {
	*bxHost
	verbose string
}

func (h *linkBX) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "tar" && len(args) > 0 && strings.HasPrefix(args[0], "-tv") {
		h.rec(name + " " + strings.Join(args, " "))
		return h.verbose, nil
	}
	return h.bxHost.Run(ctx, stdin, name, args...)
}

func TestRestorePathRefusesArchiveThroughLink(t *testing.T) {
	h := &linkBX{bxHost: newBX(true, wpListing), verbose: evilVerbose}
	_, err := (&Linux{H: h}).BackupAdmin("ornek.com", sites.BackupOp{Op: "restore_path", Name: "20200101000000.tar.gz", Path: "wp-content/uploads/a.jpg"})
	if err == nil || h.has("--no-wildcards") || h.has("cp -aT") {
		t.Fatalf("must refuse before extracting: %v %v", err, h.cmds)
	}
}

type linkClone struct {
	*cloneHost
	verbose string
}

func (h *linkClone) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "tar" && len(args) > 0 && strings.HasPrefix(args[0], "-tv") {
		h.rec(name + " " + strings.Join(args, " "))
		return h.verbose, nil
	}
	return h.cloneHost.Run(ctx, stdin, name, args...)
}

func TestCloneFromBackupRefusesArchiveThroughLink(t *testing.T) {
	h := &linkClone{cloneHost: newClone(), verbose: evilVerbose}
	if _, err := (&Linux{H: h}).Clone("src.com", "dst.com", "20200101000000.tar.gz", false); err == nil || h.has(" -xzf") {
		t.Fatalf("must refuse before extracting: %v %v", err, h.cmds)
	}
}

type linkMV struct {
	*mvHost
	verbose string
}

func (h *linkMV) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "tar" && len(args) > 0 && strings.HasPrefix(args[0], "-tv") {
		h.cmds = append(h.cmds, name+" "+strings.Join(args, " "))
		return h.verbose, nil
	}
	return h.mvHost.Run(ctx, stdin, name, args...)
}

func TestMoveImportRefusesArchiveThroughLink(t *testing.T) {
	m := newMV("static")
	m.listing = "public/index.html"
	m.files[backupRoot+"/kaynak.example.net/20240101000000.tar.gz"] = "x"
	h := &linkMV{mvHost: m, verbose: evilVerbose}
	if _, err := (&Linux{H: h}).Move("", sites.MoveOp{Op: "import", From: "kaynak.example.net", Archive: "20240101000000.tar.gz", To: mvNew}); err == nil || m.has(" -xzf") {
		t.Fatalf("must refuse before extracting: %v %v", err, m.cmds)
	}
}

// Bypass 1: the owner/group text is free-form in the tar header. With --numeric-owner it is uid/gid, so a spaced name
// can no longer shift the columns; and a line that does not fit the expected shape refuses the whole archive.
func TestUnsafeArchiveOwnerShift(t *testing.T) {
	shifted := "lrwxrwxrwx a b c/root 0 2024-01-01 00:00 public -> /etc\n-rw-r--r-- 0/0 12 2024-01-01 00:00 public/ld.so.preload\n"
	if why := unsafeArchive(shifted); why == "" {
		t.Fatal("a listing with a shifted owner column must be refused (unparseable)")
	}
	numeric := "lrwxrwxrwx 0/0 0 2024-01-01 00:00 public -> /etc\n-rw-r--r-- 0/0 12 2024-01-01 00:00 public/ld.so.preload\n"
	if why := unsafeArchive(numeric); !strings.Contains(why, "public/ld.so.preload") {
		t.Fatalf("numeric-owner listing must be refused as a link traversal: %q", why)
	}
	for _, bad := range []string{"garbage line\n", "lrwxrwxrwx 0/0 0 2024-01-01 00:00 x -> /etc\n -> /tmp\n"} {
		if unsafeArchive(bad) == "" {
			t.Fatalf("unparseable listing must be refused: %q", bad)
		}
	}
}

// Bypass 2: the link target is attacker text too and may contain " -> ". Every split point is a candidate link name.
func TestUnsafeArchiveArrowInTarget(t *testing.T) {
	l := "drwxr-xr-x 0/0 0 2024-01-01 00:00 x/ -> y/\n" +
		"lrwxrwxrwx 0/0 0 2024-01-01 00:00 public -> x/ -> y/../../../../../etc\n" +
		"-rw-r--r-- 0/0 12 2024-01-01 00:00 public/ld.so.preload\n"
	if why := unsafeArchive(l); !strings.Contains(why, "public/ld.so.preload") {
		t.Fatalf("symlink with ' -> ' in its target must still register as 'public': %q", why)
	}
	h := "hrw-r--r-- 0/0 0 2024-01-01 00:00 pub link to a link to b\n-rw-r--r-- 0/0 1 2024-01-01 00:00 pub/x\n"
	if unsafeArchive(h) == "" {
		t.Fatal("hard link with ' link to ' in its target must register too")
	}
	if why := unsafeArchive("lrwxrwxrwx 0/0 0 2024-01-01 00:00 uploads -> ../shared\n"); why != "" {
		t.Fatalf("a leaf link with a '..' target is legitimate: %q", why)
	}
}

// The listing must be requested with numeric owners and escaped names.
func TestCheckArchiveLinksArgs(t *testing.T) {
	h := &linkHost{bkHost: &bkHost{fakeHost: newFake()}, verbose: goodVerbose}
	if err := (&Linux{H: h}).checkArchiveLinks(context.Background(), "/x.tar.gz", true); err != nil {
		t.Fatal(err)
	}
	if !h.has("--numeric-owner") || !h.has("--quoting-style=escape") {
		t.Fatalf("tar listing flags missing: %v", h.cmds)
	}
}
