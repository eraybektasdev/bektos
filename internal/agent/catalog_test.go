package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// catHost: bir sunucunun katalog kurulumunun baktığı yanları (PHP sürümleri/modülleri, composer, disk).
type catHost struct {
	*fakeHost
	php      map[string]string // sürüm -> `php -m` çıktısı
	composer bool
	df       string
}

const catMods = "[PHP Modules]\nctype\ncurl\ndom\nfileinfo\ngd\nlibxml\nmbstring\nopenssl\nPDO\npdo_mysql\nposix\nsession\nSimpleXML\ntokenizer\nxml\nxmlreader\nxmlwriter\nzip\nzlib\n\n[Zend Modules]\nZend OPcache\n"

func newCat() *catHost {
	return &catHost{fakeHost: newFake(), php: map[string]string{"8.3": catMods, "8.4": catMods}, composer: true,
		df: "Filesystem 1048576-blocks Used Available Capacity Mounted on\n/dev/vda1 40000 10000 30000 25% /\n"}
}

func (h *catHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	switch {
	case c == "ls -1 /etc/php":
		var vs []string
		for v := range h.php {
			vs = append(vs, v)
		}
		h.fakeHost.cmds = append(h.fakeHost.cmds, c)
		h.fakeHost.stdins = append(h.fakeHost.stdins, stdin)
		return strings.Join(vs, "\n"), nil
	case strings.HasPrefix(name, "php") && len(args) == 1 && args[0] == "-m":
		h.fakeHost.cmds = append(h.fakeHost.cmds, c)
		h.fakeHost.stdins = append(h.fakeHost.stdins, stdin)
		if m, ok := h.php[strings.TrimPrefix(name, "php")]; ok {
			return m, nil
		}
		return "", errNo
	case c == "which composer":
		h.fakeHost.cmds = append(h.fakeHost.cmds, c)
		h.fakeHost.stdins = append(h.fakeHost.stdins, stdin)
		if h.composer {
			return "/usr/local/bin/composer", nil
		}
		return "", errNo
	case name == "test" && len(args) == 2 && args[0] == "-e" && strings.HasPrefix(args[1], caddyDir+"/"): // a vhost file exists only when something wrote it
		h.fakeHost.cmds = append(h.fakeHost.cmds, c)
		h.fakeHost.stdins = append(h.fakeHost.stdins, stdin)
		if _, ok := h.files[args[1]]; ok {
			return "", nil
		}
		return "", errNo
	case name == "df":
		h.fakeHost.cmds = append(h.fakeHost.cmds, c)
		h.fakeHost.stdins = append(h.fakeHost.stdins, stdin)
		return h.df, nil
	}
	return h.fakeHost.Run(ctx, stdin, name, args...)
}

func sumOf(s string) string { x := sha256.Sum256([]byte(s)); return hex.EncodeToString(x[:]) }

// fakeCatalogFetch: indiriciyi değiştirir. got = çağrılan adresler; sum = döndürülecek özet ("" = girişteki doğru özet).
func fakeCatalogFetch(t *testing.T, h *catHost, sum string) *[]string {
	t.Helper()
	got := &[]string{}
	old, oldTmp := catalogFetch, catalogTmpRoot
	catalogTmpRoot = t.TempDir()
	t.Cleanup(func() { catalogFetch, catalogTmpRoot = old, oldTmp })
	catalogFetch = func(_ context.Context, url, dst string, max int64) (string, error) {
		*got = append(*got, url)
		h.fakeHost.cmds = append(h.fakeHost.cmds, "FETCH "+url)
		h.fakeHost.stdins = append(h.fakeHost.stdins, "")
		if err := os.WriteFile(dst, []byte("zip"), 0o600); err != nil {
			return "", err
		}
		if sum != "" {
			return sum, nil
		}
		e, _ := sites.CatalogByID("nextcloud")
		for _, c := range sites.Catalog() {
			if c.Source.URL == url {
				e = c
			}
		}
		return e.Source.SHA256, nil
	}
	return got
}

