package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

// Site taşıma. İki iş:
//
//	rename  Birincil alan adını değiştirir. Kullanıcı, veritabanı, PHP havuzu ve klasör adı alan adından türetildiği için
//	        yerinde yeniden adlandırma yerine ŞÖYLE yapılır: eski sitenin tam yedeği alınır (güvenlik yedeği), yeni ad için
//	        sıfırdan bir site o yedekten kurulur (klonlama ile aynı kod), eski sitenin vhost / PHP ayarları / wp-config sabitleri /
//	        zamanlı görevleri / özel hata sayfaları yeni ada taşınır, yeni site doğrulanır ve ANCAK ONDAN SONRA eski site silinir.
//	        Aradaki herhangi bir adım başarısız olursa yeni site silinir ve eski site hiç dokunulmamış kalır.
//	inspect Başka bir sunucudan gelen arşivin (uzak depolamadan indirilir) ne içerdiğine bakar; hiçbir şey kurmaz.
//	import  O arşivden bu sunucuda yeni bir site kurar (WordPress ya da statik); başarısızsa yarım kalan site geri alınır.
//
// Her işlem tek ajan kilidi altında çalışır; Node/Next.js siteleri henüz desteklenmez.

const moveStage = backupRoot + "/.move-"

func (l *Linux) Move(domain string, op sites.MoveOp) (res sites.MoveResult, err error) {
	if op.Op == "import" || op.Op == "inspect" {
		domain = ""
	} else if domain, err = sites.ValidateDomain(domain); err != nil {
		return res, err
	}
	op, err = sites.NormMoveOp(domain, op)
	if err != nil {
		return res, err
	}
	var locked []string // the site(s) this operation uses: preflight reads one, rename touches both names, import the new one, inspect none
	switch op.Op {
	case "preflight":
		locked = []string{domain}
	case "rename":
		locked = []string{domain, op.To}
	case "import":
		locked = []string{op.To}
	}
	defer l.lockSites(locked...)()
	ctx := longCtx(context.Background())
	switch op.Op {
	case "preflight":
		return l.movePreflight(ctx, domain, op.To)
	case "rename":
		return l.moveRename(ctx, domain, op)
	case "inspect":
		return l.moveInspect(ctx, op)
	default: // import
		return l.moveImport(ctx, op)
	}
}

// parseKB reads the first number of `du -sk` / `stat` style output.
func parseKB(out string) int64 {
	f := strings.Fields(out)
	if len(f) == 0 {
		return 0
	}
	n, _ := strconv.ParseInt(f[0], 10, 64)
	return n
}

