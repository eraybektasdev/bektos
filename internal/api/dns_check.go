package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

const dnsLookupTimeout = 4 * time.Second

// dnsRow: sitenin bir alan adının DNS durumu.
//
//	ok        : en az bir adres bu sunucuya çıkıyor
//	mismatch  : adresler var ama bu sunucuyu göstermiyor
//	proxied   : Cloudflare proxy açık; görünen adresler Cloudflare'in, gerçek hedef doğrulanamaz
//	none      : A/AAAA kaydı yok (alan adı çözülmüyor)
//	unknown   : sunucunun genel IP adresi bilinmiyor (DNS sayfasından girin); adresler yine de listelenir
//	error     : sorgu başarısız (zaman aşımı vb.)
type dnsRow struct {
	Domain string   `json:"domain"`
	Role   string   `json:"role"` // primary | www | alias | subdomain | parked | addon
	Status string   `json:"status"`
	Addrs  []string `json:"addrs"`
	Note   string   `json:"note,omitempty"`
}

func (s *Server) resolveHost(ctx context.Context, host string) ([]string, error) {
	if s.lookupHost != nil {
		return s.lookupHost(ctx, host)
	}
	return net.DefaultResolver.LookupHost(ctx, host)
}

// publicLocalIPs: sunucunun arayüzlerindeki genel (özel/loopback/link-local olmayan) adresler.
func (s *Server) publicLocalIPs() []net.IP {
	if s.localIPs != nil {
		return s.localIPs()
	}
	var out []net.IP
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && ipn.IP.IsGlobalUnicast() && !ipn.IP.IsPrivate() {
			out = append(out, ipn.IP)
		}
	}
	return out
}

// expectedIPs: alan adlarının göstermesi gereken adresler. Ayarlı sunucu IP'si varsa o ve sunucunun kendi genel
// adresleri; yoksa yalnızca kendi genel adresleri (bulut NAT'ında boş kalabilir → "unknown").
func (s *Server) expectedIPs() (configured string, want []net.IP) {
	configured, _ = s.st.GetSetting(dnsIPKey)
	if ip := net.ParseIP(configured); ip != nil {
		want = append(want, ip)
	}
	return configured, append(want, s.publicLocalIPs()...)
}

func anyIPMatch(addrs []string, want []net.IP) bool {
	for _, a := range addrs {
		ip := net.ParseIP(a)
		for _, w := range want {
			if ip != nil && ip.Equal(w) {
				return true
			}
		}
	}
	return false
}

// siteDNSCheck: GET /sites/{id}/dns-check. Sitenin kendi alan adı, www'si ve yönlendirme takma adlarının
// A/AAAA kayıtlarının bu sunucuyu gösterip göstermediğini söyler. Yalnızca panelde kayıtlı site alan adları
// sorgulanır (isteğe bağlı alan adı alınmaz); salt okunur, her rol/token (site kapsamı dahil) okuyabilir.
func (s *Server) siteDNSCheck(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	rows := []dnsRow{{Domain: site.Domain, Role: "primary"}, {Domain: "www." + site.Domain, Role: "www"}}
	var aliasErr string
	if res, err := s.prov.Ext(sites.ExtOp{Op: "domains.list", Domain: site.Domain}); err != nil {
		aliasErr = "takma adlar okunamadı"
	} else {
		var al []struct {
			Alias string `json:"alias"`
		}
		if json.Unmarshal(res.Data, &al) == nil {
			for _, a := range al {
				if a.Alias != "" {
					rows = append(rows, dnsRow{Domain: a.Alias, Role: "alias"})
				}
			}
		}
	}
	if hl, err := s.siteHostList(site.Domain); err != nil {
		aliasErr = "ek adresler okunamadı"
	} else {
		for _, h := range hl {
			rows = append(rows, dnsRow{Domain: h.Host, Role: h.Kind}) // subdomain | parked | addon
		}
	}
	configured, want := s.expectedIPs()
	s.fillDNSRows(r.Context(), rows, want)
	cfErr := s.markProxied(r, rows)
	for i := range rows {
		if rows[i].Addrs == nil {
			rows[i].Addrs = []string{}
		}
	}
	out := map[string]any{"domain": site.Domain, "server_ip": configured, "status": rows[0].Status, "rows": rows}
	if aliasErr != "" {
		out["alias_error"] = aliasErr
	}
	if cfErr != "" {
		out["cloudflare_error"] = cfErr
	}
	writeJSON(w, 200, out)
}

// fillDNSRows looks every row's name up (8 at a time, each with its own timeout) and sets Status, Addrs and Note.
func (s *Server) fillDNSRows(parent context.Context, rows []dnsRow, want []net.IP) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i := range rows {
		wg.Add(1)
		sem <- struct{}{}
		go func(row *dnsRow) {
			defer wg.Done()
			defer func() { <-sem }()
			ctx, cancel := context.WithTimeout(parent, dnsLookupTimeout)
			defer cancel()
			addrs, err := s.resolveHost(ctx, row.Domain)
			var dnsErr *net.DNSError
			switch {
			case err != nil && errors.As(err, &dnsErr) && dnsErr.IsNotFound, err == nil && len(addrs) == 0:
				row.Status, row.Note = "none", "A/AAAA kaydı yok"
			case err != nil:
				row.Status, row.Note = "error", "sorgu başarısız"
			default:
				row.Addrs = addrs
				switch {
				case anyIPMatch(addrs, want):
					row.Status = "ok"
				case len(want) == 0:
					row.Status, row.Note = "unknown", "sunucunun IP adresi bilinmiyor"
				default:
					row.Status, row.Note = "mismatch", "kayıt bu sunucuyu göstermiyor"
				}
			}
		}(&rows[i])
	}
	wg.Wait()
}

// markProxied: uyuşmayan satır varsa ve Cloudflare bağlıysa, proxy açık olduğu için mi? (Cloudflare adresleri görünür.)
// Dönüş: Cloudflare okunamadıysa kısa hata metni.
func (s *Server) markProxied(r *http.Request, rows []dnsRow) string {
	for _, row := range rows {
		if row.Status == "mismatch" {
			proxied, cfErr := s.cfProxiedNames(r)
			for i := range rows {
				if rows[i].Status == "mismatch" && proxied[strings.ToLower(rows[i].Domain)] {
					rows[i].Status, rows[i].Note = "proxied", "Cloudflare proxy açık; gerçek hedef doğrulanamaz"
				}
			}
			return cfErr
		}
	}
	return ""
}

// cfProxiedNames: Cloudflare bağlıysa proxy açık A/AAAA/CNAME kayıtlarının tam adları (en iyi çaba).
func (s *Server) cfProxiedNames(r *http.Request) (map[string]bool, string) {
	set := map[string]bool{}
	c := s.cf()
	if c == nil {
		return set, ""
	}
	ctx, cancel := dnsCtx(r)
	defer cancel()
	zones, err := c.Zones(ctx)
	if err != nil {
		return set, "Cloudflare okunamadı"
	}
	for _, z := range zones {
		recs, err := c.Records(ctx, z.ID)
		if err != nil {
			return set, "Cloudflare okunamadı"
		}
		for _, rec := range recs {
			if rec.Proxied && (rec.Type == "A" || rec.Type == "AAAA" || rec.Type == "CNAME") {
				set[strings.ToLower(rec.Name)] = true
			}
		}
	}
	return set, ""
}