func catInstall(l *Linux, app, domain string, str map[string]string) (sites.CatalogInstall, []string, error) {
	if str == nil {
		str = map[string]string{}
	}
	str["app"] = app
	r, err := l.Ext(sites.ExtOp{Op: "catalog.install", Domain: domain, Str: str})
	var out sites.CatalogInstall
	if err == nil {
		_ = json.Unmarshal(r.Data, &out)
	}
	return out, r.Steps, err
}

func (h *catHost) idx(sub string) int {
	for i, c := range h.fakeHost.cmds {
		if strings.Contains(c, sub) {
			return i
		}
	}
	return -1
}

func TestCatalogStaticTemplate(t *testing.T) {
	h := newCat()
	l := &Linux{H: h}
	out, steps, err := catInstall(l, "static-landing", "Kafe.Ornek.com", map[string]string{"title": "Kafe <b>"})
	if err == nil {
		t.Fatal("başlıkta < geçmemeli")
	}
	out, steps, err = catInstall(l, "static-landing", "Kafe.Ornek.com", map[string]string{"title": "Kafe Ornek"})
	if err != nil {
		t.Fatal(err)
	}
	idx := h.files["/srv/sites/kafe.ornek.com/public/index.html"]
	if !strings.Contains(idx, "<title>Kafe Ornek</title>") || strings.Contains(idx, "{{") {
		t.Fatalf("şablon yer tutucuları doldurulmadı:\n%s", idx)
	}
	if !strings.Contains(h.files["/srv/sites/kafe.ornek.com/.bektos-app"], `"app":"static-landing"`) || h.files["/srv/sites/kafe.ornek.com/.bektos-static"] == "" {
		t.Fatalf("işaret dosyaları: %v", h.files)
	}
	if out.SiteKind != "static" || out.URL != "https://kafe.ornek.com/" || len(steps) == 0 {
		t.Fatalf("%+v %v", out, steps)
	}
	if h.has("mysql") || h.has("unzip") || h.idx("FETCH") >= 0 {
		t.Fatal("gömülü şablon ne veritabanı ne indirme ister")
	}
}

// nthFailHost: belirli komutun n'inci çalıştırılışında hata verir (ilki geçer).
type nthFailHost struct {
	*catHost
	sub  string
	n    int
	seen int
}

func (h *nthFailHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if strings.Contains(name+" "+strings.Join(args, " "), h.sub) {
		h.seen++
		if h.seen == h.n {
			h.catHost.fakeHost.cmds = append(h.catHost.fakeHost.cmds, name+" "+strings.Join(args, " "))
			return "", errNo
		}
	}
	return h.catHost.Run(ctx, stdin, name, args...)
}

func TestCatalogStaticRollsBackWhenTemplateFails(t *testing.T) {
	ch := newCat()
	id := ident("a.example.com")
	// provisionStatic kendi örnek sayfasının chown'unu yapar (1.), şablon yazımı ikinci chown'dur
	h := &nthFailHost{catHost: ch, sub: "chown " + id + ":" + id + " /srv/sites/a.example.com/public/index.html", n: 2}
	l := &Linux{H: h}
	if _, _, err := catInstall(l, "static-soon", "a.example.com", nil); err == nil || !strings.Contains(err.Error(), "şablon") {
		t.Fatalf("şablon hatası beklenir: %v", err)
	}
	if !ch.has("userdel --remove " + id) {
		t.Fatal("yeni site geri alınmalı")
	}
	if !strings.Contains(strings.Join(ch.removed, " "), "/etc/caddy/sites/a.example.com.caddy") {
		t.Fatalf("Caddy dosyası kaldırılmalı: %v", ch.removed)
	}
}

