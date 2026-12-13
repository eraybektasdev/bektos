package agent

import (
	"context"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

func me(t *testing.T) string {
	t.Helper()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	return u.Username
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A site user plants "<name>.tmp" -> victim. The root write must not touch the victim (it used to truncate it).
func TestOSHostWriteFileIgnoresPlantedTmpLink(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(dir, "x.tmp")); err != nil {
		t.Fatal(err)
	}
	if err := (OSHost{}).WriteFile(filepath.Join(dir, "x"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if read(t, victim) != "SECRET" {
		t.Fatal("planted .tmp link redirected the write")
	}
	if read(t, filepath.Join(dir, "x")) != "new" {
		t.Fatal("content not written")
	}
	// the destination itself being a link is replaced, not followed
	if err := os.Symlink(victim, filepath.Join(dir, "y")); err != nil {
		t.Fatal(err)
	}
	if err := (OSHost{}).WriteFile(filepath.Join(dir, "y"), []byte("new"), 0o640); err != nil {
		t.Fatal(err)
	}
	if read(t, victim) != "SECRET" {
		t.Fatal("destination link was followed")
	}
	if fi, _ := os.Lstat(filepath.Join(dir, "y")); fi.Mode()&os.ModeSymlink != 0 || fi.Mode().Perm() != 0o640 {
		t.Fatalf("y must be a regular 0640 file: %v", fi.Mode())
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(m) != 1 { // only the attacker's own link is left
		t.Fatalf("leftover temp files: %v", m)
	}
}

func TestWriteFileOwnedRefusesLinksInTheChain(t *testing.T) {
	home := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "victim"), []byte("SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(home, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	h := OSHost{}
	owner := me(t)
	// normal case works and keeps the mode
	if err := h.WriteFileOwned(home, home+"/public/wp-config.php", []byte("ok"), 0o640, owner); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(home + "/public/wp-config.php"); fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v", fi.Mode())
	}
	// planted temp-name link: the (random) temp name is never the planted one
	_ = os.Symlink(filepath.Join(outside, "victim"), home+"/public/.wp-config.php.tmp")
	if err := h.WriteFileOwned(home, home+"/public/wp-config.php", []byte("again"), 0o640, owner); err != nil {
		t.Fatal(err)
	}
	// public replaced by a link to another tree: refused, nothing written outside
	if err := os.RemoveAll(home + "/public"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, home+"/public"); err != nil {
		t.Fatal(err)
	}
	if err := h.WriteFileOwned(home, home+"/public/wp-config.php", []byte("evil"), 0o640, owner); err == nil {
		t.Fatal("link in the chain must be refused")
	}
	if err := h.MkdirOwned(home, home+"/public/x", 0o750, owner); err == nil {
		t.Fatal("mkdir through a link must be refused")
	}
	if _, err := os.Stat(filepath.Join(outside, "wp-config.php")); err == nil {
		t.Fatal("wrote outside the site")
	}
	if _, err := os.Stat(filepath.Join(outside, "x")); err == nil {
		t.Fatal("created a folder outside the site")
	}
	if read(t, filepath.Join(outside, "victim")) != "SECRET" {
		t.Fatal("victim changed")
	}
	// paths outside base or with .. are refused
	for _, bad := range []string{outside + "/f", home + "/../f", home + "/a/../../f", home} {
		if err := h.WriteFileOwned(home, bad, []byte("x"), 0o600, owner); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestMkdirOwnedSetsModeAndIsIdempotent(t *testing.T) {
	home := t.TempDir()
	h := OSHost{}
	if err := h.MkdirOwned(home, home+"/public", 0o750, me(t)); err != nil {
		t.Fatal(err)
	}
	if err := h.MkdirOwned(home, home+"/public", 0o750, me(t)); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(home + "/public"); !fi.IsDir() || fi.Mode().Perm() != 0o750 {
		t.Fatalf("%v", fi.Mode())
	}
}

func TestMoveOutNeverFollowsLinks(t *testing.T) {
	home := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "passwd")
	_ = os.WriteFile(secret, []byte("root:x"), 0o644)
	dest := t.TempDir()
	h := OSHost{}
	// a folder swapped for a link to another tree
	_ = os.Symlink(outside, home+"/a")
	if err := h.MoveOut(home, home+"/a/passwd", dest+"/q1"); err == nil {
		t.Fatal("folder link must be refused")
	}
	// the file itself is a link
	_ = os.Mkdir(home+"/b", 0o755)
	_ = os.Symlink(secret, home+"/b/passwd")
	if err := h.MoveOut(home, home+"/b/passwd", dest+"/q2"); err == nil {
		t.Fatal("file link must be refused")
	}
	if read(t, secret) != "root:x" {
		t.Fatal("outside file was moved")
	}
	// a regular file moves: copy is private, original gone
	_ = os.WriteFile(home+"/b/shell.php", []byte("<?php"), 0o644)
	if err := h.MoveOut(home, home+"/b/shell.php", dest+"/q3"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(dest + "/q3"); err != nil || fi.Mode().Perm() != 0o600 || read(t, dest+"/q3") != "<?php" {
		t.Fatalf("quarantine copy wrong: %v", err)
	}
	if _, err := os.Stat(home + "/b/shell.php"); err == nil {
		t.Fatal("original must be removed")
	}
	// directories are refused; an existing destination is never overwritten
	_ = os.Mkdir(home+"/d", 0o755)
	if err := h.MoveOut(home, home+"/d", dest+"/q4"); err == nil {
		t.Fatal("directory accepted")
	}
	_ = os.WriteFile(home+"/f", []byte("1"), 0o644)
	if err := h.MoveOut(home, home+"/f", dest+"/q3"); err == nil || read(t, dest+"/q3") != "<?php" {
		t.Fatal("existing quarantine file overwritten")
	}
}

// Fake hosts without ownedFS get plain commands, but the chown must never follow a link.
func TestWriteOwnedFallbackUsesChownH(t *testing.T) {
	h := newFake()
	l := &Linux{H: h}
	if err := l.writeOwned(context.Background(), "/srv/sites/a.com", "/srv/sites/a.com/.env", []byte("x"), 0o600, "wabc"); err != nil {
		t.Fatal(err)
	}
	if !h.has("chown -h wabc:wabc /srv/sites/a.com/.env") {
		t.Fatalf("%v", h.cmds)
	}
	if strings.Contains(strings.Join(h.cmds, "\n"), "chown wabc") {
		t.Fatal("chown without -h")
	}
}

// ownedRec is a host that has the descriptor-based capability and records how it is used.
type ownedRec struct {
	*hxHost
	writes, mkdirs, moves []string
}

func (o *ownedRec) WriteFileOwned(base, path string, d []byte, _ os.FileMode, owner string) error {
	o.writes = append(o.writes, base+"|"+path+"|"+owner)
	o.files[path] = string(d)
	return nil
}
func (o *ownedRec) MkdirOwned(base, path string, _ os.FileMode, owner string) error {
	o.mkdirs = append(o.mkdirs, base+"|"+path+"|"+owner)
	o.dirs[path] = true
	return nil
}
func (o *ownedRec) MoveOut(base, path, dest string) error {
	o.moves = append(o.moves, base+"|"+path+"|"+dest)
	return nil
}

// Document-root creation (folder + sample page) goes through the no-link descriptor chain below the site home, never
// through root-run install/chown on the tenant-owned public/ tree.
func TestEnsureDocrootUsesDescriptorChain(t *testing.T) {
	o := &ownedRec{hxHost: newHX("wordpress")}
	l := &Linux{H: o}
	if _, err := hxAdd(l, "subdomain", "blog.ornek.com", "siteler/magaza"); err != nil {
		t.Fatal(err)
	}
	id := ident(hxDom)
	home := "/srv/sites/" + hxDom
	want := []string{home + "|" + home + "/public/siteler|" + id, home + "|" + home + "/public/siteler/magaza|" + id}
	if strings.Join(o.mkdirs, "\n") != strings.Join(want, "\n") {
		t.Fatalf("mkdirs %v", o.mkdirs)
	}
	if len(o.writes) != 1 || o.writes[0] != home+"|"+home+"/public/siteler/magaza/index.html|"+id {
		t.Fatalf("writes %v", o.writes)
	}
	if anyCmd(o.hxHost.cmds, "install -d -o "+id) || anyCmd(o.hxHost.cmds, "chown "+id) {
		t.Fatalf("root install/chown on a tenant tree: %v", o.cmds)
	}
}

func TestNodeEnvWrittenWithoutFollowingLinks(t *testing.T) {
	o := &ownedRec{hxHost: newHX("wordpress")}
	l := &Linux{H: o}
	if err := l.writeEnv(context.Background(), "wabc", "/srv/sites/a.com", 3000, map[string]string{"A": "1"}); err != nil {
		t.Fatal(err)
	}
	if len(o.writes) != 1 || o.writes[0] != "/srv/sites/a.com|/srv/sites/a.com/.env|wabc" {
		t.Fatalf("%v", o.writes)
	}
	if anyCmd(o.hxHost.cmds, "chown") {
		t.Fatal("chown after write must not exist (the owner is set on the descriptor)")
	}
}

// Quarantine hands the move to the descriptor-based host method instead of a root `mv` on a re-resolved path.
func TestQuarantineUsesMoveOut(t *testing.T) {
	l, sh := newSec()
	o := &ownedSec{secHost: sh}
	l.H = o
	sh.realpath = "/srv/sites/ornek.com/public/wp-content/y.php"
	if _, err := l.Security("ornek.com", sites.SecurityOp{Op: "quarantine", Path: "wp-content/y.php"}); err != nil {
		t.Fatal(err)
	}
	if len(o.moves) != 1 || !strings.HasPrefix(o.moves[0], "/srv/sites/ornek.com|/srv/sites/ornek.com/public/wp-content/y.php|/var/backups/bektos/ornek.com/quarantine/") {
		t.Fatalf("%v", o.moves)
	}
	if sh.has("mv ") {
		t.Fatalf("root mv: %v", sh.cmds)
	}
}

type ownedSec struct {
	*secHost
	moves []string
}

func (o *ownedSec) WriteFileOwned(string, string, []byte, os.FileMode, string) error { return nil }
func (o *ownedSec) MkdirOwned(string, string, os.FileMode, string) error             { return nil }
func (o *ownedSec) MoveOut(b, p, d string) error {
	o.moves = append(o.moves, b+"|"+p+"|"+d)
	return nil
}

func anyCmd(cmds []string, sub string) bool {
	for _, c := range cmds {
		if strings.Contains(c, sub) {
			return true
		}
	}
	return false
}
