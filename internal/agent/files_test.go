package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

const root = "/srv/sites/ornek.com/public"

// fsHost emulates the few commands the file manager runs as the site user.
type fsHost struct {
	*bkHost
	links   map[string]string // realpath of key resolves to value
	missing map[string]bool
	exists  map[string]bool // `test -e` is true for these
	find    string
}

func (f *fsHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "runuser" && len(args) > 3 {
		cmd, rest := args[3], args[4:]
		last := ""
		if len(rest) > 0 {
			last = rest[len(rest)-1]
		}
		switch cmd {
		case "realpath":
			f.bkHost.fakeHost.cmds = append(f.bkHost.fakeHost.cmds, "runuser "+strings.Join(args, " "))
			f.bkHost.fakeHost.stdins = append(f.bkHost.fakeHost.stdins, stdin)
			if f.missing[last] {
				return "", errNo
			}
			for k, t := range f.links { // like the real thing: a link anywhere in the path redirects it
				if last == k || strings.HasPrefix(last, k+"/") {
					return t + strings.TrimPrefix(last, k), nil
				}
			}
			return last, nil
		case "find":
			f.bkHost.rec("runuser " + strings.Join(args, " "))
			return f.find, nil
		case "stat":
			f.bkHost.rec("runuser " + strings.Join(args, " "))
			if strings.Contains(strings.Join(rest, " "), "%F|%s") {
				return "regular file|5", nil
			}
			return "regular file", nil
		case "base64":
			f.bkHost.rec("runuser " + strings.Join(args, " "))
			return "aGVsbG8=", nil
		case "test":
			f.bkHost.rec("runuser " + strings.Join(args, " "))
			if f.exists[last] {
				return "", nil
			}
			return "", errNo
		}
	}
	return f.bkHost.Run(ctx, stdin, name, args...)
}

func newFS() *fsHost {
	return &fsHost{bkHost: &bkHost{fakeHost: newFake(), wp: true}, links: map[string]string{}, missing: map[string]bool{}, exists: map[string]bool{}}
}

func TestFilesListSortsAndHidesWpConfig(t *testing.T) {
	h := newFS()
	h.find = "f\t10\t1700000000.5\t644\tb.txt\x00d\t4096\t1700000000.0\t755\twp-content\x00f\t3000\t1.0\t640\twp-config.php\x00f\t1\t1.0\t644\tA.txt\x00l\t9\t1.0\t777\tlnk\x00"
	res, err := (&Linux{H: h}).Files("ornek.com", sites.FileOp{Op: "list", Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range res.Entries {
		names = append(names, e.Name+":"+e.Type)
	}
	if strings.Join(names, ",") != "wp-content:dir,A.txt:file,b.txt:file,lnk:link" {
		t.Fatalf("got %v", names)
	}
}

func TestFilesCannotLeaveRoot(t *testing.T) {
	h := newFS()
	h.links[root+"/evil"] = "/etc/shadow"
	h.links[root+"/dirlink"] = "/etc"
	h.missing[root+"/etc/passwd"] = true
	l := &Linux{H: h}
	for _, p := range []string{"/evil", "/dirlink", "../../etc/passwd", "/a/../../../etc/passwd"} {
		if _, err := l.Files("ornek.com", sites.FileOp{Op: "read", Path: p}); err == nil {
			t.Errorf("read %q allowed", p)
		}
	}
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "list", Path: "/dirlink"}); err == nil {
		t.Error("listing outside the root through a symlink allowed")
	}
	// a delete of a link inside root must act on the link: parent is resolved, last part is not
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "delete", Path: "/evil"}); err != nil {
		t.Fatalf("deleting the link itself should work: %v", err)
	}
	if !h.has("rm -rf -- " + root + "/evil") {
		t.Fatalf("must rm the link path, not its target: %v", h.cmds)
	}
	if h.has("rm -rf -- /etc/shadow") {
		t.Fatal("deleted the symlink TARGET")
	}
	// parent that escapes through a link must also be refused
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "write", Path: "/dirlink/new.txt", Data: []byte("x")}); err == nil {
		t.Error("write through a directory symlink allowed")
	}
}

func TestFilesProtectWpConfig(t *testing.T) {
	h := newFS()
	h.links[root+"/alias.txt"] = root + "/wp-config.php"
	l := &Linux{H: h}
	cases := []sites.FileOp{
		{Op: "read", Path: "/wp-config.php"}, {Op: "read", Path: "/alias.txt"}, {Op: "write", Path: "/wp-config.php", Data: []byte("x")},
		{Op: "delete", Path: "/wp-config.php"}, {Op: "rename", Path: "/wp-config.php", To: "/x.txt"}, {Op: "rename", Path: "/a.txt", To: "/wp-config.php"},
		{Op: "mkdir", Path: "/wp-config.php"}, {Op: "read", Path: "//./wp-config.php"},
	}
	for _, c := range cases {
		if _, err := l.Files("ornek.com", c); err == nil {
			t.Errorf("%+v allowed", c)
		}
	}
}

func TestFilesReadWriteDeleteRename(t *testing.T) {
	h := newFS()
	l := &Linux{H: h}
	res, err := l.Files("ornek.com", sites.FileOp{Op: "read", Path: "/a.txt"})
	if err != nil || string(res.Data) != "hello" {
		t.Fatalf("read: %v %q", err, res.Data)
	}
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "write", Path: "/new.txt", Data: []byte("içerik\n")}); err != nil {
		t.Fatal(err)
	}
	dd, mv := idx(h.fakeHost, "dd of="+root+"/new.txt.bektos-new"), idx(h.fakeHost, "mv -f -- "+root+"/new.txt.bektos-new "+root+"/new.txt")
	if dd < 0 || mv < dd || h.stdins[dd] != "içerik\n" {
		t.Fatalf("write must go through a temp file as the site user: %v", h.cmds)
	}
	if !h.has("runuser -u " + ident("ornek.com") + " -- dd") {
		t.Fatal("writes must run as the site user, never as root")
	}
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "delete", Path: "/"}); err == nil {
		t.Error("deleting the web root allowed")
	}
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "delete", Path: "/wp-content/old"}); err != nil || !h.has("rm -rf -- "+root+"/wp-content/old") {
		t.Fatalf("delete: %v", err)
	}
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "rename", Path: "/a", To: "/a/b"}); err == nil {
		t.Error("moving a folder into itself allowed")
	}
	h.exists[root+"/taken"] = true
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "rename", Path: "/a", To: "/taken"}); err == nil {
		t.Error("overwriting by rename allowed")
	}
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "rename", Path: "/a", To: "/b"}); err != nil || !h.has("mv -n -- "+root+"/a "+root+"/b") {
		t.Fatalf("rename: %v", err)
	}
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "write", Path: "/big", Data: make([]byte, sites.MaxFileBytes+1)}); err == nil {
		t.Error("oversize write allowed")
	}
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "chown", Path: "/a"}); err == nil {
		t.Error("unknown op allowed")
	}
}

func TestFilesRefusesUnknownSiteKind(t *testing.T) {
	h := &fsHost{bkHost: &bkHost{fakeHost: newFake()}, links: map[string]string{}, missing: map[string]bool{}, exists: map[string]bool{}}
	if _, err := (&Linux{H: h}).Files("ornek.com", sites.FileOp{Op: "list", Path: "/"}); err == nil {
		t.Fatal("a folder that is no known site kind was allowed")
	}
	if _, err := (&Linux{H: newFS()}).Files("../x", sites.FileOp{Op: "list", Path: "/"}); err == nil {
		t.Fatal("bad domain allowed")
	}
}