func TestCatalogNextcloudInstall(t *testing.T) {
	h := newCat()
	l := &Linux{H: h}
	got := fakeCatalogFetch(t, h, "")
	out, steps, err := catInstall(l, "nextcloud", "bulut.ornek.com", map[string]string{"admin_user": "yonetici"})
	if err != nil {
		t.Fatal(err)
	}
	nc, _ := sites.CatalogByID("nextcloud")
	if len(*got) != 1 || (*got)[0] != nc.Source.URL || !strings.HasPrefix((*got)[0], "https://") {
		t.Fatalf("indirilen adres katalogdaki sabit adres olmalı: %v", *got)
	}
	id := ident("bulut.ornek.com")
	// indirme ve özet doğrulaması sistem değişikliklerinden ÖNCE
	if f, u := h.idx("FETCH "), h.idx("useradd"); f < 0 || u < 0 || f > u {
		t.Fatalf("indirme kullanıcı oluşturmadan önce olmalı: fetch=%d useradd=%d", f, u)
	}
	for _, want := range []string{"unzip -q -d /srv/sites/bulut.ornek.com/.bektos-extract", "mv -- /srv/sites/bulut.ornek.com/.bektos-extract/nextcloud /srv/sites/bulut.ornek.com/public",
		"chown -R " + id + ":" + id + " /srv/sites/bulut.ornek.com/public", "systemctl reload php8.3-fpm", "caddy validate", "setfacl -R -x u:caddy /srv/sites/bulut.ornek.com/public/config"} {
		if !h.has(want) {
			t.Errorf("komut eksik: %s", want)
		}
	}
	if !h.has("CREATE DATABASE") && !strings.Contains(strings.Join(h.stdins, "\n"), "CREATE DATABASE") {
		t.Error("veritabanı oluşturulmadı")
	}
	ac := h.files["/srv/sites/bulut.ornek.com/public/config/autoconfig.php"]
	if !strings.Contains(ac, "'dbname' => '"+id+"'") || !strings.Contains(ac, "'adminlogin' => 'yonetici'") || !strings.Contains(ac, "'directory' => '/srv/sites/bulut.ornek.com/data'") {
		t.Fatalf("autoconfig:\n%s", ac)
	}
	if h.modes["/srv/sites/bulut.ornek.com/public/config/autoconfig.php"] != 0o640 {
		t.Error("autoconfig yalnızca sahibine ve gruba okunur olmalı")
	}
	conf := h.files["/etc/caddy/sites/bulut.ornek.com.caddy"]
	for _, want := range []string{"root * /srv/sites/bulut.ornek.com/public\n", "front_controller_active", "/config/*", "carddav", "/run/php/" + id + ".sock"} {
		if !strings.Contains(conf, want) {
			t.Errorf("Caddy yapılandırmasında %q yok:\n%s", want, conf)
		}
	}
	pool := h.files["/etc/php/8.3/fpm/pool.d/"+id+".conf"]
	if !strings.Contains(pool, "upload_max_filesize") || !strings.Contains(pool, "open_basedir") {
		t.Errorf("havuz:\n%s", pool)
	}
	if !strings.Contains(h.files["/etc/bektos-cron/"+id+"-app.sh"], "php8.3 -f cron.php") || !strings.Contains(h.files["/etc/cron.d/bektos-"+id], "systemd-run") {
		t.Errorf("cron: %q / %q", h.files["/etc/cron.d/bektos-"+id], h.files["/etc/bektos-cron/"+id+"-app.sh"])
	}
	if out.App != "nextcloud" || out.SiteKind != "php" || out.PHPVersion != "8.3" || out.Credentials["username"] != "yonetici" || len(out.Credentials["password"]) != 20 {
		t.Fatalf("%+v", out)
	}
	if !strings.Contains(h.files["/srv/sites/bulut.ornek.com/.bektos-app"], `"version":"`+nc.Version+`"`) {
		t.Error("işaret dosyası")
	}
	if len(steps) < 6 {
		t.Errorf("adımlar: %v", steps)
	}
	// parolalar komut satırında (ps'te) görünmemeli: veritabanı parolası yalnızca stdin ve yapılandırma dosyasında
	pass := out.Credentials["password"]
	for _, c := range h.fakeHost.cmds {
		if strings.Contains(c, pass) {
			t.Fatalf("yönetici parolası komut satırında: %s", c)
		}
	}
	var dbPass string
	for _, s := range h.fakeHost.stdins {
		if i := strings.Index(s, "IDENTIFIED BY '"); i >= 0 {
			dbPass = s[i+15 : i+15+32]
		}
	}
	if len(dbPass) != 32 {
		t.Fatal("veritabanı parolası stdin'de bulunamadı")
	}
	for _, c := range h.fakeHost.cmds {
		if strings.Contains(c, dbPass) {
			t.Fatalf("veritabanı parolası komut satırında: %s", c)
		}
	}
}

