package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/bektos/bektos/internal/sites"
)

// E-posta DNS denetimi (bkz. docs/eposta-yonetimi.md): MX, posta sunucusu adının A kaydı, SPF, DKIM, DMARC ve ters DNS (PTR)
// gerçekten DNS'te var mı ve bu sunucuyla uyuşuyor mu. Çözümleme ve "bu sunucu" mantığı dns_check.go ile ortaktır
// (resolveHost, expectedIPs, fillDNSRows, markProxied); yalnız TXT/MX/PTR sorguları buraya eklidir.

// mailLookups: yalnızca testlerde değiştirilir; nil alan gerçek çözümleyiciyi kullanır.
type mailLookups struct {
	TXT  func(ctx context.Context, name string) ([]string, error)
	MX   func(ctx context.Context, name string) ([]*net.MX, error)
	Addr func(ctx context.Context, ip string) ([]string, error)
}

func notFound(err error) bool {
	var de *net.DNSError
	return errors.As(err, &de) && de.IsNotFound
}

func (s *Server) lookupTXT(ctx context.Context, name string) ([]string, error) {
	var out []string
	var err error
	if s.mailLookup != nil && s.mailLookup.TXT != nil {
		out, err = s.mailLookup.TXT(ctx, name)
	} else {
		out, err = net.DefaultResolver.LookupTXT(ctx, name)
	}
	if notFound(err) {
		return nil, nil
	}
	return out, err
}

func (s *Server) lookupMX(ctx context.Context, name string) ([]string, error) {
	var mx []*net.MX
	var err error
	if s.mailLookup != nil && s.mailLookup.MX != nil {
		mx, err = s.mailLookup.MX(ctx, name)
	} else {
		mx, err = net.DefaultResolver.LookupMX(ctx, name)
	}
	var out []string
	for _, m := range mx {
		if h := strings.ToLower(strings.TrimSuffix(m.Host, ".")); h != "" && h != "." {
			out = append(out, h)
		}
	}
	if len(out) > 0 {
		return out, nil // Go may return the usable records together with an error for a broken one
	}
	if notFound(err) {
		return nil, nil
	}
	return nil, err
}

func (s *Server) lookupPTR(ctx context.Context, ip string) ([]string, error) {
	var out []string
	var err error
	if s.mailLookup != nil && s.mailLookup.Addr != nil {
		out, err = s.mailLookup.Addr(ctx, ip)
	} else {
		out, err = net.DefaultResolver.LookupAddr(ctx, ip)
	}
	for i := range out {
		out[i] = strings.ToLower(strings.TrimSuffix(out[i], "."))
	}
	if len(out) > 0 {
		return out, nil
	}
	if notFound(err) {
		return nil, nil
	}
	return nil, err
}

// mailCheck: bir denetimin sonucu. Status: ok | warn | fail | unknown (sorgu yapılamadı ya da doğrulanamadı).
type mailCheck struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Status   string   `json:"status"`
	Found    []string `json:"found"`
	Expected string   `json:"expected,omitempty"`
	Note     string   `json:"note"`
}

// dnsTags: "v=DMARC1; p=none; rua=..." gibi etiket listesini ayrıştırır (anahtarlar küçük harfe çevrilir).
func dnsTags(v string) map[string]string {
	m := map[string]string{}
	for _, part := range strings.Split(v, ";") {
		if k, val, ok := strings.Cut(strings.TrimSpace(part), "="); ok {
			if k = strings.ToLower(strings.TrimSpace(k)); k != "" {
				if _, dup := m[k]; !dup {
					m[k] = strings.TrimSpace(val)
				}
			}
		}
	}
	return m
}

func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '"' {
			return -1
		}
		return r
	}, s)
}

func withPrefix(recs []string, prefix string) []string {
	var out []string
	for _, r := range recs {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(r)), prefix) {
			out = append(out, strings.TrimSpace(r))
		}
	}
	return out
}

func lookupFail(c *mailCheck, err error) {
	c.Status, c.Note = "unknown", "DNS sorgusu yapılamadı ("+clip(err.Error(), 80)+"); biraz sonra yeniden deneyin"
}

