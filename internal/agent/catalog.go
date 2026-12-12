package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// Uygulama kataloğu kurulumu (bkz. docs/uygulama-katalogu.md). Ajan çağıranın verdiği hiçbir adres, özet ya da komutu
// kullanmaz: yalnızca katalog kimliğini (sites.Catalog) ve doğrulanmış seçenekleri alır; indirme adresi, sha256, paket
// adı ve sürüm panelin kodundaki giriştendir. Kurulum başarısız olursa yapılan her şey ters sırayla geri alınır.

// extCatalog: catalog.env (salt okunur: kurulabilirlik bilgisi) ve catalog.install.
func (l *Linux) extCatalog(op sites.ExtOp) (sites.ExtResult, error) {
	switch op.Op {
	case "catalog.env":
		return jsonResult(l.catalogEnv(context.Background()))
	case "catalog.install":
		return l.CatalogInstall(context.Background(), op)
	}
	return sites.ExtResult{}, fmt.Errorf("bilinmeyen işlem")
}

// catalogInstaller: bağlamla kurulum. Soket sunucusu kurulumu bağlantıya bağlı bir bağlamla çağırır: panel bağlantıyı
// kapatırsa ya da süre dolarsa bağlam iptal edilir, kurulum durur ve yapılanlar geri alınır.
type catalogInstaller interface {
	CatalogInstall(ctx context.Context, op sites.ExtOp) (sites.ExtResult, error)
}

// connContext: istemci bağlantıyı kapatınca ya da bağlantı süresi dolunca iptal edilen bağlam. İstemci isteği
// gönderdikten sonra başka bir şey yazmaz; bu yüzden okuma yalnızca bağlantı kapanınca ya da süre dolunca döner.
func connContext(c net.Conn) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		b := make([]byte, 512)
		for {
			if _, err := c.Read(b); err != nil {
				cancel()
				return
			}
		}
	}()
	return ctx, cancel
}

// catalogRollbackMargin: kurulumun kendi süresi bağlantı süresinden bu kadar kısadır; süre dolduğunda geri alma
// ve hata yanıtı bağlantı kapanmadan biter.
const catalogRollbackMargin = 3 * time.Minute

// errCatalogCanceled: kurulum süresi doldu ya da panel bağlantıyı kapattı.
func errCatalogCanceled(ctx context.Context) error {
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("kurulum süresi doldu; yapılanlar geri alındı")
	}
	return fmt.Errorf("panel bağlantısı kesildi; kurulum durduruldu ve yapılanlar geri alındı")
}

// parsePHPModules: `php -m` çıktısından küçük harfli modül adları ([PHP Modules] başlıkları atılır).
func parsePHPModules(out string) []string {
	var mods []string
	for _, ln := range strings.Split(out, "\n") {
		ln = strings.ToLower(strings.TrimSpace(ln))
		if ln == "" || strings.HasPrefix(ln, "[") {
			continue
		}
		mods = append(mods, ln)
	}
	return mods
}

// catalogEnv sunucudan kurulabilirliği belirleyen bilgileri okur; hiçbir şeyi değiştirmez.
func (l *Linux) catalogEnv(ctx context.Context) sites.CatalogEnv {
	env := sites.CatalogEnv{Modules: map[string][]string{}}
	if out, e := l.H.Run(ctx, "", "php", "-r", `echo PHP_MAJOR_VERSION.".".PHP_MINOR_VERSION;`); e == nil {
		env.PHPDefault = strings.TrimSpace(out)
	}
	for _, v := range l.phpVersions(ctx) {
		if out, e := l.H.Run(ctx, "", "php"+v, "-m"); e == nil {
			env.Modules[v] = parsePHPModules(out)
		}
	}
	_, e := l.H.Run(ctx, "", "which", "composer")
	env.Composer = e == nil
	_, e = l.H.Run(ctx, "", "which", "unzip")
	env.Unzip = e == nil
	env.DiskFreeMB = l.freeDiskMB(ctx)
	return env
}

