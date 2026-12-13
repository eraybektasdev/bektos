package agent

import (
	"context"
	"errors"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// rdHost is a small virtual file system: enough for cat / ls / install / rm and the Caddy commands.
type rdHost struct {
	files      map[string]string
	cmds       []string
	validateOK bool
	reloadOK   bool
	validates  int
	reloads    int
}

func newRD(domain string) *rdHost {
	h := &rdHost{files: map[string]string{}, validateOK: true, reloadOK: true}
	h.files[caddyDir+"/"+domain+".caddy"] = caddyConf(domain, "/srv/sites/"+domain+"/public", "/run/php/x.sock")
	return h
}

func (h *rdHost) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	h.cmds = append(h.cmds, c)
	switch name {
	case "cat":
		if v, ok := h.files[args[len(args)-1]]; ok {
			return strings.TrimSpace(v), nil // like OSHost.Run
		}
		return "", errors.New("no such file")
	case "ls":
		dir := args[len(args)-1] + "/"
		var out []string
		for p := range h.files {
			if strings.HasPrefix(p, dir) && !strings.Contains(p[len(dir):], "/") {
				out = append(out, p[len(dir):])
			}
		}
		if len(out) == 0 {
			return "", errors.New("no such directory")
		}
		sort.Strings(out)
		return strings.Join(out, "\n"), nil
	case "rm":
		dir := args[len(args)-1] + "/"
		for p := range h.files {
			if strings.HasPrefix(p, dir) {
				delete(h.files, p)
			}
		}
	case "caddy":
		h.validates++
		if !h.validateOK {
			return "", errors.New("caddy: Error: adapting config: unrecognized directive")
		}
	case "systemctl":
		if len(args) > 0 && args[0] == "reload" {
			h.reloads++
			if !h.reloadOK {
				return "", errors.New("reload failed")
			}
		}
	}
	return "", nil
}

func (h *rdHost) WriteFile(p string, d []byte, _ os.FileMode) error {
	h.files[p] = string(d)
	return nil
}
func (h *rdHost) Remove(p string) error { delete(h.files, p); return nil }

const rdDom = "ornek.com"

func rdVhost(h *rdHost) string { return h.files[caddyDir+"/"+rdDom+".caddy"] }

func TestRedirectRulesRenderAndRoundTrip(t *testing.T) {
	h := newRD(rdDom)
	l := &Linux{H: h}
	orig := rdVhost(h)
	for _, r := range []sites.RedirectRule{
		{From: "/eski", To: "/yeni"},
		{From: "/blog", To: "https://haber.example.com/arsiv", Code: 302, Prefix: true},
		{From: "/docs/v1.2", To: "/kilavuz", Prefix: true, KeepRest: true},
		{From: "/", To: "/ana?x=1&y=2", Code: 302},
	} {
		if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "rule_set", Rule: &r}); err != nil {
			t.Fatalf("%+v: %v", r, err)
		}
	}
	conf := rdVhost(h)
	for _, want := range []string{
		"@bkr0 path /eski\n", "redir @bkr0 /yeni 301", // exact rules first, longest first
		"@bkr1 path /\n", "redir @bkr1 /ana?x=1&y=2 302",
		"@bkr2 path_regexp bkr2 (?i)^/docs/v1\\.2((?:/[A-Za-z0-9._~+-]+)*/?)$", "redir @bkr2 /kilavuz{re.bkr2.1} 301",
		"@bkr3 path /blog /blog/*", "redir @bkr3 https://haber.example.com/arsiv 302",
		"\troute {\n", redirBegin, redirEnd,
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("eksik %q:\n%s", want, conf)
		}
	}
	// the block sits inside the real site block, not in the www block
	if strings.Index(conf, redirBegin) < strings.Index(conf, "\n"+rdDom+" {\n") {
		t.Fatal("blok yanlış yerde")
	}
	if !strings.HasSuffix(conf, "file_server\n}\n") || !strings.Contains(conf, "php_fastcgi") {
		t.Fatal("site bloğunun geri kalanı bozulmamalı")
	}
	res, err := l.Redirects(rdDom, sites.RedirectOp{Op: "get"})
	if err != nil || len(res.Config.Rules) != 4 {
		t.Fatalf("%+v %v", res, err)
	}
	// same From replaces (case-insensitive), it does not add
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "rule_set", Rule: &sites.RedirectRule{From: "/ESKI", To: "/baska", Code: 302}}); err != nil {
		t.Fatal(err)
	}
	res, _ = l.Redirects(rdDom, sites.RedirectOp{Op: "get"})
	if len(res.Config.Rules) != 4 {
		t.Fatalf("üzerine yazmalı: %+v", res.Config.Rules)
	}
	// prefix rule can be deleted with or without the trailing slash
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "rule_del", From: "/blog/"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "rule_del", From: "/blog"}); err == nil {
		t.Fatal("olmayan kural silinemez")
	}
	for _, f := range []string{"/docs/v1.2", "/", "/ESKI"} {
		if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "rule_del", From: f}); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	if rdVhost(h) != orig {
		t.Fatalf("tüm kurallar silinince vhost eski hâline dönmeli:\n%s", rdVhost(h))
	}
}

