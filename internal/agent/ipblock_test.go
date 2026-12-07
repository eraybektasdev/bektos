package agent

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

func ipOp(l *Linux, op sites.IPBlockOp) (sites.IPBlockResult, error) { return l.IPBlock(rdDom, op) }

func TestIPBlockRenderAndRoundTrip(t *testing.T) {
	h := newRD(rdDom)
	l := &Linux{H: h}
	orig := rdVhost(h)
	for _, op := range []sites.IPBlockOp{
		{Op: "deny_add", Entry: &sites.IPEntry{Value: "203.0.113.9", Note: "kaba kuvvet saldırısı"}},
		{Op: "deny_add", Entry: &sites.IPEntry{Value: "198.51.100.77/24"}}, // masked to 198.51.100.0/24
		{Op: "deny_add", Entry: &sites.IPEntry{Value: "2001:db8::1"}},
		{Op: "allow_add", Entry: &sites.IPEntry{Value: "198.51.100.5", Note: "ofis"}},
	} {
		op := op
		if _, err := ipOp(l, op); err != nil {
			t.Fatalf("%+v: %v", op, err)
		}
	}
	conf := rdVhost(h)
	for _, want := range []string{
		ipBegin, ipEnd, "# deny 203.0.113.9 kaba kuvvet saldırısı\n", "# deny 198.51.100.0/24\n", "# allow 198.51.100.5 ofis\n",
		"@bkid {\n\t\t\tremote_ip 203.0.113.9 198.51.100.0/24 2001:db8::1\n\t\t\tnot remote_ip 198.51.100.5\n\t\t}\n",
		"respond @bkid \"Forbidden\" 403",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("eksik %q:\n%s", want, conf)
		}
	}
	if strings.Contains(conf, "@bkia") || strings.Contains(conf, "@bkhl") {
		t.Fatal("kapalı kip ve hotlink render edilmemeli")
	}
	if strings.Index(conf, ipBegin) < strings.Index(conf, "\n"+rdDom+" {\n") {
		t.Fatal("blok yanlış yerde (www bloğuna girmemeli)")
	}
	if !strings.HasSuffix(conf, "file_server\n}\n") || !strings.Contains(conf, "php_fastcgi") || !strings.Contains(conf, "redir https://"+rdDom) {
		t.Fatal("site bloğunun geri kalanı bozulmamalı")
	}
	res, err := ipOp(l, sites.IPBlockOp{Op: "get"})
	if err != nil || len(res.Config.Deny) != 3 || len(res.Config.Allow) != 1 || res.Config.Deny[0].Note != "kaba kuvvet saldırısı" || res.Config.Allow[0].Note != "ofis" {
		t.Fatalf("%+v %v", res, err)
	}
	// the same value replaces (note changes), it does not add
	if _, err := ipOp(l, sites.IPBlockOp{Op: "deny_add", Entry: &sites.IPEntry{Value: "203.0.113.9", Note: "yeni not"}}); err != nil {
		t.Fatal(err)
	}
	res, _ = ipOp(l, sites.IPBlockOp{Op: "get"})
	if len(res.Config.Deny) != 3 || res.Config.Deny[2].Note != "yeni not" {
		t.Fatalf("üzerine yazmalı: %+v", res.Config.Deny)
	}
	if _, err := ipOp(l, sites.IPBlockOp{Op: "deny_del", Value: "198.51.100.0/24"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ipOp(l, sites.IPBlockOp{Op: "deny_del", Value: "198.51.100.0/24"}); err == nil {
		t.Fatal("olmayan IP silinemez")
	}
	for _, op := range []sites.IPBlockOp{{Op: "deny_del", Value: "203.0.113.9"}, {Op: "deny_del", Value: "2001:db8::1"}, {Op: "allow_del", Value: "198.51.100.5"}} {
		if _, err := ipOp(l, op); err != nil {
			t.Fatalf("%+v: %v", op, err)
		}
	}
	if rdVhost(h) != orig {
		t.Fatalf("her şey silinince vhost eski hâline dönmeli:\n%s", rdVhost(h))
	}
}

func TestIPBlockAllowOnlyAndPaths(t *testing.T) {
	h := newRD(rdDom)
	l := &Linux{H: h}
	orig := rdVhost(h)
	if _, err := ipOp(l, sites.IPBlockOp{Op: "mode_set", AllowOnly: true}); err == nil {
		t.Fatal("izinli liste boşken yalnız-izinli kipi açılamaz (site herkese kapanır)")
	}
	if rdVhost(h) != orig {
		t.Fatal("vhost değişmemeli")
	}
	if _, err := ipOp(l, sites.IPBlockOp{Op: "allow_add", Entry: &sites.IPEntry{Value: "192.0.2.1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ipOp(l, sites.IPBlockOp{Op: "mode_set", AllowOnly: true}); err != nil {
		t.Fatal(err)
	}
	conf := rdVhost(h)
	if !strings.Contains(conf, "@bkia {\n\t\t\tnot remote_ip 192.0.2.1\n\t\t}\n\t\trespond @bkia \"Forbidden\" 403") || strings.Contains(conf, "\t\t\tpath /") {
		t.Fatalf("tüm site kipi:\n%s", conf)
	}
	// the last allowed address cannot be removed while the mode is on
	if _, err := ipOp(l, sites.IPBlockOp{Op: "allow_del", Value: "192.0.2.1"}); err == nil {
		t.Fatal("kip açıkken son izinli IP silinemez")
	}
	if _, err := ipOp(l, sites.IPBlockOp{Op: "mode_set", AllowOnly: true, Paths: []string{"/wp-admin/", "/giris", "/WP-ADMIN"}}); err != nil {
		t.Fatal(err)
	}
	conf = rdVhost(h)
	if !strings.Contains(conf, "path /wp-admin /wp-admin/* /giris /giris/*\n\t\t\tnot path "+sites.IPAjaxPath+"\n") {
		t.Fatalf("yol kısıtı:\n%s", conf)
	}
	res, _ := ipOp(l, sites.IPBlockOp{Op: "get"})
	if !res.Config.AllowOnly || len(res.Config.OnlyPaths) != 2 || res.Config.OnlyPaths[0] != "/wp-admin" {
		t.Fatalf("%+v", res.Config)
	}
	// "/" means the whole site
	if _, err := ipOp(l, sites.IPBlockOp{Op: "mode_set", AllowOnly: true, Paths: []string{"/"}}); err != nil {
		t.Fatal(err)
	}
	if res, _ = ipOp(l, sites.IPBlockOp{Op: "get"}); len(res.Config.OnlyPaths) != 0 {
		t.Fatalf("/ tüm site demek: %+v", res.Config.OnlyPaths)
	}
	// switching off drops the paths and the route; the allow list stays
	if _, err := ipOp(l, sites.IPBlockOp{Op: "mode_set", AllowOnly: false, Paths: []string{"/x"}}); err != nil {
		t.Fatal(err)
	}
	res, _ = ipOp(l, sites.IPBlockOp{Op: "get"})
	if res.Config.AllowOnly || len(res.Config.OnlyPaths) != 0 || len(res.Config.Allow) != 1 || strings.Contains(rdVhost(h), "@bkia") {
		t.Fatalf("%+v\n%s", res.Config, rdVhost(h))
	}
	// a hand-edited file that closes the site to everybody is not trusted
	h.files[caddyDir+"/"+rdDom+".caddy"] = strings.Replace(rdVhost(h), "\t# allow 192.0.2.1\n", "\t# mode {\"allow_only\":true}\n", 1)
	if res, _ = ipOp(l, sites.IPBlockOp{Op: "get"}); res.Config.AllowOnly {
		t.Fatal("izinli listesiz allow_only güvenilmemeli")
	}
}

func TestIPBlockValidatesInput(t *testing.T) {
	h := newRD(rdDom)
	l := &Linux{H: h}
	orig := rdVhost(h)
	for _, v := range []string{
		"", "abc", "1.2.3", "1.2.3.4; reload", "1.2.3.4\nrespond 200", "1.2.3.4 5.6.7.8", "256.1.1.1", "1.2.3.4/33", "0.0.0.0/0", "::/0", "0.0.0.0", "::",
		"224.0.0.1", "ff02::1", "fe80::1%eth0", "::ffff:1.2.3.4/120", "1.2.3.4/", "{http.request.remote}", "1.2.3.4`", "1.2.3.4}", strings.Repeat("1", 50),
	} {
		for _, k := range []string{"deny_add", "allow_add"} {
			if _, err := ipOp(l, sites.IPBlockOp{Op: k, Entry: &sites.IPEntry{Value: v}}); err == nil {
				t.Errorf("%s kabul edildi: %q", k, v)
			}
		}
	}
	for _, n := range []string{"a\nb", "a\rb", "a\tb", "a\x00b", "a\u2028b", strings.Repeat("x", sites.MaxIPNote+1)} {
		if _, err := ipOp(l, sites.IPBlockOp{Op: "deny_add", Entry: &sites.IPEntry{Value: "1.2.3.4", Note: n}}); err == nil {
			t.Errorf("not kabul edildi: %q", n)
		}
	}
	for _, op := range []sites.IPBlockOp{
		{Op: "nope"}, {Op: "deny_add"}, {Op: "allow_add"}, {Op: "hotlink_set"}, {Op: "deny_del", Value: "x y"},
		{Op: "mode_set", AllowOnly: true, Paths: []string{"wp-admin"}}, {Op: "mode_set", AllowOnly: true, Paths: []string{"/a*"}},
		{Op: "mode_set", AllowOnly: true, Paths: []string{"/a/../b"}}, {Op: "mode_set", AllowOnly: true, Paths: []string{"/a b"}},
		{Op: "hotlink_set", Hotlink: &sites.Hotlink{Enabled: true, Extensions: []string{"jp g"}}},
		{Op: "hotlink_set", Hotlink: &sites.Hotlink{Enabled: true, Extensions: []string{"a|b"}}},
		{Op: "hotlink_set", Hotlink: &sites.Hotlink{Enabled: true, Extensions: []string{"toolongext1"}}},
		{Op: "hotlink_set", Hotlink: &sites.Hotlink{Enabled: true, Allowed: []string{"evil.com\nrespond 200"}}},
		{Op: "hotlink_set", Hotlink: &sites.Hotlink{Enabled: true, Allowed: []string{"a b.com"}}},
		{Op: "hotlink_set", Hotlink: &sites.Hotlink{Enabled: true, Allowed: []string{"x.com)|(.*"}}},
		{Op: "hotlink_set", Hotlink: &sites.Hotlink{Enabled: true, Allowed: []string{"http://x.com"}}},
	} {
		if _, err := ipOp(l, op); err == nil {
			t.Errorf("kabul edildi: %+v", op)
		}
	}
	if _, err := l.IPBlock("../x", sites.IPBlockOp{Op: "get"}); err == nil {
		t.Error("kötü alan adı")
	}
	if rdVhost(h) != orig || len(h.files) != 1 || h.validates != 0 {
		t.Fatalf("geçersiz girdi vhost'a ya da Caddy'ye ulaşmamalı: %v", h.files)
	}
	// limits
	for i := 0; i < sites.MaxIPDeny; i++ {
		v := fmt.Sprintf("10.%d.%d.1", i/250, i%250)
		if _, err := ipOp(l, sites.IPBlockOp{Op: "deny_add", Entry: &sites.IPEntry{Value: v}}); err != nil {
			t.Fatalf("%d %s: %v", i, v, err)
		}
	}
	if _, err := ipOp(l, sites.IPBlockOp{Op: "deny_add", Entry: &sites.IPEntry{Value: "192.0.2.1"}}); err == nil || !strings.Contains(err.Error(), "en fazla") {
		t.Fatalf("201. engel reddedilmeli: %v", err)
	}
	for i := 0; i < sites.MaxIPAllow; i++ {
		if _, err := ipOp(l, sites.IPBlockOp{Op: "allow_add", Entry: &sites.IPEntry{Value: fmt.Sprintf("172.16.0.%d", i+1)}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ipOp(l, sites.IPBlockOp{Op: "allow_add", Entry: &sites.IPEntry{Value: "172.16.1.1"}}); err == nil {
		t.Fatal("51. izinli IP reddedilmeli")
	}
}

func TestIPBlockNoteCannotBreakOutOfTheBlock(t *testing.T) {
	h := newRD(rdDom)
	l := &Linux{H: h}
	for _, n := range []string{"# END bektOS ipblock", "}", "respond 200", "{http.request.uri} `x`", "\"; reload"} {
		if _, err := ipOp(l, sites.IPBlockOp{Op: "deny_add", Entry: &sites.IPEntry{Value: "192.0.2.7", Note: n}}); err != nil {
			t.Fatalf("%q: %v", n, err)
		}
		conf := rdVhost(h)
		if strings.Count(conf, ipEnd) != 1 || strings.Count(conf, "\"Forbidden\" 403") != 1 || strings.Count(conf, "route {") != 1 {
			t.Fatalf("%q: not blok sınırından çıktı:\n%s", n, conf)
		}
		res, _ := ipOp(l, sites.IPBlockOp{Op: "get"})
		if len(res.Config.Deny) != 1 || res.Config.Deny[0].Note != n {
			t.Fatalf("%q: not geri okunamadı: %+v", n, res.Config.Deny)
		}
	}
}

func TestIPBlockHotlinkRenderAndRegex(t *testing.T) {
	h := newRD(rdDom)
	l := &Linux{H: h}
	orig := rdVhost(h)
	if _, err := ipOp(l, sites.IPBlockOp{Op: "hotlink_set", Hotlink: &sites.Hotlink{Enabled: true, Extensions: []string{".PNG", "jpg", "png"}, Allowed: []string{"Partner.example.org", "*.cdn.example.net"}}}); err != nil {
		t.Fatal(err)
	}
	conf := rdVhost(h)
	pathRe := `(?i)\.(png|jpg)$`
	refRe := `(?i)^https?://([a-z0-9-]+\.)*(ornek\.com|partner\.example\.org|cdn\.example\.net)(:[0-9]+)?([/?]|$)`
	for _, want := range []string{
		"@bkhx path_regexp " + pathRe + "\n", "header @bkhx +Vary Referer\n", "\t\t\theader Referer *\n",
		"not header_regexp Referer " + refRe + "\n", "respond @bkhl \"Forbidden\" 403",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("eksik %q:\n%s", want, conf)
		}
	}
	// the matcher and the helper agree on real inputs (RE2, same engine as Caddy)
	cfg := parseIPBlock(conf).Hotlink
	pre, rre := regexp.MustCompile(pathRe), regexp.MustCompile(refRe)
	for _, c := range []struct {
		path, ref string
		block     bool
	}{
		{"/a.png", "", false}, {"/a.PNG", "https://evil.example/p", true}, {"/a.jpg", "https://ornek.com/p", false}, {"/a.jpg", "http://www.ornek.com:8080/p?x=1", false},
		{"/a.jpg", "https://blog.partner.example.org/", false}, {"/a.jpg", "https://ornek.com.evil.net/", true}, {"/a.jpg", "https://evilornek.com/", true},
		{"/a.jpg", "https://evil.net/https://ornek.com/", true}, {"/a.jpg", "https://evil.net/?r=ornek.com", true}, {"/a.jpg", "https://ornek.com@evil.net/", true},
		{"/a.jpg", "https://x.cdn.example.net/", false}, {"/a.gif", "https://evil.example/", false}, {"/a.png.php", "https://evil.example/", false}, {"/a.html", "https://evil.example/", false},
	} {
		got := pre.MatchString(c.path) && c.ref != "" && !rre.MatchString(c.ref)
		if got != c.block || sites.HotlinkBlocked(cfg, rdDom, c.path, c.ref) != c.block {
			t.Errorf("%s ref=%q: engellenme beklenen %v", c.path, c.ref, c.block)
		}
	}
	// block_empty also refuses a visit without Referer and drops the "header present" condition
	if _, err := ipOp(l, sites.IPBlockOp{Op: "hotlink_set", Hotlink: &sites.Hotlink{Enabled: true, BlockEmpty: true}}); err != nil {
		t.Fatal(err)
	}
	conf = rdVhost(h)
	if strings.Contains(conf, "header Referer *") || !strings.Contains(conf, "not header_regexp Referer") || !strings.Contains(conf, `\.(jpg|jpeg|png|gif|webp|avif|svg|ico|bmp|mp4|webm|mp3|ogg|wav)$`) {
		t.Fatalf("boş Referer + varsayılan uzantılar:\n%s", conf)
	}
	if !sites.HotlinkBlocked(parseIPBlock(conf).Hotlink, rdDom, "/a.png", "") {
		t.Fatal("boş Referer engellenmeli")
	}
	// switching off keeps the settings (as a comment) but removes the route
	if _, err := ipOp(l, sites.IPBlockOp{Op: "hotlink_set", Hotlink: &sites.Hotlink{Enabled: false, BlockEmpty: true, Allowed: []string{"x.example.com"}}}); err != nil {
		t.Fatal(err)
	}
	conf = rdVhost(h)
	res, _ := ipOp(l, sites.IPBlockOp{Op: "get"})
	if strings.Contains(conf, "@bkhl") || strings.Contains(conf, "route {") || res.Config.Hotlink.Enabled || len(res.Config.Hotlink.Allowed) != 1 || !res.Config.Hotlink.BlockEmpty {
		t.Fatalf("kapalıyken ayar saklanmalı, kural olmamalı:\n%s\n%+v", conf, res.Config.Hotlink)
	}
	// nothing saved at all renders nothing
	if _, err := ipOp(l, sites.IPBlockOp{Op: "hotlink_set", Hotlink: &sites.Hotlink{}}); err != nil {
		t.Fatal(err)
	}
	if rdVhost(h) != orig {
		t.Fatalf("varsayılana dönünce vhost eski hâline dönmeli:\n%s", rdVhost(h))
	}
}

func TestIPBlockSitsBeforeRedirectsAndMaintenance(t *testing.T) {
	h := newRD(rdDom)
	l := &Linux{H: h}
	check := func(label string) {
		conf := rdVhost(h)
		a, b := strings.Index(conf, ipBegin), strings.Index(conf, redirBegin)
		if a < 0 || b < 0 || a > b || strings.Count(conf, ipBegin) != 1 || strings.Count(conf, redirBegin) != 1 {
			t.Fatalf("%s: IP engeli yönlendirme/bakım bloğundan önce gelmeli:\n%s", label, conf)
		}
		if strings.Index(conf, "@bkid") > strings.Index(conf, "@bkm") && strings.Contains(conf, "@bkm") {
			t.Fatalf("%s: engelli IP bakım sayfasını görmemeli", label)
		}
	}
	// ip block first, then redirects
	if _, err := ipOp(l, sites.IPBlockOp{Op: "deny_add", Entry: &sites.IPEntry{Value: "192.0.2.1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "rule_set", Rule: &sites.RedirectRule{From: "/a", To: "/b"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "maint_on", Maint: &sites.Maintenance{}}); err != nil {
		t.Fatal(err)
	}
	check("önce IP")
	// the other order, and updating either block later keeps the order
	h2 := newRD(rdDom)
	l = &Linux{H: h2}
	h = h2
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "rule_set", Rule: &sites.RedirectRule{From: "/a", To: "/b"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ipOp(l, sites.IPBlockOp{Op: "deny_add", Entry: &sites.IPEntry{Value: "192.0.2.1"}}); err != nil {
		t.Fatal(err)
	}
	check("önce yönlendirme")
	if _, err := l.Redirects(rdDom, sites.RedirectOp{Op: "rule_set", Rule: &sites.RedirectRule{From: "/c", To: "/d"}}); err != nil {
		t.Fatal(err)
	}
	check("yönlendirme güncellenince")
	if _, err := ipOp(l, sites.IPBlockOp{Op: "deny_add", Entry: &sites.IPEntry{Value: "192.0.2.2"}}); err != nil {
		t.Fatal(err)
	}
	check("IP güncellenince")
	// both blocks read back independently
	res, _ := ipOp(l, sites.IPBlockOp{Op: "get"})
	rr, _ := l.Redirects(rdDom, sites.RedirectOp{Op: "get"})
	if len(res.Config.Deny) != 2 || len(rr.Config.Rules) != 2 {
		t.Fatalf("%+v %+v", res.Config, rr.Config.Rules)
	}
}

func TestIPBlockCaddyRollback(t *testing.T) {
	for _, fail := range []string{"validate", "reload"} {
		h := newRD(rdDom)
		l := &Linux{H: h}
		orig := rdVhost(h)
		if fail == "validate" {
			h.validateOK = false
		} else {
			h.reloadOK = false
		}
		before := h.reloads
		_, err := ipOp(l, sites.IPBlockOp{Op: "deny_add", Entry: &sites.IPEntry{Value: "192.0.2.1"}})
		if err == nil || !strings.Contains(err.Error(), "geri alındı") {
			t.Fatalf("%s: %v", fail, err)
		}
		if rdVhost(h) != orig {
			t.Fatalf("%s: vhost geri alınmadı:\n%s", fail, rdVhost(h))
		}
		if fail == "reload" && h.reloads != before+2 {
			t.Fatalf("yeniden yükleme başarısızsa eski yapılandırma tekrar yüklenmeli: %d", h.reloads)
		}
	}
	// writing the same state again does not touch Caddy
	h := newRD(rdDom)
	l := &Linux{H: h}
	if _, err := ipOp(l, sites.IPBlockOp{Op: "deny_add", Entry: &sites.IPEntry{Value: "192.0.2.1"}}); err != nil {
		t.Fatal(err)
	}
	n := h.reloads
	res, err := ipOp(l, sites.IPBlockOp{Op: "deny_add", Entry: &sites.IPEntry{Value: "192.0.2.1"}})
	if err != nil || h.reloads != n || !strings.Contains(strings.Join(res.Steps, " "), "zaten") {
		t.Fatalf("%v %v %d", res.Steps, err, h.reloads)
	}
}

func TestIPBlockSuspendedSite(t *testing.T) {
	h := newRD(rdDom)
	l := &Linux{H: h}
	if _, err := ipOp(l, sites.IPBlockOp{Op: "deny_add", Entry: &sites.IPEntry{Value: "192.0.2.1"}}); err != nil {
		t.Fatal(err)
	}
	saved := rdVhost(h)
	h.files[suspendPath(rdDom, "json")] = `{"at":"2026-01-01","kind":"wordpress"}`
	h.files[suspendPath(rdDom, "caddy")] = saved
	h.files[caddyDir+"/"+rdDom+".caddy"] = suspendedConf(rdDom)
	res, err := ipOp(l, sites.IPBlockOp{Op: "get"})
	if err != nil || len(res.Config.Deny) != 1 {
		t.Fatalf("askıdaki sitenin ayarı saklanan vhost'tan okunmalı: %+v %v", res, err)
	}
	for _, op := range []sites.IPBlockOp{{Op: "deny_add", Entry: &sites.IPEntry{Value: "192.0.2.2"}}, {Op: "deny_del", Value: "192.0.2.1"}, {Op: "hotlink_set", Hotlink: &sites.Hotlink{}}} {
		if _, err := ipOp(l, op); err == nil || !strings.Contains(err.Error(), "askıya") {
			t.Errorf("askıdaki siteye yazılamaz: %+v %v", op, err)
		}
	}
	if h.files[caddyDir+"/"+rdDom+".caddy"] != suspendedConf(rdDom) {
		t.Fatal("askı sayfası bozulmamalı")
	}
}

func TestIPBlockNeedsOwnSiteBlock(t *testing.T) {
	h := &rdHost{files: map[string]string{caddyDir + "/" + rdDom + ".caddy": "baska.com {\n\trespond 200\n}\n"}, validateOK: true, reloadOK: true}
	if _, err := (&Linux{H: h}).IPBlock(rdDom, sites.IPBlockOp{Op: "get"}); err == nil {
		t.Fatal("alan adının bloğu yoksa hata")
	}
	h2 := newRD(rdDom)
	delete(h2.files, caddyDir+"/"+rdDom+".caddy")
	if _, err := (&Linux{H: h2}).IPBlock(rdDom, sites.IPBlockOp{Op: "get"}); err == nil {
		t.Fatal("vhost yoksa hata")
	}
}

func TestIPBlockedBy(t *testing.T) {
	c := sites.EmptyIPBlock()
	c.Deny = []sites.IPEntry{{Value: "10.0.0.0/8"}, {Value: "192.0.2.9"}}
	c.Allow = []sites.IPEntry{{Value: "10.1.2.3"}}
	for ip, want := range map[string]string{"10.1.2.3": "allow", "10.9.9.9": "deny", "192.0.2.9": "deny", "198.51.100.1": ""} {
		if got := sites.IPBlockedBy(c, ip, "/"); got != want {
			t.Errorf("%s: %q != %q", ip, got, want)
		}
	}
	c.AllowOnly = true
	if sites.IPBlockedBy(c, "198.51.100.1", "/x") != "closed" || sites.IPBlockedBy(c, "10.1.2.3", "/x") != "allow" {
		t.Error("kapalı kip")
	}
	c.OnlyPaths = []string{"/wp-admin"}
	for p, want := range map[string]string{"/": "", "/wp-admin": "closed", "/WP-Admin/x.php": "closed", "/wp-admins": "", sites.IPAjaxPath: ""} {
		if got := sites.IPBlockedBy(c, "198.51.100.1", p); got != want {
			t.Errorf("%s: %q != %q", p, got, want)
		}
	}
}