func TestCatalogHashMismatchChangesNothing(t *testing.T) {
	h := newCat()
	l := &Linux{H: h}
	fakeCatalogFetch(t, h, sumOf("saldırgan arşivi"))
	_, _, err := catInstall(l, "matomo", "stat.ornek.com", nil)
	if err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("özet uyuşmazlığı reddedilmeli: %v", err)
	}
	for _, bad := range []string{"useradd", "unzip -q", "caddy validate", "setfacl", "CREATE DATABASE"} {
		if h.has(bad) || strings.Contains(strings.Join(h.fakeHost.stdins, "\n"), bad) {
			t.Errorf("özet uyuşmazken %s çalıştı", bad)
		}
	}
	if len(h.fakeHost.files) != 0 {
		t.Errorf("dosya yazıldı: %v", h.fakeHost.files)
	}
	if ents, _ := os.ReadDir(catalogTmpRoot); len(ents) != 0 {
		t.Errorf("geçici indirme silinmedi: %v", ents)
	}
}

func TestCatalogRollsBackEverything(t *testing.T) {
	h := newCat()
	h.failOn = "caddy validate"
	l := &Linux{H: h}
	fakeCatalogFetch(t, h, "")
	if _, _, err := catInstall(l, "matomo", "stat.ornek.com", nil); err == nil {
		t.Fatal("hata beklenir")
	}
	id := ident("stat.ornek.com")
	if !h.has("userdel --remove "+id) || !strings.Contains(strings.Join(h.fakeHost.stdins, "\n"), "DROP DATABASE IF EXISTS `"+id+"`") {
		t.Fatal("kullanıcı ve veritabanı geri alınmalı")
	}
	removed := strings.Join(h.removed, " ")
	if !strings.Contains(removed, "/etc/caddy/sites/stat.ornek.com.caddy") || !strings.Contains(removed, id+".conf") {
		t.Fatalf("Caddy ve havuz dosyaları geri alınmalı: %v", h.removed)
	}
}

func TestCatalogMatomoShowsDBCredentialsOnce(t *testing.T) {
	h := newCat()
	l := &Linux{H: h}
	fakeCatalogFetch(t, h, "")
	out, _, err := catInstall(l, "matomo", "stat.ornek.com", map[string]string{"php_version": "8.4"})
	if err != nil {
		t.Fatal(err)
	}
	id := ident("stat.ornek.com")
	if !h.has("systemctl reload php8.4-fpm") || h.files["/etc/php/8.4/fpm/pool.d/"+id+".conf"] == "" {
		t.Error("seçilen PHP sürümünün havuzu yazılmalı")
	}
	if out.PHPVersion != "8.4" || out.Credentials["db_name"] != id || out.Credentials["db_user"] != id || len(out.Credentials["db_password"]) != 32 {
		t.Fatalf("%+v", out)
	}
	conf := h.files["/etc/caddy/sites/stat.ornek.com.caddy"]
	if !strings.Contains(conf, "not path /tmp/assets/*") || !strings.Contains(conf, "/config/*") {
		t.Errorf("Matomo tmp/assets sunulmalı, config sunulmamalı:\n%s", conf)
	}
}

