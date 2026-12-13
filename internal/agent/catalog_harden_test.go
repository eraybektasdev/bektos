package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// Katalog kurulumunun sertleştirmeleri: config/ klasörünün dosya izniyle de kapanması, Matomo'da yalnız giriş noktası
// PHP dosyaları, iptal/bağlantı kesilmesinde geri alma, uzun adımlarda ajan kilidinin bırakılması, hata kodları.

func TestCatalogConfigClosedToOthers(t *testing.T) {
	for _, app := range []string{"nextcloud", "matomo"} {
		h := newCat()
		l := &Linux{H: h}
		fakeCatalogFetch(t, h, "")
		dom := app + ".ornek.com"
		if _, _, err := catInstall(l, app, dom, nil); err != nil {
			t.Fatal(app, err)
		}
		cfg := "/srv/sites/" + dom + "/public/config"
		// ACL girdisini silmek yetmez (web kullanıcısı "diğer" sınıfına düşer): "diğer" izinleri de kaldırılmalı,
		// arşivin chown'undan ve ACL adımlarından SONRA
		ch, own, acl := h.idx("chmod -R o-rwx -- "+cfg), h.idx("chown -R "), h.idx("setfacl -R -d -x u:caddy "+cfg)
		if ch < 0 || own < 0 || acl < 0 || ch < own || ch < acl {
			t.Errorf("%s: config/ 'diğer' izinleri kapatılmadı ya da sıra yanlış: chmod=%d chown=%d setfacl=%d", app, ch, own, acl)
		}
	}
	h := newCat()
	l := &Linux{H: h}
	if _, _, err := catInstall(l, "laravel", "lar.ornek.com", nil); err != nil {
		t.Fatal(err)
	}
	if h.idx("o-rwx") >= 0 {
		t.Error("laravel için config kapatma beklenmez (belge kökü zaten ayrı)")
	}
}

func TestCatalogMatomoOnlyEntryPHP(t *testing.T) {
	conf := catalogCaddy("matomo", "stat.ornek.com", "/srv/sites/stat.ornek.com/public", "/run/php/x.sock")
	for _, want := range []string{"@phpdirect {", `path_regexp (?i)\.php(/|$)`, "not path /index.php /matomo.php /piwik.php /js/index.php", "respond @phpdirect 404"} {
		if !strings.Contains(conf, want) {
			t.Errorf("Matomo Caddy yapılandırmasında %q yok:\n%s", want, conf)
		}
	}
	if strings.Index(conf, "respond @phpdirect 404") > strings.Index(conf, "php_fastcgi") {
		t.Error("doğrudan PHP engeli php_fastcgi'den önce yazılmalı")
	}
	if strings.Contains(catalogCaddy("nextcloud", "b.ornek.com", "/d", "/s"), "@phpdirect") {
		t.Error("Nextcloud kendi ön denetleyicisini kullanır; Matomo kuralı ona eklenmemeli")
	}
}

// ctxHost: gerçek OSHost gibi davranır: iptal edilmiş bağlamla komut çalıştırmaz. `on` komutunda iptal tetiklenir
// (cancel verilmişse) ya da iptal beklenir (started verilmişse: bağlantı kapanınca gelmeli).
type ctxHost struct {
	*catHost
	on        string
	cancel    context.CancelFunc
	started   chan struct{}
	hit       bool
	gotCancel bool
	canceled  []string // iptal edilmiş bağlamla denenen komutlar
}

func (h *ctxHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	if !h.hit && strings.Contains(c, h.on) {
		h.hit = true
		h.catHost.fakeHost.cmds = append(h.catHost.fakeHost.cmds, c)
		if h.cancel != nil {
			h.cancel()
		} else {
			close(h.started)
			select {
			case <-ctx.Done():
				h.gotCancel = true
			case <-time.After(5 * time.Second):
				return "", errors.New("iptal gelmedi")
			}
		}
		return "", ctx.Err()
	}
	if ctx.Err() != nil {
		h.canceled = append(h.canceled, c)
		return "", ctx.Err()
	}
	return h.catHost.Run(ctx, stdin, name, args...)
}

