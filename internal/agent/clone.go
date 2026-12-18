package agent

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/bektos/bektos/internal/sites"
)

var tablePrefixRe = regexp.MustCompile(`\$table_prefix\s*=\s*'([A-Za-z0-9_]{1,40})'`)

// Clone creates a new WordPress site (dst) from an existing site (src, live state) or from one
// of its backups. The copy gets its own user, database, PHP pool and vhost; wp-config.php is
// REGENERATED with the new database credentials (the clone must never share the source's
// database password), and the old address is replaced everywhere in the database.
// staging=true additionally blocks search engines and puts the site behind a password.
func (l *Linux) Clone(src, dst, backup string, staging bool) (res sites.Result, err error) {
	defer l.lockSites(src, dst)()
	return l.cloneCore(src, dst, backup, staging, false)
}

// cloneCore is Clone without taking the agent lock (the caller holds it). external=true: backup is an archive that came
// from ANOTHER server (src is only the name it is stored under, no site of that name has to exist here); the address
// to replace is read from the restored database, and anything that is not a plain file or folder is dropped, because
// the archive is not trusted the way this server's own backups are.
func (l *Linux) cloneCore(src, dst, backup string, staging, external bool) (res sites.Result, err error) {
	src, err = sites.ValidateDomain(src)
	if err != nil {
		return res, err
	}
	dst, err = sites.ValidateDomain(dst)
	if err != nil {
		return res, err
	}
	if src == dst && !external {
		return res, fmt.Errorf("hedef alan adı kaynakla aynı olamaz")
	}
	if strings.HasPrefix(dst, src) && src != dst { // the replacement would otherwise rewrite its own output (a.com → a.com.tr → a.com.tr.tr)
		return res, fmt.Errorf("hedef alan adı kaynak alan adıyla başlamamalı")
	}
	if backup != "" && !ValidBackupName(backup) {
		return res, fmt.Errorf("geçersiz yedek adı")
	}
	if external && backup == "" {
		return res, fmt.Errorf("arşiv adı gerekli")
	}
	ctx := longCtx(context.Background()) // copying and loading a big site can take a long while
	if l.hostEntryExists(ctx, dst) {
		return res, fmt.Errorf("%s zaten bir sitenin alt alan adı / park / ek alan adı olarak kullanılıyor", dst)
	}

	sid, did := ident(src), ident(dst)
	shome, dhome := sitesRoot+"/"+src, sitesRoot+"/"+dst
	dpublic := dhome + "/public"
	if !external {
		if k, e := l.siteKind(ctx, shome); e != nil || k != "wordpress" {
			return res, fmt.Errorf("kaynak bir WordPress sitesi değil")
		}
		if l.isSuspended(ctx, src) { // kopyalama wp-cli (PHP) kullanır; askıdaki kaynak önce geri açılmalı
			return res, errSuspended
		}
	}
	if _, e := l.H.Run(ctx, "", "test", "-e", dhome); e == nil {
		return res, fmt.Errorf("hedef alan adı için sunucuda zaten bir klasör var")
	}
	if _, e := l.H.Run(ctx, "", "id", did); e == nil {
		return res, fmt.Errorf("hedef için sistem kullanıcısı zaten var")
	}
	phpVer, e := l.H.Run(ctx, "", "php", "-r", `echo PHP_MAJOR_VERSION.".".PHP_MINOR_VERSION;`)
	if e != nil || !validPHPVer(phpVer) {
		return res, fmt.Errorf("PHP bulunamadı veya sürüm okunamadı")
	}

	var undo []func()
	add := func(m string) { res.Steps = append(res.Steps, m) }
	step := func(msg string, f func() error) error {
		if e := f(); e != nil {
			return fmt.Errorf("%s: %w", msg, e)
		}
		add(msg)
		return nil
	}
	run := func(stdin, name string, args ...string) error { _, e := l.H.Run(ctx, stdin, name, args...); return e }
	asUser := func(args ...string) (string, error) {
		return l.H.Run(ctx, "", "runuser", append([]string{"-u", did, "--", "wp", "--path=" + dpublic, "--skip-plugins", "--skip-themes"}, args...)...)
	}
	stage := backupRoot + "/.clone-" + did
	defer func() {
		_, _ = l.H.Run(ctx, "", "rm", "-rf", "--", stage)
		if err != nil {
			for i := len(undo) - 1; i >= 0; i-- {
				undo[i]()
			}
			res = sites.Result{}
		}
	}()

	// 1) source material: a fresh dump + the files (live), or an unpacked backup
	if err = run("", "install", "-d", "-m", "0700", "-o", "root", "-g", "root", backupRoot, stage); err != nil {
		return
	}
	srcPublic := shome + "/public"
	if backup == "" {
		if err = step("kaynağın veritabanı dökümü alındı", func() error {
			return run("", "mysqldump", "--single-transaction", "--quick", "--result-file="+stage+"/db.sql", sid)
		}); err != nil {
			return
		}
	} else {
		arch := backupRoot + "/" + src + "/" + backup
		if err = step("yedek arşivi açıldı ("+backup+")", func() error {
			if e := l.ensureArchive(ctx, src, backup); e != nil {
				return e
			}
			list, e := l.tarNames(ctx, arch)
			if errors.Is(e, errListTooBig) {
				return e
			}
			if e != nil || !strings.Contains(list, "db.sql") || !strings.Contains(list, "public/wp-config.php") {
				return fmt.Errorf("yedek bir WordPress yedeği değil")
			}
			// ownership never comes from the archive (it may have been fetched from remote storage or uploaded);
			// devices/fifos have no business in a site and are refused before anything is copied
			if e := l.checkArchiveLinks(ctx, arch, true); e != nil {
				return e
			}
			if e := run("", "tar", "--acls", "--no-same-owner", "-xzf", arch, "-C", stage); e != nil {
				return e
			}
			return l.refuseSpecialFiles(ctx, stage)
		}); err != nil {
			return
		}
		srcPublic = stage + "/public"
	}
	phpPrefix := "wp_"
	var cfgOut string
	var cfgErr error
	if backup == "" { // live tree: tenant-controlled, read as the site user (a link must not make root read another site's file)
		cfgOut, cfgErr = l.readAsSite(ctx, sid, srcPublic+"/wp-config.php")
	} else {
		cfgOut, cfgErr = l.H.Run(ctx, "", "cat", "--", srcPublic+"/wp-config.php")
	}
	if out, e := cfgOut, cfgErr; e == nil {
		if m := tablePrefixRe.FindStringSubmatch(out); m != nil {
			phpPrefix = m[1]
		}
	}

	// 2) the new site's own user, pool, database
	if err = step("sistem kullanıcısı ve dizin oluşturuldu", func() error {
		if e := run("", "useradd", "--create-home", "--home-dir", dhome, "--shell", "/usr/sbin/nologin", did); e != nil {
			return e
		}
		undo = append(undo, func() { _ = run("", "userdel", "--remove", did) })
		for _, d := range []string{dhome, dpublic, dhome + "/tmp"} {
			if e := run("", "install", "-d", "-o", did, "-g", did, "-m", "0750", d); e != nil {
				return e
			}
		}
		return run("", "setfacl", "-m", "u:"+webUser+":x", dhome)
	}); err != nil {
		return
	}
	sock := "/run/php/" + did + ".sock"
	poolPath := poolFile(phpVer, did)
	if err = step("PHP-FPM havuzu oluşturuldu", func() error {
		if e := l.H.WriteFile(poolPath, []byte(poolConf(did, dhome, sock)), 0o644); e != nil {
			return e
		}
		undo = append(undo, func() { _ = l.H.Remove(poolPath); _ = l.reloadPHP(ctx, phpVer) })
		return l.reloadPHP(ctx, phpVer)
	}); err != nil {
		return
	}
	dbPass, err := randHex(16)
	if err != nil {
		return
	}
	if err = step("yeni veritabanı ve kullanıcı oluşturuldu", func() error {
		undo = append(undo, func() { _ = l.dropDB(ctx, did) })
		return run(fmt.Sprintf("CREATE DATABASE `%[1]s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_520_ci;\n"+
			"CREATE USER '%[1]s'@'localhost' IDENTIFIED BY '%[2]s';\n"+
			"GRANT ALL PRIVILEGES ON `%[1]s`.* TO '%[1]s'@'localhost';\nFLUSH PRIVILEGES;\n", did, dbPass), "mysql")
	}); err != nil {
		return
	}

	// 3) content
	if err = step("dosyalar kopyalandı", func() error {
		if backup == "" {
			// the live source tree is controlled by the source site user (public itself may be a link to another site):
			// read it as that user and write it as the new site's user, nothing here runs as root
			if e := run("", "bash", "-c", `set -o pipefail; runuser -u "$1" -- tar -C "$2" -cf - . | runuser -u "$3" -- tar -C "$4" -xpf -`,
				"clone-copy", sid, srcPublic, did, dpublic); e != nil {
				return e
			}
		} else if e := run("", "cp", "-a", srcPublic+"/.", dpublic+"/"); e != nil {
			return e
		}
		relabelTree(dpublic) // SELinux: yedekten kopyalanan dosyalar sahne klasörünün etiketini taşır
		if e := run("", "chown", "-R", "-h", did+":"+did, dpublic); e != nil {
			return e
		}
		// start from clean ACLs, then give the web server read access like a fresh site
		for _, a := range [][]string{{"-R", "-b", dpublic}, {"-R", "-m", "u:" + webUser + ":rX", dpublic}, {"-R", "-d", "-m", "u:" + webUser + ":rX", dpublic}} {
			if e := run("", "setfacl", a...); e != nil {
				return e
			}
		}
		return nil
	}); err != nil {
		return
	}
	if external { // an archive from elsewhere: links could point at server files, devices have no business in a web root
		if odd, _ := l.H.Run(ctx, "", "find", dpublic, "!", "-type", "f", "!", "-type", "d"); strings.TrimSpace(odd) != "" {
			n := len(strings.Split(strings.TrimSpace(odd), "\n"))
			if err = run("", "find", dpublic, "!", "-type", "f", "!", "-type", "d", "-delete"); err != nil {
				return
			}
			add(fmt.Sprintf("%d bağlantı/özel dosya güvenlik için silindi", n))
		}
	}
	if err = step("wp-config.php yeni veritabanı bilgileriyle yazıldı", func() error {
		salts, e := l.H.Run(ctx, "", "curl", "-fsS", "https://api.wordpress.org/secret-key/1.1/salt/")
		if e != nil {
			return e
		}
		// dpublic holds the copied (tenant-controlled) tree: no link may redirect the root write or chown
		if e := l.writeOwned(ctx, dhome, dpublic+"/wp-config.php", []byte(wpConfigPrefix(did, dbPass, salts, phpPrefix)), 0o640, did); e != nil {
			return e
		}
		return l.dropWebACL(ctx, did, dpublic+"/wp-config.php")
	}); err != nil {
		return
	}
	if err = step("veritabanı aktarıldı", func() error {
		// the archive may come from another server: never root's client or root's MariaDB login (see loadDump)
		return l.loadDump(ctx, did, sqlLogin{user: did, pass: dbPass}, did, stage+"/db.sql", false)
	}); err != nil {
		return
	}
	oldHost := src
	if external { // the archive's own address is in its database, not in its name
		if su, e := asUser("option", "get", "siteurl"); e == nil {
			if u, e := url.Parse(strings.TrimSpace(su)); e == nil && u.Host != "" {
				oldHost = strings.ToLower(u.Hostname())
			}
		}
		if oldHost != dst && strings.HasPrefix(dst, oldHost) {
			err = fmt.Errorf("hedef alan adı arşivdeki adresle (%s) başlamamalı: adres değiştirme kendi çıktısını yeniden yazar", oldHost)
			return
		}
	}
	if oldHost != dst {
		if err = step("adresler "+oldHost+" → "+dst+" olarak değiştirildi", func() error {
			for _, p := range [][2]string{{"https://" + oldHost, "https://" + dst}, {"http://" + oldHost, "https://" + dst}, {"//" + oldHost, "//" + dst}} {
				if _, e := asUser("search-replace", p[0], p[1], "--all-tables-with-prefix", "--quiet"); e != nil {
					return e
				}
			}
			return nil
		}); err != nil {
			return
		}
	}

	// 4) web server
	var creds map[string]string
	caddyPath := caddyDir + "/" + dst + ".caddy"
	if err = step("Caddy yapılandırması yazıldı, SSL otomatik alınacak", func() error {
		conf := caddyConf(dst, dpublic, sock)
		if staging {
			pw, e := randHex(8)
			if e != nil {
				return e
			}
			h, e := bcrypt.GenerateFromPassword([]byte(pw), 12)
			if e != nil {
				return e
			}
			conf = stagingCaddyConf(dst, dpublic, sock, string(h))
			creds = map[string]string{"staging_user": "staging", "staging_password": pw}
		}
		if e := l.H.WriteFile(caddyPath, []byte(l.maybeWAF(ctx, l.maybeLog(ctx, conf, dst), dst)), 0o644); e != nil {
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
	if staging {
		if err = step("arama motorlarına kapatıldı, siteye parola kondu", func() error {
			_, e := asUser("option", "update", "blog_public", "0")
			return e
		}); err != nil {
			return
		}
	}
	if creds == nil {
		creds = map[string]string{}
	}
	l.recordSiteKind(ctx, dst, "wordpress")
	creds["login_url"] = "https://" + dst + "/wp-admin/"
	creds["note"] = "Yönetici hesapları kaynak siteyle aynıdır (aynı kullanıcı adı ve parola)."
	res.Credentials = creds
	return res, nil
}

func stagingCaddyConf(domain, public, sock, hash string) string {
	return fmt.Sprintf(`www.%[1]s {
	redir https://%[1]s{uri} permanent
}

%[1]s {
	root * %[2]s
	encode zstd gzip
	header X-Robots-Tag "noindex, nofollow"
	basicauth {
		staging %[4]s
	}
	@blocked path /wp-config.php /xmlrpc.php *.sql *.log /.git/*
	respond @blocked 404
	php_fastcgi unix/%[3]s
	file_server
}
`, domain, public, sock, hash)
}
