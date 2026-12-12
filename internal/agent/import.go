package agent

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

const importDir = "/var/lib/bektos/incoming"

var (
	wpDefineRe = func(name string) *regexp.Regexp {
		return regexp.MustCompile(`define\(\s*['"]` + name + `['"]\s*,\s*['"]([^'"]*)['"]`)
	}
	prefixAnyRe = regexp.MustCompile(`\$table_prefix\s*=\s*['"]([A-Za-z0-9_]{1,40})['"]`)
)

// pickDocroot chooses the WordPress folder from the wp-config.php paths found in an archive: the
// shallowest one that is not part of a plugin or theme (cPanel: .../homedir/public_html).
func pickDocroot(configs []string) (string, error) {
	var c []string
	for _, p := range configs {
		if p != "" && !strings.Contains(p, "/wp-content/") {
			c = append(c, p)
		}
	}
	if len(c) == 0 {
		return "", fmt.Errorf("arşivde wp-config.php bulunamadı; yalnızca WordPress siteleri içe aktarılabilir")
	}
	sort.Slice(c, func(i, j int) bool {
		di, dj := strings.Count(c[i], "/"), strings.Count(c[j], "/")
		if di != dj {
			return di < dj
		}
		return c[i] < c[j]
	})
	return path.Dir(c[0]), nil
}

// pickSQL chooses the database dump: the one named after DB_NAME (cPanel: mysql/<db>.sql), else the only
// plausible .sql file. cPanel's account-wide mysql.sql (users and grants) is never imported.
func pickSQL(files []string, dbName string) (string, error) {
	var cands []string
	for _, f := range files {
		b := path.Base(f)
		if !strings.HasSuffix(b, ".sql") || b == "mysql.sql" || strings.Contains(b, "grants") {
			continue
		}
		if dbName != "" && b == dbName+".sql" {
			return f, nil
		}
		cands = append(cands, f)
	}
	switch len(cands) {
	case 0:
		return "", fmt.Errorf("arşivde veritabanı dökümü (.sql) bulunamadı")
	case 1:
		return cands[0], nil
	}
	var inMysql []string
	for _, f := range cands {
		if strings.Contains(f, "/mysql/") {
			inMysql = append(inMysql, f)
		}
	}
	if len(inMysql) == 1 {
		return inMysql[0], nil
	}
	return "", fmt.Errorf("arşivde birden çok .sql dosyası var (%d); doğru olanı bırakıp tekrar deneyin", len(cands))
}