// freeKB: free space (KB) of the file system that holds the sites; 0 when it cannot be read.
func (l *Linux) freeKB(ctx context.Context) int64 {
	out, err := l.H.Run(ctx, "", "df", "-Pk", sitesRoot)
	if err != nil {
		return 0
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 {
		return 0
	}
	f := strings.Fields(lines[len(lines)-1])
	if len(f) < 4 {
		return 0
	}
	n, _ := strconv.ParseInt(f[3], 10, 64)
	return n
}

// needKB: what a rename needs besides the site itself: the safety archive, the unpacked copy and the new site.
func needKB(sizeKB int64) int64 { return sizeKB*3 + 100*1024 }

// targetBlockers: reasons the new address cannot be used on this server.
func (l *Linux) targetBlockers(ctx context.Context, old, to, kind string) (out []string) {
	if n, taken := l.hostTaken(ctx, to, "www."+to); taken {
		out = append(out, n+" bu sunucuda zaten kullanılıyor (başka bir site, yönlendirme ya da ek adres)")
	}
	if _, e := l.H.Run(ctx, "", "test", "-e", caddyDir+"/"+to+".caddy"); e == nil {
		out = append(out, to+" için sunucuda zaten bir Caddy yapılandırması var")
	}
	if _, e := l.H.Run(ctx, "", "test", "-e", sitesRoot+"/"+to); e == nil {
		out = append(out, to+" için sunucuda zaten bir klasör var")
	}
	if _, e := l.H.Run(ctx, "", "id", ident(to)); e == nil {
		out = append(out, to+" için sistem kullanıcısı zaten var")
	}
	if kind == "wordpress" && old != "" && strings.HasPrefix(to, old) {
		out = append(out, "yeni alan adı eskisiyle başlamamalı ("+old+"): adres değiştirme kendi çıktısını yeniden yazar")
	}
	return out
}

func (l *Linux) movePreflight(ctx context.Context, old, to string) (res sites.MoveResult, err error) {
	home := sitesRoot + "/" + old
	kind, e := l.siteKind(ctx, home)
	if e != nil {
		return res, fmt.Errorf("site bulunamadı ya da türü tanınamadı")
	}
	res = sites.MoveResult{Kind: kind, Blockers: []string{}, Warnings: []string{}, Carried: []string{}}
	block := func(m string) { res.Blockers = append(res.Blockers, m) }
	warn := func(m string) { res.Warnings = append(res.Warnings, m) }
	carry := func(m string) { res.Carried = append(res.Carried, m) }
	id := ident(old)

	if kind == "app" {
		block("Node/Next.js siteleri henüz yeni alan adına taşınamaz (yeni adla yeni site oluşturup yeniden yayınlayın)")
	}
	if l.isSuspended(ctx, old) {
		block("site askıda; önce geri açın")
	}
	if hs := l.hostsOf(ctx, old); len(hs) > 0 {
		names := make([]string, 0, len(hs))
		for _, h := range hs {
			names = append(names, h.Host)
		}
		block("sitenin ek adresleri var (" + strings.Join(names, ", ") + "): önce kaldırın ya da başka bir sitede kullanın")
	}
	if kind == "wordpress" {
		if extra, e := l.listExtraDBs(ctx, id); e == nil && len(extra) > 0 {
			block(fmt.Sprintf("%d ek veritabanı var: yeni ada taşınmaz, önce silin", len(extra)))
		}
		if rem, e := l.remoteAccounts(ctx, id); e == nil && len(rem) > 0 {
			block("veritabanı uzaktan erişim hesapları var: önce kaldırın")
		}
	}
	if _, e := l.H.Run(ctx, "", "test", "-f", sftpState+"/"+old); e == nil {
		block("SFTP erişimi açık: önce kapatın (yeni adda yeniden açabilirsiniz)")
	}
	if n := len(l.sftpxLoad(ctx, old)); n > 0 {
		block(fmt.Sprintf("%d ek SFTP hesabı var: önce silin (yeni adda yeniden oluşturabilirsiniz)", n))
	}
	if to != "" {
		for _, m := range l.targetBlockers(ctx, old, to, kind) {
			block(m)
		}
	}
	if out, e := l.H.Run(ctx, "", "du", "-sk", home); e == nil {
		res.SizeKB = parseKB(out)
	}
	res.FreeKB = l.freeKB(ctx)
	if res.SizeKB > 0 && res.FreeKB > 0 && res.FreeKB < needKB(res.SizeKB) {
		block(fmt.Sprintf("diskte yeterli boş yer yok: taşıma geçici olarak site boyutunun yaklaşık 3 katı alan ister (%d MB gerekli, %d MB boş)", needKB(res.SizeKB)/1024, res.FreeKB/1024))
	}

	carry("Caddy kuralları: yönlendirmeler, özel hata sayfaları, bakım modu, IP engeli, dizin koruması")
	carry("yönlendirilen eski adresler (varsa) yeni ada bağlanır")
	if kind == "wordpress" {
		carry("PHP sürümü ve ayarları, işçi sayısı, veritabanı bağlantı sınırı")
		carry("wp-config.php özel sabitleri (veritabanı bilgileri yeni kullanıcıyla değişir)")
		carry("veritabanındaki adresler yeni alan adına çevrilir (serialize güvenli)")
	}
	if kind != "static" {
		if st, e := l.H.Run(ctx, "", "cat", "--", cronState+"/"+old+".json"); e == nil && strings.TrimSpace(st) != "" {
			var jobs []sites.CronJob
			if json.Unmarshal([]byte(st), &jobs) == nil && len(jobs) > 0 {
				carry(fmt.Sprintf("%d zamanlı görev", len(jobs)))
			}
		}
	}
	if kind == "wordpress" {
		warn("Taşıma süresince eski site bakım modunda (ziyaretçiler 503 görür); WordPress 10 dakikadan eski bakım dosyasını yok sayar, uzun taşımalarda bu süreden sonra gelen yazmalar yeni siteye geçmez")
	} else {
		warn("Bu site türünde bakım modu yok: yedek alındıktan sonra eski sitede yapılan dosya değişiklikleri yeni siteye geçmez ve eski siteyle birlikte silinir")
	}
	warn("Yedek geçmişi eski adın altında kalır; yeni adda yedekler sıfırdan başlar (işlemin güvenlik yedeği eski ad altında saklanır)")
	warn("Yeni alan adının A kaydını bu sunucuya yönlendirin; SSL sertifikası ilk istekte otomatik alınır")
	return res, nil
}

// carryWPConfig puts the new site's database login into the OLD wp-config.php, so every custom constant (memory limit,
// multisite, cache settings, salts) survives the rename. ok=false when the old file does not have the usual defines.
func carryWPConfig(oldCfg, oldDomain, newDomain, user, pass string) (string, bool) {
	cfg := oldCfg
	for _, kv := range [][2]string{{"DB_NAME", user}, {"DB_USER", user}, {"DB_PASSWORD", pass}} {
		re := wpDefineRe(kv[0])
		loc := re.FindStringSubmatchIndex(cfg)
		if loc == nil || kv[1] == "" {
			return "", false
		}
		cfg = cfg[:loc[2]] + kv[1] + cfg[loc[3]:] // group 1 is the value
	}
	return sites.ReplaceDomain(cfg, oldDomain, newDomain), true
}

// moveConf turns a site's Caddy file into the one of the renamed site: the address, the folder, the PHP socket.
func moveConf(conf, old, nw, oldID, newID string) string {
	return strings.ReplaceAll(sites.ReplaceDomain(conf, old, nw), oldID, newID)
}

func (l *Linux) moveRename(ctx context.Context, old string, op sites.MoveOp) (res sites.MoveResult, err error) {
	nw := op.To
	pre, err := l.movePreflight(ctx, old, nw)
	if err != nil {
		return res, err
	}
	if len(pre.Blockers) > 0 {
		pre.Warnings = nil
		return pre, fmt.Errorf("taşıma yapılamaz: %s", strings.Join(pre.Blockers, "; "))
	}
	kind := pre.Kind
	oldID, newID := ident(old), ident(nw)
	oldHome, newHome := sitesRoot+"/"+old, sitesRoot+"/"+nw
	add := func(m string) { res.Steps = append(res.Steps, m) }
	warn := func(m string) { res.Warnings = append(res.Warnings, m) }
	run := func(stdin, name string, args ...string) error { _, e := l.H.Run(ctx, stdin, name, args...); return e }
	cat := func(p string) (string, error) { return l.H.Run(ctx, "", "cat", "--", p) }

	// The old site stops taking writes (WordPress maintenance mode) from before its backup until it is removed: whatever
	// is written after the backup would not be in the new site and would be deleted with the old one. A failure brings
	// the old site back live (the deferred release); static and app sites have no such mode (see the preflight warning).
	releaseOld, heldOld := func() {}, false
	if kind == "wordpress" {
		releaseOld, heldOld = l.holdMaintenance(ctx, old, add)
		defer releaseOld()
	}

	// 1) a safety archive of the old site: it stays on this server whatever happens next
	bk, e := l.backupLocked(ctx, old, false)
	if e != nil {
		return res, fmt.Errorf("güvenlik yedeği alınamadı, hiçbir şey değiştirilmedi: %w", e)
	}
	res.Backup = bk.Name
	add("eski sitenin güvenlik yedeği alındı (" + bk.Name + ")")

	// 2) the new site, built from that archive
	var cres sites.Result
	if kind == "wordpress" {
		cres, e = l.cloneCore(old, nw, bk.Name, false, false)
	} else {
		cres, e = l.staticFromArchive(ctx, old, bk.Name, nw, false)
	}
	if e != nil {
		return res, fmt.Errorf("yeni site kurulamadı, eski site olduğu gibi duruyor: %w", e)
	}
	res.Steps = append(res.Steps, cres.Steps...)
	res.Credentials = cres.Credentials
	res.Kind = kind

	// from here on a failure takes the new site out again; the old one has not been touched
	fail := func(e error) (sites.MoveResult, error) {
		if de := l.deprovisionLocked(ctx, nw); de != nil {
			add("yeni site tamamen silinemedi: " + shortErr(de))
		} else {
			add("yeni site geri alındı (silindi)")
		}
		return res, fmt.Errorf("%w; eski site olduğu gibi duruyor", e)
	}

	// 3) the old site's web server rules, under the new name
	newConfPath := caddyDir + "/" + nw + ".caddy"
	if oldConf, e := cat(caddyDir + "/" + old + ".caddy"); e == nil && strings.TrimSpace(oldConf) != "" {
		fresh, _ := cat(newConfPath)
		conf := moveConf(oldConf, old, nw, oldID, newID) + "\n"
		if e := l.H.WriteFile(newConfPath, []byte(conf), 0o644); e != nil {
			return fail(e)
		}
		if e := l.caddyReload(ctx); e != nil {
			_ = l.H.WriteFile(newConfPath, []byte(fresh+"\n"), 0o644)
			_ = l.caddyReload(ctx)
			return fail(e)
		}
		add("Caddy kuralları (yönlendirme, IP engeli, dizin koruması, hata sayfaları, bakım modu) yeni adrese taşındı")
	} else {
		warn("eski sitenin Caddy yapılandırması okunamadı; yeni site varsayılan yapılandırmayla yayında")
	}

	if kind == "wordpress" {
		// PHP pool: version and settings of the old site
		oldVer, newVer := l.poolVersion(ctx, oldID), l.poolVersion(ctx, newID)
		if oldVer != "" && newVer != "" {
			if conf, e := cat(poolFile(oldVer, oldID)); e == nil && strings.TrimSpace(conf) != "" {
				nc := sites.ReplaceDomain(strings.ReplaceAll(conf, oldID, newID), old, nw)
				fresh, _ := cat(poolFile(newVer, newID))
				if e := l.H.WriteFile(poolFile(oldVer, newID), []byte(nc), 0o644); e != nil {
					return fail(e)
				}
				if oldVer != newVer {
					_ = l.H.Remove(poolFile(newVer, newID))
				}
				restore := func() {
					if oldVer != newVer {
						_ = l.H.Remove(poolFile(oldVer, newID))
						_ = l.H.WriteFile(poolFile(newVer, newID), []byte(fresh+"\n"), 0o644)
						_ = l.reloadPHP(ctx, newVer)
					} else {
						_ = l.H.WriteFile(poolFile(newVer, newID), []byte(fresh+"\n"), 0o644)
					}
					_ = l.reloadPHP(ctx, oldVer)
				}
				if e := run("", fpmCmd(oldVer), "-t"); e != nil {
					restore()
					return fail(fmt.Errorf("PHP yapılandırması geçersiz: %s", shortErr(e)))
				}
				if e := l.reloadPHP(ctx, oldVer); e != nil {
					restore()
					return fail(fmt.Errorf("PHP yeniden yüklenemedi: %s", shortErr(e)))
				}
				if oldVer != newVer {
					_ = l.reloadPHP(ctx, newVer)
				}
				add("PHP havuzu ayarları taşındı (PHP " + oldVer + ")")
			}
		}
		// wp-config.php: custom constants survive, the database login is the new site's
		// both trees are tenant-controlled: read as the owning site user, never as root (links)
		oldCfg, e1 := l.readAsSite(ctx, oldID, oldHome+"/public/wp-config.php")
		newCfg, e2 := l.readAsSite(ctx, newID, newHome+"/public/wp-config.php")
		if e1 == nil && e2 == nil {
			pm := wpDefineRe("DB_PASSWORD").FindStringSubmatch(newCfg)
			if pm == nil {
				return fail(fmt.Errorf("yeni sitenin veritabanı bilgisi okunamadı"))
			}
			if merged, ok := carryWPConfig(oldCfg, old, nw, newID, pm[1]); ok {
				p := newHome + "/public/wp-config.php"
				if e := l.writeOwned(ctx, newHome, p, []byte(merged), 0o640, newID); e != nil {
					return fail(e)
				}
				_ = l.dropWebACL(ctx, newID, p)
				add("wp-config.php özel sabitleri taşındı")
			} else {
				warn("eski wp-config.php beklenen biçimde değildi: özel sabitleri (bellek sınırı vb.) taşınmadı, panelin standart yapılandırması kullanıldı")
			}
		}
		if out, e := l.H.Run(ctx, fmt.Sprintf("SELECT max_user_connections FROM mysql.user WHERE User='%s' AND Host='localhost';\n", oldID), "mysql", "-N"); e == nil {
			if n, _ := strconv.Atoi(strings.TrimSpace(out)); n > 0 {
				if e := run(fmt.Sprintf("ALTER USER '%s'@'localhost' WITH MAX_USER_CONNECTIONS %d;\n", newID, n), "mysql"); e == nil {
					add(fmt.Sprintf("veritabanı bağlantı sınırı taşındı (%d)", n))
				} else {
					warn("veritabanı bağlantı sınırı taşınamadı")
				}
			}
		}
	}

	// scheduled jobs (they run as the site user and cd into the site folder, so the file is regenerated)
	if kind != "static" {
		if st, e := cat(cronState + "/" + old + ".json"); e == nil {
			var jobs []sites.CronJob
			if json.Unmarshal([]byte(sites.ReplaceDomain(st, old, nw)), &jobs) == nil && len(jobs) > 0 {
				b, _ := json.Marshal(jobs)
				dir := newHome
				if kind == "wordpress" {
					dir = newHome + "/public"
				}
				if e := l.H.WriteFile(cronState+"/"+nw+".json", b, 0o600); e != nil {
					return fail(e)
				}
				if e := l.cronInstall(ctx, newID, newHome, dir, jobs); e != nil {
					l.cronUninstall(ctx, newID)
					_ = l.H.Remove(cronState + "/" + nw + ".json")
					return fail(e)
				}
				add(fmt.Sprintf("%d zamanlı görev taşındı", len(jobs)))
			}
		}
	}
	// custom error pages (the vhost already points at the new folder)
	if run("", "test", "-d", pageDir(old)) == nil {
		if e := run("", "cp", "-a", pageDir(old), pageDir(nw)); e != nil {
			return fail(fmt.Errorf("özel hata sayfaları kopyalanamadı: %s", shortErr(e)))
		}
		add("özel hata sayfaları taşındı")
	}

	// 4) the new site has to work before the old one goes
	if kind == "wordpress" {
		if e := run("", "runuser", "-u", newID, "--", "wp", "--path="+newHome+"/public", "--skip-plugins", "--skip-themes", "core", "is-installed"); e != nil {
			return fail(fmt.Errorf("yeni site doğrulanamadı (WordPress okunamadı): %s", shortErr(e)))
		}
	} else if e := run("", "test", "-d", newHome+"/public"); e != nil {
		return fail(fmt.Errorf("yeni sitenin dosyaları bulunamadı"))
	}
	add("yeni site doğrulandı")
	if heldOld { // the archive was taken in maintenance mode: the copy must not stay in it
		if e := run("", "runuser", "-u", newID, "--", "wp", "--path="+newHome+"/public", "--skip-plugins", "--skip-themes", "maintenance-mode", "deactivate"); e != nil {
			// wp-cli failed (or the copy was not in maintenance after all): remove the file itself, as the site user
			if e2 := run("", "runuser", "-u", newID, "--", "rm", "-f", "--", newHome+"/public/.maintenance"); e2 != nil {
				warn("yeni sitede bakım modu kapatılamadı (wp maintenance-mode deactivate): " + shortErr(e))
			}
		}
	}

	// 5) the old address's redirect aliases follow the site
	for _, a := range l.redirAliasesOf(ctx, old) {
		if e := l.H.WriteFile(caddyDir+"/_redir-"+a+".caddy", []byte(redirVhost(a, nw)), 0o644); e != nil {
			warn("yönlendirme taşınamadı: " + a)
			continue
		}
		add("yönlendirme " + a + " → " + nw + " olarak güncellendi")
	}

	// 6) the old site goes
	if e := l.deprovisionLocked(ctx, old); e != nil {
		releaseOld() // still there: not left in maintenance mode
		warn("eski site tamamen silinemedi (yeni site çalışıyor): " + shortErr(e))
	} else {
		add("eski site (" + old + ") kaldırıldı")
	}
	if op.RedirectOld {
		conf := redirMarker + nw + "\n" + old + ", www." + old + " {\n\tredir https://" + nw + "{uri} permanent\n}\n"
		p := caddyDir + "/_redir-" + old + ".caddy"
		if e := l.H.WriteFile(p, []byte(conf), 0o644); e != nil {
			warn("eski adresten yönlendirme yazılamadı: " + shortErr(e))
		} else if e := l.caddyReload(ctx); e != nil {
			_ = l.H.Remove(p)
			_ = l.caddyReload(ctx)
			warn("eski adresten yönlendirme kurulamadı: " + shortErr(e))
		} else {
			add(old + " → " + nw + " kalıcı yönlendirmesi kuruldu")
		}
	}
	warn("Yeni alan adının A kaydını bu sunucuya yönlendirin (Cloudflare bağlıysa panel yapabilir)")
	return res, nil
}

// redirAliasesOf lists the redirect aliases (domains.add) that point at a site.
func (l *Linux) redirAliasesOf(ctx context.Context, primary string) []string {
	var out []string
	names, _ := l.H.Run(ctx, "", "ls", "-1", caddyDir)
	for _, n := range strings.Fields(names) {
		if !strings.HasPrefix(n, "_redir-") || !strings.HasSuffix(n, ".caddy") {
			continue
		}
		conf, e := l.H.Run(ctx, "", "cat", "--", caddyDir+"/"+n)
		if e != nil || !strings.HasPrefix(conf, redirMarker+primary+"\n") {
			continue
		}
		if a := strings.TrimSuffix(strings.TrimPrefix(n, "_redir-"), ".caddy"); sites.ValidHostname(a) {
			out = append(out, a)
		}
	}
	return out
}

// archiveShape reads what a backup archive holds from its `tar -t` listing.
type archiveShape struct {
	kind                 string // wordpress | static | app | ""
	hasDB, hasPublic     bool
	hasConfig, hasExtras bool
}

var extraListRe = regexp.MustCompile(`(^|/)extra-[a-z][a-z0-9]{0,15}\.sql$`)

func shapeOf(listing string) archiveShape {
	a := archiveShape{
		hasDB:     listingHas(listing, "db.sql"),
		hasPublic: listingPrefix(listing, "public/"),
		hasConfig: listingHas(listing, "public/wp-config.php"),
	}
	for _, line := range strings.Split(listing, "\n") {
		if extraListRe.MatchString(strings.TrimPrefix(strings.TrimSpace(line), "./")) {
			a.hasExtras = true
		}
	}
	switch {
	case listingPrefix(listing, "releases/"):
		a.kind = "app"
	case a.hasDB || a.hasConfig:
		a.kind = "wordpress"
	case a.hasPublic:
		a.kind = "static"
	}
	return a
}

// inspectArchive fetches the archive when needed and reports its shape plus the reasons it cannot be imported.
func (l *Linux) inspectArchive(ctx context.Context, from, name string) (a archiveShape, res sites.MoveResult, err error) {
	if e := l.ensureArchive(ctx, from, name); e != nil {
		return a, res, e
	}
	arch := backupRoot + "/" + from + "/" + name
	listing, e := l.tarNames(ctx, arch)
	if e != nil {
		return a, res, fmt.Errorf("arşiv okunamıyor: %s", shortErr(e))
	}
	a = shapeOf(listing)
	res = sites.MoveResult{Kind: a.kind, Blockers: []string{}, Warnings: []string{}}
	if out, e := l.H.Run(ctx, "", "stat", "-c", "%s", arch); e == nil {
		res.SizeKB = parseKB(out) / 1024
	}
	block := func(m string) { res.Blockers = append(res.Blockers, m) }
	switch a.kind {
	case "":
		block("arşivde tanınan bir site yok (public klasörü ya da veritabanı dökümü bulunamadı)")
	case "app":
		block("Node/Next.js arşivleri henüz içe aktarılamaz")
	case "wordpress":
		if !a.hasDB {
			block("arşiv yalnız dosyaları içeriyor (veritabanı dökümü yok); tam yedek (kapsam: tümü) gerekli")
		}
		if !a.hasConfig {
			block("arşivde public/wp-config.php yok; yalnız veritabanı yedeği içe aktarılamaz")
		}
		if a.hasExtras {
			res.Warnings = append(res.Warnings, "arşivde ek veritabanı dökümleri (extra-*.sql) var: bunlar aktarılmaz, gerekirse yeni sitede elle oluşturun")
		}
	}
	return a, res, nil
}

func (l *Linux) moveInspect(ctx context.Context, op sites.MoveOp) (sites.MoveResult, error) {
	a, res, err := l.inspectArchive(ctx, op.From, op.Archive)
	if err != nil {
		return res, err
	}
	if op.To != "" {
		for _, m := range l.targetBlockers(ctx, "", op.To, a.kind) {
			res.Blockers = append(res.Blockers, m)
		}
	}
	return res, nil
}

func (l *Linux) moveImport(ctx context.Context, op sites.MoveOp) (res sites.MoveResult, err error) {
	a, ins, err := l.inspectArchive(ctx, op.From, op.Archive)
	if err != nil {
		return res, err
	}
	blockers := append(ins.Blockers, l.targetBlockers(ctx, "", op.To, a.kind)...)
	if len(blockers) > 0 {
		ins.Blockers = blockers
		return ins, fmt.Errorf("içe aktarma yapılamaz: %s", strings.Join(blockers, "; "))
	}
	var cres sites.Result
	if a.kind == "wordpress" {
		cres, err = l.cloneCore(op.From, op.To, op.Archive, false, true)
	} else {
		cres, err = l.staticFromArchive(ctx, op.From, op.Archive, op.To, true)
	}
	res = sites.MoveResult{Kind: a.kind, Steps: cres.Steps, Credentials: cres.Credentials, Warnings: ins.Warnings, SizeKB: ins.SizeKB}
	if err != nil {
		return res, fmt.Errorf("içe aktarma başarısız, yarım kalan site geri alındı: %w", err)
	}
	res.Warnings = append(res.Warnings, "Alan adının A kaydını bu sunucuya yönlendirin; kaynak sunucudaki site siz kapatana kadar çalışmaya devam eder")
	return res, nil
}

// staticFromArchive creates a static site (own user, public folder, vhost) from an archive's public folder. external:
// the archive came from another server, so links and device files are dropped. A failure removes what was created.
func (l *Linux) staticFromArchive(ctx context.Context, archDomain, name, dst string, external bool) (res sites.Result, err error) {
	did := ident(dst)
	dhome := sitesRoot + "/" + dst
	dpublic := dhome + "/public"
	caddyPath := caddyDir + "/" + dst + ".caddy"
	if l.hostEntryExists(ctx, dst) {
		return res, fmt.Errorf("%s zaten bir sitenin alt alan adı / park / ek alan adı olarak kullanılıyor", dst)
	}
	run := func(stdin, n string, args ...string) error { _, e := l.H.Run(ctx, stdin, n, args...); return e }
	if run("", "test", "-e", dhome) == nil {
		return res, fmt.Errorf("hedef alan adı için sunucuda zaten bir klasör var")
	}
	if run("", "id", did) == nil {
		return res, fmt.Errorf("hedef için sistem kullanıcısı zaten var")
	}
	if e := l.ensureArchive(ctx, archDomain, name); e != nil {
		return res, e
	}
	arch := backupRoot + "/" + archDomain + "/" + name
	listing, e := l.tarNames(ctx, arch)
	if errors.Is(e, errListTooBig) {
		return res, e
	}
	if e != nil || !listingPrefix(listing, "public/") {
		return res, fmt.Errorf("yedek bir statik site yedeği değil")
	}
	var undo []func()
	stage := moveStage + did
	defer func() {
		_, _ = l.H.Run(ctx, "", "rm", "-rf", "--", stage)
		if err != nil {
			for i := len(undo) - 1; i >= 0; i-- {
				undo[i]()
			}
			res = sites.Result{}
		}
	}()
	add := func(m string) { res.Steps = append(res.Steps, m) }
	step := func(msg string, f func() error) error {
		if e := f(); e != nil {
			return fmt.Errorf("%s: %w", msg, e)
		}
		add(msg)
		return nil
	}
	if err = run("", "install", "-d", "-m", "0700", "-o", "root", "-g", "root", backupRoot, stage); err != nil {
		return
	}
	if err = step("yedek arşivi açıldı ("+name+")", func() error {
		if e := l.checkArchiveLinks(ctx, arch, true); e != nil {
			return e
		}
		if external {
			return run("", "tar", "--no-same-owner", "-xzf", arch, "-C", stage)
		}
		if e := run("", "tar", "--acls", "--no-same-owner", "-xzf", arch, "-C", stage); e != nil {
			return e
		}
		return l.refuseSpecialFiles(ctx, stage)
	}); err != nil {
		return
	}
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
		if e := run("", "setfacl", "-m", "u:"+webUser+":x", dhome); e != nil {
			return e
		}
		return l.H.WriteFile(dhome+"/.bektos-static", []byte("static\n"), 0o644)
	}); err != nil {
		return
	}
	if err = step("dosyalar kopyalandı", func() error {
		if e := run("", "cp", "-a", stage+"/public/.", dpublic+"/"); e != nil {
			return e
		}
		relabelTree(dpublic) // SELinux: sahne klasöründen kopyalanan dosyalar o klasörün etiketini taşır
		if external {
			if odd, _ := l.H.Run(ctx, "", "find", dpublic, "!", "-type", "f", "!", "-type", "d"); strings.TrimSpace(odd) != "" {
				if e := run("", "find", dpublic, "!", "-type", "f", "!", "-type", "d", "-delete"); e != nil {
					return e
				}
				add("bağlantı/özel dosyalar güvenlik için silindi")
			}
		}
		if e := run("", "chown", "-R", "-h", did+":"+did, dpublic); e != nil {
			return e
		}
		for _, a := range [][]string{{"-R", "-b", dpublic}, {"-R", "-m", "u:" + webUser + ":rX", dpublic}, {"-R", "-d", "-m", "u:" + webUser + ":rX", dpublic}} {
			if e := run("", "setfacl", a...); e != nil {
				return e
			}
		}
		return nil
	}); err != nil {
		return
	}
	if err = step("Caddy yapılandırması yazıldı, SSL otomatik alınacak", func() error {
		if e := l.H.WriteFile(caddyPath, []byte(l.maybeWAF(ctx, l.maybeLog(ctx, staticCaddyConf(dst, dpublic), dst), dst)), 0o644); e != nil {
			return e
		}
		undo = append(undo, func() { _ = l.H.Remove(caddyPath); _ = run("", "systemctl", "reload", "caddy") })
		return l.caddyReload(ctx)
	}); err != nil {
		return
	}
	l.recordSiteKind(ctx, dst, "static")
	res.Credentials = map[string]string{"login_url": "https://" + dst + "/", "note": "Dosyalar yedekten kopyalandı."}
	return res, nil
}
