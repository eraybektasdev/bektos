package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/bektos/bektos/internal/remote"
	"github.com/bektos/bektos/internal/sites"
)

const (
	sitesRoot = "/srv/sites"
	caddyDir  = "/etc/caddy/sites"
	webUser   = "caddy" // web server user; must be able to reach each site's php socket
)

// Linux provisions sites on Debian/Ubuntu using Caddy, PHP-FPM, MariaDB and wp-cli.
type Linux struct {
	H   Host
	mu  sync.Mutex   // shared resources (caddy reload, nftables, apt, docker...); site operations take sl first (sitelock.go)
	sl  siteLocks    // per-site locks: tenant-code (wp-cli) work holds only its own site's lock
	svc sync.RWMutex // services shared by all sites (MariaDB, PHP-FPM): restarts write, wp-cli work reads (sitelock.go)
	// scanMu: one malware scan at a time; the (read-only, long) scan does not hold mu (security.go).
	scanMu sync.Mutex
	scanj  scanJobs // background malware scans (scanjob.go)
	phpj   phpJobs  // background PHP install/remove (phpinstall.go)
	bkj    bkJobs   // background backup / restore / remote copy (backupjob.go)
	// linkMu: one served-tree link sweep at a time (linkaudit.go); linkNext: the site the next sweep starts with
	linkMu   sync.Mutex
	linkNext int
	// NewStore overrides the S3 client (tests).
	NewStore func(remote.Config) remote.ObjectStore
	// LookupHost: www adının DNS'te var olup olmadığını sorar (www.go); nil ise www bloğu hep yazılır (testler).
	LookupHost func(ctx context.Context, host string) ([]string, error)
}

// ident derives deterministic, shell-safe names (user, db, pool) from a domain.
func ident(domain string) string {
	h := sha256.Sum256([]byte(domain))
	return "w" + hex.EncodeToString(h[:])[:11] // 12 chars: valid unix user, db name and db user
}

// randSource is the random source of randHex and randPassword (tests replace it). It reads rand.Reader directly:
// since Go 1.24 rand.Read would crash the whole process on a failing source, whereas a failing rand.Reader.Read is an
// ordinary error here.
var randSource io.Reader = rand.Reader

// randHex returns n random bytes as hex. A failing system random source is an error, never a panic: the callers are
// agent handlers and background jobs that hold locks and have half-done work to undo.
func randHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(randSource, b); err != nil {
		return "", fmt.Errorf("rastgele değer üretilemedi: %w", err)
	}
	return hex.EncodeToString(b), nil
}

func (l *Linux) Provision(req sites.Request) (sites.Result, error) {
	if d, e := sites.ValidateDomain(req.Domain); e == nil && l.hostEntryExists(context.Background(), d) {
		return sites.Result{}, fmt.Errorf("%s zaten bir sitenin alt alan adı / park / ek alan adı olarak kullanılıyor; önce oradan kaldırın", d)
	}
	switch req.Kind {
	case "wordpress":
		return l.provisionWP(req)
	case "static":
		return l.provisionStatic(req)
	case "nextjs", "node":
		return l.provisionNode(req)
	}
	return sites.Result{}, fmt.Errorf("%s henüz desteklenmiyor", req.Kind)
}

