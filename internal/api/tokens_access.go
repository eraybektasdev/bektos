package api

import (
	"errors"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/store"
)

// API token erişim sınırları: son kullanma tarihi ve IP/CIDR kısıtı. İki sınır da kapsam (read/full/custom), kaynak
// izin matrisi ve site kısıtıyla birlikte (VE) değerlendirilir; hiçbiri bir diğerini gevşetmez.

const (
	maxTokenIPs     = 50
	maxTokenExpiry  = 5 * 365 * 24 * time.Hour // en fazla 5 yıl; süresiz için alanı hiç göndermeyin
	tokenDenyWindow = 10 * time.Minute         // aynı reddin denetim kaydı bu aralıkta bir kez yazılır
)

// normalizeCIDR tek bir IP ya da CIDR'ı kanonik biçime çevirir: ağ adresine maskelenir, IPv4-eşlemeli IPv6 IPv4'e
// indirgenir, çıplak IP /32 veya /128 olur. "Tüm adresler" (/0) kısıt sayılmayacağı için reddedilir.
func normalizeCIDR(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 64 {
		return "", errors.New("geçersiz IP veya CIDR: " + clip(raw, 40))
	}
	var pfx netip.Prefix
	if strings.Contains(raw, "/") {
		p, err := netip.ParsePrefix(raw)
		if err != nil {
			return "", errors.New("geçersiz CIDR: " + clip(raw, 40))
		}
		if p.Addr().Is4In6() {
			if p.Bits() < 96 {
				return "", errors.New("IPv4-eşlemeli IPv6 aralığı desteklenmiyor: " + clip(raw, 40))
			}
			p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
		}
		pfx = p
	} else {
		a, err := netip.ParseAddr(raw)
		if err != nil || a.Zone() != "" {
			return "", errors.New("geçersiz IP: " + clip(raw, 40))
		}
		a = a.Unmap()
		pfx = netip.PrefixFrom(a, a.BitLen())
	}
	if !pfx.IsValid() {
		return "", errors.New("geçersiz CIDR: " + clip(raw, 40))
	}
	if pfx.Bits() == 0 {
		return "", errors.New("tüm adresleri kapsayan aralık (/0) kısıt sayılmaz: " + clip(raw, 40))
	}
	return pfx.Masked().String(), nil
}

// normalizeIPList listeyi doğrular, kanonikleştirir ve yinelenenleri atar. Boş liste = kısıt yok.
func normalizeIPList(in []string) ([]string, error) {
	if len(in) > maxTokenIPs {
		return nil, errors.New("en fazla " + strconv.Itoa(maxTokenIPs) + " IP/CIDR girilebilir")
	}
	out := []string{}
	seen := map[string]bool{}
	for _, raw := range in {
		c, err := normalizeCIDR(raw)
		if err != nil {
			return nil, err
		}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out, nil
}

// ipAllowed: ip, listedeki aralıklardan birinde mi. Boş liste kısıtsız demektir (çağıran bunu ayrıca denetler).
// Çözülemeyen istemci adresi ya da bozuk kayıt reddedilir (güvenli varsayılan: red).
func ipAllowed(list []string, ip string) bool {
	a, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return false
	}
	a = a.WithZone("").Unmap()
	for _, c := range list {
		p, err := netip.ParsePrefix(c)
		if err != nil {
			continue
		}
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// parseExpiry RFC 3339 zamanını doğrular: gelecekte ve en çok 5 yıl sonrasında olmalı. Dönüş: unix saniye.
func parseExpiry(v string, now time.Time) (int64, error) {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(v))
	if err != nil {
		return 0, errors.New("son kullanma tarihi RFC 3339 biçiminde olmalı (ör. 2027-01-31T23:59:59Z)")
	}
	if !t.After(now) {
		return 0, errors.New("son kullanma tarihi gelecekte olmalı")
	}
	if t.After(now.Add(maxTokenExpiry)) {
		return 0, errors.New("son kullanma tarihi en fazla 5 yıl sonrası olabilir")
	}
	return t.Unix(), nil
}

// tokenGate: süresi dolmuş ya da izinli IP'ler dışından gelen token isteğini reddeder. (0, "") = geçti.
// İkisi de geçerli bir sırla yapılan istektir (tahmin değil), bu yüzden giriş hız sınırına sayılmaz: yanlış kurulmuş bir
// betik, yöneticinin kendi IP'sinden girişini ya da başka token'ları kilitlememeli. Ret denetim kaydına
// "token.auth.failed" olarak yazılır (aynı ret 10 dakikada bir; kayıt seli olmaz).
func (s *Server) tokenGate(r *http.Request, t *store.Token, ip string) (int, string) {
	if t.ExpiredAt(time.Now()) {
		s.tokenDenied(r, t, ip, "süresi doldu")
		return http.StatusUnauthorized, "token süresi dolmuş"
	}
	if len(t.AllowedIPs) > 0 && !ipAllowed(t.AllowedIPs, ip) {
		s.tokenDenied(r, t, ip, "izinli IP listesi dışında")
		return http.StatusForbidden, "bu token bu IP adresinden kullanılamaz"
	}
	return 0, ""
}

func (s *Server) tokenDenied(r *http.Request, t *store.Token, ip, reason string) {
	key := strconv.FormatInt(t.ID, 10) + "|" + reason + "|" + ip
	now := time.Now()
	s.mu.Lock()
	if s.tokDeny == nil {
		s.tokDeny = map[string]time.Time{}
	}
	if len(s.tokDeny) > 1000 {
		for k, at := range s.tokDeny {
			if now.Sub(at) > tokenDenyWindow {
				delete(s.tokDeny, k)
			}
		}
	}
	at, seen := s.tokDeny[key]
	skip := (seen && now.Sub(at) < tokenDenyWindow) || len(s.tokDeny) > 10000
	if !skip {
		s.tokDeny[key] = now
	}
	s.mu.Unlock()
	if !skip {
		s.auditAs(r, "token:"+clip(t.Name, 60), "token.auth.failed", reason)
	}
}

// tokenResources: izin matrisi katalogu ve istek yapanın görünen IP'si (arayüz "IP'mi ekle" için kullanır).
func (s *Server) tokenResources(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"resources":   permCatalog,
		"levels":      []string{"none", "read", "write"},
		"client_ip":   s.clientIP(r),
		"trust_proxy": s.TrustProxy,
		"max_ips":     maxTokenIPs,
	})
}

