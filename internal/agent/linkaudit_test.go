package agent

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

type lkLink struct {
	target   string
	readable bool
	raw      string // the link text; defaults to target
}

// lkHost plays the part of a server whose site users planted links. It answers the way the real commands do:
// find -P lists the links of the tree (public/ itself if it is a link, without looking into it), find -H follows
// public/ when it is a link, the site user's listing misses what lies below a folder the tenant closed to itself
// (blind), the web server's listing does not, and the classification script prints what linkScript prints.
type lkHost struct {
	cmds   []string
	domain []string
	links  map[string]lkLink // absolute path -> link
	failRm map[string]bool
	blind  map[string]bool // folders the site user cannot enter (chmod 050), the web server can
	// failures of the commands, by who ran them ("site" = the site user's find, "web", "classify")
	errs       map[string]error
	noReadlink bool
	onScan     func(id string) // called whenever a site user's find runs
}

func newLK(domains ...string) *lkHost {
	return &lkHost{domain: domains, links: map[string]lkLink{}, failRm: map[string]bool{}, blind: map[string]bool{}, errs: map[string]error{}}
}

func lkRaw(l lkLink) string {
	if l.raw != "" {
		return l.raw
	}
	return l.target
}

func (h *lkHost) isBlind(p string) bool {
	for b := range h.blind {
		if strings.HasPrefix(p, b+"/") {
			return true
		}
	}
	return false
}

