package agent

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

var wpOptNumRe = regexp.MustCompile(`^[01]$`)

// pushDirs are the code directories a push replaces. Uploads and WordPress core are left alone:
// media added on the live site since the clone must survive, and core updates have their own flow.
var pushDirs = []string{"themes", "plugins", "mu-plugins"}

// Push publishes a staging site onto its live site.
//
//	what = "code": replace wp-content/themes, plugins and mu-plugins with staging's
//	what = "db":   replace the live database tables with staging's (then fix the addresses)
//	what = "all":  both
//
// The live site's wp-config.php, uploads and search-engine visibility setting are never
// overwritten. A full backup of the live site comes first; if the live site fails to load
// afterwards it is restored automatically.
func (l *Linux) Push(src, dst, what string) (res sites.Result, err error) {
	src, err = sites.ValidateDomain(src)
	if err != nil {
		return res, err
	}
	dst, err = sites.ValidateDomain(dst)
	if err != nil {
		return res, err
	}
	if src == dst {
		return res, fmt.Errorf("kaynak ve hedef aynı site")
	}
	doCode, doDB := what == "code" || what == "all", what == "db" || what == "all"
	if !doCode && !doDB {
		return res, fmt.Errorf("geçersiz seçim (code, db veya all)")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	ctx := context.Background()
	sid, did := ident(src), ident(dst)
	shome, dhome := sitesRoot+"/"+src, sitesRoot+"/"+dst
	spub, dpub := shome+"/public", dhome+"/public"
	for _, h := range []string{shome, dhome} {
		if k, e := l.siteKind(ctx, h); e != nil || k != "wordpress" {
			return res, fmt.Errorf("her iki site de WordPress olmalı")
		}
	}
	for _, d := range []string{src, dst} {
		if err = l.guardSuspended(ctx, d); err != nil {
			return res, err
		}
	}
	prefix := func(pub string) string {
		if out, e := l.H.Run(ctx, "", "cat", "--", pub+"/wp-config.php"); e == nil {
			if m := tablePrefixRe.FindStringSubmatch(out); m != nil {
				return m[1]
			}
		}
		return "wp_"
	}
	if doDB && prefix(spub) != prefix(dpub) {
		return res, fmt.Errorf("tablo önekleri farklı (%s ≠ %s): veritabanı aktarılamaz", prefix(spub), prefix(dpub))
	}
	wp := func(skip bool, args ...string) (string, error) {
		a := []string{"-u", did, "--", "wp", "--path=" + dpub}
		if skip {
			a = append(a, "--skip-plugins", "--skip-themes")
		}
		return l.H.Run(ctx, "", "runuser", append(a, args...)...)
	}
	run := func(stdin, n string, args ...string) error { _, e := l.H.Run(ctx, stdin, n, args...); return e }
	add := func(m string) { res.Steps = append(res.Steps, m) }

	pre, err := l.backupLocked(ctx, dst, false)
	if err != nil {
		return res, fmt.Errorf("canlı sitenin yedeği alınamadı, hiçbir şey değiştirilmedi: %w", err)
	}
	add("canlı sitenin güvenlik yedeği alındı (" + pre.Name + ")")

	stage := backupRoot + "/.push-" + did
	var failed error
	defer func() { _, _ = l.H.Run(ctx, "", "rm", "-rf", "--", stage) }()

	func() {
		if doCode {
			for _, d := range pushDirs {
				from, to := spub+"/wp-content/"+d, dpub+"/wp-content/"+d
				if _, e := l.H.Run(ctx, "", "test", "-d", from); e != nil {
					continue
				}
				if e := run("", "rm", "-rf", "--", to+".bektos-new", to+".bektos-old"); e != nil {
					failed = e
					return
				}
				if e := run("", "cp", "-a", from, to+".bektos-new"); e != nil {
					failed = fmt.Errorf("%s kopyalanamadı: %w", d, e)
					return
				}
				for _, c := range [][]string{
					{"chown", "-R", did + ":" + did, to + ".bektos-new"},
					{"setfacl", "-R", "-b", to + ".bektos-new"},
					{"setfacl", "-R", "-m", "u:" + webUser + ":rX", to + ".bektos-new"},
					{"setfacl", "-R", "-d", "-m", "u:" + webUser + ":rX", to + ".bektos-new"},
				} {
					if e := run("", c[0], c[1:]...); e != nil {
						failed = e
						return
					}
				}
				if _, e := l.H.Run(ctx, "", "test", "-d", to); e == nil { // may be absent (e.g. no mu-plugins yet)
					if e := run("", "mv", "--", to, to+".bektos-old"); e != nil {
						failed = e
						return
					}
				}
				if e := run("", "mv", "--", to+".bektos-new", to); e != nil {
					failed = e
					return
				}
				_, _ = l.H.Run(ctx, "", "rm", "-rf", "--", to+".bektos-old")
				add("kod aktarıldı: wp-content/" + d)
			}
		}
		if doDB {
			vis, _ := wp(true, "option", "get", "blog_public") // live search-engine visibility must survive
			vis = lastLine(vis)
			if !wpOptNumRe.MatchString(vis) {
				vis = "1"
			}
			if e := run("", "install", "-d", "-m", "0700", "-o", "root", "-g", "root", backupRoot, stage); e != nil {
				failed = e
				return
			}
			if e := run("", "mysqldump", "--single-transaction", "--quick", "--result-file="+stage+"/db.sql", sid); e != nil {
				failed = fmt.Errorf("staging veritabanı dökümü alınamadı: %w", e)
				return
			}
			if e := run("SOURCE "+stage+"/db.sql;\n", "mysql", did); e != nil {
				failed = fmt.Errorf("veritabanı aktarılamadı: %w", e)
				return
			}
			add("veritabanı aktarıldı")
			for _, p := range [][2]string{{"https://" + src, "https://" + dst}, {"http://" + src, "https://" + dst}, {"//" + src, "//" + dst}} {
				if _, e := wp(true, "search-replace", p[0], p[1], "--all-tables-with-prefix", "--quiet"); e != nil {
					failed = fmt.Errorf("adresler değiştirilemedi: %w", e)
					return
				}
			}
			if _, e := wp(true, "option", "update", "blog_public", vis); e != nil {
				failed = e
				return
			}
			add("adresler " + src + " → " + dst + " yapıldı; arama motoru görünürlüğü canlıdaki gibi korundu")
		}
		// loads WordPress WITH all plugins and themes: a fatal error in the pushed code shows here
		if out, e := wp(false, "eval", "echo 'bektos-ok';"); e != nil || !strings.Contains(out, "bektos-ok") {
			failed = fmt.Errorf("aktarım sonrası canlı site yüklenemedi (%s)", shortErr(e))
			return
		}
		add("canlı site aktarım sonrası sorunsuz yükleniyor")
	}()

	if failed == nil {
		l.pruneBackups(ctx, backupRoot+"/"+dst)
		return res, nil
	}
	rb, e := l.restoreLocked(ctx, dst, pre.Name, false)
	if e != nil {
		return sites.Result{Steps: res.Steps}, fmt.Errorf("%v. Canlı site eski haline DÖNDÜRÜLEMEDİ (%v); yedek: %s", failed, e, pre.Name)
	}
	res.Steps = append(res.Steps, rb.Steps...)
	return sites.Result{Steps: res.Steps}, fmt.Errorf("%v. Canlı site aktarımdan önceki haline geri yüklendi", failed)
}
