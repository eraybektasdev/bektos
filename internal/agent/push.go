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

// forceRemove deletes trees as site user id. A tree with a read-only folder (mode 0555, common in vendor code) cannot be
// emptied by rm -rf: entries of a folder need its write bit. The owner gives itself back rwX first (the chmod error is
// ignored: a missing path is normal), then removes; the rm must succeed. chmod -R never follows links met inside.
func (l *Linux) forceRemove(ctx context.Context, id string, paths ...string) error {
	_, _ = l.H.Run(ctx, "", "runuser", append([]string{"-u", id, "--", "chmod", "-R", "u+rwX", "--"}, paths...)...)
	_, err := l.H.Run(ctx, "", "runuser", append([]string{"-u", id, "--", "rm", "-rf", "--"}, paths...)...)
	return err
}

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
	defer l.lockSites(src, dst)()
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
	prefix := func(id, pub string) string {
		if out, e := l.readAsSite(ctx, id, pub+"/wp-config.php"); e == nil {
			if m := tablePrefixRe.FindStringSubmatch(out); m != nil {
				return m[1]
			}
		}
		return "wp_"
	}
	if doDB && prefix(sid, spub) != prefix(did, dpub) {
		return res, fmt.Errorf("tablo önekleri farklı (%s ≠ %s): veritabanı aktarılamaz", prefix(sid, spub), prefix(did, dpub))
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

	// A staging themes/plugins/mu-plugins that is itself a link would be packed as a link member, and extracting it with
	// --strip-components=1 drops that member: the live folder would be replaced by an EMPTY one (and the old one deleted).
	// Refuse before anything changes (no backup, no maintenance mode) and say how to fix it.
	if doCode {
		for _, d := range pushDirs {
			if e := run("", "runuser", "-u", sid, "--", "test", "-L", spub+"/wp-content/"+d); e == nil {
				return res, fmt.Errorf("staging sitesinde wp-content/%s sembolik bağlantı: aktarım bağlantıyı izlemez ve canlıdaki klasörü boşaltırdı, bu yüzden hiçbir şey değiştirilmedi. Bağlantıyı gerçek bir klasörle değiştirip yeniden deneyin", d)
			}
		}
	}

	// the live site is in maintenance mode from before its backup until the end (also after an automatic restore): writes
	// arriving in between would be erased by the restore
	release, _ := l.holdMaintenance(ctx, dst, add)
	defer release()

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
			// wp-content of both sites is controlled by the site users (they can make it, or anything below it, a link).
			// So nothing here runs as root: the copy is read as the staging user and written as the live user, and every
			// rm/setfacl/mv runs as the live user too. Whatever a link points at, the kernel only lets that user reach
			// their own files, so neither a victim site nor a system file can be reached through it.
			asSrc := func(args ...string) error { return run("", "runuser", append([]string{"-u", sid, "--"}, args...)...) }
			asDst := func(args ...string) error { return run("", "runuser", append([]string{"-u", did, "--"}, args...)...) }
			rmTree := func(paths ...string) error { return l.forceRemove(ctx, did, paths...) }
			for _, d := range pushDirs {
				from, to := spub+"/wp-content/"+d, dpub+"/wp-content/"+d
				if e := asSrc("test", "-d", from); e != nil {
					continue
				}
				if e := rmTree(to+".bektos-new", to+".bektos-old"); e != nil {
					failed = e
					return
				}
				if e := asDst("mkdir", "--", to+".bektos-new"); e != nil {
					failed = fmt.Errorf("%s kopyalanamadı: %w", d, e)
					return
				}
				if e := run("", "bash", "-c", `set -o pipefail; runuser -u "$1" -- tar -C "$2" -cf - -- "$3" | runuser -u "$4" -- tar -C "$5" -xpf - --strip-components=1`,
					"push-copy", sid, spub+"/wp-content", d, did, to+".bektos-new"); e != nil {
					failed = fmt.Errorf("%s kopyalanamadı: %w", d, e)
					return
				}
				for _, c := range [][]string{
					{"setfacl", "-R", "-b", to + ".bektos-new"},
					{"setfacl", "-R", "-m", "u:" + webUser + ":rX", to + ".bektos-new"},
					{"setfacl", "-R", "-d", "-m", "u:" + webUser + ":rX", to + ".bektos-new"},
				} {
					if e := asDst(c...); e != nil {
						failed = e
						return
					}
				}
				if e := asDst("test", "-d", to); e == nil { // may be absent (e.g. no mu-plugins yet)
					if e := asDst("mv", "--", to, to+".bektos-old"); e != nil {
						failed = e
						return
					}
				}
				if e := asDst("mv", "--", to+".bektos-new", to); e != nil {
					failed = e
					return
				}
				if e := rmTree(to + ".bektos-old"); e != nil { // the new code is live; a leftover only costs disk, the next push cleans it
					add("eski " + d + " klasörü tümüyle silinemedi (" + shortErr(e) + "); sonraki aktarımda temizlenir")
				}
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
			// the staging tenant controls table names, which mysqldump echoes into "--" comment lines: a newline there
			// would turn the rest into client commands / SQL. Never root's client or root's login (see loadDump).
			if e := l.restoreMainDB(ctx, did, dhome, stage+"/db.sql"); e != nil {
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
