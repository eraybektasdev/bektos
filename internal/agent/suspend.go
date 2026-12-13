package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// suspendDir tutar: askıdaki sitenin durum dosyası (<alan>.json), asıl Caddy vhost'unun kopyası (<alan>.caddy)
// ve PHP havuzu (<alan>.pool). Caddy'nin import glob'unun dışında olduğu için bunlar yüklenmez.
const suspendDir = "/var/lib/bektos/suspended"

const suspendedMarker = "# bektOS suspended\n"

var errSuspended = fmt.Errorf("site askıya alınmış; önce geri açın")

type suspendState struct {
	At      string `json:"at"`
	Kind    string `json:"kind"`
	PHPVer  string `json:"php_ver,omitempty"`
	Unit    string `json:"unit,omitempty"`
	HadCron bool   `json:"had_cron,omitempty"`
	Partial bool   `json:"partial,omitempty"` // suspend.on yarıda kaldı; yeniden çalıştırılınca tamamlanır
}

// SuspendInfo extSuspend'in "suspend.status" yanıtıdır.
type SuspendInfo struct {
	Suspended bool   `json:"suspended"`
	Since     string `json:"since,omitempty"`
}

func suspendPath(domain, ext string) string { return suspendDir + "/" + domain + "." + ext }

// suspendState'i okur; dosya yoksa ok=false.
func (l *Linux) suspendLoad(ctx context.Context, domain string) (st suspendState, ok bool) {
	out, err := l.H.Run(ctx, "", "cat", "--", suspendPath(domain, "json"))
	if err != nil || strings.TrimSpace(out) == "" {
		return st, false
	}
	if json.Unmarshal([]byte(out), &st) != nil {
		return st, false
	}
	return st, true
}

// isSuspended: site askıdaysa true. Askıdayken vhost/havuz/birim/cron'a yazan işlemler bunu kontrol eder.
func (l *Linux) isSuspended(ctx context.Context, domain string) bool {
	_, ok := l.suspendLoad(ctx, domain)
	return ok
}

// guardSuspended askıdaki sitede yazan işlemleri reddeder.
func (l *Linux) guardSuspended(ctx context.Context, domain string) error {
	if l.isSuspended(ctx, domain) {
		return errSuspended
	}
	return nil
}

// suspendedHTML sabit metindir; kullanıcı girdisi gömülmez. Süslü parantez yok (Caddy yer tutucusu sanılmasın).
const suspendedHTML = `<!doctype html><html lang="tr"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex"><title>Site askıya alındı</title></head>` +
	`<body style="font-family:system-ui,sans-serif;background:#f5f6f8;color:#222;margin:0;display:flex;min-height:100vh;align-items:center;justify-content:center">` +
	`<main style="max-width:30rem;padding:2rem;text-align:center"><h1 style="font-size:1.5rem">Bu site askıya alındı</h1>` +
	`<p style="color:#555">Site geçici olarak yayında değil. Ayrıntı için site yöneticisiyle iletişime geçin.</p></main></body></html>`

// suspendedConf askıdaki sitenin vhost'u: 503 + sade sayfa. Alan adı ValidateDomain'den geçmiştir.
func suspendedConf(domain string) string {
	return suspendedMarker +
		"www." + domain + " {\n\tredir https://" + domain + "{uri} permanent\n}\n\n" +
		domain + " {\n" +
		"\theader Cache-Control no-store\n" +
		"\theader X-Robots-Tag noindex\n" +
		"\theader Retry-After 3600\n" +
		"\theader Content-Type \"text/html; charset=utf-8\"\n" +
		"\trespond `" + suspendedHTML + "` 503\n}\n"
}

var appPortRe = regexp.MustCompile(`reverse_proxy\s+127\.0\.0\.1:([0-9]+)`)

// extSuspend: suspend.status | suspend.on | suspend.off. Veri hiçbir adımda silinmez; her adım tekrar çalıştırılabilir.
func (l *Linux) extSuspend(op sites.ExtOp) (sites.ExtResult, error) {
	domain, err := sites.ValidateDomain(op.Domain)
	if err != nil {
		return sites.ExtResult{}, err
	}
	// Site kilidi tüm işlem boyunca; genel kilit yalnız Caddy/PHP-FPM/cron dosyalarına dokunan adımlarda ve geri açmada
	// sağlık beklemesinden (uygulama için ~150 sn) ÖNCE bırakılır: bekleme sırasında diğer sitelerin işlemleri durmaz.
	defer l.sl.lock(domain)()
	g := l.holdGlobal()
	defer g.release()
	ctx := context.Background()
	home := sitesRoot + "/" + domain
	if _, e := l.H.Run(ctx, "", "test", "-d", home); e != nil {
		return sites.ExtResult{}, fmt.Errorf("site bulunamadı")
	}
	st, on := l.suspendLoad(ctx, domain)
	switch op.Op {
	case "suspend.status":
		return jsonResult(SuspendInfo{Suspended: on, Since: st.At})
	case "suspend.on":
		if on && !st.Partial {
			return jsonResult(SuspendInfo{Suspended: true, Since: st.At}, "site zaten askıda")
		}
		if on { // yarım kalmış askıya alma: kayıtlı durumla tamamla
			return l.suspendOn(ctx, domain, home, &st)
		}
		return l.suspendOn(ctx, domain, home, nil)
	case "suspend.off":
		if !on {
			return jsonResult(SuspendInfo{}, "site askıda değil")
		}
		return l.suspendOff(ctx, domain, home, st, g.release)
	}
	return sites.ExtResult{}, fmt.Errorf("bilinmeyen işlem")
}

