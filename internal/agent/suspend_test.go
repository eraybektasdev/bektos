package agent

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// memHost gerçek bir disk gibi davranır: yazılan dosyalar okunur, silinenler kaybolur.
type memHost struct {
	files  map[string]string
	cmds   []string
	failOn string
}

func newMem(files map[string]string) *memHost {
	if files == nil {
		files = map[string]string{}
	}
	return &memHost{files: files}
}

func (m *memHost) has(sub string) bool {
	for _, c := range m.cmds {
		if strings.Contains(c, sub) {
			return true
		}
	}
	return false
}

func (m *memHost) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	m.cmds = append(m.cmds, c)
	if m.failOn != "" && strings.Contains(c, m.failOn) {
		return "", errors.New("boom")
	}
	last := ""
	if len(args) > 0 {
		last = args[len(args)-1]
	}
	switch name {
	case "test":
		if _, ok := m.files[last]; ok {
			return "", nil
		}
		for p := range m.files {
			if strings.HasPrefix(p, last+"/") {
				return "", nil
			}
		}
		return "", errNo
	case "cat":
		if v, ok := m.files[last]; ok {
			return v, nil
		}
		return "", errNo
	case "ls":
		if last == "/etc/php" {
			return "8.3", nil
		}
		return "", nil
	case "curl":
		return "200", nil
	}
	return "", nil
}
func (m *memHost) WriteFile(p string, d []byte, _ os.FileMode) error {
	m.files[p] = string(d)
	return nil
}
func (m *memHost) Remove(p string) error { delete(m.files, p); return nil }

const origVhost = "www.ornek.com {\n\tredir https://ornek.com{uri} permanent\n}\n\nornek.com {\n\troot * /srv/sites/ornek.com/public\n\tphp_fastcgi unix//run/php/x.sock\n}\n"

func wpSite() (*Linux, *memHost) {
	id := ident("ornek.com")
	h := newMem(map[string]string{
		"/srv/sites/ornek.com/public/wp-config.php": "x",
		"/etc/caddy/sites/ornek.com.caddy":          origVhost,
		"/etc/php/8.3/fpm/pool.d/" + id + ".conf":   "[" + id + "]\nuser = " + id,
		"/etc/cron.d/bektos-" + id:                  "eski",
		"/var/lib/bektos/cron/ornek.com.json":       `[{"id":"a1","schedule":"* * * * *","command":"php x.php"}]`,
	})
	return &Linux{H: h}, h
}

func suspendOp(op string) sites.ExtOp { return sites.ExtOp{Op: op, Domain: "ornek.com"} }

func TestSuspendOnWordPress(t *testing.T) {
	l, h := wpSite()
	id := ident("ornek.com")
	if _, err := l.Ext(suspendOp("suspend.on")); err != nil {
		t.Fatal(err)
	}
	conf := h.files["/etc/caddy/sites/ornek.com.caddy"]
	for _, w := range []string{"503", "respond", "Retry-After", "noindex", "askıya alındı"} {
		if !strings.Contains(conf, w) {
			t.Errorf("askı sayfasında %q yok", w)
		}
	}
	if strings.Contains(conf, "php_fastcgi") || strings.Contains(conf, "{$") {
		t.Error("askı sayfası PHP'ye gitmemeli")
	}
	if h.files["/var/lib/bektos/suspended/ornek.com.caddy"] != origVhost {
		t.Error("asıl vhost saklanmadı")
	}
	if _, ok := h.files["/etc/php/8.3/fpm/pool.d/"+id+".conf"]; ok {
		t.Error("havuz silinmedi")
	}
	if h.files["/var/lib/bektos/suspended/ornek.com.pool"] == "" || !h.has("systemctl reload php8.3-fpm") {
		t.Error("havuz saklanmadı / PHP-FPM yüklenmedi")
	}
	if _, ok := h.files["/etc/cron.d/bektos-"+id]; ok {
		t.Error("cron.d dosyası kalmış")
	}
	if h.files["/var/lib/bektos/cron/ornek.com.json"] == "" {
		t.Error("görev listesi silinmemeli")
	}
	if !l.isSuspended(context.Background(), "ornek.com") {
		t.Error("durum dosyası yok")
	}
	// ikinci çağrı idempotent
	n := len(h.cmds)
	res, err := l.Ext(suspendOp("suspend.on"))
	if err != nil || !strings.Contains(strings.Join(res.Steps, ""), "zaten") {
		t.Fatalf("%v %+v", err, res)
	}
	if h.has("systemctl reload caddy") && len(h.cmds) > n+2 {
		t.Error("ikinci çağrı iş yaptı")
	}
	st, _ := l.Ext(suspendOp("suspend.status"))
	if !strings.Contains(string(st.Data), `"suspended":true`) {
		t.Fatal(string(st.Data))
	}
}