// updateToken token'ın son kullanma tarihini, IP kısıtını ve (özel token için) izin matrisini değiştirir.
// Alan yoksa dokunulmaz; expires_at "" süre sınırını, allowed_ips [] IP kısıtını kaldırır.
func (s *Server) updateToken(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "geçersiz id")
		return
	}
	var b struct {
		ExpiresAt  *string           `json:"expires_at"`
		AllowedIPs *[]string         `json:"allowed_ips"`
		Perms      map[string]string `json:"perms"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if b.ExpiresAt == nil && b.AllowedIPs == nil && b.Perms == nil {
		writeErr(w, 400, "değiştirilecek alan yok (expires_at, allowed_ips, perms)")
		return
	}
	t, err := s.st.TokenByID(id)
	if err != nil {
		writeErr(w, 404, "token bulunamadı")
		return
	}
	var up store.TokenUpdate
	var changes []string
	if b.ExpiresAt != nil {
		var exp int64
		if strings.TrimSpace(*b.ExpiresAt) != "" {
			if exp, err = parseExpiry(*b.ExpiresAt, time.Now()); err != nil {
				writeErr(w, 400, err.Error())
				return
			}
			changes = append(changes, "expires="+time.Unix(exp, 0).UTC().Format(time.RFC3339))
		} else {
			changes = append(changes, "expires=none")
		}
		up.ExpiresUnix = &exp
	}
	if b.AllowedIPs != nil {
		l, err := normalizeIPList(*b.AllowedIPs)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		up.IPs = &l
		changes = append(changes, "ips="+ipSummary(l))
	}
	if b.Perms != nil {
		if t.Scope != "custom" {
			writeErr(w, 400, "izin matrisi yalnızca özel (custom) token'larda değiştirilebilir")
			return
		}
		p, err := normalizePerms(b.Perms)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		up.Perms = &p
		changes = append(changes, "perms:"+strings.TrimSpace(permSummary(p)))
	}
	if err := s.st.UpdateToken(id, up); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, 404, "token bulunamadı")
			return
		}
		writeErr(w, 500, "token güncellenemedi")
		return
	}
	s.audit(r, "token.update", clip(t.Name, 60)+" "+strings.Join(changes, " "))
	nt, err := s.st.TokenByID(id)
	if err != nil {
		writeErr(w, 500, "token okunamadı")
		return
	}
	writeJSON(w, 200, nt)
}

func ipSummary(l []string) string {
	if len(l) == 0 {
		return "none"
	}
	return strings.Join(l, ",")
}
