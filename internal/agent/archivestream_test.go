package agent

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// ---- OSHost.RunLines: the streaming reader behind every archive listing ----

// Run keeps the first MiB and the last 4 KiB of an output; RunLines must hand over every line.
func TestOSHostRunLinesIsComplete(t *testing.T) {
	const n = 300000 // ~2 MiB of "1\n2\n...": well over what Run keeps
	out, err := OSHost{}.Run(context.Background(), "", "seq", "1", fmt.Sprint(n))
	if err != nil || !strings.Contains(out, "çıktı kırpıldı") {
		t.Fatalf("fixture: Run must truncate this output (err=%v, len=%d)", err, len(out))
	}
	cnt, last := 0, ""
	err = OSHost{}.RunLines(context.Background(), "seq", []string{"1", fmt.Sprint(n)}, func(line string) error {
		cnt++
		last = line
		return nil
	})
	if err != nil || cnt != n || last != fmt.Sprint(n) {
		t.Fatalf("RunLines: err=%v count=%d last=%q", err, cnt, last)
	}
}

func TestOSHostRunLinesDetails(t *testing.T) {
	var got []string
	collect := func(l string) error { got = append(got, l); return nil }
	// a last line without newline, an empty line in the middle, stderr kept out of the lines
	err := OSHost{}.RunLines(context.Background(), "sh", []string{"-c", "printf 'a\\n\\nb'; echo warn >&2"}, collect)
	if err != nil || strings.Join(got, "|") != "a||b" {
		t.Fatalf("%v %q", err, got)
	}
	// non-zero exit is an error that carries stderr
	err = OSHost{}.RunLines(context.Background(), "sh", []string{"-c", "echo x; echo boom >&2; exit 3"}, func(string) error { return nil })
	if err == nil || exitCode(err) != 3 || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("failure must be reported with its exit code and stderr: %v", err)
	}
	// a line longer than the limit is an error, never cut
	err = OSHost{}.RunLines(context.Background(), "sh", []string{"-c", "head -c 2000000 /dev/zero | tr '\\0' a"}, func(string) error { return nil })
	if !errors.Is(err, errLineTooLong) {
		t.Fatalf("overlong line: %v", err)
	}
}