// Import replaces the content of a freshly created WordPress site with an archive from another host:
// a cPanel full backup (cpmove-*.tar.gz) or any .tar/.tar.gz/.zip holding the WordPress folder and one .sql dump.
// The site keeps its own user, database and credentials; wp-config.php is regenerated, the old address is replaced.
func (l *Linux) Import(domain string, op sites.ImportOp) (res sites.Result, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return res, err
	}
	if !sites.ValidImportName(op.File) {
		return res, fmt.Errorf("geçersiz dosya adı (.tar.gz, .tgz, .tar veya .zip olmalı)")
	}
	defer l.lockSite(domain)()
	ctx := context.Background()
	id := ident(domain)
	home := sitesRoot + "/" + domain
	public := home + "/public"
	archive := importDir + "/" + op.File
	if k, e := l.siteKind(ctx, home); e != nil || k != "wordpress" {
		return res, fmt.Errorf("içe aktarma yalnızca WordPress siteleri için")
	}
	run := func(stdin, n string, a ...string) error { _, e := l.H.Run(ctx, stdin, n, a...); return e }
	out := func(n string, a ...string) string { o, _ := l.H.Run(ctx, "", n, a...); return o }
	add := func(m string) { res.Steps = append(res.Steps, m) }
	asUser := func(args ...string) (string, error) {
		return l.H.Run(ctx, "", "runuser", append([]string{"-u", id, "--", "wp", "--path=" + public, "--skip-plugins", "--skip-themes"}, args...)...)
	}
	if e := run("", "test", "-f", archive); e != nil {
		return res, fmt.Errorf("yüklenen dosya bulunamadı")
	}

	stage := strings.TrimSpace(out("mktemp", "-d", "/var/tmp/bektos-import.XXXXXX"))
	if stage == "" || !strings.HasPrefix(stage, "/var/tmp/bektos-import.") {
		return res, fmt.Errorf("geçici klasör oluşturulamadı")
	}
	_ = run("", "chmod", "0700", stage)
	defer func() { _, _ = l.H.Run(ctx, "", "rm", "-rf", "--", stage) }()

	if strings.HasSuffix(op.File, ".zip") {
		if e := run("", "test", "-x", "/usr/bin/unzip"); e != nil {
			if e := run("", "env", "DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_SUSPEND=1", "apt-get", "-o", "DPkg::Lock::Timeout=120", "install", "-y", "unzip"); e != nil {
				return res, fmt.Errorf("unzip kurulamadı: %s", shortErr(e))
			}
		}
		// root unpacks this archive: refuse one that writes below a link it created itself or climbs out with ".."
		if err = l.checkZipLinks(ctx, archive); err == nil {
			err = run("", "unzip", "-q", "-o", archive, "-d", stage)
		}
	} else {
		if strings.HasSuffix(op.File, ".zst") || strings.HasSuffix(op.File, ".tzst") {
			if e := run("", "test", "-x", "/usr/bin/zstd"); e != nil {
				if e := run("", "env", "DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_SUSPEND=1", "apt-get", "-o", "DPkg::Lock::Timeout=120", "install", "-y", "zstd"); e != nil {
					return res, fmt.Errorf("zstd kurulamadı: %s", shortErr(e))
				}
			}
		}
		if err = l.checkArchiveLinks(ctx, archive, false); err == nil {
			err = run("", "tar", "--no-same-owner", "--no-same-permissions", "-xf", archive, "-C", stage)
		}
	}
	if err != nil {
		return res, fmt.Errorf("arşiv açılamadı: %s", shortErr(err))
	}
	// Plesk backups keep the site content in nested .tgz files next to the XML manifest: open them one level deep
	if first := strings.TrimSpace(out("find", stage, "-name", "wp-config.php", "-type", "f")); first == "" {
		for _, n := range strings.Split(strings.TrimSpace(out("find", stage, "(", "-name", "*.tgz", "-o", "-name", "*.tar.gz", "-o", "-name", "*.tar", ")", "-type", "f")), "\n") {
			if n == "" || !strings.HasPrefix(n, stage+"/") {
				continue
			}
			dir := n + ".d"
			if run("", "mkdir", "-m", "0700", dir) == nil && l.checkArchiveLinks(ctx, n, false) == nil {
				_ = run("", "tar", "--no-same-owner", "--no-same-permissions", "-xf", n, "-C", dir)
			}
		}
		add("iç içe arşivler açıldı (Plesk)")
	}
	// only plain files and folders survive: links could point at server files, devices have no business here
	if odd := out("find", stage, "!", "-type", "f", "!", "-type", "d"); odd != "" {
		n := len(strings.Split(odd, "\n"))
		_ = run("", "find", stage, "!", "-type", "f", "!", "-type", "d", "-delete")
		add(fmt.Sprintf("%d bağlantı/özel dosya güvenlik için silindi", n))
	}
	add("arşiv açıldı")

	docroot, err := pickDocroot(strings.Split(strings.TrimSpace(out("find", stage, "-name", "wp-config.php", "-type", "f")), "\n"))
	if err != nil {
		return res, err
	}
	oldCfg := out("cat", "--", docroot+"/wp-config.php")
	dbName := ""
	if m := wpDefineRe("DB_NAME").FindStringSubmatch(oldCfg); m != nil {
		dbName = m[1]
	}
	prefix := "wp_"
	if m := prefixAnyRe.FindStringSubmatch(oldCfg); m != nil {
		prefix = m[1]
	}
	if gz := strings.Split(strings.TrimSpace(out("find", stage, "-name", "*.sql.gz", "-type", "f")), "\n"); len(gz) > 0 && gz[0] != "" {
		for _, f := range gz {
			if e := run("", "gunzip", "-f", "--", f); e != nil {
				return res, fmt.Errorf("sıkıştırılmış döküm açılamadı: %s", shortErr(e))
			}
		}
	}
	sqlFile, err := pickSQL(strings.Split(strings.TrimSpace(out("find", stage, "-name", "*.sql", "-type", "f")), "\n"), dbName)
	if err != nil {
		return res, err
	}
	add("WordPress klasörü ve veritabanı dökümü bulundu (" + path.Base(sqlFile) + ")")

	// the site's own database login, from the config this site was created with
	cfg := out("cat", "--", public+"/wp-config.php")
	pm := wpDefineRe("DB_PASSWORD").FindStringSubmatch(cfg)
	if pm == nil {
		return res, fmt.Errorf("sitenin veritabanı bilgisi okunamadı")
	}
	dbPass := pm[1]

	if e := run(fmt.Sprintf("DROP DATABASE `%[1]s`;\nCREATE DATABASE `%[1]s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_520_ci;\n", id), "mysql"); e != nil {
		return res, fmt.Errorf("veritabanı sıfırlanamadı: %s", shortErr(e))
	}
	// the dump comes from an uploaded archive: it runs as the site's own database user through a client that runs as
	// the site's OS user (never root), so neither its SQL nor mysql client commands in it reach beyond this site
	load := func(login sqlLogin) error { return l.loadDump(ctx, id, login, id, sqlFile, false) }
	if cnfValueOK(dbPass) {
		err = load(sqlLogin{user: id, pass: dbPass})
	} else {
		err = l.withTmpLogin(ctx, id, load)
	}
	if err != nil {
		return res, fmt.Errorf("veritabanı aktarılamadı: %s", shortErr(err))
	}
	add("veritabanı aktarıldı")

	// files
	old := home + "/.public.old"
	_ = run("", "rm", "-rf", "--", old)
	if e := run("", "mv", "--", public, old); e != nil {
		return res, e
	}
	if e := run("", "mv", "--", docroot, public); e != nil {
		_ = run("", "mv", "--", old, public)
		return res, e
	}
	_ = run("", "rm", "-rf", "--", old)
	_ = run("", "chown", "-R", "-h", id+":"+id, public)
	_ = run("", "chmod", "-R", "u+rwX,g+rX,go-w,o-rwx", public)
	for _, a := range [][]string{{"-R", "-b", public}, {"-R", "-m", "u:" + webUser + ":rX", public}, {"-R", "-d", "-m", "u:" + webUser + ":rX", public}} {
		if e := run("", "setfacl", a...); e != nil {
			return res, e
		}
	}
	for _, f := range []string{"object-cache.php", "advanced-cache.php"} { // cache drop-ins from the old host point at services that are not here
		_ = run("", "rm", "-f", "--", public+"/wp-content/"+f)
	}
	salts, e := l.H.Run(ctx, "", "curl", "-fsS", "https://api.wordpress.org/secret-key/1.1/salt/")
	if e != nil {
		return res, fmt.Errorf("güvenlik anahtarları alınamadı: %s", shortErr(e))
	}
	if e := l.writeOwned(ctx, home, public+"/wp-config.php", []byte(wpConfigPrefix(id, dbPass, salts, prefix)), 0o640, id); e != nil {
		return res, e
	}
	_ = run("", "setfacl", "-x", "u:"+webUser, public+"/wp-config.php")
	add("dosyalar yerleştirildi, wp-config.php yeni veritabanı bilgileriyle yazıldı")

	// addresses
	if su, e := asUser("option", "get", "siteurl"); e == nil {
		if u, e := url.Parse(strings.TrimSpace(su)); e == nil && u.Host != "" && u.Host != domain {
			base := u.Scheme + "://" + u.Host + strings.TrimRight(u.Path, "/")
			for _, p := range [][2]string{{base, "https://" + domain}, {"//" + u.Host, "//" + domain}, {"http://" + u.Host, "https://" + domain}} {
				if _, e := asUser("search-replace", p[0], p[1], "--all-tables-with-prefix", "--skip-columns=guid", "--quiet"); e != nil {
					return res, fmt.Errorf("adresler değiştirilemedi: %s", shortErr(e))
				}
			}
			add("adresler " + u.Host + " → " + domain + " olarak değiştirildi")
		}
	}
	_, _ = asUser("cache", "flush")
	_, _ = asUser("rewrite", "flush")
	add("içe aktarma tamam")
	return res, nil
}