// freeDiskMB: site dizininin bulunduğu diskteki boş MB (okunamazsa 0 = bilinmiyor).
func (l *Linux) freeDiskMB(ctx context.Context) int {
	out, e := l.H.Run(ctx, "", "df", "-Pm", sitesRoot)
	if e != nil {
		out, e = l.H.Run(ctx, "", "df", "-Pm", "/")
		if e != nil {
			return 0
		}
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 {
		return 0
	}
	f := strings.Fields(lines[len(lines)-1])
	if len(f) < 4 {
		return 0
	}
	n, _ := strconv.Atoi(f[3])
	return n
}

// CatalogInstall: catalog.install. ctx iptal edilirse (süre doldu, panel bağlantıyı kapattı) kurulum adımlar arasında
// durur, çalışan komut sonlandırılır ve yapılanlar geri alınır; geri alma iptal edilmemiş bir bağlamla çalışır.
func (l *Linux) CatalogInstall(ctx context.Context, op sites.ExtOp) (sites.ExtResult, error) {
	e, ok := sites.CatalogByID(op.Str["app"])
	if !ok {
		return sites.ExtResult{}, sites.CatalogRefusedf("bilinmeyen katalog uygulaması")
	}
	in, err := sites.ValidateCatalogInput(e, sites.CatalogInput{Domain: op.Domain, PHPVersion: op.Str["php_version"], Title: op.Str["title"], AdminUser: op.Str["admin_user"]})
	if err != nil {
		return sites.ExtResult{}, sites.CatalogRefusedf("%v", err)
	}
	ctx, cancel := context.WithTimeout(ctx, catalogInstallLimit-catalogRollbackMargin)
	defer cancel()
	if l.hostEntryExists(ctx, in.Domain) {
		return sites.ExtResult{}, sites.CatalogConflictf("%s zaten bir sitenin alt alan adı / park / ek alan adı olarak kullanılıyor; önce oradan kaldırın", in.Domain)
	}
	// The Docker app store (apps.go) keeps its vhosts in the same folder but is not in the panel's site list nor in the
	// hosts directory: writing this domain's vhost over one of them would take the app offline, and a failed install
	// would then delete it. Any vhost file already there means the name is taken.
	if _, e := l.H.Run(ctx, "", "test", "-e", caddyDir+"/"+in.Domain+".caddy"); e == nil {
		return sites.ExtResult{}, sites.CatalogConflictf("%s için zaten bir site veya uygulama (Docker uygulaması dahil) var", in.Domain)
	}
	var res sites.CatalogInstall
	var steps []string
	if e.SiteKind == "static" {
		res, steps, err = l.catalogStatic(ctx, e, in)
	} else {
		res, steps, err = l.catalogPHP(ctx, e, in)
	}
	if err != nil {
		return sites.ExtResult{}, err
	}
	return jsonResult(res, steps...)
}

func appMarker(e sites.CatalogEntry) []byte {
	b, _ := json.Marshal(map[string]string{"app": e.ID, "version": e.Version, "installed_at": time.Now().UTC().Format(time.RFC3339)})
	return append(b, '\n')
}

// catalogStatic: gömülü şablonlu statik site (mevcut statik site kurulumu + şablon dosyaları).
func (l *Linux) catalogStatic(ctx context.Context, e sites.CatalogEntry, in sites.CatalogInput) (res sites.CatalogInstall, steps []string, err error) {
	files, ok := catalogTemplate(e.Source.Template, in.Title, in.Domain)
	if !ok {
		return res, nil, fmt.Errorf("şablon bulunamadı")
	}
	pr, err := l.provisionStatic(sites.Request{Domain: in.Domain, Kind: "static"})
	if err != nil {
		return res, nil, err
	}
	steps = append(steps, pr.Steps...)
	defer l.lockSite(in.Domain)()
	id, home := ident(in.Domain), sitesRoot+"/"+in.Domain
	defer func() {
		if err != nil { // şablon yazılamadıysa ya da kurulum iptal edildiyse yeni site de geri alınır
			_ = l.deprovisionLocked(context.WithoutCancel(ctx), in.Domain)
			res, steps = sites.CatalogInstall{}, nil
		}
	}()
	if ctx.Err() != nil {
		return res, nil, errCatalogCanceled(ctx)
	}
	for name, body := range files {
		p := home + "/public/" + name
		if err = l.H.WriteFile(p, []byte(body), 0o644); err != nil {
			return res, nil, fmt.Errorf("şablon yazılamadı: %w", err)
		}
		if _, err = l.H.Run(ctx, "", "chown", id+":"+id, p); err != nil {
			return res, nil, fmt.Errorf("şablon yazılamadı: %w", err)
		}
	}
	if err = l.H.WriteFile(home+"/.bektos-app", appMarker(e), 0o644); err != nil {
		return res, nil, err
	}
	steps = append(steps, e.Name+" şablonu yazıldı")
	return sites.CatalogInstall{App: e.ID, Version: e.Version, SiteKind: "static", URL: "https://" + in.Domain + "/"}, steps, nil
}

// poolExtra: uygulamanın havuz ayarları (yükleme sınırı, bellek).
func poolExtra(app string) string {
	switch app {
	case "nextcloud":
		return "php_admin_value[memory_limit] = 512M\nphp_admin_value[upload_max_filesize] = 512M\nphp_admin_value[post_max_size] = 512M\n" +
			"php_admin_value[max_execution_time] = 3600\nphp_admin_value[output_buffering] = 0\n"
	case "matomo":
		return "php_admin_value[memory_limit] = 256M\n"
	}
	return ""
}

// catalogCaddy: uygulamaya özel Caddy gövdesi. Hassas klasörler (yapılandırma, kaynak) sunulmaz.
func catalogCaddy(app, domain, docroot, sock string) string {
	head := fmt.Sprintf("www.%[1]s {\n\tredir https://%[1]s{uri} permanent\n}\n\n%[1]s {\n\troot * %[2]s\n\tencode zstd gzip\n", domain, docroot)
	switch app {
	case "nextcloud":
		return head + "\theader Strict-Transport-Security \"max-age=15552000\"\n" +
			"\tredir /.well-known/carddav /remote.php/dav 301\n\tredir /.well-known/caldav /remote.php/dav 301\n" +
			"\t@forbidden path /.htaccess /data/* /config/* /db_structure /README /3rdparty/* /lib/* /templates/* /occ /console.php /build/* /tests/*\n" +
			"\trespond @forbidden 404\n\tphp_fastcgi unix/" + sock + " {\n\t\tenv front_controller_active true\n\t}\n\tfile_server\n}\n"
	case "matomo":
		// Matomo'nun .htaccess'i ve resmi nginx örneği gibi: yalnızca giriş noktası PHP dosyaları çalışır, eklenti ve
		// diğer klasörlerdeki .php dosyaları doğrudan çağrılamaz (404).
		return head + "\t@blocked {\n\t\tpath /config/* /tmp/* /lang/* /core/* /vendor/* /.git/* *.sql *.log\n\t\tnot path /tmp/assets/*\n\t}\n" +
			"\trespond @blocked 404\n" +
			"\t@phpdirect {\n\t\tpath_regexp (?i)\\.php(/|$)\n\t\tnot path " + strings.Join(matomoPHPEntry, " ") + "\n\t}\n" +
			"\trespond @phpdirect 404\n\tphp_fastcgi unix/" + sock + "\n\tfile_server\n}\n"
	case "laravel":
		return head + "\t@blocked path /.env /.git/* /storage/* /vendor/* *.sql *.log\n\trespond @blocked 404\n\tphp_fastcgi unix/" + sock + "\n\tfile_server\n}\n"
	}
	return head + "\tphp_fastcgi unix/" + sock + "\n\tfile_server\n}\n"
}

// matomoPHPEntry: Matomo'da doğrudan çağrılabilen PHP dosyaları (resmi nginx yapılandırmasındaki izin listesi).
var matomoPHPEntry = []string{"/index.php", "/matomo.php", "/piwik.php", "/js/index.php", "/plugins/HeatmapSessionRecording/configs.php"}

// aclDeny: web sunucusunun okuyamayacağı klasörler (yapılandırma dosyalarında veritabanı parolası olur). Caddy
// eşleyicisi bunları zaten sunmaz; dosya izni ikinci savunmadır: web kullanıcısının ACL girdisi silinir ve "diğer"
// izinleri kaldırılır (chmod -R o-rwx).
func aclDeny(app string) []string {
	switch app {
	case "nextcloud", "matomo":
		return []string{"config"}
	}
	return nil
}

func laravelEnv(title, domain, id, dbPass string) string {
	return fmt.Sprintf("APP_NAME=\"%s\"\nAPP_ENV=production\nAPP_KEY=\nAPP_DEBUG=false\nAPP_URL=https://%s\n\n"+
		"LOG_CHANNEL=stack\nLOG_LEVEL=error\n\nDB_CONNECTION=mysql\nDB_HOST=localhost\nDB_PORT=3306\nDB_DATABASE=%s\nDB_USERNAME=%s\nDB_PASSWORD=%s\n\n"+
		"SESSION_DRIVER=file\nCACHE_STORE=file\nQUEUE_CONNECTION=sync\n", title, domain, id, id, dbPass)
}

func nextcloudAutoconfig(id, dbPass, home, admin, adminPass string) string {
	return fmt.Sprintf("<?php\n$AUTOCONFIG = [\n  'dbtype' => 'mysql',\n  'dbname' => '%[1]s',\n  'dbuser' => '%[1]s',\n  'dbpass' => '%[2]s',\n  'dbhost' => 'localhost',\n"+
		"  'dbtableprefix' => 'oc_',\n  'directory' => '%[3]s/data',\n  'adminlogin' => '%[4]s',\n  'adminpass' => '%[5]s',\n];\n", id, dbPass, home, admin, adminPass)
}

func inStrings(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// catalogPHP: PHP uygulaması (arşivden ya da composer'dan) için kullanıcı + PHP-FPM havuzu + veritabanı + Caddy.
func (l *Linux) catalogPHP(ctx context.Context, e sites.CatalogEntry, in sites.CatalogInput) (res sites.CatalogInstall, steps []string, err error) {
	domain := in.Domain
	env := l.catalogEnv(ctx)
	fit := e.Fit(env, true)
	if len(fit.Blockers) > 0 {
		return res, nil, sites.CatalogRefusedf("%s kurulamaz: %s", e.Name, strings.Join(fit.Blockers, "; "))
	}
	phpVer := in.PHPVersion
	if phpVer == "" {
		phpVer = fit.Default
	} else if !inStrings(fit.PHP, phpVer) {
		return res, nil, sites.CatalogRefusedf("PHP %s bu uygulama için uygun değil (uygun sürümler: %s)", phpVer, strings.Join(fit.PHP, ", "))
	}
	if _, e2 := l.H.Run(ctx, "SELECT 1;\n", "mysql"); e2 != nil {
		return res, nil, fmt.Errorf("MariaDB'ye bağlanılamadı: %w", e2)
	}
	composer := ""
	if e.Source.Type == sites.SrcComposer {
		out, e2 := l.H.Run(ctx, "", "which", "composer")
		composer = strings.TrimSpace(out)
		if e2 != nil || composer == "" {
			return res, nil, sites.CatalogRefusedf("composer bulunamadı")
		}
	}

	// 1) Her değişiklikten ÖNCE: indirme ve özet doğrulaması. Uyuşmazsa sunucuda hiçbir şey oluşmamıştır.
	archive := ""
	if e.Source.Type == sites.SrcArchive {
		if e2 := os.MkdirAll(catalogTmpRoot, 0o700); e2 != nil {
			return res, nil, fmt.Errorf("geçici dizin açılamadı: %w", e2)
		}
		tmp, e2 := os.MkdirTemp(catalogTmpRoot, "dl-")
		if e2 != nil {
			return res, nil, fmt.Errorf("geçici dizin açılamadı: %w", e2)
		}
		defer os.RemoveAll(tmp)
		archive = tmp + "/app.zip"
		fctx, cancel := context.WithTimeout(ctx, catalogFetchTimeout)
		sum, e2 := catalogFetch(fctx, e.Source.URL, archive, int64(e.Source.MaxMB)<<20)
		cancel()
		if e2 != nil {
			return res, nil, e2
		}
		if sum != e.Source.SHA256 {
			_ = os.Remove(archive)
			return res, nil, fmt.Errorf("indirilen arşivin sha256 özeti katalogdakiyle uyuşmuyor; kurulum durduruldu (beklenen %s…, gelen %.12s…)", e.Source.SHA256[:12], sum)
		}
		steps = append(steps, e.Name+" "+e.Version+" indirildi, sha256 doğrulandı")
	}

	// Ajanın genel kilidi yalnızca sistem yapılandırmasına dokunan kısa adımlarda tutulur (kullanıcı, havuz, veritabanı;
	// sonra ACL, Caddy, cron). Uzun süren arşiv açma / composer / artisan adımları kilitsiz çalışır: yalnızca bu sitenin
	// henüz panelde kaydı olmayan dizinine dokunurlar, bu sırada diğer ajan işlemleri (yedek, site ekleme) bekletilmez.
	// Aynı alan adına ikinci bir kurulumu panelin kurulum kilidi (createMu) engeller. Site kilidi tüm işlem boyunca
	// tutulur (kaldırma/yedek aynı siteye bu sırada giremez); genel kilit aşağıdaki lock() ile açılıp kapanır ve
	// ertelenen işlevde (panikte de) bırakılır; site kilidi en son açılır (sitelock.go sırası).
	defer l.sl.lock(domain)()
	gh := l.holdGlobal()
	defer gh.release() // ertelenmiş işlevlerin en sonunda (panikte de) genel kilit bırakılır; site kilidi ondan sonra
	lock := gh.set
	id := ident(domain)
	home := sitesRoot + "/" + domain
	public := home + "/public"
	docroot := public
	if e.DocRoot != "" {
		docroot = public + "/" + e.DocRoot
	}
	sock := "/run/php/" + id + ".sock"
	dbPass, err := randHex(16)
	if err != nil {
		return res, nil, err
	}
	poolPath := poolFile(phpVer, id)
	caddyPath := caddyDir + "/" + domain + ".caddy"
	title := in.Title
	if title == "" {
		title = domain
	}
	var undo []func()
	defer func() {
		if err != nil { // başarısızlıkta (iptal dahil) yapılan her şey kilit altında ters sırayla geri alınır
			lock(true)
			for i := len(undo) - 1; i >= 0; i-- {
				undo[i]()
			}
			res, steps = sites.CatalogInstall{}, nil
		}
		lock(false)
	}()
	run := func(stdin, name string, args ...string) error {
		_, e2 := l.H.Run(ctx, stdin, name, args...)
		return e2
	}
	rctx := context.WithoutCancel(ctx) // geri alma, kurulum iptal edilmiş olsa da çalışmalı
	urun := func(stdin, name string, args ...string) error {
		_, e2 := l.H.Run(rctx, stdin, name, args...)
		return e2
	}
	long := longCtx(ctx) // arşiv açma ve composer 10 dakikalık varsayılan tavanı aşabilir
	runLong := func(stdin, name string, args ...string) error {
		_, e2 := l.H.Run(long, stdin, name, args...)
		return e2
	}
	step := func(msg string, f func() error) error {
		if ctx.Err() != nil {
			return errCatalogCanceled(ctx)
		}
		if e2 := f(); e2 != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("%s: %w", msg, errCatalogCanceled(ctx))
			}
			return fmt.Errorf("%s: %w", msg, e2)
		}
		steps = append(steps, msg)
		return nil
	}

	if err = step("sistem kullanıcısı ve dizin oluşturuldu", func() error {
		if e2 := run("", "useradd", "--create-home", "--home-dir", home, "--shell", "/usr/sbin/nologin", id); e2 != nil {
			return e2
		}
		undo = append(undo, func() { _ = urun("", "userdel", "--remove", id) })
		dirs := []string{home, public, home + "/tmp"}
		if e.Setup == sites.SetupAutoconfig {
			dirs = append(dirs, home+"/data")
		}
		for _, d := range dirs {
			if e2 := run("", "install", "-d", "-o", id, "-g", id, "-m", "0750", d); e2 != nil {
				return e2
			}
		}
		return nil
	}); err != nil {
		return
	}

	if err = step("PHP-FPM havuzu oluşturuldu (PHP "+phpVer+")", func() error {
		if e2 := l.H.WriteFile(poolPath, []byte(poolConf(id, home, sock)+poolExtra(e.ID)), 0o644); e2 != nil {
			return e2
		}
		undo = append(undo, func() { _ = l.H.Remove(poolPath); _ = l.reloadPHP(rctx, phpVer) })
		return l.reloadPHP(ctx, phpVer)
	}); err != nil {
		return
	}

	if err = step("veritabanı ve kullanıcı oluşturuldu", func() error {
		sql := fmt.Sprintf("CREATE DATABASE `%[1]s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_520_ci;\n"+
			"CREATE USER '%[1]s'@'localhost' IDENTIFIED BY '%[2]s';\n"+
			"GRANT ALL PRIVILEGES ON `%[1]s`.* TO '%[1]s'@'localhost';\nFLUSH PRIVILEGES;\n", id, dbPass)
		undo = append(undo, func() { _ = l.dropDB(rctx, id) })
		return run(sql, "mysql")
	}); err != nil {
		return
	}

	lock(false) // uzun adımlar: kilitsiz
	switch e.Source.Type {
	case sites.SrcArchive:
		if err = step(e.Name+" dosyaları açıldı", func() error {
			ex := home + "/.bektos-extract"
			if e2 := runLong("", "unzip", "-q", "-d", ex, archive); e2 != nil {
				return e2
			}
			// public boştur: yerine arşivin üst klasörü taşınır (aynı disk, kopya yok)
			for _, a := range [][]string{{"rmdir", "--", public}, {"mv", "--", ex + "/" + e.Source.StripDir, public}, {"rm", "-rf", "--", ex},
				{"chown", "-R", id + ":" + id, public}, {"chmod", "0750", public}} {
				if e2 := run("", a[0], a[1:]...); e2 != nil {
					return e2
				}
			}
			return nil
		}); err != nil {
			return
		}
	case sites.SrcComposer:
		if err = step(e.Source.Package+" "+e.Source.Version+" composer ile kuruldu", func() error {
			ch := home + "/.composer"
			e2 := runLong("", "runuser", "-u", id, "--", "env", "HOME="+home, "COMPOSER_HOME="+ch, "COMPOSER_NO_INTERACTION=1",
				"php"+phpVer, composer, "create-project", "--no-interaction", "--no-scripts", "--no-dev", "--prefer-dist",
				e.Source.Package, public, e.Source.Version)
			_ = run("", "rm", "-rf", "--", ch)
			return e2
		}); err != nil {
			return
		}
	}

	// uygulama ayarları
	adminUser, adminPass := "", ""
	switch e.Setup {
	case sites.SetupAutoconfig:
		adminUser = in.AdminUser
		if adminPass, err = randHex(10); err != nil {
			return
		}
		if adminUser == "" {
			adminUser = "admin"
		}
		if err = step("Nextcloud otomatik kurulum ayarı (autoconfig.php) yazıldı", func() error {
			p := public + "/config/autoconfig.php"
			if e2 := l.H.WriteFile(p, []byte(nextcloudAutoconfig(id, dbPass, home, adminUser, adminPass)), 0o640); e2 != nil {
				return e2
			}
			return run("", "chown", id+":"+id, p)
		}); err != nil {
			return
		}
	case sites.SetupArtisan:
		if err = step(".env yazıldı, uygulama anahtarı üretildi, veritabanı geçişleri çalıştı", func() error {
			p := public + "/.env"
			if e2 := l.H.WriteFile(p, []byte(laravelEnv(title, domain, id, dbPass)), 0o640); e2 != nil {
				return e2
			}
			if e2 := run("", "chown", id+":"+id, p); e2 != nil {
				return e2
			}
			art := func(args ...string) error {
				return run("", "runuser", append([]string{"-u", id, "--", "php" + phpVer, public + "/artisan"}, args...)...)
			}
			if e2 := art("key:generate", "--force"); e2 != nil {
				return e2
			}
			return art("migrate", "--force")
		}); err != nil {
			return
		}
	}

	lock(true)
	if err = step("web sunucusu için dosya izinleri ayarlandı", func() error {
		acls := [][]string{{"-m", "u:" + webUser + ":x", home}}
		if e.DocRoot == "" {
			acls = append(acls, []string{"-R", "-m", "u:" + webUser + ":rX", public}, []string{"-R", "-d", "-m", "u:" + webUser + ":rX", public})
		} else { // proje kökü (.env, kaynak) web sunucusuna kapalı; yalnızca belge kökü okunur
			acls = append(acls, []string{"-m", "u:" + webUser + ":x", public},
				[]string{"-R", "-m", "u:" + webUser + ":rX", docroot}, []string{"-R", "-d", "-m", "u:" + webUser + ":rX", docroot})
		}
		for _, d := range aclDeny(e.ID) {
			acls = append(acls, []string{"-R", "-x", "u:" + webUser, public + "/" + d}, []string{"-R", "-d", "-x", "u:" + webUser, public + "/" + d})
		}
		for _, a := range acls {
			if e2 := run("", "setfacl", a...); e2 != nil {
				return e2
			}
		}
		// ACL girdisini silmek reddetmez: web kullanıcısı "diğer" sınıfına düşer ve arşivden gelen 0755/0644 izinlerle
		// okuyabilirdi. "Diğer" izinleri kaldırılır; klasöre girilemediği için uygulamanın sonradan yazacağı 0644
		// dosyalar (örn. Matomo config.ini.php) da web sunucusuna kapalı kalır. PHP havuzu site kullanıcısıyla okur.
		for _, d := range aclDeny(e.ID) {
			if e2 := run("", "chmod", "-R", "o-rwx", "--", public+"/"+d); e2 != nil {
				return e2
			}
		}
		return nil
	}); err != nil {
		return
	}

	if err = step("Caddy yapılandırması yazıldı, SSL otomatik alınacak", func() error {
		conf := catalogCaddy(e.ID, domain, docroot, sock)
		if e2 := l.H.WriteFile(caddyPath, []byte(l.maybeWAF(ctx, l.maybeLog(ctx, conf, domain), domain)), 0o644); e2 != nil {
			return e2
		}
		undo = append(undo, func() { _ = l.H.Remove(caddyPath); _ = urun("", "systemctl", "reload", "caddy") })
		if e2 := run("", "caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"); e2 != nil {
			return e2
		}
		return run("", "systemctl", "reload", "caddy")
	}); err != nil {
		return
	}

	if e.ID == "nextcloud" {
		if err = step("arka plan işleri için cron kaydı eklendi (5 dakikada bir)", func() error {
			p := cronDir + "/bektos-" + id
			job := sites.CronJob{Schedule: "*/5 * * * *", Command: "php" + phpVer + " -f cron.php"}
			if e2 := l.H.WriteFile(p, []byte(cronFile(id, public, home+"/cron.log", []sites.CronJob{job})), 0o644); e2 != nil {
				return e2
			}
			undo = append(undo, func() { _ = l.H.Remove(p) })
			return nil
		}); err != nil {
			return
		}
	}

	if ctx.Err() != nil { // panel yanıtı alamayacak: site kaydı yazılmaz, sunucuda sahipsiz kurulum kalmasın
		err = errCatalogCanceled(ctx)
		return
	}
	if e2 := l.H.WriteFile(home+"/.bektos-app", appMarker(e), 0o644); e2 != nil {
		err = fmt.Errorf("kurulum işareti yazılamadı: %w", e2)
		return
	}

	res = sites.CatalogInstall{App: e.ID, Version: e.Version, SiteKind: "php", URL: "https://" + domain + "/", PHPVersion: phpVer}
	switch e.Setup {
	case sites.SetupAutoconfig:
		res.Credentials = map[string]string{"login_url": res.URL, "username": adminUser, "password": adminPass}
	case sites.SetupWeb:
		res.Credentials = map[string]string{"setup_url": res.URL, "db_host": "localhost", "db_name": id, "db_user": id, "db_password": dbPass}
	case sites.SetupArtisan:
		res.Credentials = map[string]string{"login_url": res.URL, "note": "Veritabanı bağlantısı .env dosyasında hazır; kodunuzu SFTP ile yükleyin."}
	}
	return res, steps, nil
}