func assertCatalogRolledBack(t *testing.T, h *catHost, dom string) {
	t.Helper()
	id := ident(dom)
	if !h.has("userdel --remove "+id) || !strings.Contains(strings.Join(h.fakeHost.stdins, "\n"), "DROP DATABASE IF EXISTS `"+id+"`") {
		t.Error("kullanıcı ve veritabanı geri alınmalı")
	}
	if !strings.Contains(strings.Join(h.removed, " "), id+".conf") {
		t.Errorf("PHP havuzu geri alınmalı: %v", h.removed)
	}
	if h.files["/srv/sites/"+dom+"/.bektos-app"] != "" || h.files["/etc/caddy/sites/"+dom+".caddy"] != "" {
		t.Error("iptal edilen kurulum işaret/vhost bırakmamalı")
	}
}

func TestCatalogCanceledRollsBack(t *testing.T) {
	ch := newCat()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := &ctxHost{catHost: ch, on: "unzip -q", cancel: cancel}
	l := &Linux{H: h}
	fakeCatalogFetch(t, ch, "")
	_, err := l.CatalogInstall(ctx, sites.ExtOp{Op: "catalog.install", Domain: "bulut.ornek.com", Str: map[string]string{"app": "nextcloud"}})
	if err == nil || !strings.Contains(err.Error(), "bağlantısı kesildi") {
		t.Fatalf("iptal hatası beklenir: %v", err)
	}
	if code, _ := sites.CatalogErrStatus(err); code != 500 {
		t.Errorf("iptal 500 olmalı: %d", code)
	}
	assertCatalogRolledBack(t, ch, "bulut.ornek.com")
	if len(h.canceled) != 0 {
		t.Fatalf("geri alma iptal edilmiş bağlamla çalıştı (gerçek sunucuda hiçbiri çalışmazdı): %v", h.canceled)
	}
	if h.catHost.idx("setfacl") >= 0 || h.catHost.idx("caddy validate") >= 0 {
		t.Error("iptalden sonra kuruluma devam edildi")
	}
}

// Panel bağlantıyı kapatınca (süre doldu, paneld yeniden başladı) ajan kurulumu durdurur ve geri alır: panelde kaydı
// olmayan sahipsiz site, veritabanı ve kullanıcı kalmaz.
func TestCatalogInstallStopsWhenPanelDisconnects(t *testing.T) {
	ch := newCat()
	h := &ctxHost{catHost: ch, on: "unzip -q", started: make(chan struct{})}
	l := &Linux{H: h}
	fakeCatalogFetch(t, ch, "")
	srv, cli := net.Pipe()
	done := make(chan struct{})
	go func() { handle(srv, l); close(done) }()
	req := Request{Op: "ext", ExtOp: &sites.ExtOp{Op: "catalog.install", Domain: "bulut.ornek.com", Str: map[string]string{"app": "nextcloud"}}}
	if err := json.NewEncoder(cli).Encode(req); err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.started:
	case <-time.After(5 * time.Second):
		t.Fatal("kurulum başlamadı")
	}
	_ = cli.Close()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("bağlantı kapanınca kurulum durmadı")
	}
	if !h.gotCancel {
		t.Fatal("çalışan komutun bağlamı bağlantı kapanınca iptal edilmedi")
	}
	assertCatalogRolledBack(t, ch, "bulut.ornek.com")
}

func TestConnContextCancelsOnClose(t *testing.T) {
	srv, cli := net.Pipe()
	ctx, cancel := connContext(srv)
	defer cancel()
	// istemcinin isteğin ardından gönderdiği satır sonu gibi artık baytlar iptal etmez
	go func() { _, _ = cli.Write([]byte("\n")) }()
	select {
	case <-ctx.Done():
		t.Fatal("bağlantı açıkken iptal edildi")
	case <-time.After(100 * time.Millisecond):
	}
	_ = cli.Close()
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("bağlantı kapanınca bağlam iptal edilmedi")
	}
}

// lockProbeHost: belirli komutlar çalışırken ajanın genel kilidinin boşta olup olmadığını yoklar.
type lockProbeHost struct {
	*catHost
	l     *Linux
	free  map[string]bool
	probe []string
}