// spfEval: tek SPF kaydının bu sunucuyu yetkilendirip yetkilendirmediğini ve kapanış kuralını değerlendirir. include/redirect
// içine bakılmaz (doğrulanamaz). mxOK: alan adının MX kayıtları bu sunucuyu gösteriyor; aOK: alan adının A kaydı bu sunucuyu gösteriyor.
func spfEval(rec string, mxOK, aOK bool, want []net.IP) (status, note string) {
	var authorized, indirect bool
	all := ""
	for _, tok := range strings.Fields(rec)[1:] {
		q := byte('+')
		if strings.ContainsRune("+-~?", rune(tok[0])) {
			q, tok = tok[0], tok[1:]
		}
		t := strings.ToLower(tok)
		switch {
		case t == "all":
			all = string(q)
		case q != '+':
			// yalnızca "+" (varsayılan) mekanizmalar yetki verir
		case t == "mx" || strings.HasPrefix(t, "mx:") || strings.HasPrefix(t, "mx/"):
			authorized = authorized || mxOK
		case t == "a" || strings.HasPrefix(t, "a:") || strings.HasPrefix(t, "a/"):
			authorized = authorized || aOK
		case strings.HasPrefix(t, "ip4:") || strings.HasPrefix(t, "ip6:"):
			v := t[4:]
			if _, n, err := net.ParseCIDR(v); err == nil {
				for _, w := range want {
					authorized = authorized || n.Contains(w)
				}
			} else if ip := net.ParseIP(v); ip != nil {
				for _, w := range want {
					authorized = authorized || ip.Equal(w)
				}
			}
		case strings.HasPrefix(t, "include:") || strings.HasPrefix(t, "redirect="):
			indirect = true
		}
	}
	if strings.Contains(strings.ToLower(rec), "redirect=") && all == "" {
		indirect = true
	}
	switch {
	case !authorized && !indirect:
		return "fail", "bu sunucu SPF'de yetkili görünmüyor: kayıt `mx` içeriyorsa MX bu sunucuyu göstermeli, ya da `ip4:" + ipHint(want) + "` ekleyin"
	case !authorized:
		return "warn", "yetki include/redirect ile veriliyor; içindeki kayıtlar doğrulanamadı"
	case all == "+":
		return "fail", "`+all` herkese gönderme izni verir; `-all` kullanın"
	case all == "?" || all == "":
		return "warn", "kapanış kuralı yok ya da `?all` (tarafsız); sahte postaya karşı koruma yok, `-all` önerilir"
	case all == "~":
		return "ok", "`~all` (yumuşak): sahte posta genellikle spam'e düşer, reddedilmez; `-all` daha sıkıdır"
	}
	return "ok", "bu sunucu yetkili; kapanış kuralı `-all`"
}

func ipHint(want []net.IP) string {
	if len(want) > 0 {
		return want[0].String()
	}
	return "SUNUCU_IP"
}