// list is what `find FLAG public -type l` prints, for the site user or the web server's user.
func (h *lkHost) list(flag, public string, web bool) []string {
	var paths []string
	for p := range h.links {
		if p == public || strings.HasPrefix(p, public+"/") {
			paths = append(paths, p)
		}
	}
	if pl, ok := h.links[public]; ok && flag == "-H" {
		// -H follows public/ itself: what lies below its target shows up below public/
		for p := range h.links {
			if strings.HasPrefix(p, pl.target+"/") {
				paths = append(paths, public+strings.TrimPrefix(p, pl.target))
			}
		}
		paths = lkWithout(paths, public)
	}
	var out []string
	for _, p := range paths {
		if !web && h.isBlind(p) {
			continue
		}
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func lkWithout(a []string, s string) []string {
	var o []string
	for _, v := range a {
		if v != s {
			o = append(o, v)
		}
	}
	return o
}

// lookup finds a link by its path, also through public/ when that is a link (the kernel resolves it)
func (h *lkHost) lookup(p string) (lkLink, bool) {
	if l, ok := h.links[p]; ok {
		return l, true
	}
	for pub, pl := range h.links {
		if strings.HasSuffix(pub, "/public") && strings.HasPrefix(p, pub+"/") {
			if l, ok := h.links[pl.target+strings.TrimPrefix(p, pub)]; ok {
				return l, true
			}
		}
	}
	return lkLink{}, false
}

// remove deletes a link by path, also when the path goes through a public/ link
func (h *lkHost) remove(p string) {
	if _, ok := h.links[p]; ok {
		delete(h.links, p)
		return
	}
	for pub, pl := range h.links {
		if strings.HasSuffix(pub, "/public") && strings.HasPrefix(p, pub+"/") {
			delete(h.links, pl.target+strings.TrimPrefix(p, pub))
			return
		}
	}
}

func lkClassify(h *lkHost, p string) string {
	l, ok := h.lookup(p)
	if !ok {
		return ""
	}
	status, target, raw := "0", l.target, lkRaw(l)
	if l.readable {
		status = "1"
	}
	if h.isBlind(p) { // the site user cannot even walk to it: readlink fails
		status, target, raw = "2", "", ""
	}
	if l.target == "" {
		status = "2"
	}
	return fmt.Sprintf("%s %s %s %s", hex.EncodeToString([]byte(p)), hex.EncodeToString([]byte(target)), status, hex.EncodeToString([]byte(raw)))
}

func (h *lkHost) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	h.cmds = append(h.cmds, c)
	switch {
	case name == "ls":
		return strings.Join(h.domain, "\n"), nil
	case name == "runuser" && lkHas(args, "-exec"):
		user := args[1]
		flag := args[lkIndex(args, "find")+1]
		public := args[lkIndex(args, "find")+2]
		web := user == webUser
		key := "site"
		if web {
			key = "web"
		} else if h.onScan != nil {
			h.onScan(user)
		}
		var out []string
		if h.noReadlink && !web {
			out = []string{noReadlinkMarker}
		} else {
			for _, p := range h.list(flag, public, web) {
				if web {
					out = append(out, hex.EncodeToString([]byte(p)))
				} else if l := lkClassify(h, p); l != "" {
					out = append(out, l)
				}
			}
		}
		return strings.Join(out, "\n"), h.errs[key]
	case name == "runuser" && lkHas(args, "sh") && lkHas(args, linkScript):
		if h.noReadlink {
			return noReadlinkMarker, nil
		}
		var out []string
		for _, p := range args[lkIndex(args, linkScript)+2:] {
			if l := lkClassify(h, p); l != "" {
				out = append(out, l)
			}
		}
		return strings.Join(out, "\n"), h.errs["classify"]
	case name == "runuser" && lkHas(args, "-delete"):
		p := args[lkIndex(args, "-P")+1]
		if h.failRm[p] {
			return "", errString("izin yok")
		}
		h.remove(p)
		return "", nil
	}
	return "", nil
}
func (h *lkHost) WriteFile(string, []byte, os.FileMode) error { return nil }
func (h *lkHost) Remove(string) error                         { return nil }

func lkHas(a []string, s string) bool { return lkIndex(a, s) >= 0 }
func lkIndex(a []string, s string) int {
	for i, v := range a {
		if v == s {
			return i
		}
	}
	return -1
}

func lkSweep(t *testing.T, h *lkHost) []sites.LinkEvent {
	t.Helper()
	return lkSweepOn(t, &Linux{H: h})
}

func lkSweepOn(t *testing.T, l *Linux) []sites.LinkEvent {
	t.Helper()
	r, err := l.Ext(sites.ExtOp{Op: "links.sweep"})
	if err != nil {
		t.Fatal(err)
	}
	var ev []sites.LinkEvent
	if e := json.Unmarshal(r.Data, &ev); e != nil {
		t.Fatal(e)
	}
	return ev
}

// exitErr is a command failure with the given exit status, the way OSHost reports it
func exitErr(t *testing.T, code int) error {
	t.Helper()
	err := exec.Command("sh", "-c", fmt.Sprintf("exit %d", code)).Run()
	if err == nil {
		t.Fatal("beklenen hata yok")
	}
	return fmt.Errorf("find: %w: ", err)
}

func TestLinkSweepRemovesEscapingLinks(t *testing.T) {
	h := newLK("a.com", "b.com")
	a := sitesRoot + "/a.com"
	b := sitesRoot + "/b.com"
	h.links[a+"/public/steal"] = lkLink{target: b + "/public/secret.txt"}                         // another tenant's file
	h.links[a+"/public/sub/caddykey"] = lkLink{target: "/var/lib/caddy/.local/share/caddy/x.key"} // Caddy's private key
	h.links[a+"/public/dangling"] = lkLink{target: "/srv/sites/b.com/public/not-yet"}             // may exist tomorrow
	h.links[a+"/public/unresolved"] = lkLink{raw: "/srv/sites/b.com/x"}                           // readlink could not resolve it
	h.links[a+"/public/inside"] = lkLink{target: a + "/releases/1/index.php", readable: true}     // own tree
	h.links[a+"/public/inside-closed"] = lkLink{target: a + "/private"}                           // own tree, even if unreadable
	h.links[a+"/public/sibling"] = lkLink{target: sitesRoot + "/a.com.evil/x"}                    // prefix trick: not the same site
	h.links[a+"/public/world"] = lkLink{target: "/usr/share/php/Foo.php", readable: true}         // the user can read it anyway
	h.links[a+"/public/ne\nwline"] = lkLink{target: b + "/public/x"}                              // any file name
	h.links[b+"/public/own"] = lkLink{target: b + "/public/index.html", readable: true}
	h.links[b+"/public/to-a"] = lkLink{target: a + "/public/index.html"}
	// public/ itself replaced by a link
	h.domain = append(h.domain, "c.com")
	h.links[sitesRoot+"/c.com/public"] = lkLink{target: b + "/public"}

	ev := lkSweep(t, h)
	got := map[string]bool{}
	for _, e := range ev {
		if !e.Removed {
			t.Errorf("silinemedi: %+v", e)
		}
		got[e.Domain+":"+e.Path] = true
	}
	for _, want := range []string{"a.com:public/steal", "a.com:public/sub/caddykey", "a.com:public/dangling", "a.com:public/unresolved",
		"a.com:public/sibling", "a.com:public/ne\nwline", "b.com:public/to-a", "c.com:public"} {
		if !got[want] {
			t.Errorf("kaçan bağ bulunmadı: %q (olaylar: %+v)", want, ev)
		}
	}
	for _, keep := range []string{a + "/public/inside", a + "/public/inside-closed", a + "/public/world", b + "/public/own"} {
		if _, ok := h.links[keep]; !ok {
			t.Errorf("zararsız bağ silindi: %s", keep)
		}
	}
	for _, gone := range []string{a + "/public/steal", a + "/public/sub/caddykey", a + "/public/sibling", b + "/public/to-a", sitesRoot + "/c.com/public"} {
		if _, ok := h.links[gone]; ok {
			t.Errorf("bağ hâlâ duruyor: %s", gone)
		}
	}
	if len(ev) != 8 {
		t.Errorf("olay sayısı %d, beklenen 8: %+v", len(ev), ev)
	}
}

// Atlatma: public/ yerel bir bağa çevrilir; find -P onun içine bakmaz, Caddy izler.
func TestLinkSweepLooksThroughPublicLinkedInsideSite(t *testing.T) {
	h := newLK("a.com", "b.com")
	a, b := sitesRoot+"/a.com", sitesRoot+"/b.com"
	h.links[a+"/public"] = lkLink{target: a + "/public2", readable: true} // inside the site: itself harmless
	h.links[a+"/public2/steal"] = lkLink{target: b + "/public/secret"}
	h.links[a+"/public2/sub/ok"] = lkLink{target: a + "/public2/index.html", readable: true}
	ev := lkSweep(t, h)
	if len(ev) != 1 || ev[0].Path != "public/steal" || !ev[0].Removed {
		t.Fatalf("public bağının ardındaki bağ bulunmadı/silinmedi: %+v", ev)
	}
	if _, ok := h.links[a+"/public2/steal"]; ok {
		t.Fatal("bağ hâlâ duruyor")
	}
	if _, ok := h.links[a+"/public"]; !ok {
		t.Fatal("site içine giden public bağı silinmemeli")
	}
	// without the second look the planted link would never be seen: only the -H scan can find it
	h2 := newLK("a.com")
	h2.links[a+"/public"] = lkLink{target: a + "/public2", readable: true}
	h2.links[a+"/public2/steal"] = lkLink{target: b + "/public/secret"}
	scanned := ""
	for _, c := range func() []string { lkSweep(t, h2); return h2.cmds }() {
		if strings.Contains(c, " find -H "+a+"/public ") {
			scanned = c
		}
	}
	if scanned == "" {
		t.Fatalf("find -H ile ikinci tarama yapılmadı: %v", h2.cmds)
	}
}

// public/ site dışına giden bir bağsa okunabilir olsa da gider (kiracının yazabildiği /tmp/x gibi yerler)
func TestLinkSweepRemovesPublicLinkLeavingSite(t *testing.T) {
	h := newLK("a.com")
	a := sitesRoot + "/a.com"
	h.links[a+"/public"] = lkLink{target: "/tmp/x", readable: true}
	ev := lkSweep(t, h)
	if len(ev) != 1 || ev[0].Path != "public" || !ev[0].Removed {
		t.Fatalf("%+v", ev)
	}
}

// Kiracı klasörü kendine kapatır (chmod 050); Caddy ACL ile girer. Kiracının görünümü bağı görmez, web sunucusunun görünümü görür.
func TestLinkSweepSeesWhatOnlyTheWebServerSees(t *testing.T) {
	h := newLK("a.com")
	a := sitesRoot + "/a.com"
	h.blind[a+"/public/d"] = true
	h.links[a+"/public/d/k"] = lkLink{target: "/var/lib/caddy/.local/share/caddy/x.key"}
	h.links[a+"/public/fine"] = lkLink{raw: "sub/file"} // cannot be resolved, but its text shows it cannot leave
	ev := lkSweep(t, h)
	if len(ev) != 1 {
		t.Fatalf("kör noktadaki bağ bulunamadı ya da fazla olay var: %+v", ev)
	}
	// the delete runs as the tenant, who cannot enter the folder: that is reported as stuck, not hidden
	rm := 0
	for _, e := range ev {
		if e.Path == "public/d/k" && e.Removed {
			rm++
		}
	}
	// the fake delete succeeds; the point here is that the link was found and judged
	if rm != 1 {
		t.Fatalf("anahtara giden bağ silinmedi: %+v", ev)
	}
	if _, ok := h.links[a+"/public/fine"]; !ok {
		t.Error("site içinde kalan çözümlenemeyen bağ silindi")
	}
	// the judging happens as the site user, never as the web server's user
	for _, c := range h.cmds {
		if strings.Contains(c, "-delete") && !strings.HasPrefix(c, "runuser -u "+ident("a.com")+" ") {
			t.Errorf("silme site kullanıcısıyla yapılmadı: %s", c)
		}
	}
}

func TestLinkSweepBlindSpotLinkThatCannotBeRemovedIsStuck(t *testing.T) {
	h := newLK("a.com")
	a := sitesRoot + "/a.com"
	h.blind[a+"/public/d"] = true
	h.links[a+"/public/d/k"] = lkLink{target: "/var/lib/caddy/x.key"}
	h.failRm[a+"/public/d/k"] = true // the tenant cannot enter d to delete it
	ev := lkSweep(t, h)
	if len(ev) != 1 || ev[0].Removed {
		t.Fatalf("silinemeyen bağ 'silindi' görünüyor: %+v", ev)
	}
}

// Tarama tamamlanamazsa "temiz" sayılmaz: olay olarak bildirilir.
func TestLinkSweepReportsIncompleteScan(t *testing.T) {
	cases := map[string]func(h *lkHost, t *testing.T){
		"web sunucusu görünümü": func(h *lkHost, t *testing.T) { h.errs["web"] = exitErr(t, 125) }, // runuser could not start
		"site kullanıcısı":      func(h *lkHost, t *testing.T) { h.errs["site"] = exitErr(t, 127) },
		"readlink -m":           func(h *lkHost, t *testing.T) { h.noReadlink = true },
	}
	for name, setup := range cases {
		h := newLK("a.com")
		h.links[sitesRoot+"/a.com/public/x"] = lkLink{target: sitesRoot + "/b.com/public/y"}
		setup(h, t)
		ev := lkSweep(t, h)
		var scan string
		for _, e := range ev {
			if e.Scan != "" && e.Domain == "a.com" {
				scan = e.Scan
			}
			if name == "readlink -m" && e.Scan == "" {
				t.Errorf("readlink yokken bağa dokunuldu: %+v", e)
			}
		}
		if scan == "" || !strings.Contains(scan, strings.Split(name, " ")[0]) {
			t.Errorf("%s: tamamlanamayan tarama bildirilmedi: %+v", name, ev)
		}
	}
	// find exits 1 for folders it could not enter: not a problem by itself (both views cover each other)
	h := newLK("a.com")
	h.errs["site"], h.errs["web"] = exitErr(t, 1), exitErr(t, 1)
	if ev := lkSweep(t, h); len(ev) != 0 {
		t.Fatalf("erişilemeyen klasör tek başına sorun sayıldı: %+v", ev)
	}
}

// The tenant tree is only ever touched as the site user (or listed as the web user), never as root.
func TestLinkSweepNeverTouchesTenantTreeAsRoot(t *testing.T) {
	h := newLK("a.com")
	h.links[sitesRoot+"/a.com/public/x"] = lkLink{target: "/srv/sites/b.com/public/y"}
	lkSweep(t, h)
	scanned, deleted, web := false, false, false
	for _, c := range h.cmds {
		switch {
		case strings.HasPrefix(c, "ls -1 "+sitesRoot):
		case strings.HasPrefix(c, "runuser -u "+ident("a.com")+" -- "):
			scanned = scanned || strings.Contains(c, " find -P "+sitesRoot+"/a.com/public -type l")
			deleted = deleted || strings.Contains(c, "-maxdepth 0 -type l -delete")
		case strings.HasPrefix(c, "runuser -u "+webUser+" -- "):
			web = web || strings.Contains(c, " find -P "+sitesRoot+"/a.com/public -type l")
			if strings.Contains(c, "-delete") || strings.Contains(c, " rm ") {
				t.Errorf("web kullanıcısı bir şey değiştirmemeli: %s", c)
			}
		default:
			t.Errorf("site ağacına site kullanıcısı olmadan dokunuldu: %s", c)
		}
	}
	if !scanned || !deleted || !web {
		t.Fatalf("tarama=%v web=%v silme=%v: %v", scanned, web, deleted, h.cmds)
	}
}

func TestLinkSweepReportsRemovalFailure(t *testing.T) {
	h := newLK("a.com")
	p := sitesRoot + "/a.com/public/x"
	h.links[p] = lkLink{target: "/srv/sites/b.com/public/y"}
	h.failRm[p] = true
	ev := lkSweep(t, h)
	if len(ev) != 1 || ev[0].Removed {
		t.Fatalf("silinemeyen bağ 'silindi' görünüyor: %+v", ev)
	}
}

func TestLinkSweepQuietWhenClean(t *testing.T) {
	h := newLK("a.com")
	h.links[sitesRoot+"/a.com/public/ok"] = lkLink{target: sitesRoot + "/a.com/public/index.html", readable: true}
	if ev := lkSweep(t, h); len(ev) != 0 {
		t.Fatalf("temiz sitede olay: %+v", ev)
	}
	// junk in the sweep directory is not a site
	h = newLK("lost+found", "..", "-rf")
	if ev := lkSweep(t, h); len(ev) != 0 || len(h.cmds) != 1 {
		t.Fatalf("site olmayan girdi işlendi: %v %v", ev, h.cmds)
	}
}

// Taramalar üst üste binmez; bütçe dolarsa kalan siteler sonraki taramanın İLK siteleri olur.
func TestLinkSweepSingleFlightAndBudgetRotation(t *testing.T) {
	h := newLK("a.com", "b.com", "c.com")
	l := &Linux{H: h}
	// a sweep that is running makes a second call return at once without scanning
	l.linkMu.Lock()
	if ev := lkSweepOn(t, l); len(ev) != 0 || len(h.cmds) != 0 {
		t.Fatalf("süren taramaya rağmen ikincisi çalıştı: %v %v", ev, h.cmds)
	}
	l.linkMu.Unlock()

	oldBudget := linkBudget
	defer func() { linkBudget = oldBudget }()
	linkBudget = 80 * time.Millisecond
	h.onScan = func(string) { time.Sleep(120 * time.Millisecond) } // the first site eats the whole budget
	ev := lkSweepOn(t, l)
	if len(ev) != 1 || ev[0].Scan == "" || ev[0].Domain != "" || !strings.Contains(ev[0].Scan, "2 site") {
		t.Fatalf("bütçe aşımı bildirilmedi: %+v", ev)
	}
	// next sweep starts with the first site that was not reached
	linkBudget = oldBudget
	h.onScan = nil
	h.cmds = nil
	lkSweepOn(t, l)
	var order []string
	for _, c := range h.cmds {
		if strings.Contains(c, " find -P ") && strings.HasPrefix(c, "runuser -u "+ident("a.com")) {
			order = append(order, "a")
		}
		if strings.Contains(c, " find -P ") && strings.HasPrefix(c, "runuser -u "+ident("b.com")) {
			order = append(order, "b")
		}
		if strings.Contains(c, " find -P ") && strings.HasPrefix(c, "runuser -u "+ident("c.com")) {
			order = append(order, "c")
		}
	}
	if strings.Join(order, "") != "bc"+"a" {
		t.Fatalf("sıra %v, beklenen b c a", order)
	}
}

func TestParseLinkLine(t *testing.T) {
	enc := func(s string) string { return hex.EncodeToString([]byte(s)) }
	if r, ok := parseLinkLine(enc("/a/b\nc") + " " + enc("/x/y") + " 1 " + enc("../y")); !ok || r.path != "/a/b\nc" || r.target != "/x/y" || !r.readable() || r.raw != "../y" {
		t.Fatalf("%+v %v", r, ok)
	}
	if r, ok := parseLinkLine(enc("/a") + "  2 "); !ok || r.target != "" || r.status != 2 || r.raw != "" { // readlink could not resolve it
		t.Fatalf("%+v %v", r, ok)
	}
	for _, bad := range []string{"", "zz yy 0 ", enc("/a") + " " + enc("/b") + " 0", enc("/a") + " " + enc("/b") + " 3 ", enc("/a") + " " + enc("/b") + " 12 ",
		"/etc/passwd /x 1 ", " " + enc("/b") + " 0 ", enc("/a") + " " + enc("/b") + " 0  extra", enc("/a") + " " + enc("/b") + " 0 zz"} {
		if _, ok := parseLinkLine(bad); ok {
			t.Errorf("geçersiz satır kabul edildi: %q", bad)
		}
	}
}

func TestLinkVerdicts(t *testing.T) {
	home := "/srv/sites/a.com"
	cases := []struct {
		name   string
		r      linkRec
		escape bool
		root   bool
	}{
		{"inside", linkRec{target: home + "/releases/1", status: 0}, false, false},
		{"outside unreadable", linkRec{target: "/srv/sites/b.com/x", status: 0}, true, true},
		{"outside readable", linkRec{target: "/usr/share/x", status: 1}, false, true},
		{"prefix trick", linkRec{target: home + ".evil/x", status: 1}, false, true},
		{"unresolved, relative text", linkRec{status: 2, raw: "releases/42"}, false, false},
		{"unresolved, inside absolute", linkRec{status: 2, raw: home + "/releases/42"}, false, false},
		{"unresolved, dotdot", linkRec{status: 2, raw: "../../b.com/x"}, true, true},
		{"unresolved, dotdot inside text", linkRec{status: 2, raw: "a/../b"}, true, true},
		{"unresolved, outside absolute", linkRec{status: 2, raw: "/etc/shadow"}, true, true},
		{"unresolved, no text", linkRec{status: 2}, true, true},
	}
	for _, c := range cases {
		if got := linkEscapes(home, c.r); got != c.escape {
			t.Errorf("%s: linkEscapes=%v, beklenen %v", c.name, got, c.escape)
		}
		if c.name == "inside" {
			continue
		}
		if got := rootLinkEscapes(home, c.r); got != c.root {
			t.Errorf("%s: rootLinkEscapes=%v, beklenen %v", c.name, got, c.root)
		}
	}
}

func TestLinkScriptShape(t *testing.T) {
	for _, want := range []string{"readlink -m --", "od -An -v -tx1", "[ -r \"$t\" ]", "[ -x \"$t\" ]", "!noreadlink"} {
		if !strings.Contains(linkScript, want) {
			t.Errorf("betikte %q yok", want)
		}
	}
	if strings.Contains(linkScript, "rm ") || strings.Contains(linkScript, "chown") {
		t.Error("tarama betiği bir şeyi değiştirmemeli")
	}
}

// readlinkStub puts a `readlink` first in PATH that behaves like GNU readlink -m (macOS has no -m: python3 stands in)
// and fails on demand for names containing "unres". Returns false when no stand-in is possible.
func readlinkStub(t *testing.T) (dir string) {
	t.Helper()
	real, err := exec.LookPath("readlink")
	if err != nil {
		t.Skip("readlink yok")
	}
	native := ""
	if exec.Command(real, "-m", "--", "/").Run() == nil {
		native = "1"
	} else if _, e := exec.LookPath("python3"); e != nil {
		t.Skip("ne GNU readlink -m ne python3 var")
	}
	dir = t.TempDir()
	stub := `#!/bin/sh
case "$*" in *unres*) [ "$1" = "-m" ] && exit 1;; esac
if [ "$1" = "-m" ]; then
  if [ -n "$STUB_NATIVE_M" ]; then exec "$STUB_REAL_READLINK" "$@"; fi
  shift; [ "$1" = "--" ] && shift
  exec python3 -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$1"
fi
exec "$STUB_REAL_READLINK" "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "readlink"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STUB_REAL_READLINK", real)
	t.Setenv("STUB_NATIVE_M", native)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

func runLinkScript(t *testing.T, paths ...string) []linkRec {
	t.Helper()
	out, err := exec.Command("sh", append([]string{"-c", linkScript, "sh"}, paths...)...).Output()
	if err != nil {
		t.Fatalf("betik çalışmadı: %v (%s)", err, out)
	}
	var recs []linkRec
	for _, line := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		r, ok := parseLinkLine(line)
		if !ok {
			t.Fatalf("betik çıktısı ayrıştırılamadı: %q", line)
		}
		recs = append(recs, r)
	}
	return recs
}

// The script itself, run by a real sh on real links (not just its text): status, hex of odd names, trailing
// newlines, unresolved links, and the readlink-missing guard.
func TestLinkScriptRunsInRealShell(t *testing.T) {
	readlinkStub(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	outside := filepath.Join(root, "outside")
	for _, d := range []string{home + "/public", outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p string, mode os.FileMode) {
		if err := os.WriteFile(p, []byte("x"), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(home+"/index.php", 0o644)
	write(outside+"/open.txt", 0o644)
	ln := func(target, name string) string {
		p := filepath.Join(home, "public", name)
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	inside := ln("../index.php", "current")
	world := ln(outside+"/open.txt", "world")
	dangling := ln(outside+"/not-yet", "dangling")
	nl := ln(outside+"/trailing\n", "ne\nwline")
	unres := ln("whatever/x", "unres-link")
	recs := runLinkScript(t, inside, world, dangling, nl, unres)
	by := map[string]linkRec{}
	for _, r := range recs {
		by[r.path] = r
	}
	if r := by[inside]; r.status != 1 || r.target != filepath.Join(home, "index.php") || r.raw != "../index.php" || linkEscapes(home, r) {
		t.Errorf("site içi bağ: %+v", r)
	}
	if r := by[world]; r.status != 1 || !insideHome(root, r.target) || linkEscapes(home, r) {
		t.Errorf("okunabilir dış bağ: %+v", r)
	}
	if r := by[dangling]; r.status != 0 || r.target != outside+"/not-yet" || !linkEscapes(home, r) {
		t.Errorf("henüz olmayan hedefe bağ: %+v", r)
	}
	if r := by[nl]; r.path != nl || r.target != outside+"/trailing\n" || strings.TrimSuffix(r.raw, "\n") != outside+"/trailing" { // (BSD readlink prints the raw text without the extra newline: only the target must be exact)
		t.Errorf("satır sonlu ad/hedef bozuldu: %+v", r)
	}
	if r := by[unres]; r.status != 2 || r.target != "" || r.raw != "whatever/x" || linkEscapes(home, r) {
		t.Errorf("çözümlenemeyen ama site içinde kalan bağ: %+v", r)
	}
	// an unreadable file outside: only meaningful when not root
	if os.Geteuid() != 0 {
		secret := outside + "/secret"
		write(secret, 0o000)
		p := ln(secret, "steal")
		if r := runLinkScript(t, p)[0]; r.status != 0 || !linkEscapes(home, r) {
			t.Errorf("okunamayan dış dosya: %+v", r)
		}
	}
}

func TestLinkScriptWithoutReadlinkTouchesNothing(t *testing.T) {
	dir := t.TempDir()
	// a readlink that does not support -m (as busybox/older tools): exits non-zero
	if err := os.WriteFile(filepath.Join(dir, "readlink"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, _ := exec.Command("sh", "-c", linkScript, "sh", "/some/link").Output()
	if strings.TrimSpace(string(out)) != noReadlinkMarker {
		t.Fatalf("readlink -m yokken işaret basılmadı: %q", out)
	}
}