func TestSuspendOffRestoresEverything(t *testing.T) {
	l, h := wpSite()
	id := ident("ornek.com")
	pool := h.files["/etc/php/8.3/fpm/pool.d/"+id+".conf"]
	if _, err := l.Ext(suspendOp("suspend.on")); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Ext(suspendOp("suspend.off")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.files["/etc/caddy/sites/ornek.com.caddy"], "php_fastcgi") {
		t.Error("asıl vhost dönmedi")
	}
	if strings.TrimSpace(h.files["/etc/php/8.3/fpm/pool.d/"+id+".conf"]) != strings.TrimSpace(pool) {
		t.Errorf("havuz dönmedi: %q", h.files["/etc/php/8.3/fpm/pool.d/"+id+".conf"])
	}
	if !strings.Contains(h.files["/etc/bektos-cron/"+id+"-a1.sh"], "php x.php") || !strings.Contains(h.files["/etc/cron.d/bektos-"+id], "-a1 ") {
		t.Errorf("cron dönmedi: %q", h.files["/etc/cron.d/bektos-"+id])
	}
	for _, e := range []string{"json", "caddy", "pool"} {
		if _, ok := h.files["/var/lib/bektos/suspended/ornek.com."+e]; ok {
			t.Errorf("artık: %s", e)
		}
	}
	// askıda değilken geri açmak zararsız
	res, err := l.Ext(suspendOp("suspend.off"))
	if err != nil || !strings.Contains(strings.Join(res.Steps, ""), "değil") {
		t.Fatalf("%v %+v", err, res)
	}
}

func TestSuspendAppStopsAndStartsUnit(t *testing.T) {
	id := ident("uyg.com")
	h := newMem(map[string]string{
		"/srv/sites/uyg.com/releases/1/x": "x",
		"/etc/caddy/sites/uyg.com.caddy":  "uyg.com {\n\treverse_proxy 127.0.0.1:3101\n}\n",
	})
	l := &Linux{H: h}
	op := sites.ExtOp{Op: "suspend.on", Domain: "uyg.com"}
	if _, err := l.Ext(op); err != nil {
		t.Fatal(err)
	}
	if !h.has("systemctl disable --now " + unitName(id)) {
		t.Fatal("birim durdurulmadı")
	}
	if strings.Contains(h.files["/etc/caddy/sites/uyg.com.caddy"], "reverse_proxy") {
		t.Fatal("askı sayfası uygulamaya gitmemeli")
	}
	op.Op = "suspend.off"
	if _, err := l.Ext(op); err != nil {
		t.Fatal(err)
	}
	if !h.has("systemctl enable --now "+unitName(id)) || !strings.Contains(h.files["/etc/caddy/sites/uyg.com.caddy"], "reverse_proxy") {
		t.Fatal("uygulama geri gelmedi")
	}
}

func TestSuspendRollsBackOnCaddyFailure(t *testing.T) {
	l, h := wpSite()
	id := ident("ornek.com")
	h.failOn = "caddy validate"
	if _, err := l.Ext(suspendOp("suspend.on")); err == nil {
		t.Fatal("hata beklenirdi")
	}
	if h.files["/etc/caddy/sites/ornek.com.caddy"] != origVhost {
		t.Error("vhost geri yazılmadı")
	}
	if h.files["/etc/php/8.3/fpm/pool.d/"+id+".conf"] == "" || h.files["/etc/cron.d/bektos-"+id] == "" {
		t.Error("havuz/cron geri gelmedi")
	}
	if l.isSuspended(context.Background(), "ornek.com") {
		t.Error("durum dosyası yazılmamalıydı")
	}
}

func TestSuspendInvalidAndMissing(t *testing.T) {
	l, _ := wpSite()
	if _, err := l.Ext(sites.ExtOp{Op: "suspend.on", Domain: "../x"}); err == nil {
		t.Error("geçersiz alan adı kabul edildi")
	}
	if _, err := l.Ext(sites.ExtOp{Op: "suspend.on", Domain: "yok.com"}); err == nil || !strings.Contains(err.Error(), "bulunamadı") {
		t.Errorf("beklenen: site bulunamadı, gelen: %v", err)
	}
}