func TestRedirectOpsValidateInput(t *testing.T) {
	h := newRD(rdDom)
	l := &Linux{H: h}
	orig := rdVhost(h)
	bad := []sites.RedirectRule{
		{From: "eski", To: "/y"}, {From: "/a b", To: "/y"}, {From: "/a/../b", To: "/y"}, {From: "/a//b", To: "/y"}, {From: "/a*", To: "/y"},
		{From: "/a?x=1", To: "/y"}, {From: "/a\n  respond 200", To: "/y"}, {From: "/a", To: "/y\n}\nrespond 200"}, {From: "/a", To: "//evil.com"},
		{From: "/a", To: "javascript:alert(1)"}, {From: "/a", To: "https://user:pw@evil.com/"}, {From: "/a", To: "/y z"}, {From: "/a", To: "/{http.request.uri}"},
		{From: "/a", To: "/y`"}, {From: "/a", To: "/y\""}, {From: "/a", To: "https://evil.com@x.com/"}, {From: "/a", To: "http://127.0.0.1/"},
		{From: "/a", To: "/y", Code: 307}, {From: "/a", To: "/y", Code: 200}, {From: "/a", To: "/", Prefix: true, KeepRest: true},
		{From: "/a", To: "/y?x=1", Prefix: true, KeepRest: true}, {From: "/a", To: "/a"}, {From: "/" + strings.Repeat("a", 200), To: "/y"},
		{From: "/a", To: "/" + strings.Repeat("a", 600)}, {From: "/a", To: ""}, {From: "", To: "/y"},
	}
	for _, r := range bad {
		r := r
		if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "rule_set", Rule: &r}); err == nil {
			t.Errorf("kabul edildi: %+v", r)
		}
	}
	if rdVhost(h) != orig || h.validates != 0 {
		t.Fatal("geçersiz girdi vhost'a ya da Caddy'ye ulaşmamalı")
	}
	for _, op := range []sites.RedirectOp{
		{Op: "nope"}, {Op: "rule_set"}, {Op: "rule_del", From: "/a b"}, {Op: "page_set", Code: 418, HTML: "x"}, {Op: "page_set", Code: 404, HTML: ""},
		{Op: "page_set", Code: 404, HTML: strings.Repeat("x", 64*1024+1)}, {Op: "page_del", Code: 200}, {Op: "page_del", Code: 404},
		{Op: "maint_on", Maint: &sites.Maintenance{Title: "a{b}"}}, {Op: "maint_on", Maint: &sites.Maintenance{Message: "`x`"}},
		{Op: "maint_on", Maint: &sites.Maintenance{Allow: []string{"1.2.3.4; reload"}}}, {Op: "maint_on", Maint: &sites.Maintenance{RetryAfter: 5}},
		{Op: "maint_on", Maint: &sites.Maintenance{Style: "neon"}}, {Op: "maint_on", Maint: &sites.Maintenance{Title: strings.Repeat("x", 101)}},
	} {
		if _, err := l.Redirects(rdDom, op); err == nil {
			t.Errorf("kabul edildi: %+v", op)
		}
	}
	if _, err := l.Redirects("../x", sites.RedirectOp{Op: "get"}); err == nil {
		t.Error("kötü alan adı")
	}
	if rdVhost(h) != orig || len(h.files) != 1 || h.validates != 0 {
		t.Fatalf("hiçbir şey değişmemeli: %v", h.files)
	}
}