// fn refusing stops an endless command promptly and its own error is what comes back.
func TestOSHostRunLinesStopsOnCallbackError(t *testing.T) {
	stop := errors.New("yeter")
	n := 0
	t0 := time.Now()
	err := OSHost{}.RunLines(context.Background(), "yes", nil, func(string) error {
		if n++; n >= 10 {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) || time.Since(t0) > 4*time.Second {
		t.Fatalf("err=%v after %v", err, time.Since(t0))
	}
}

func TestOSHostRunLinesTimeLimit(t *testing.T) {
	ctx := limitCtx(context.Background(), 300*time.Millisecond)
	t0 := time.Now()
	if err := (OSHost{}).RunLines(ctx, "sleep", []string{"20"}, func(string) error { return nil }); err == nil || time.Since(t0) > 4*time.Second {
		t.Fatalf("time ceiling not applied: %v after %v", err, time.Since(t0))
	}
}

// ---- a host that behaves like the real one: Run truncates (capBuf + TrimSpace), RunLines streams ----

type bigHost struct {
	*fakeHost
	out map[string]string // command name -> full stdout
}

func (h *bigHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	_, _ = h.fakeHost.Run(ctx, stdin, name, args...)
	if s, ok := h.out[name]; ok {
		b := &capBuf{}
		_, _ = b.Write([]byte(s))
		return strings.TrimSpace(b.String()), nil // exactly what OSHost.Run returns
	}
	return "", nil
}

func (h *bigHost) RunLines(ctx context.Context, name string, args []string, fn func(string) error) error {
	h.fakeHost.cmds = append(h.fakeHost.cmds, name+" "+strings.Join(args, " "))
	for _, l := range strings.Split(h.out[name], "\n") {
		if e := fn(l); e != nil {
			return e
		}
	}
	return nil
}

// bigTarVerbose builds a `tar -tv` listing of n plain files (several MiB) with extra lines spliced in at the middle.
func bigTarVerbose(n int, middle ...string) string {
	var sb strings.Builder
	for i := 0; i < n; i++ {
		if i == n/2 {
			for _, m := range middle {
				sb.WriteString(m + "\n")
			}
		}
		fmt.Fprintf(&sb, "-rw-r--r-- 0/0 %9d 2024-01-01 00:00 public/wp-content/uploads/2024/01/dosya-adi-epey-uzun-%07d.jpg\n", i, i)
	}
	return sb.String()
}

func TestBigListingFixtureIsTruncatedByRun(t *testing.T) {
	h := &bigHost{fakeHost: newFake(), out: map[string]string{"tar": bigTarVerbose(30000)}}
	got, _ := h.Run(context.Background(), "", "tar", "-tvzf", "x")
	if !strings.Contains(got, "çıktı kırpıldı") {
		t.Fatal("the fixture must reproduce the real Run truncation, or the tests below prove nothing")
	}
}

// A large but harmless archive used to be refused (the truncation marker line is not a tar line); it must pass now.
func TestCheckArchiveLinksLargeListing(t *testing.T) {
	h := &bigHost{fakeHost: newFake(), out: map[string]string{"tar": bigTarVerbose(30000, "drwxr-xr-x 0/0 0 2024-01-01 00:00 public/wp-content/uploads/")}}
	if err := (&Linux{H: h}).checkArchiveLinks(context.Background(), "/b.tar.gz", true); err != nil {
		t.Fatalf("a big good archive must be accepted: %v", err)
	}
}

// A link traversal in the middle of a big listing must be found (a truncated view would have dropped it).
func TestCheckArchiveLinksFindsTraversalInTheMiddle(t *testing.T) {
	evil := []string{
		"lrwxrwxrwx 0/0 0 2024-01-01 00:00 public/lnk -> /etc",
		"-rw-r--r-- 0/0 12 2024-01-01 00:00 public/lnk/ld.so.preload",
	}
	h := &bigHost{fakeHost: newFake(), out: map[string]string{"tar": bigTarVerbose(30000, evil...)}}
	err := (&Linux{H: h}).checkArchiveLinks(context.Background(), "/b.tar.gz", true)
	if err == nil || !strings.Contains(err.Error(), "public/lnk/ld.so.preload") {
		t.Fatalf("traversal in the middle of a big listing must be refused for the right reason: %v", err)
	}
	// the other order: the member comes first, the link that covers it later
	rev := []string{
		"-rw-r--r-- 0/0 12 2024-01-01 00:00 public/lnk/ld.so.preload",
		"lrwxrwxrwx 0/0 0 2024-01-01 00:00 public/lnk -> /etc",
	}
	h = &bigHost{fakeHost: newFake(), out: map[string]string{"tar": bigTarVerbose(30000, rev...)}}
	if err := (&Linux{H: h}).checkArchiveLinks(context.Background(), "/b.tar.gz", true); err == nil || !strings.Contains(err.Error(), "public/lnk") {
		t.Fatalf("link after the member it covers must be refused too: %v", err)
	}
}

// The scanner keeps hashes of folders and links, not members: memory follows folders, not files.
func TestArchiveScannerMemoryFollowsFolders(t *testing.T) {
	a := newArchiveScanner()
	for _, l := range strings.Split(bigTarVerbose(100000), "\n") {
		if a.feed(l) != nil {
			t.Fatal(a.bad)
		}
	}
	if len(a.dirs) > 10 || len(a.links) != 0 {
		t.Fatalf("100000 files in 5 folders kept %d folder hashes", len(a.dirs))
	}
}

// ---- the member list readers (shape of a backup archive) ----

// db.sql / public/wp-config.php in the middle of a huge listing must still be seen (Run would have cut them out and a
// good backup would have been called "not a WordPress backup").
func TestTarNamesIsComplete(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 60000; i++ {
		if i == 30000 {
			sb.WriteString("db.sql\npublic/wp-config.php\n")
		}
		fmt.Fprintf(&sb, "public/wp-content/uploads/2024/01/dosya-adi-epey-uzun-%07d.jpg\n", i)
	}
	h := &bigHost{fakeHost: newFake(), out: map[string]string{"tar": sb.String()}}
	l := &Linux{H: h}
	cut, _ := h.Run(context.Background(), "", "tar", "-tzf", "x")
	if strings.Contains(cut, "public/wp-config.php") {
		t.Fatal("fixture: Run must have cut the middle out")
	}
	names, err := l.tarNames(context.Background(), "/b.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	a := shapeOf(names)
	if !a.hasDB || !a.hasConfig || a.kind != "wordpress" {
		t.Fatalf("shape from a complete listing: %+v", a)
	}
	if strings.Count(names, "\n") != 60001 {
		t.Fatalf("entries lost: %d", strings.Count(names, "\n"))
	}
}

func TestTarNamesTooBigIsAnExplicitError(t *testing.T) {
	old := archiveListMax
	archiveListMax = 1 << 10
	defer func() { archiveListMax = old }()
	h := &bigHost{fakeHost: newFake(), out: map[string]string{"tar": strings.Repeat("public/uzun-dosya-adi.php\n", 100)}}
	_, err := (&Linux{H: h}).tarNames(context.Background(), "/b.tar.gz")
	if !errors.Is(err, errListTooBig) || !strings.Contains(err.Error(), "işlem yapılmadı") {
		t.Fatalf("a listing over the cap must be an explicit error, never a silently cut list: %v", err)
	}
}

// ---- unzip branch of Import: the same link check as the tar branch ----

const evilZipInfo = `Archive:  /var/lib/bektos/incoming/site.zip
Zip file size: 745 bytes, number of entries: 3
drwxr-xr-x  3.0 unx        0 bx stor 26-Dec-11 23:19 public/
lrwxr-xr-x  3.0 unx        4 bx stor 26-Dec-11 23:19 public/lnk
-rw-r--r--  3.0 unx        2 tx stor 26-Dec-11 23:19 public/lnk/ld.so.preload
3 files, 6 bytes uncompressed, 6 bytes compressed:  0.0%`

const goodZipInfo = `Archive:  /var/lib/bektos/incoming/site.zip
Zip file size: 745 bytes, number of entries: 3
drwxr-xr-x  3.0 unx        0 bx stor 26-Dec-11 23:19 public_html/
-rw-r--r--  3.0 unx        2 tx stor 26-Dec-11 23:19 public_html/wp-config.php
lrwxr-xr-x  3.0 unx        4 bx stor 26-Dec-11 23:19 public_html/uploads
3 files, 6 bytes uncompressed, 6 bytes compressed:  0.0%`

type zipImp struct {
	impHost
	info string
}

func (h zipImp) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "zipinfo" {
		_, _ = h.fakeHost.Run(ctx, stdin, name, args...)
		return h.info, nil
	}
	return h.impHost.Run(ctx, stdin, name, args...)
}

func TestImportZipRefusesArchiveThroughLink(t *testing.T) {
	h := zipImp{impHost{newFake()}, evilZipInfo}
	_, err := (&Linux{H: h}).Import("ornek.com", sites.ImportOp{File: "site.zip"})
	if err == nil || !strings.Contains(err.Error(), "bağlantının altına") {
		t.Fatalf("zip with a member below a link must be refused: %v", err)
	}
	if h.has("unzip -q -o") {
		t.Fatalf("nothing may be extracted as root: %v", h.cmds)
	}
	// a leaf link (uploads symlink) is fine, as for tar
	h = zipImp{impHost{newFake()}, goodZipInfo}
	if _, err := (&Linux{H: h}).Import("ornek.com", sites.ImportOp{File: "site.zip"}); err != nil {
		t.Fatalf("normal zip must still import: %v", err)
	}
	if !h.has("zipinfo -s -- /var/lib/bektos/incoming/site.zip") || !h.has("unzip -q -o") {
		t.Fatalf("listing check then extraction expected: %v", h.cmds)
	}
}

func TestUnsafeZipListing(t *testing.T) {
	check := func(info string) string {
		a := newArchiveScanner()
		for _, l := range strings.Split(info, "\n") {
			if a.feedZip(l) != nil {
				break
			}
		}
		return a.bad
	}
	if why := check(evilZipInfo); !strings.Contains(why, "public/lnk/ld.so.preload") {
		t.Fatalf("%q", why)
	}
	if why := check(goodZipInfo); why != "" {
		t.Fatalf("%q", why)
	}
	for name, info := range map[string]string{
		"dotdot":    "-rw-r--r--  3.0 unx 2 tx stor 26-Dec-11 23:19 a/../../etc/x\n",
		"backslash": "-rw-r--r--  3.0 unx 2 tx stor 26-Dec-11 23:19 ..\\..\\etc\\x\n",
		"link then member (backslash path)": "lrwxr-xr-x  3.0 unx 4 bx stor 26-Dec-11 23:19 pub\n" +
			"-rw-r--r--  3.0 unx 2 tx stor 26-Dec-11 23:19 pub\\ld.so.preload\n",
		"member before link": "-rw-r--r--  3.0 unx 2 tx stor 26-Dec-11 23:19 pub/x\nlrwxr-xr-x  3.0 unx 4 bx stor 26-Dec-11 23:19 pub\n",
		"unknown line":       "this is not zipinfo output\n",
	} {
		if check(info) == "" {
			t.Errorf("%s: must be refused", name)
		}
	}
	if check("Archive:  x.zip\nZip file size: 22 bytes, number of entries: 0\nEmpty zipfile.\n") != "" {
		t.Error("empty archive is fine")
	}
}

// Real zip files, real zipinfo (Info-ZIP): the line format the parser relies on, with a listing far over what Run keeps.
func TestCheckZipLinksRealZipinfo(t *testing.T) {
	if _, err := exec.LookPath("zipinfo"); err != nil {
		t.Skip("zipinfo yok")
	}
	dir := t.TempDir()
	mk := func(name string, n int, extra ...[2]string) string { // extra: {name, symlinkTarget or ""}
		p := filepath.Join(dir, name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		zw := zip.NewWriter(f)
		add := func(nm, link string) {
			h := &zip.FileHeader{Name: nm, Method: zip.Store}
			if link != "" {
				h.SetMode(os.ModeSymlink | 0o777)
			} else {
				h.SetMode(0o644)
			}
			w, err := zw.CreateHeader(h)
			if err != nil {
				t.Fatal(err)
			}
			if link != "" {
				_, _ = w.Write([]byte(link))
			}
		}
		for i := 0; i < n; i++ {
			if i == n/2 {
				for _, e := range extra {
					add(e[0], e[1])
				}
			}
			add(fmt.Sprintf("public/wp-content/uploads/2024/01/dosya-adi-epey-uzun-%07d.jpg", i), "")
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
		return p
	}
	l := &Linux{H: OSHost{}}
	ctx := context.Background()

	big := mk("big.zip", 20000, [2]string{"public/uploads", "/mnt/uploads"}) // leaf link: allowed
	if out, _ := (OSHost{}).Run(ctx, "", "zipinfo", "-s", "--", big); !strings.Contains(out, "çıktı kırpıldı") {
		t.Fatal("fixture: the listing must exceed what Run keeps")
	}
	if err := l.checkZipLinks(ctx, big); err != nil {
		t.Fatalf("big zip with a leaf link: %v", err)
	}
	evil := mk("evil.zip", 20000, [2]string{"public/lnk", "/etc"}, [2]string{"public/lnk/ld.so.preload", ""})
	if err := l.checkZipLinks(ctx, evil); err == nil || !strings.Contains(err.Error(), "public/lnk/ld.so.preload") {
		t.Fatalf("link traversal in the middle of a big zip: %v", err)
	}
	dd := mk("dd.zip", 3, [2]string{"public/../../etc/x", ""})
	if err := l.checkZipLinks(ctx, dd); err == nil {
		t.Fatal("'..' entry must be refused")
	}
	if err := l.checkZipLinks(ctx, filepath.Join(dir, "yok.zip")); err == nil {
		t.Fatal("unreadable archive must not pass the check")
	}
}

// ---- the file manager's unzip: link / path checks must see every entry of a big archive too ----

// fxBig makes fxHost behave like the real one for listings: Run truncates, RunLines streams the whole output.
type fxBig struct{ *fxHost }

func (h fxBig) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	out, err := h.fxHost.Run(ctx, stdin, name, args...)
	if name == "runuser" && len(args) > 3 && args[3] == "zipinfo" {
		b := &capBuf{}
		_, _ = b.Write([]byte(out))
		return strings.TrimSpace(b.String()), err
	}
	return out, err
}

func (h fxBig) RunLines(ctx context.Context, name string, args []string, fn func(string) error) error {
	out, err := h.fxHost.Run(ctx, "", name, args...)
	if err != nil {
		return err
	}
	for _, l := range strings.Split(out, "\n") {
		if e := fn(l); e != nil {
			return e
		}
	}
	return nil
}

func bigZipinfo(n int, middle string) string {
	var sb strings.Builder
	sb.WriteString("Archive:  /x.zip\nZip file size: 1 bytes, number of entries: 20000\n")
	for i := 0; i < n; i++ {
		if i == n/2 {
			sb.WriteString(middle)
		}
		fmt.Fprintf(&sb, "-rw-r--r--  2.0 unx        9 tx        9 stor 20-Jan-01 10:00 public/wp-content/uploads/2024/01/dosya-adi-epey-uzun-%07d.jpg\n", i)
	}
	fmt.Fprintf(&sb, "%d files, 180000 bytes uncompressed, 180000 bytes compressed:  0.0%%\n", n)
	return sb.String()
}

func bigNames(n int, middle string) string {
	var sb strings.Builder
	for i := 0; i < n; i++ {
		if i == n/2 {
			sb.WriteString(middle)
		}
		fmt.Fprintf(&sb, "public/wp-content/uploads/2024/01/dosya-adi-epey-uzun-%07d.jpg\n", i)
	}
	return sb.String()
}

func TestFilesUnzipChecksEveryEntryOfABigListing(t *testing.T) {
	newHost := func(info, names string) (*Linux, fxBig) {
		h := newFX()
		h.kinds[root] = "directory"
		h.zipinfo, h.names = info, names
		fb := fxBig{h}
		return &Linux{H: fb}, fb
	}
	// fixture sanity: Run alone would have cut the middle of this listing out
	_, probe := newHost(bigZipinfo(20000, ""), "a.txt\n")
	if cut, _ := probe.Run(context.Background(), "", "runuser", "-u", "x", "--", "zipinfo", "--", "/z"); !strings.Contains(cut, "çıktı kırpıldı") {
		t.Fatal("fixture must exceed what Run keeps")
	}

	l, h := newHost(bigZipinfo(20000, ""), bigNames(20000, ""))
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "unzip", Path: "/paket.zip"}); err != nil {
		t.Fatalf("a big clean archive must still unzip: %v", err)
	}
	if !h.has("unzip -q -n -d") {
		t.Fatalf("not extracted: %v", h.cmds)
	}

	l, h = newHost(bigZipinfo(20000, "lrwxrwxrwx  2.0 unx        9 bx        9 stor 20-Jan-01 10:00 link\n"), bigNames(20000, ""))
	fileErr(t, l, sites.FileOp{Op: "unzip", Path: "/paket.zip"}, "sembolik bağlantı")
	if h.has("unzip -q") {
		t.Fatal("must not extract")
	}

	l, h = newHost(bigZipinfo(20000, ""), bigNames(20000, "../../etc/passwd\n"))
	fileErr(t, l, sites.FileOp{Op: "unzip", Path: "/paket.zip"}, "geçersiz yol")
	if h.has("unzip -q") {
		t.Fatal("must not extract")
	}
}