func (l *Linux) provisionWP(req sites.Request) (res sites.Result, err error) {
	domain, err := sites.ValidateDomain(req.Domain) // re-validate: the agent never trusts its caller
	if err != nil {
		return res, err
	}
	if err := sites.ValidateEmail(req.AdminEmail); err != nil {
		return res, err
	}
	if err := sites.ValidateWPOptions(req); err != nil {
		return res, err
	}
	defer l.lockSite(domain)()

	ctx := context.Background()
	id := ident(domain)
	home := sitesRoot + "/" + domain
	public := home + "/public"
	sock := "/run/php/" + id + ".sock"
	dbPass, err := randHex(16)
	if err != nil {
		return res, err
	}
	adminPass, adminUser, generated := "", "admin", true
	if req.AdminPassword == "" {
		if adminPass, err = randHex(10); err != nil {
			return res, err
		}
	}
	if req.AdminPassword != "" {
		adminPass, generated = req.AdminPassword, false
	}
	if req.AdminUser != "" {
		adminUser = req.AdminUser
	}
	title, locale := req.Title, req.Locale
	if title == "" {
		title = domain
	}
	if locale == "" {
		locale = "tr_TR"
	}

	var undo []func()
	step := func(msg string, f func() error) error {
		if err := f(); err != nil {
			return fmt.Errorf("%s: %w", msg, err)
		}
		res.Steps = append(res.Steps, msg)
		return nil
	}
	defer func() {
		if err != nil { // roll back whatever succeeded, newest first
			for i := len(undo) - 1; i >= 0; i-- {
				undo[i]()
			}
			res = sites.Result{}
		}
	}()
	run := func(stdin, name string, args ...string) error {
		_, e := l.H.Run(ctx, stdin, name, args...)
		return e
	}
	asUser := func(stdin string, args ...string) error {
		return run(stdin, "runuser", append([]string{"-u", id, "--"}, args...)...)
	}

	phpVer, e := l.H.Run(ctx, "", "php", "-r", `echo PHP_MAJOR_VERSION.".".PHP_MINOR_VERSION;`)
	if e != nil || !validPHPVer(phpVer) {
		return res, fmt.Errorf("PHP bulunamadı veya sürüm okunamadı")
	}
	if req.PHPVersion != "" && req.PHPVersion != phpVer {
		if !validPHPVer(req.PHPVersion) {
			return res, fmt.Errorf("geçersiz PHP sürümü")
		}
		if err = l.checkPHPVersion(ctx, req.PHPVersion); err != nil {
			return res, err
		}
		phpVer = req.PHPVersion
	}
	poolPath := "/etc/php/" + phpVer + "/fpm/pool.d/" + id + ".conf"
	caddyPath := caddyDir + "/" + domain + ".caddy"

	if err = step("sistem kullanıcısı ve dizin oluşturuldu", func() error {
		if e := run("", "useradd", "--create-home", "--home-dir", home, "--shell", "/usr/sbin/nologin", id); e != nil {
			return e
		}
		undo = append(undo, func() { _ = run("", "userdel", "--remove", id) })
		for _, d := range []string{home, public, home + "/tmp"} {
			if e := run("", "install", "-d", "-o", id, "-g", id, "-m", "0750", d); e != nil {
				return e
			}
		}
		// ACLs (not group membership, which a running Caddy would not pick up) let the
		// web server traverse the home dir and read public files, and nothing else.
		for _, a := range [][]string{
			{"-m", "u:" + webUser + ":x", home},
			{"-R", "-m", "u:" + webUser + ":rX", public},
			{"-R", "-d", "-m", "u:" + webUser + ":rX", public},
		} {
			if e := run("", "setfacl", a...); e != nil {
				return e
			}
		}
		return nil
	}); err != nil {
		return
	}

	if err = step("PHP-FPM havuzu oluşturuldu", func() error {
		if e := l.H.WriteFile(poolPath, []byte(poolConf(id, home, sock)), 0o644); e != nil {
			return e
		}
		undo = append(undo, func() { _ = l.H.Remove(poolPath); l.reloadPHP(ctx, phpVer) })
		return l.reloadPHP(ctx, phpVer)
	}); err != nil {
		return
	}

	if err = step("veritabanı ve kullanıcı oluşturuldu", func() error {
		sql := fmt.Sprintf("CREATE DATABASE `%[1]s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_520_ci;\n"+
			"CREATE USER '%[1]s'@'localhost' IDENTIFIED BY '%[2]s';\n"+
			"GRANT ALL PRIVILEGES ON `%[1]s`.* TO '%[1]s'@'localhost';\nFLUSH PRIVILEGES;\n", id, dbPass)
		undo = append(undo, func() { _ = l.dropDB(ctx, id) })
		return run(sql, "mysql")
	}); err != nil {
		return
	}

	if err = step("WordPress indirildi", func() error {
		a := []string{"wp", "core", "download", "--path=" + public, "--locale=" + locale}
		if req.WPVersion != "" {
			a = append(a, "--version="+req.WPVersion)
		}
		return asUser("", a...)
	}); err != nil {
		return
	}

	if err = step("wp-config.php yazıldı", func() error {
		salts, e := l.H.Run(ctx, "", "curl", "-fsS", "https://api.wordpress.org/secret-key/1.1/salt/")
		if e != nil {
			return e
		}
		cfg := wpConfig(id, dbPass, salts)
		if e := l.writeOwned(ctx, home, public+"/wp-config.php", []byte(cfg), 0o640, id); e != nil {
			return e
		}
		// the inherited default ACL would let the web server read DB credentials; remove it
		return run("", "setfacl", "-x", "u:"+webUser, public+"/wp-config.php")
	}); err != nil {
		return
	}

	if err = step("Caddy yapılandırması yazıldı, SSL otomatik alınacak", func() error {
		if e := l.H.WriteFile(caddyPath, []byte(l.maybeWAF(ctx, l.maybeLog(ctx, caddyConf(domain, public, sock), domain), domain)), 0o644); e != nil {
			return e
		}
		undo = append(undo, func() { _ = l.H.Remove(caddyPath); _ = run("", "systemctl", "reload", "caddy") })
		if e := run("", "caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"); e != nil {
			return e
		}
		return run("", "systemctl", "reload", "caddy")
	}); err != nil {
		return
	}

	if err = step("WordPress kuruldu", func() error {
		// Admin password goes through stdin (--prompt), never argv, so it cannot show up in `ps`.
		return asUser(adminPass+"\n", "wp", "core", "install", "--path="+public,
			"--url=https://"+domain, "--title="+title, "--admin_user="+adminUser,
			"--admin_email="+req.AdminEmail, "--prompt=admin_password", "--skip-email")
	}); err != nil {
		return
	}

	l.recordSiteKind(ctx, domain, "wordpress")
	res.Credentials = map[string]string{
		"login_url": "https://" + domain + "/wp-admin/",
		"username":  adminUser,
		"password":  adminPass,
	}
	if !generated {
		res.Credentials["password"] = "(kurulumda sizin seçtiğiniz parola)"
	}
	res.Steps = append(res.Steps, "PHP "+phpVer)
	return res, nil
}