func TestRedirectLoopsAndLimits(t *testing.T) {
	h := newRD(rdDom)
	l := &Linux{H: h}
	set := func(from, to string, prefix, keep bool) error {
		_, err := l.Redirects(rdDom, sites.RedirectOp{Op: "rule_set", Rule: &sites.RedirectRule{From: from, To: to, Prefix: prefix, KeepRest: keep}})
		return err
	}
	if err := set("/a", "/b", false, false); err != nil {
		t.Fatal(err)
	}
	if err := set("/b", "/a", false, false); err == nil || !strings.Contains(err.Error(), "döngü") {
		t.Fatalf("döngü reddedilmeli: %v", err)
	}
	if err := set("/", "/yeni", true, true); err == nil {
		t.Fatal("/ -> /yeni (alt yol ekle) kendi hedefine döner")
	}
	if err := set("/", "https://baska.example.com", true, true); err != nil {
		t.Fatal(err)
	}
	before := rdVhost(h)
	for i := 0; i < sites.MaxRedirectRules; i++ {
		if err := set("/x"+strings.Repeat("a", i), "https://baska.example.com/p", false, false); err != nil {
			if i < sites.MaxRedirectRules-2 {
				t.Fatalf("%d: %v", i, err)
			}
			break
		}
	}
	res, _ := l.Redirects(rdDom, sites.RedirectOp{Op: "get"})
	if len(res.Config.Rules) != sites.MaxRedirectRules {
		t.Fatalf("üst sınır: %d kural", len(res.Config.Rules))
	}
	if err := set("/fazla", "/y", false, false); err == nil {
		t.Fatal("51. kural reddedilmeli")
	}
	if rdVhost(h) == before {
		t.Fatal("sınıra kadar kurallar yazılmış olmalı")
	}
}

func TestRedirectCaddyRollback(t *testing.T) {
	for _, fail := range []string{"validate", "reload"} {
		h := newRD(rdDom)
		l := &Linux{H: h}
		orig := rdVhost(h)
		if fail == "validate" {
			h.validateOK = false
		} else {
			h.reloadOK = false
		}
		reloadsBefore := h.reloads
		_, err := l.Redirects(rdDom, sites.RedirectOp{Op: "rule_set", Rule: &sites.RedirectRule{From: "/a", To: "/b"}})
		if err == nil || !strings.Contains(err.Error(), "geri alındı") {
			t.Fatalf("%s: %v", fail, err)
		}
		if rdVhost(h) != orig {
			t.Fatalf("%s: vhost geri alınmadı:\n%s", fail, rdVhost(h))
		}
		if fail == "reload" && h.reloads != reloadsBefore+2 {
			t.Fatalf("yeniden yükleme başarısızsa eski yapılandırma tekrar yüklenmeli: %d", h.reloads)
		}
		// a page: the file goes back too (new page removed)
		_, err = l.Redirects(rdDom, sites.RedirectOp{Op: "page_set", Code: 404, HTML: "<h1>x</h1>"})
		if err == nil {
			t.Fatalf("%s: sayfa için de hata beklenir", fail)
		}
		if _, ok := h.files[pageDir(rdDom)+"/404.html"]; ok {
			t.Fatalf("%s: yeni sayfa dosyası geri alınmalı", fail)
		}
	}
	// an existing page is restored to its old content
	h := newRD(rdDom)
	l := &Linux{H: h}
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "page_set", Code: 404, HTML: "<h1>eski</h1>"}); err != nil {
		t.Fatal(err)
	}
	h.files[pageDir(rdDom)+"/503.html"] = "<h1>503</h1>"
	h.validateOK = false
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "page_set", Code: 500, HTML: "<h1>yeni</h1>"}); err == nil {
		t.Fatal("hata beklenir")
	}
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "page_del", Code: 404}); err == nil {
		t.Fatal("hata beklenir")
	}
	if h.files[pageDir(rdDom)+"/404.html"] != "<h1>eski</h1>" {
		t.Fatalf("silinen sayfa geri gelmeli: %q", h.files[pageDir(rdDom)+"/404.html"])
	}
}