func TestCatalogLaravelComposer(t *testing.T) {
	h := newCat()
	l := &Linux{H: h}
	out, _, err := catInstall(l, "laravel", "uygulama.ornek.com", map[string]string{"title": "Benim Uygulamam"})
	if err != nil {
		t.Fatal(err)
	}
	id := ident("uygulama.ornek.com")
	var cmd string
	for _, c := range h.fakeHost.cmds {
		if strings.Contains(c, "create-project") {
			cmd = c
		}
	}
	for _, want := range []string{"runuser -u " + id + " -- env HOME=/srv/sites/uygulama.ornek.com", "php8.3 /usr/local/bin/composer create-project", "--no-scripts", "--no-dev", "laravel/laravel /srv/sites/uygulama.ornek.com/public 13.11.0"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("composer komutunda %q yok: %s", want, cmd)
		}
	}
	if h.idx("FETCH") >= 0 {
		t.Error("composer girişi arşiv indirmez")
	}
	env := h.files["/srv/sites/uygulama.ornek.com/public/.env"]
	if !strings.Contains(env, "DB_DATABASE="+id) || !strings.Contains(env, `APP_NAME="Benim Uygulamam"`) || !strings.Contains(env, "APP_DEBUG=false") || !strings.Contains(env, "APP_URL=https://uygulama.ornek.com") {
		t.Fatalf(".env:\n%s", env)
	}
	if h.modes["/srv/sites/uygulama.ornek.com/public/.env"] != 0o640 {
		t.Error(".env izni 0640 olmalı")
	}
	if !h.has("php8.3 /srv/sites/uygulama.ornek.com/public/artisan key:generate --force") || !h.has("artisan migrate --force") {
		t.Error("artisan adımları eksik")
	}
	conf := h.files["/etc/caddy/sites/uygulama.ornek.com.caddy"]
	if !strings.Contains(conf, "root * /srv/sites/uygulama.ornek.com/public/public\n") || !strings.Contains(conf, "/.env") {
		t.Fatalf("belge kökü public/public olmalı ve .env sunulmamalı:\n%s", conf)
	}
	// proje kökü (public) web sunucusuna kapalı: yalnızca belge kökü için recursive okuma izni
	if h.has("setfacl -R -m u:caddy:rX /srv/sites/uygulama.ornek.com/public\n") || h.has("-R -m u:caddy:rX /srv/sites/uygulama.ornek.com/public ") {
		t.Error("proje kökü web sunucusuna okunur yapıldı (.env sızar)")
	}
	if !h.has("setfacl -R -m u:caddy:rX /srv/sites/uygulama.ornek.com/public/public") {
		t.Error("belge kökü okunur olmalı")
	}
	for _, c := range h.fakeHost.cmds {
		if i := strings.Index(env, "DB_PASSWORD="); i >= 0 && strings.Contains(c, env[i+12:i+44]) {
			t.Fatalf("veritabanı parolası komut satırında: %s", c)
		}
	}
	if out.SiteKind != "php" || out.Credentials["login_url"] != "https://uygulama.ornek.com/" {
		t.Fatalf("%+v", out)
	}
}

func TestCatalogPreflightRefusals(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*catHost)
		app  string
		want string
	}{
		{"php-eski", func(h *catHost) { h.php = map[string]string{"8.2": catMods} }, "nextcloud", "PHP 8.3"},
		{"php-yok", func(h *catHost) { h.php = map[string]string{} }, "nextcloud", "PHP 8.3"},
		{"eklenti-eksik", func(h *catHost) { h.php = map[string]string{"8.3": strings.Replace(catMods, "gd\n", "", 1)} }, "nextcloud", "gd"},
		{"composer-yok", func(h *catHost) { h.composer = false }, "laravel", "composer"},
		{"disk-az", func(h *catHost) {
			h.df = "Filesystem 1M-blocks Used Available Capacity Mounted on\n/dev/vda1 4000 3000 500 85% /\n"
		}, "nextcloud", "boş disk"},
	}
	for _, c := range cases {
		h := newCat()
		c.mut(h)
		fetched := fakeCatalogFetch(t, h, "")
		l := &Linux{H: h}
		_, _, err := catInstall(l, c.app, "x.ornek.com", nil)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
		if len(*fetched) != 0 || h.has("useradd") {
			t.Errorf("%s: ön denetim başarısızken indirme/kurulum başladı", c.name)
		}
	}
}