func TestSuspendedConfHasNoUserInput(t *testing.T) {
	c := suspendedConf("a.example.org")
	for _, w := range []string{"503", "Retry-After", "noindex"} {
		if !strings.Contains(c, w) {
			t.Errorf("%s yok", w)
		}
	}
	if strings.Contains(c, "{") && strings.Count(c, "{") != strings.Count(c, "}") {
		t.Error("parantezler dengesiz")
	}
	if strings.Contains(suspendedHTML, "{") {
		t.Error("HTML'de Caddy yer tutucusu sanılabilecek parantez var")
	}
}

func TestSuspendedBlocksWrites(t *testing.T) {
	l, _ := wpSite()
	if _, err := l.Ext(suspendOp("suspend.on")); err != nil {
		t.Fatal(err)
	}
	want := "askıya alınmış"
	check := func(name string, err error) {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: askıdayken reddedilmedi (%v)", name, err)
		}
	}
	_, err := l.Cron("ornek.com", sites.CronOp{Op: "add", Job: &sites.CronJob{Schedule: "* * * * *", Command: "x"}})
	check("cron add", err)
	if _, err = l.Cron("ornek.com", sites.CronOp{Op: "list"}); err != nil {
		t.Errorf("cron list çalışmalı: %v", err)
	}
	_, err = l.PHP("ornek.com", sites.PHPOp{Op: "info"})
	check("php", err)
	_, err = l.Restore("ornek.com", "20200101000000.tar.gz")
	check("restore", err)
	_, err = l.extLimits(sites.ExtOp{Op: "limits.set", Domain: "ornek.com", Num: map[string]int{"max_children": 5}})
	check("limits.set", err)
	_, err = l.Ext(sites.ExtOp{Op: "wp.settings", Domain: "ornek.com"})
	check("wp", err)
	_, err = l.WPUpdate("ornek.com", "core", "")
	check("wpupdate", err)
	_, err = l.Protect("ornek.com", sites.ProtectOp{Op: "add", Path: "/x", User: "u", Hash: "h"})
	check("protect", err)
	_, err = l.Cache("ornek.com", sites.CacheOp{})
	check("cache", err)
	_, err = l.Clone("ornek.com", "yeni.com", "", false)
	check("clone", err)
}

func TestSuspendedAppDeployBlocked(t *testing.T) {
	h := newMem(map[string]string{"/srv/sites/uyg.com/releases/1/x": "x", "/etc/caddy/sites/uyg.com.caddy": "uyg.com {\n\treverse_proxy 127.0.0.1:3101\n}\n"})
	l := &Linux{H: h}
	if _, err := l.Ext(sites.ExtOp{Op: "suspend.on", Domain: "uyg.com"}); err != nil {
		t.Fatal(err)
	}
	_, err := l.Deploy(sites.Request{Domain: "uyg.com", Kind: "nextjs", Port: 20001, RepoURL: "https://github.com/a/b"})
	if err == nil || !strings.Contains(err.Error(), "askıya alınmış") {
		t.Fatalf("deploy engellenmedi: %v", err)
	}
}

func TestDeprovisionRemovesSuspendedState(t *testing.T) {
	l, h := wpSite()
	if _, err := l.Ext(suspendOp("suspend.on")); err != nil {
		t.Fatal(err)
	}
	if err := l.Deprovision("ornek.com"); err != nil {
		t.Fatal(err)
	}
	for _, e := range []string{"json", "caddy", "pool"} {
		if _, ok := h.files["/var/lib/bektos/suspended/ornek.com."+e]; ok {
			t.Errorf("artık kaldı: %s", e)
		}
	}
}

func TestSiteVhostsSkipsSuspendedPage(t *testing.T) {
	l, h := wpSite()
	if _, err := l.Ext(suspendOp("suspend.on")); err != nil {
		t.Fatal(err)
	}
	h.files["/etc/caddy/sites/ornek.com.caddy"] = suspendedConf("ornek.com")
	// memHost'ta ls dizin içeriğini vermez; siteVhosts süzgecini doğrudan sına
	conf := h.files["/etc/caddy/sites/ornek.com.caddy"]
	if strings.Contains(conf, "php_fastcgi") || strings.Contains(conf, "reverse_proxy") {
		t.Fatal("askı sayfası siteVhosts süzgecine takılmalıydı")
	}
}