// mailDNSCheck: GET /mail/check/{domain}. Salt okunur (her rol/token okuyabilir); yalnızca posta sunucusuna eklenmiş alan adları sorgulanır.
func (s *Server) mailDNSCheck(w http.ResponseWriter, r *http.Request) {
	res, err := s.prov.Mail(sites.MailOp{Op: "status"})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if !res.Ready {
		writeErr(w, 400, "önce e-posta kurulumunu yapın")
		return
	}
	name := strings.ToLower(r.PathValue("domain"))
	var dom *sites.MailDomain
	for i := range res.Domains {
		if res.Domains[i].Name == name {
			dom = &res.Domains[i]
		}
	}
	if dom == nil {
		writeErr(w, 404, "bu alan adı posta sunucusunda ekli değil")
		return
	}
	expect := func(typ, rname string) string {
		for _, rec := range dom.Records {
			if rec.Type == typ && rec.Name == rname {
				return rec.Content
			}
		}
		return ""
	}
	host := strings.ToLower(res.Hostname)
	configured, want := s.expectedIPs()

	var mx, hostC, spf, dkim, dmarc, ptr = mailCheck{ID: "mx", Label: "MX kaydı", Found: []string{}}, mailCheck{ID: "host", Label: "Posta sunucusu adı (A)", Found: []string{}},
		mailCheck{ID: "spf", Label: "SPF", Found: []string{}}, mailCheck{ID: "dkim", Label: "DKIM", Found: []string{}},
		mailCheck{ID: "dmarc", Label: "DMARC", Found: []string{}}, mailCheck{ID: "ptr", Label: "Ters DNS (PTR)", Found: []string{}}
	mx.Expected, hostC.Expected = host, strings.Join(want2s(configured, want), ", ")
	spf.Expected, dkim.Expected, dmarc.Expected = expect("TXT", name), expect("TXT", dkimName(dom)), expect("TXT", "_dmarc."+name)
	ptr.Expected = host

	lctx := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(r.Context(), dnsLookupTimeout)
	}
	var wg sync.WaitGroup
	run := func(f func(ctx context.Context)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := lctx()
			defer cancel()
			f(ctx)
		}()
	}
	var mxHosts, spfRecs, dkimRecs, dmarcRecs, ptrNames []string
	var mxErr, spfErr, dkimErr, dmarcErr, ptrErr error
	rows := []dnsRow{{Domain: host, Role: "mailhost"}, {Domain: name, Role: "primary"}}
	run(func(ctx context.Context) { mxHosts, mxErr = s.lookupMX(ctx, name) })
	run(func(ctx context.Context) { spfRecs, spfErr = s.lookupTXT(ctx, name) })
	run(func(ctx context.Context) { dkimRecs, dkimErr = s.lookupTXT(ctx, dkimName(dom)) })
	run(func(ctx context.Context) { dmarcRecs, dmarcErr = s.lookupTXT(ctx, "_dmarc."+name) })
	if net.ParseIP(configured) != nil {
		run(func(ctx context.Context) { ptrNames, ptrErr = s.lookupPTR(ctx, configured) })
	}
	wg.Add(1)
	go func() { defer wg.Done(); s.fillDNSRows(r.Context(), rows, want) }()
	wg.Wait()

	// Posta sunucusu adı (A): dns_check ile aynı durum kümesi; Cloudflare proxy'si e-posta için sorundur.
	cfErr := s.markProxied(r, rows[:1])
	hostC.Found = append(hostC.Found, rows[0].Addrs...)
	switch rows[0].Status {
	case "ok":
		hostC.Status, hostC.Note = "ok", "posta sunucusu adı bu sunucuya çıkıyor"
	case "mismatch":
		hostC.Status, hostC.Note = "fail", "adres bu sunucuyu göstermiyor: A kaydını sunucunun IP adresine çevirin"
	case "proxied":
		hostC.Status, hostC.Note = "fail", "Cloudflare proxy açık: SMTP/IMAP proxy'den geçmez; kaydı \"yalnız DNS\" (gri bulut) yapın"
	case "none":
		hostC.Status, hostC.Note = "fail", "posta sunucusu adı çözülmüyor: A kaydı ekleyin"
	default:
		hostC.Status, hostC.Note = "unknown", "sunucunun IP adresi bilinmiyor ya da sorgu başarısız; Alan adı / DNS sayfasından IP girin"
	}
	if cfErr != "" && hostC.Status == "fail" {
		hostC.Note += " (" + cfErr + ")"
	}

	// MX
	mxOK := false
	switch {
	case mxErr != nil:
		lookupFail(&mx, mxErr)
	case len(mxHosts) == 0:
		mx.Status, mx.Note = "fail", "MX kaydı yok: gelen posta bu alan adına ulaşmaz"
	default:
		mx.Found = mxHosts
		for _, h := range mxHosts {
			mxOK = mxOK || h == host
		}
		if mxOK {
			mx.Status, mx.Note = "ok", "MX bu sunucunun posta adını gösteriyor"
		} else {
			mx.Status, mx.Note = "fail", "MX başka bir sunucuyu gösteriyor: gelen posta bu sunucuya gelmez ("+strings.Join(mxHosts, ", ")+")"
		}
	}

	// SPF
	aOK := rows[1].Status == "ok"
	switch {
	case spfErr != nil:
		lookupFail(&spf, spfErr)
	default:
		recs := withPrefix(spfRecs, "v=spf1")
		spf.Found = recs
		switch {
		case len(recs) == 0:
			spf.Status, spf.Note = "fail", "SPF kaydı yok: giden postalar spam'e düşebilir"
		case len(recs) > 1:
			spf.Status, spf.Note = "fail", "birden fazla SPF kaydı var; yalnız biri olmalı (alıcılar hepsini geçersiz sayar)"
		case len(want) == 0 && strings.Contains(strings.ToLower(recs[0]), "ip4:"):
			spf.Status, spf.Note = "unknown", "sunucunun IP adresi bilinmiyor; ip4 girdisi doğrulanamadı"
		default:
			spf.Status, spf.Note = spfEval(recs[0], mxOK, aOK, want)
		}
	}

	// DKIM
	switch {
	case dkimErr != nil:
		lookupFail(&dkim, dkimErr)
	default:
		recs := withPrefix(dkimRecs, "v=dkim1")
		dkim.Found = recs
		wantP := dnsTags(dkim.Expected)["p"]
		switch {
		case len(dkimRecs) > 0 && len(recs) == 0:
			dkim.Found = dkimRecs
			dkim.Status, dkim.Note = "fail", "bu adda DKIM (v=DKIM1) olmayan bir TXT kaydı var"
		case len(recs) == 0:
			dkim.Status, dkim.Note = "fail", "DKIM kaydı yok: giden postalar imzalansa da alıcı doğrulayamaz"
		case len(recs) > 1:
			dkim.Status, dkim.Note = "fail", "birden fazla DKIM kaydı var"
		default:
			got := squash(dnsTags(recs[0])["p"])
			switch {
			case got == "":
				dkim.Status, dkim.Note = "fail", "DKIM anahtarı boş (iptal edilmiş)"
			case wantP == "":
				dkim.Status, dkim.Note = "unknown", "sunucudaki anahtar okunamadı; karşılaştırılamadı"
			case got != squash(wantP):
				dkim.Status, dkim.Note = "fail", "DNS'teki anahtar bu sunucunun anahtarıyla uyuşmuyor (eski anahtar ya da yanlış kopya): paneldeki değeri yazın"
			default:
				dkim.Status, dkim.Note = "ok", "DNS'teki anahtar bu sunucunun imza anahtarıyla aynı"
			}
		}
	}

	// DMARC
	switch {
	case dmarcErr != nil:
		lookupFail(&dmarc, dmarcErr)
	default:
		recs := withPrefix(dmarcRecs, "v=dmarc1")
		dmarc.Found = recs
		switch {
		case len(recs) == 0:
			dmarc.Status, dmarc.Note = "fail", "DMARC kaydı yok: büyük sağlayıcılar toplu gönderimde DMARC ister"
		case len(recs) > 1:
			dmarc.Status, dmarc.Note = "fail", "birden fazla DMARC kaydı var; yalnız biri olmalı"
		default:
			t := dnsTags(recs[0])
			switch strings.ToLower(t["p"]) {
			case "reject", "quarantine":
				dmarc.Status, dmarc.Note = "ok", "politika "+strings.ToLower(t["p"])+": SPF/DKIM'den geçemeyen postaya uygulanır"
			case "none":
				dmarc.Status, dmarc.Note = "warn", "politika none (yalnız izleme): koruma yok; her şey yolundaysa quarantine'e geçin"
			default:
				dmarc.Status, dmarc.Note = "fail", "kayıtta geçerli bir p= politikası yok (none, quarantine ya da reject)"
			}
			if t["rua"] == "" && dmarc.Status != "fail" {
				dmarc.Note += "; rapor adresi (rua) yok"
			}
		}
	}

	// PTR (sunucu düzeyinde; alan adından bağımsız)
	switch {
	case net.ParseIP(configured) == nil:
		ptr.Status, ptr.Note = "unknown", "sunucunun IP adresi girilmemiş (Alan adı / DNS sayfası); ters DNS denenemedi"
	case ptrErr != nil:
		lookupFail(&ptr, ptrErr)
	case len(ptrNames) == 0:
		ptr.Found = []string{}
		ptr.Status, ptr.Note = "warn", "ters DNS (PTR) kaydı yok: birçok alıcı bunu olmayan sunucudan gelen postayı reddeder; sağlayıcınızın panelinden "+configured+" için PTR'yi "+host+" yapın"
	default:
		ptr.Found = ptrNames
		ok := false
		for _, n := range ptrNames {
			ok = ok || n == host
		}
		if ok {
			ptr.Status, ptr.Note = "ok", "ters DNS posta sunucusu adını gösteriyor"
		} else {
			ptr.Status, ptr.Note = "warn", "ters DNS başka bir ad gösteriyor; "+configured+" için PTR'yi "+host+" yapın (sağlayıcı panelinden)"
		}
	}

	checks := []mailCheck{mx, hostC, spf, dkim, dmarc, ptr}
	sum := "ok"
	for _, c := range checks {
		switch c.Status {
		case "fail":
			sum = "fail"
		case "warn", "unknown":
			if sum == "ok" {
				sum = "warn"
			}
		}
	}
	writeJSON(w, 200, map[string]any{
		"domain": name, "hostname": host, "server_ip": configured, "status": sum, "checks": checks,
		"note": "Sorgular bu sunucunun DNS çözümleyicisiyle yapılır; yeni kayıtların yayılması dakikalar-saatler sürebilir. Alıcıların gerçek gönderim sonucu (spam klasörü) ölçülmez.",
	})
}

// dkimName: DKIM kaydının adı. Seçici ajanın ürettiği kayıttan okunur (anahtar henüz yoksa varsayılan "bektos").
func dkimName(d *sites.MailDomain) string {
	for _, rec := range d.Records {
		if rec.Type == "TXT" && strings.Contains(rec.Name, "._domainkey.") {
			return rec.Name
		}
	}
	return "bektos._domainkey." + d.Name
}

func want2s(configured string, want []net.IP) []string {
	if net.ParseIP(configured) != nil {
		return []string{configured}
	}
	out := []string{}
	for _, w := range want {
		out = append(out, w.String())
	}
	return out
}