func (l *Linux) caddyReload(ctx context.Context) error {
	if _, e := l.H.Run(ctx, "", "caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"); e != nil {
		return fmt.Errorf("Caddy yapılandırması geçersiz: %s", shortErr(e))
	}
	if _, e := l.H.Run(ctx, "", "systemctl", "reload", "caddy"); e != nil {
		return fmt.Errorf("Caddy yeniden yüklenemedi: %s", shortErr(e))
	}
	return nil
}

func (l *Linux) suspendOn(ctx context.Context, domain, home string, prev *suspendState) (sites.ExtResult, error) {
	id := ident(domain)
	kind, err := l.siteKind(ctx, home)
	if err != nil {
		return sites.ExtResult{}, fmt.Errorf("site bulunamadı")
	}
	vhost := caddyDir + "/" + domain + ".caddy"
	var steps []string
	var undo []func()
	fail := func(e error) (sites.ExtResult, error) {
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
		return sites.ExtResult{}, e
	}
	step := func(m string) { steps = append(steps, m) }

	orig, e := l.H.Run(ctx, "", "cat", "--", vhost)
	if e != nil || strings.TrimSpace(orig) == "" {
		return sites.ExtResult{}, fmt.Errorf("sitenin Caddy yapılandırması okunamadı")
	}
	if strings.HasPrefix(orig, suspendedMarker) { // yarım kalmış önceki deneme: asıl vhost zaten saklanmış olmalı
		saved, e2 := l.H.Run(ctx, "", "cat", "--", suspendPath(domain, "caddy"))
		if e2 != nil || strings.TrimSpace(saved) == "" {
			return sites.ExtResult{}, fmt.Errorf("asıl yapılandırma bulunamadı; elle denetleyin")
		}
		orig = saved
	}
	if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0700", "-o", "root", "-g", "root", suspendDir); e != nil {
		return sites.ExtResult{}, e
	}
	if e := l.H.WriteFile(suspendPath(domain, "caddy"), []byte(orig), 0o600); e != nil {
		return sites.ExtResult{}, e
	}
	st := suspendState{At: time.Now().UTC().Format(time.RFC3339), Kind: kind}
	if prev != nil { // yarım kalmış önceki deneme: kayıtlı bilgilerle devam et
		st = *prev
		st.Kind = kind
	}
	jsonPath := suspendPath(domain, "json")
	// Önce her şey okunup saklanır, durum dosyası "partial" olarak yazılır; ancak ondan sonra yıkıcı adımlar başlar.
	// Böylece araya çökme girse bile durum dosyası vardır: suspend.on devam eder, suspend.off geri alır.
	var pool, cronOut string
	var cronPath string
	switch kind {
	case "wordpress":
		ver := l.poolVersion(ctx, id)
		if prev != nil && st.PHPVer != "" {
			ver = st.PHPVer
		}
		if ver == "" {
			return sites.ExtResult{}, fmt.Errorf("sitenin PHP havuzu bulunamadı")
		}
		var e error
		if prev != nil { // havuz önceki denemede saklanmış (ve silinmiş olabilir)
			pool, e = l.H.Run(ctx, "", "cat", "--", suspendPath(domain, "pool"))
			pool = strings.TrimRight(pool, "\n")
			if e != nil || strings.TrimSpace(pool) == "" {
				return sites.ExtResult{}, fmt.Errorf("saklanan PHP havuzu bulunamadı; elle denetleyin")
			}
		} else {
			pool, e = l.H.Run(ctx, "", "cat", "--", poolFile(ver, id))
			if e != nil {
				return sites.ExtResult{}, fmt.Errorf("havuz dosyası okunamadı: %s", shortErr(e))
			}
			if e := l.H.WriteFile(suspendPath(domain, "pool"), []byte(pool+"\n"), 0o600); e != nil {
				return sites.ExtResult{}, e
			}
		}
		st.PHPVer = ver
	case "app":
		st.Unit = unitName(id)
	}
	if kind != "static" {
		cronPath = cronDir + "/bektos-" + id
		if out, e := l.H.Run(ctx, "", "cat", "--", cronPath); e == nil && strings.TrimSpace(out) != "" {
			cronOut = out
			st.HadCron = true
		}
	}
	st.Partial = true
	b, _ := json.Marshal(st)
	if e := l.H.WriteFile(jsonPath, b, 0o600); e != nil {
		return sites.ExtResult{}, e
	}
	if prev == nil { // ilk denemede hata olursa durum dosyası da geri alınır
		undo = append(undo, func() { _ = l.H.Remove(jsonPath) })
	}

	switch kind {
	case "wordpress":
		ver := st.PHPVer
		if e := l.H.Remove(poolFile(ver, id)); e != nil {
			return fail(e)
		}
		undo = append(undo, func() {
			_ = l.H.WriteFile(poolFile(ver, id), []byte(pool+"\n"), 0o644)
			_ = l.reloadPHP(ctx, ver)
		})
		if e := l.reloadPHP(ctx, ver); e != nil {
			return fail(fmt.Errorf("PHP-FPM yeniden yüklenemedi: %s", shortErr(e)))
		}
		_, _ = l.H.Run(ctx, "", "pkill", "-u", id)
		step("PHP havuzu durduruldu")
	case "app":
		unit := st.Unit
		if _, e := l.H.Run(ctx, "", "systemctl", "disable", "--now", unit); e != nil {
			return fail(fmt.Errorf("uygulama durdurulamadı: %s", shortErr(e)))
		}
		undo = append(undo, func() { _, _ = l.H.Run(ctx, "", "systemctl", "enable", "--now", unit) })
		step("uygulama servisi durduruldu")
	}

	if cronOut != "" {
		if e := l.H.Remove(cronPath); e != nil {
			return fail(e)
		}
		undo = append(undo, func() { _ = l.H.WriteFile(cronPath, []byte(cronOut+"\n"), 0o644) })
		step("zamanlı görevler durduruldu")
	}

	hundo, e := l.hostsSuspend(ctx, domain) // alt alan adları / park / ek alan adları da 503'e geçer
	if e != nil {
		return fail(e)
	}
	undo = append(undo, hundo)
	if e := l.H.WriteFile(vhost, []byte(suspendedConf(domain)), 0o644); e != nil {
		return fail(e)
	}
	undo = append(undo, func() { _ = l.H.WriteFile(vhost, []byte(orig), 0o644); _ = l.caddyReload(ctx) })
	if e := l.caddyReload(ctx); e != nil {
		_ = l.H.WriteFile(vhost, []byte(orig), 0o644)
		undo = undo[:len(undo)-1] // vhost zaten geri yazıldı, tekrar yüklemeye gerek yok
		return fail(e)
	}
	step("Caddy askıya alma sayfasına (503) geçti")

	st.Partial = false
	b, _ = json.Marshal(st)
	if e := l.H.WriteFile(jsonPath, b, 0o600); e != nil {
		return fail(e)
	}
	return jsonResult(SuspendInfo{Suspended: true, Since: st.At}, steps...)
}