func (l *Linux) Deprovision(domain string) error {
	domain, err := sites.ValidateDomain(domain)
	if err != nil {
		return err
	}
	defer l.lockSite(domain)()
	return l.deprovisionLocked(context.Background(), domain)
}

// deprovisionLocked removes a site's on-server resources; the caller holds the agent lock and has validated domain.
func (l *Linux) deprovisionLocked(ctx context.Context, domain string) error {
	id := ident(domain)
	var first error
	keep := func(e error) {
		if e != nil && first == nil {
			first = e
		}
	}
	l.sftpPurgeSite(ctx, domain) // additional SFTP accounts share the site's uid: they go before the site user
	unit := unitName(id)
	_, _ = l.H.Run(ctx, "", "systemctl", "disable", "--now", unit)
	keep(l.H.Remove("/etc/systemd/system/" + unit))
	_, _ = l.H.Run(ctx, "", "systemctl", "daemon-reload")
	keep(l.H.Remove(caddyDir + "/" + domain + ".caddy"))
	l.forgetSiteKind(domain)
	l.removeRedirects(ctx, domain)
	l.removeHosts(ctx, domain)                                  // alt alan adı / park / ek alan adı vhost'ları
	_, _ = l.H.Run(ctx, "", "rm", "-rf", "--", pageDir(domain)) // özel hata sayfaları
	keep(l.H.Remove(cronDir + "/bektos-" + id))
	keep(l.H.Remove(cronState + "/" + domain + ".json"))
	l.cleanupSuspended(domain)
	_, _ = l.H.Run(ctx, "", "systemctl", "reload", "caddy")
	if ver := l.poolVersion(ctx, id); ver != "" { // the pool may have moved to another PHP version
		keep(l.H.Remove("/etc/php/" + ver + "/fpm/pool.d/" + id + ".conf"))
		_ = l.reloadPHP(ctx, ver)
	}
	keep(l.dropExtraDBs(ctx, id))
	keep(l.dropDB(ctx, id))
	_, _ = l.H.Run(ctx, "", "pkill", "-u", id)
	keep(ignoreMissingUser(l.userdel(ctx, id)))
	return first
}