func TestErrorPages(t *testing.T) {
	h := newRD(rdDom)
	l := &Linux{H: h}
	orig := rdVhost(h)
	html404 := "<!doctype html><title>404</title><style>body{color:red}</style><h1>{{yok}}</h1>"
	if res, err := l.Redirects(rdDom, sites.RedirectOp{Op: "page_set", Code: 404, HTML: html404}); err != nil || len(res.Config.Pages) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "page_set", Code: 503, HTML: "<h1>bakım</h1>"}); err != nil {
		t.Fatal(err)
	}
	p := pageDir(rdDom) + "/404.html"
	if h.files[p] != html404 {
		t.Fatal("sayfa içeriği olduğu gibi dosyaya yazılmalı (Caddy ayarına değil)")
	}
	conf := rdVhost(h)
	if strings.Contains(conf, "{{yok}}") || strings.Contains(conf, "color:red") {
		t.Fatal("sayfa HTML'i Caddy yapılandırmasına girmemeli")
	}
	for _, want := range []string{"handle_errors {", "root * " + pageDir(rdDom), "@bke404 expression {http.error.status_code} == 404", "rewrite * /404.html", "@bke503 expression {http.error.status_code} == 503"} {
		if !strings.Contains(conf, want) {
			t.Errorf("eksik %q:\n%s", want, conf)
		}
	}
	if !hasCmd(h.cmds, "install -d -m 0755 -o root -g root "+pagesDir+" "+pageDir(rdDom)) {
		t.Fatalf("dizin kök sahipli ve herkese okunur olmalı: %v", h.cmds)
	}
	res, err := l.Redirects(rdDom, sites.RedirectOp{Op: "get"})
	if err != nil || len(res.Config.Pages) != 2 || res.Config.Pages[0].Code != 404 || res.Config.Pages[0].HTML != html404 {
		t.Fatalf("%+v %v", res, err)
	}
	// updating the content of an existing page needs no new Caddy configuration
	v := h.validates
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "page_set", Code: 404, HTML: "<h1>yeni</h1>"}); err != nil {
		t.Fatal(err)
	}
	if h.validates != v || h.files[p] != "<h1>yeni</h1>" {
		t.Fatal("içerik güncellemesi yeniden yükleme gerektirmez")
	}
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "page_del", Code: 404}); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.files[p]; ok || strings.Contains(rdVhost(h), "bke404") {
		t.Fatal("sayfa ve bloğu silinmeli")
	}
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "page_del", Code: 503}); err != nil {
		t.Fatal(err)
	}
	if rdVhost(h) != orig {
		t.Fatalf("temiz geri dönmeli:\n%s", rdVhost(h))
	}
}

func hasCmd(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func TestMaintenanceMode(t *testing.T) {
	h := newRD(rdDom)
	l := &Linux{H: h}
	orig := rdVhost(h)
	m := sites.Maintenance{Title: "Güncelleme <b>sürüyor</b>", Message: "Yarım saat içinde döneriz.\nTeşekkürler & iyi günler", Style: "dark", RetryAfter: 600, Allow: []string{"203.0.113.7", "10.1.2.3/8", "2001:db8::1", "203.0.113.7"}}
	res, err := l.Redirects(rdDom, sites.RedirectOp{Op: "maint_on", Maint: &m})
	if err != nil || !res.Config.Maintenance.Enabled {
		t.Fatalf("%+v %v", res, err)
	}
	if got := res.Config.Maintenance.Allow; len(got) != 3 || got[1] != "10.0.0.0/8" {
		t.Fatalf("IP'ler kanonik ve tekil olmalı: %v", got)
	}
	conf := rdVhost(h)
	for _, want := range []string{
		"@bkm not remote_ip 203.0.113.7 10.0.0.0/8 2001:db8::1\n", "header @bkm Retry-After 600", "header @bkm Cache-Control no-store",
		"header @bkm X-Bektos-Maintenance 1", "respond @bkm `<!doctype html>", "` 503\n", "Güncelleme &lt;b&gt;sürüyor&lt;/b&gt;", "Teşekkürler &amp; iyi günler",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("eksik %q:\n%s", want, conf)
		}
	}
	if strings.Contains(conf, "<b>") {
		t.Fatal("başlık HTML olarak kaçırılmalı")
	}
	// the literal holds no brace (Caddy would read it as a placeholder)
	body := conf[strings.Index(conf, "respond @bkm `")+14:]
	body = body[:strings.Index(body, "` 503")]
	if strings.ContainsAny(body, "{}`") {
		t.Fatalf("sayfa sabitinde { } ya da ` olmamalı: %s", body)
	}
	// maintenance comes before the rules so it wins
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "rule_set", Rule: &sites.RedirectRule{From: "/a", To: "/b"}}); err != nil {
		t.Fatal(err)
	}
	conf = rdVhost(h)
	if strings.Index(conf, "respond @bkm") > strings.Index(conf, "redir @bkr0") {
		t.Fatal("bakım kuralların önünde olmalı")
	}
	// the saved settings come back, also while off
	if res, err = l.Redirects(rdDom, sites.RedirectOp{Op: "maint_off"}); err != nil || res.Config.Maintenance.Enabled {
		t.Fatalf("%+v %v", res, err)
	}
	conf = rdVhost(h)
	if strings.Contains(conf, "respond @bkm") || strings.Contains(conf, "@bkm") {
		t.Fatal("kapalıyken bakım yanıtı olmamalı")
	}
	g, _ := l.Redirects(rdDom, sites.RedirectOp{Op: "get"})
	if g.Config.Maintenance.Title != m.Title || g.Config.Maintenance.Style != "dark" || g.Config.Maintenance.RetryAfter != 600 || len(g.Config.Rules) != 1 {
		t.Fatalf("ayarlar saklanmalı: %+v", g.Config)
	}
	// without allow-list everybody gets the page; reopening reuses the saved settings
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "maint_off", Maint: &sites.Maintenance{Title: "Yeni", RetryAfter: 120}}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "maint_on"}); err != nil {
		t.Fatal(err)
	}
	conf = rdVhost(h)
	if !strings.Contains(conf, "@bkm path /*") || !strings.Contains(conf, "Retry-After 120") || !strings.Contains(conf, "<h1 style=\"font-size:1.6rem;margin:.25rem 0 .75rem\">Yeni</h1>") {
		t.Fatalf("%s", conf)
	}
	for _, op := range []string{"maint_off"} {
		if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: op}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "rule_del", From: "/a"}); err != nil {
		t.Fatal(err)
	}
	// only the saved (disabled) settings remain: no directive at all
	if strings.Contains(rdVhost(h), "route {") || strings.Contains(rdVhost(h), "respond @bkm") {
		t.Fatalf("yalnız ayar yorumu kalmalı:\n%s", rdVhost(h))
	}
	_ = orig
}