func (h *lockProbeHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	for _, p := range h.probe {
		if strings.Contains(c, p) {
			ok := h.l.mu.TryLock()
			if ok {
				h.l.mu.Unlock()
			}
			h.free[p] = ok
		}
	}
	return h.catHost.Run(ctx, stdin, name, args...)
}

func TestCatalogLongStepsReleaseAgentLock(t *testing.T) {
	for _, c := range []struct {
		app          string
		free, held   []string
		needsArchive bool
	}{
		{"nextcloud", []string{"unzip -q"}, []string{"useradd", "setfacl", "caddy validate"}, true},
		{"laravel", []string{"create-project", "artisan migrate"}, []string{"useradd", "setfacl", "caddy validate"}, false},
	} {
		ch := newCat()
		h := &lockProbeHost{catHost: ch, free: map[string]bool{}, probe: append(append([]string{}, c.free...), c.held...)}
		l := &Linux{H: h}
		h.l = l
		if c.needsArchive {
			fakeCatalogFetch(t, ch, "")
		}
		if _, _, err := catInstall(l, c.app, c.app+".ornek.com", nil); err != nil {
			t.Fatal(c.app, err)
		}
		for _, p := range c.free {
			if v, ok := h.free[p]; !ok || !v {
				t.Errorf("%s: %q sırasında ajan kilidi boşta olmalı (diğer işlemler bekletilmesin)", c.app, p)
			}
		}
		for _, p := range c.held {
			if v, ok := h.free[p]; !ok || v {
				t.Errorf("%s: %q kilit altında çalışmalı", c.app, p)
			}
		}
		if !l.mu.TryLock() {
			t.Fatalf("%s: kurulumdan sonra kilit bırakılmalı", c.app)
		}
		l.mu.Unlock()
	}
	// başarısız kurulumda geri alma kilit altında, sonra kilit bırakılır
	ch := newCat()
	ch.failOn = "artisan migrate"
	h := &lockProbeHost{catHost: ch, free: map[string]bool{}, probe: []string{"userdel"}}
	l := &Linux{H: h}
	h.l = l
	if _, _, err := catInstall(l, "laravel", "lar.ornek.com", nil); err == nil {
		t.Fatal("hata beklenir")
	}
	if v, ok := h.free["userdel"]; !ok || v {
		t.Error("geri alma kilit altında çalışmalı")
	}
	if !l.mu.TryLock() {
		t.Fatal("başarısız kurulumdan sonra kilit bırakılmalı")
	}
	l.mu.Unlock()
}

func TestCatalogAgentErrorCodes(t *testing.T) {
	// alan adı başka yerde kullanılıyor: 409
	h := newCat()
	l := &Linux{H: &hostTakenHost{catHost: h}}
	_, _, err := catInstall(l, "static-soon", "alt.ornek.com", nil)
	if code, msg := sites.CatalogErrStatus(err); err == nil || code != 409 || strings.Contains(msg, "[katalog") {
		t.Errorf("çakışma 409 olmalı: %v", err)
	}
	// ön denetim reddi: 400
	h = newCat()
	h.composer = false
	_, _, err = catInstall(&Linux{H: h}, "laravel", "x.ornek.com", nil)
	if code, _ := sites.CatalogErrStatus(err); err == nil || code != 400 {
		t.Errorf("ön denetim 400 olmalı: %v", err)
	}
	_, _, err = catInstall(&Linux{H: newCat()}, "nextcloud", "a.ornek.com;rm", nil)
	if code, _ := sites.CatalogErrStatus(err); err == nil || code != 400 {
		t.Errorf("geçersiz girdi 400 olmalı: %v", err)
	}
	// özet uyuşmazlığı ve kurulum sırasındaki hatalar: 500
	h = newCat()
	fakeCatalogFetch(t, h, sumOf("başka"))
	_, _, err = catInstall(&Linux{H: h}, "matomo", "s.ornek.com", nil)
	if code, _ := sites.CatalogErrStatus(err); err == nil || code != 500 {
		t.Errorf("özet uyuşmazlığı 500 olmalı: %v", err)
	}
}