// userdel removes the account and its home. pkill only sends the signal, so a process that is still shutting down
// (a Node app, a lingering SFTP session) makes userdel refuse; retry a few times, with SIGKILL after the first.
func (l *Linux) userdel(ctx context.Context, id string) (string, error) {
	var out string
	var err error
	for i := 0; i < 5; i++ {
		if out, err = l.H.Run(ctx, "", "userdel", "--remove", id); err == nil || !strings.Contains(err.Error(), "currently used by process") {
			return out, err
		}
		_, _ = l.H.Run(ctx, "", "pkill", "-KILL", "-u", id)
		_, _ = l.H.Run(ctx, "", "sleep", "1")
	}
	return out, err
}

func ignoreMissingUser(_ string, err error) error {
	if err != nil && strings.Contains(err.Error(), "does not exist") {
		return nil
	}
	return err
}

func (l *Linux) dropDB(ctx context.Context, id string) error {
	l.dropRemoteUsers(ctx, id)
	_, err := l.H.Run(ctx, fmt.Sprintf("DROP DATABASE IF EXISTS `%[1]s`;\nDROP USER IF EXISTS '%[1]s'@'localhost';\n", id), "mysql")
	return err
}

func (l *Linux) reloadPHP(ctx context.Context, ver string) error {
	_, err := l.H.Run(ctx, "", "systemctl", "reload", "php"+ver+"-fpm")
	return err
}

func validPHPVer(v string) bool {
	if len(v) < 3 || len(v) > 4 {
		return false
	}
	for _, c := range v {
		if (c < '0' || c > '9') && c != '.' {
			return false
		}
	}
	return true
}

// ---- config templates (inputs are validated/derived, never raw user text) ----

func poolConf(id, home, sock string) string {
	return fmt.Sprintf(`[%[1]s]
user = %[1]s
group = %[1]s
listen = %[3]s
listen.owner = %[4]s
listen.group = %[4]s
listen.mode = 0660
pm = ondemand
pm.max_children = 8
pm.process_idle_timeout = 20s
php_admin_value[open_basedir] = %[2]s:/tmp
php_admin_value[upload_tmp_dir] = %[2]s/tmp
php_admin_value[disable_functions] = exec,passthru,shell_exec,system,proc_open,popen
php_admin_flag[expose_php] = off
`, id, home, sock, webUser)
}

func caddyConf(domain, public, sock string) string {
	return fmt.Sprintf(`www.%[1]s {
	redir https://%[1]s{uri} permanent
}

%[1]s {
	root * %[2]s
	encode zstd gzip
	@blocked path /wp-config.php /xmlrpc.php *.sql *.log /.git/*
	respond @blocked 404
	php_fastcgi unix/%[3]s
	file_server
}
`, domain, public, sock)
}

func wpConfig(id, dbPass, salts string) string { return wpConfigPrefix(id, dbPass, salts, "wp_") }

func wpConfigPrefix(id, dbPass, salts, prefix string) string {
	return fmt.Sprintf(`<?php
define('DB_NAME', '%[1]s');
define('DB_USER', '%[1]s');
define('DB_PASSWORD', '%[2]s');
define('DB_HOST', 'localhost');
define('DB_CHARSET', 'utf8mb4');
define('DB_COLLATE', '');
%[3]s
$table_prefix = '%[4]s';
define('WP_DEBUG', false);
define('DISALLOW_FILE_EDIT', true);
define('FORCE_SSL_ADMIN', true);
if ( ! defined('ABSPATH') ) { define('ABSPATH', __DIR__ . '/'); }
require_once ABSPATH . 'wp-settings.php';
`, id, dbPass, salts, prefix)
}