// suspendOff geri açar. releaseGlobal, canlıya dönüş (Caddy yeniden yüklemesi) tamamlandıktan sonra genel kilidi bırakır:
// kalan adımlar (durum dosyalarını silme, sağlık denetimi) yalnız bu siteye aittir ve site kilidi tutulmaya devam eder.
func (l *Linux) suspendOff(ctx context.Context, domain, home string, st suspendState, releaseGlobal func()) (sites.ExtResult, error) {
	id := ident(domain)
	vhost := caddyDir + "/" + domain + ".caddy"
	orig, e := l.H.Run(ctx, "", "cat", "--", suspendPath(domain, "caddy"))
	if e != nil || strings.TrimSpace(orig) == "" {
		return sites.ExtResult{}, fmt.Errorf("saklanan site yapılandırması bulunamadı; veri silinmedi, elle denetleyin")
	}
	orig += "\n"
	orig = strings.TrimLeft(orig, "\n")
	// askıdayken erişim günlüğü / süzgeç ayarı değişmiş olabilir: vhost'u güncel duruma getir
	if l.logEnabled(ctx) {
		orig = withAccessLog(orig, domain)
	} else {
		orig = withoutImport(orig, logImport)
	}
	if l.wafEnabled(ctx) {
		orig = withImport(orig, domain, wafImport)
	} else {
		orig = withoutImport(orig, wafImport)
	}
	var steps []string
	var undo []func()
	fail := func(e error) (sites.ExtResult, error) {
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
		return sites.ExtResult{}, e
	}
	step := func(m string) { steps = append(steps, m) }

	if st.PHPVer != "" {
		pool, e := l.H.Run(ctx, "", "cat", "--", suspendPath(domain, "pool"))
		if e != nil || strings.TrimSpace(pool) == "" {
			return sites.ExtResult{}, fmt.Errorf("saklanan PHP havuzu bulunamadı; veri silinmedi, elle denetleyin")
		}
		pf := poolFile(st.PHPVer, id)
		if e := l.H.WriteFile(pf, []byte(pool+"\n"), 0o644); e != nil {
			return fail(e)
		}
		undo = append(undo, func() { _ = l.H.Remove(pf); _ = l.reloadPHP(ctx, st.PHPVer) })
		if e := l.reloadPHP(ctx, st.PHPVer); e != nil {
			return fail(fmt.Errorf("PHP-FPM yeniden yüklenemedi: %s", shortErr(e)))
		}
		step("PHP havuzu geri getirildi")
	}
	if st.Unit != "" {
		if _, e := l.H.Run(ctx, "", "systemctl", "enable", "--now", st.Unit); e != nil {
			return fail(fmt.Errorf("uygulama başlatılamadı: %s", shortErr(e)))
		}
		undo = append(undo, func() { _, _ = l.H.Run(ctx, "", "systemctl", "disable", "--now", st.Unit) })
		step("uygulama servisi başlatıldı")
	}
	if st.Kind != "static" {
		if jobs := l.cronLoad(ctx, cronState+"/"+domain+".json"); len(jobs) > 0 {
			dir := home
			if st.Kind == "wordpress" {
				dir = home + "/public"
			}
			cronPath := cronDir + "/bektos-" + id
			if e := l.H.WriteFile(cronPath, []byte(cronFile(id, dir, home+"/cron.log", jobs)), 0o644); e != nil {
				return fail(e)
			}
			undo = append(undo, func() { _ = l.H.Remove(cronPath) })
			step("zamanlı görevler geri getirildi")
		}
	}
	hundo, e := l.hostsResume(ctx, domain)
	if e != nil {
		return fail(e)
	}
	undo = append(undo, hundo)
	if e := l.H.WriteFile(vhost, []byte(orig), 0o644); e != nil {
		return fail(e)
	}
	susp := suspendedConf(domain)
	if e := l.caddyReload(ctx); e != nil {
		_ = l.H.WriteFile(vhost, []byte(susp), 0o644)
		return fail(e)
	}
	undo = nil
	step("Caddy site yapılandırması geri yüklendi")

	// Site artık canlı: askı durum dosyaları HEMEN silinir (sağlık beklemesi bunların ardına kaldı; beklerken çökme ya da
	// iptal siteyi canlıyken "askıda" göstermez) ve paylaşılan kaynak adımları bittiği için genel kilit bırakılır.
	for _, ext := range []string{"json", "caddy", "pool"} {
		_ = l.H.Remove(suspendPath(domain, ext))
	}
	_, _ = l.H.Run(ctx, "", "rm", "-rf", "--", hostsSuspendDir(domain))
	releaseGlobal()

	// Sağlık denetimi yalnız UYARIDIR: vhost, havuz ve servis artık canlı. Başarısızlıkta durum dosyasını
	// tutmak siteyi "askıda" gösterir ama gerçekte yayındadır; zaten bozuk bir site (HTTP 500) hiç
	// geri açılamaz ve guardSuspended yazma uçlarını sonsuza dek kilitlerdi. Sonuç adımlarda görünür.
	if st.Unit != "" {
		if m := appPortRe.FindStringSubmatch(orig); m != nil {
			p, _ := strconv.Atoi(m[1])
			if e := l.waitHealthy(ctx, p); e != nil {
				step("UYARI: site geri açıldı ama uygulama yanıt vermiyor (" + shortErr(e) + "); servis günlüğünü denetleyin")
			} else {
				step("site yanıt veriyor")
			}
		}
	} else if c := l.httpCode(ctx, domain); c == 0 || c >= 500 {
		step(fmt.Sprintf("UYARI: site geri açıldı ama beklenen yanıt gelmedi (HTTP %d); site hatalıysa düzeltin, askı durumu kaldırıldı", c))
	} else {
		step("site yanıt veriyor")
	}
	return jsonResult(SuspendInfo{}, steps...)
}

// cleanupSuspended: site silinirken askı artıklarını temizler.
func (l *Linux) cleanupSuspended(domain string) {
	for _, ext := range []string{"json", "caddy", "pool"} {
		_ = l.H.Remove(suspendPath(domain, ext))
	}
	_, _ = l.H.Run(context.Background(), "", "rm", "-rf", "--", hostsSuspendDir(domain))
}