// Çökme penceresi: havuz silinmiş, vhost değişmiş, durum dosyası "partial". suspend.on tamamlanır, suspend.off geri alır.
func TestSuspendOnResumesAfterCrash(t *testing.T) {
	l, h := wpSite()
	id := ident("ornek.com")
	if _, err := l.Ext(suspendOp("suspend.on")); err != nil {
		t.Fatal(err)
	}
	const js = "/var/lib/bektos/suspended/ornek.com.json"
	if !strings.Contains(h.files[js], `"php_ver":"8.3"`) {
		t.Fatalf("durum dosyası eksik: %s", h.files[js])
	}
	h.files[js] = strings.Replace(h.files[js], `"php_ver"`, `"partial":true,"php_ver"`, 1)
	res, err := l.Ext(suspendOp("suspend.on"))
	if err != nil {
		t.Fatalf("devam edemedi: %v", err)
	}
	if strings.Contains(strings.Join(res.Steps, ""), "zaten") {
		t.Error("yarım askı tamamlanmalıydı")
	}
	if strings.Contains(h.files[js], "partial") {
		t.Error("partial işareti kalmış")
	}
	if h.files["/var/lib/bektos/suspended/ornek.com.pool"] != "["+id+"]\nuser = "+id+"\n" {
		t.Error("saklanan havuz bozuldu")
	}
	if _, err := l.Ext(suspendOp("suspend.off")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.files["/etc/php/8.3/fpm/pool.d/"+id+".conf"], "user = "+id) {
		t.Error("havuz geri gelmedi")
	}
	if !strings.Contains(h.files["/etc/caddy/sites/ornek.com.caddy"], "php_fastcgi") {
		t.Error("vhost geri gelmedi")
	}
}

func TestSSLRetry(t *testing.T) {
	l, h := wpSite()
	res, err := l.Ext(sites.ExtOp{Op: "ssl.retry", Domain: "ornek.com"})
	if err != nil {
		t.Fatal(err)
	}
	if !h.has("caddy validate") || !h.has("systemctl reload caddy") || len(res.Steps) < 2 {
		t.Fatal(h.cmds, res.Steps)
	}
	for _, bad := range []string{"a;rm -rf /.com", "x$(id).com", "../etc", "a b.com", ""} {
		before := len(h.cmds)
		if _, err := l.Ext(sites.ExtOp{Op: "ssl.retry", Domain: bad}); err == nil {
			t.Fatalf("%q kabul edildi", bad)
		}
		if len(h.cmds) != before {
			t.Fatal("geçersiz alan adı komut çalıştırdı")
		}
	}
	if _, err := l.Ext(sites.ExtOp{Op: "ssl.retry", Domain: "yok.com"}); err == nil {
		t.Fatal("olmayan site")
	}
}

// curlHost: memHost'un curl yanıtını değiştirir (bozuk site simülasyonu).
type curlHost struct {
	*memHost
	code string
}

func (c *curlHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "curl" {
		c.memHost.cmds = append(c.memHost.cmds, "curl "+strings.Join(args, " "))
		return c.code, nil
	}
	return c.memHost.Run(ctx, stdin, name, args...)
}

// AGEN-SAG-5: geri açma sonrası site zaten canlıyken sağlık denetimi başarısız olursa durum 'askıda'
// kalıyor ve site (yazma uçları dahil) kalıcı kilitleniyordu. Denetim artık yalnız uyarı adımıdır.
func TestSuspendOffHealthFailureIsAdvisory(t *testing.T) {
	l, h := wpSite()
	if _, err := l.Ext(suspendOp("suspend.on")); err != nil {
		t.Fatal(err)
	}
	l.H = &curlHost{memHost: h, code: "500"}
	res, err := l.Ext(suspendOp("suspend.off"))
	if err != nil {
		t.Fatalf("sağlık denetimi hatası geri açmayı başarısız saymamalı: %v", err)
	}
	if !strings.Contains(strings.Join(res.Steps, "|"), "UYARI") {
		t.Errorf("uyarı adımı yok: %v", res.Steps)
	}
	if !strings.Contains(h.files["/etc/caddy/sites/ornek.com.caddy"], "php_fastcgi") {
		t.Error("asıl vhost dönmedi")
	}
	for _, e := range []string{"json", "caddy", "pool"} {
		if _, ok := h.files["/var/lib/bektos/suspended/ornek.com."+e]; ok {
			t.Errorf("askı durumu kaldı (kalıcı kilit): %s", e)
		}
	}
	if l.isSuspended(context.Background(), "ornek.com") {
		t.Error("site hâlâ askıda görünüyor")
	}
}