func TestCatalogRejectsBadInput(t *testing.T) {
	h := newCat()
	l := &Linux{H: h}
	fetched := fakeCatalogFetch(t, h, "")
	for _, c := range []struct {
		app, domain string
		str         map[string]string
	}{
		{"bilinmeyen", "a.ornek.com", nil},
		{"../etc", "a.ornek.com", nil},
		{"nextcloud", "a.ornek.com;rm", nil},
		{"nextcloud", "a.ornek.com", map[string]string{"php_version": "8.2"}},
		{"nextcloud", "a.ornek.com", map[string]string{"php_version": "8.3; id"}},
		{"nextcloud", "a.ornek.com", map[string]string{"admin_user": "a b"}},
		{"matomo", "a.ornek.com", map[string]string{"admin_user": "yonetici"}},
		{"static-soon", "a.ornek.com", map[string]string{"php_version": "8.3"}},
		{"laravel", "a.ornek.com", map[string]string{"title": `x" ; rm -rf /`}},
	} {
		if _, _, err := catInstall(l, c.app, c.domain, c.str); err == nil {
			t.Errorf("%+v kabul edildi", c)
		}
	}
	// serbest adres/özet alanları yok sayılır: kurulum katalogdaki adresle ilerler
	_, _ = l.Ext(sites.ExtOp{Op: "catalog.install", Domain: "a.ornek.com", Str: map[string]string{"app": "nextcloud", "url": "https://evil.example/x.zip", "sha256": "00"}})
	for _, u := range *fetched {
		if strings.Contains(u, "evil") {
			t.Fatal("çağıranın verdiği adres kullanıldı")
		}
	}
}

func TestCatalogHostTaken(t *testing.T) {
	h := newCat()
	l := &Linux{H: &hostTakenHost{catHost: h}}
	fakeCatalogFetch(t, h, "")
	if _, _, err := catInstall(l, "static-soon", "alt.ornek.com", nil); err == nil || !strings.Contains(err.Error(), "alt alan adı") {
		t.Fatalf("%v", err)
	}
	if h.has("useradd") {
		t.Fatal("kurulum başlamamalı")
	}
}

type hostTakenHost struct{ *catHost }

func (h *hostTakenHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "cat" && strings.Contains(strings.Join(args, " "), "alt.ornek.com") {
		return "# bektOS host x\n", nil
	}
	return h.catHost.Run(ctx, stdin, name, args...)
}

func TestCatalogEnv(t *testing.T) {
	h := newCat()
	l := &Linux{H: h}
	r, err := l.Ext(sites.ExtOp{Op: "catalog.env"})
	if err != nil {
		t.Fatal(err)
	}
	var env sites.CatalogEnv
	if err := json.Unmarshal(r.Data, &env); err != nil {
		t.Fatal(err)
	}
	if !env.Composer || !env.Unzip || env.DiskFreeMB != 30000 || len(env.Modules["8.3"]) < 10 || env.PHPDefault != "8.3" {
		t.Fatalf("%+v", env)
	}
	for _, m := range env.Modules["8.3"] {
		if m != strings.ToLower(m) || strings.HasPrefix(m, "[") {
			t.Fatalf("modül adı: %q", m)
		}
	}
}

// ---- indirici ----