func TestRedirectsSuspendedSite(t *testing.T) {
	h := newRD(rdDom)
	l := &Linux{H: h}
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "rule_set", Rule: &sites.RedirectRule{From: "/a", To: "/b"}}); err != nil {
		t.Fatal(err)
	}
	saved := rdVhost(h)
	h.files[suspendPath(rdDom, "json")] = `{"at":"2026-01-01","kind":"wordpress"}`
	h.files[suspendPath(rdDom, "caddy")] = saved
	h.files[caddyDir+"/"+rdDom+".caddy"] = suspendedConf(rdDom)
	res, err := l.Redirects(rdDom, sites.RedirectOp{Op: "get"})
	if err != nil || len(res.Config.Rules) != 1 {
		t.Fatalf("askıdaki sitenin ayarı saklanan vhost'tan okunmalı: %+v %v", res, err)
	}
	for _, op := range []sites.RedirectOp{{Op: "rule_set", Rule: &sites.RedirectRule{From: "/c", To: "/d"}}, {Op: "rule_del", From: "/a"}, {Op: "maint_on"}, {Op: "page_set", Code: 404, HTML: "x"}} {
		if _, err := l.Redirects(rdDom, op); err == nil || !strings.Contains(err.Error(), "askıya") {
			t.Errorf("askıdaki siteye yazılamaz: %+v %v", op, err)
		}
	}
	if h.files[caddyDir+"/"+rdDom+".caddy"] != suspendedConf(rdDom) {
		t.Fatal("askı sayfası bozulmamalı")
	}
}

func TestRedirectsNeedsOwnSiteBlock(t *testing.T) {
	h := &rdHost{files: map[string]string{caddyDir + "/" + rdDom + ".caddy": "baska.com {\n\trespond 200\n}\n"}, validateOK: true, reloadOK: true}
	l := &Linux{H: h}
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "get"}); err == nil {
		t.Fatal("alan adının bloğu yoksa hata")
	}
	h2 := newRD(rdDom)
	delete(h2.files, caddyDir+"/"+rdDom+".caddy")
	if _, err := (&Linux{H: h2}).Redirects(rdDom, sites.RedirectOp{Op: "get"}); err == nil {
		t.Fatal("vhost yoksa hata")
	}
}

func TestDeprovisionRemovesPages(t *testing.T) {
	h := newRD(rdDom)
	l := &Linux{H: h}
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "page_set", Code: 404, HTML: "<h1>x</h1>"}); err != nil {
		t.Fatal(err)
	}
	_ = l.Deprovision(rdDom)
	if _, ok := h.files[pageDir(rdDom)+"/404.html"]; ok {
		t.Fatal("silinen sitenin özel sayfaları kalmamalı")
	}
}

func TestParseRedirectBlockDropsTamperedLines(t *testing.T) {
	conf := "ornek.com {\n" + redirBegin +
		"\t# rule 301 exact /ok /yeni\n" +
		"\t# rule 301 exact /x /y}\n" + // brace: invalid target
		"\t# rule 307 exact /z /y\n" +
		"\t# rule 301 weird /w /y\n" +
		"\t# maint {\"enabled\":true,\"title\":\"a{b\"}\n" +
		redirEnd + "}\n"
	rules, m := parseRedirectBlock(conf)
	if len(rules) != 1 || rules[0].From != "/ok" {
		t.Fatalf("%+v", rules)
	}
	if m.Title != "" || m.Enabled {
		t.Fatalf("geçersiz bakım ayarı yok sayılmalı: %+v", m)
	}
}