func TestFetchWith(t *testing.T) {
	body := strings.Repeat("abc", 1000)
	mux := http.NewServeMux()
	mux.HandleFunc("/ok.zip", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) })
	mux.HandleFunc("/nf", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	mux.HandleFunc("/go-http", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "http://example.com/x", 302) })
	mux.HandleFunc("/go-ok", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/ok.zip", 302) })
	mux.HandleFunc("/chunked", func(w http.ResponseWriter, r *http.Request) {
		for i := 0; i < 50; i++ {
			_, _ = w.Write([]byte(strings.Repeat("x", 100)))
			w.(http.Flusher).Flush()
		}
	})
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	c := srv.Client()
	c.CheckRedirect = httpsRedirects
	dir := t.TempDir()
	ctx := context.Background()

	sum, err := fetchWith(ctx, c, srv.URL+"/ok.zip", filepath.Join(dir, "a"), 1<<20)
	if err != nil || sum != sumOf(body) {
		t.Fatalf("%v %s", err, sum)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a")); string(b) != body {
		t.Error("dosya içeriği")
	}
	if fi, _ := os.Stat(filepath.Join(dir, "a")); fi.Mode().Perm() != 0o600 {
		t.Errorf("izin %v", fi.Mode())
	}
	if sum, err := fetchWith(ctx, c, srv.URL+"/go-ok", filepath.Join(dir, "r"), 1<<20); err != nil || sum != sumOf(body) {
		t.Errorf("https yönlendirmesi izinli: %v", err)
	}
	for name, u := range map[string]string{"404": srv.URL + "/nf", "http-yönlendirme": srv.URL + "/go-http", "düz-http": "http://example.com/x.zip", "büyük": srv.URL + "/ok.zip", "büyük-parçalı": srv.URL + "/chunked"} {
		max := int64(1 << 20)
		if strings.HasPrefix(name, "büyük") {
			max = 2000
		}
		dst := filepath.Join(dir, "f-"+name)
		if _, err := fetchWith(ctx, c, u, dst, max); err == nil {
			t.Errorf("%s reddedilmeli", name)
		}
		if _, err := os.Stat(dst); err == nil {
			t.Errorf("%s: yarım dosya silinmeli", name)
		}
	}
	if _, err := fetchWith(ctx, c, srv.URL+"/ok.zip", filepath.Join(dir, "a"), 1<<20); err == nil {
		t.Error("var olan dosyanın üzerine yazılmamalı")
	}
}

func TestCatalogTemplateEscapes(t *testing.T) {
	f, ok := catalogTemplate("landing", `A&B <x>`, "d.example.com")
	if !ok || strings.Contains(f["index.html"], "<x>") || !strings.Contains(f["index.html"], "A&amp;B &lt;x&gt;") {
		t.Fatal("başlık HTML kaçışlı yazılmalı")
	}
	if _, ok := catalogTemplate("../x", "a", "b"); ok {
		t.Fatal("bilinmeyen şablon")
	}
}

// A Docker app (apps.go) owns caddyDir/<domain>.caddy but is not a panel site nor a hosts entry: the catalog install used
// to overwrite its vhost and, on a later failure, delete it.
func TestCatalogInstallRefusesDomainWithExistingVhost(t *testing.T) {
	for _, app := range []string{"nextcloud", "static-landing"} {
		h := newCat()
		h.files[caddyDir+"/bulut.ornek.com.caddy"] = "bulut.ornek.com {\n\t# bektOS app n8n-abc123\n\treverse_proxy 127.0.0.1:20001\n}\n"
		l := &Linux{H: h}
		_, _, err := catInstall(l, app, "bulut.ornek.com", nil)
		if code, _ := sites.CatalogErrStatus(err); err == nil || code != 409 {
			t.Fatalf("%s: 409 bekleniyordu: %v", app, err)
		}
		if h.has("useradd") || h.has("DROP DATABASE") || h.has("rm ") || len(h.removed) != 0 {
			t.Fatalf("%s: hiçbir şey yapılmamalı: %v %v", app, h.cmds, h.removed)
		}
		if got := h.files[caddyDir+"/bulut.ornek.com.caddy"]; !strings.Contains(got, "bektOS app n8n-abc123") {
			t.Fatalf("%s: mevcut vhost korunmalı: %q", app, got)
		}
	}
}
