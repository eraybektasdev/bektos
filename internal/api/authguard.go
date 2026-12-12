package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// ---- istemci adresi (X-Forwarded-For güveni) ----

// proxyHeader: panelin önündeki Caddy'nin her isteğe eklediği paylaşılan sır başlığı.
// Caddy'deki "header_up" istemcinin gönderdiği aynı adlı başlığı ezer; sırrı bilmeyen
// yerel bir süreç (ör. kiracı PHP kodu 127.0.0.1:8443'e doğrudan bağlanınca) bu başlığı
// doğru değerle gönderemez, X-Forwarded-For'u da yok sayılır.
const proxyHeader = "X-Bektos-Proxy"

func peerHost(r *http.Request) string {
	h := r.RemoteAddr
	if i := strings.LastIndex(h, ":"); i > 0 {
		h = h[:i]
	}
	return strings.Trim(h, "[]")
}

func isLoopback(h string) bool {
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// proxyAuthentic: istek, sırrı bilen yapılandırılmış vekilden mi geldi? Sır ayarlı değilse
// hiçbir istek vekil sayılmaz (güvenli varsayılan: X-Forwarded-For yok sayılır).
func (s *Server) proxyAuthentic(r *http.Request) bool {
	if s.ProxySecret == "" {
		return false
	}
	got := r.Header.Get(proxyHeader)
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(s.ProxySecret)) == 1
}

// clientIP: isteği yapan istemcinin adresi. X-Forwarded-For yalnızca TrustProxy açıkken, eş loopback
// ise VE istek paylaşılan vekil sırrını taşıyorsa okunur; değer sağdan sola, güvenilen vekil
// (loopback) atlamaları geçilerek ilk güvenilmeyen adrestir. Sol taraftaki değerler istemcinin
// kendisinin yazabildiği alanlardır, hiçbir zaman kullanılmaz.
func (s *Server) clientIP(r *http.Request) string {
	h := peerHost(r)
	if !s.TrustProxy || !isLoopback(h) || !s.proxyAuthentic(r) {
		return h
	}
	vals := r.Header.Values("X-Forwarded-For")
	var parts []string
	for _, v := range vals {
		parts = append(parts, strings.Split(v, ",")...)
	}
	for i := len(parts) - 1; i >= 0; i-- {
		p := strings.TrimSpace(parts[i])
		if p == "" {
			continue
		}
		if isLoopback(p) {
			continue // güvenilen vekil atlaması (aynı makinedeki Caddy)
		}
		return p // ayrıştırılamayan değer olduğu gibi döner: IP izin listesi onu reddeder
	}
	return h
}

// ---- hız sınırı ----

const (
	failWindow    = 10 * time.Minute
	failIPLimit   = 10 // aynı istemci adresinden (IPv6'da /64) 10 dakikada en çok başarısız deneme
	failUserLimit = 30 // aynı kullanıcı adına (tüm adreslerden) 10 dakikada en çok başarısız deneme
	failSweepAt   = 4096
)

// loginFailAlert: aynı IP'den 10 dakikada bu kadar başarısız deneme olunca bir kez bildirilir.
const loginFailAlert = 5

type limitKey struct {
	key string
	max int
}

// rateIPKey: hız sınırı anahtarı. IPv6 istemciler /64 ağına göre gruplanır (tek bir müşteri
// bağlantısı genelde bütün bir /64'ü kullanır; tam adresle her denemede adres değiştirilebilirdi).
func rateIPKey(ip string) limitKey {
	k := ip
	if p := net.ParseIP(ip); p != nil && p.To4() == nil {
		k = p.Mask(net.CIDRMask(64, 128)).String() + "/64"
	}
	return limitKey{"ip:" + k, failIPLimit}
}

func rateUserKey(name string) limitKey {
	return limitKey{"user:" + strings.ToLower(clip(strings.TrimSpace(name), 64)), failUserLimit}
}

// pruneLocked: süresi geçen kayıtları atar, boşalan anahtarı siler. failMu tutulurken çağrılır.
func (s *Server) pruneLocked(key string, cut time.Time) int {
	l := s.fails[key]
	kept := l[:0]
	for _, t := range l {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(s.fails, key)
		return 0
	}
	s.fails[key] = kept
	return len(kept)
}

func (s *Server) sweepLocked(cut time.Time) {
	if len(s.fails) < failSweepAt {
		return
	}
	for k := range s.fails {
		s.pruneLocked(k, cut)
	}
}

// attempt: tahmin edilebilir bir sırrın (parola, 2FA kodu, kurulum belirteci) bir denemesi için
// ayrılmış hak. Hak, denetimle AYNI kilit altında kaydedilir; böylece eşzamanlı istekler bcrypt
// sürerken sınırı aşamaz. Başarıda ok() hakkı iade eder, başarısızlıkta fail() kaydı bırakır.
type attempt struct {
	s    *Server
	ip   string
	keys []limitKey
	at   time.Time
	done bool
}

// reserve: anahtarların hiçbiri sınırda değilse her birine bir deneme yazar ve hakkı döner.
func (s *Server) reserve(ip string, extra ...limitKey) (*attempt, bool) {
	keys := append([]limitKey{rateIPKey(ip)}, extra...)
	now := time.Now()
	cut := now.Add(-failWindow)
	s.failMu.Lock()
	defer s.failMu.Unlock()
	s.sweepLocked(cut)
	for _, k := range keys {
		if s.pruneLocked(k.key, cut) >= k.max {
			return nil, false
		}
	}
	for _, k := range keys {
		s.fails[k.key] = append(s.fails[k.key], now)
	}
	return &attempt{s: s, ip: ip, keys: keys, at: now}, true
}

// ok: deneme başarılı (ya da hiç tahmin yapılmadı): ayrılan hak geri verilir.
func (a *attempt) ok() {
	if a == nil || a.done {
		return
	}
	a.done = true
	a.s.failMu.Lock()
	defer a.s.failMu.Unlock()
	for _, k := range a.keys {
		l := a.s.fails[k.key]
		for i, t := range l {
			if t.Equal(a.at) {
				l = append(l[:i], l[i+1:]...)
				break
			}
		}
		if len(l) == 0 {
			delete(a.s.fails, k.key)
		} else {
			a.s.fails[k.key] = l
		}
	}
}

// fail: deneme başarısız: ayrılan hak sayılmış olarak kalır.
func (a *attempt) fail() {
	if a == nil || a.done {
		return
	}
	a.done = true
	a.s.failMu.Lock()
	n := a.s.pruneLocked(a.keys[0].key, time.Now().Add(-failWindow))
	a.s.failMu.Unlock()
	a.s.failAlert(a.ip, n)
}

// rateLimited: yalnız okuyan denetim. Tahmin edilemeyen sırlar (256 bit API token'ı, webhook sırrı)
// için kullanılır: orada denetim ile kayıt arasındaki yarış bir şey kazandırmaz, geçerli isteklerin
// eşzamanlı çalışabilmesi daha önemlidir. Parola/kod gibi tahmin edilebilir sırlar reserve kullanır.
func (s *Server) rateLimited(ip string) bool {
	k := rateIPKey(ip)
	s.failMu.Lock()
	defer s.failMu.Unlock()
	return s.pruneLocked(k.key, time.Now().Add(-failWindow)) >= k.max
}

// recordFail: rateLimited ile birlikte kullanılan başarısız deneme kaydı.
func (s *Server) recordFail(ip string) {
	k := rateIPKey(ip)
	now := time.Now()
	s.failMu.Lock()
	s.sweepLocked(now.Add(-failWindow))
	s.pruneLocked(k.key, now.Add(-failWindow))
	s.fails[k.key] = append(s.fails[k.key], now)
	n := len(s.fails[k.key])
	s.failMu.Unlock()
	s.failAlert(ip, n)
}

func (s *Server) failAlert(ip string, n int) {
	if n == loginFailAlert {
		s.emit(Event{Kind: "login_failed", Level: "warn",
			Title: fmt.Sprintf("Çok sayıda başarısız giriş denemesi: %s", clip(ip, 45)),
			Body:  fmt.Sprintf("Son 10 dakikada %d başarısız giriş ya da geçersiz token denemesi. %d denemede bu adres geçici olarak engellenir.", n, failIPLimit)})
	}
}

// ---- ilk kurulum belirteci ----

// EnsureSetupToken: hiç kullanıcı yoksa ve belirteç dosyası yoksa rastgele tek kullanımlık bir
// kurulum belirteci oluşturur (0600). Kullanıcı varsa kalmış eski dosyayı siler. Oluşturduysa true.
func (s *Server) EnsureSetupToken() (bool, error) {
	if s.SetupTokenFile == "" {
		return false, errors.New("kurulum belirteci dosyası ayarlı değil")
	}
	n, err := s.st.UserCount()
	if err != nil {
		return false, err
	}
	if n > 0 {
		if err := os.Remove(s.SetupTokenFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		return false, nil
	}
	if b, err := os.ReadFile(s.SetupTokenFile); err == nil && strings.TrimSpace(string(b)) != "" {
		return false, nil
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return false, err
	}
	_ = os.Remove(s.SetupTokenFile) // boş dosya kalmışsa
	f, err := os.OpenFile(s.SetupTokenFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return false, err
	}
	if _, err := f.WriteString(hex.EncodeToString(buf) + "\n"); err != nil {
		f.Close()
		return false, err
	}
	return true, f.Close()
}

// checkSetupToken: kurulum belirteci denetimi. SetupTokenFile boşsa (yalnız gömülü kullanım/testler;
// paneld her zaman ayarlar) belirteç istenmez. Sonuç 0 ise geçti; değilse HTTP kodu ve mesaj.
func (s *Server) checkSetupToken(r *http.Request, given string) (int, string) {
	if s.SetupTokenFile == "" {
		return 0, ""
	}
	a, ok := s.reserve(s.clientIP(r))
	if !ok {
		return 429, "çok fazla deneme, 10 dakika sonra tekrar deneyin"
	}
	b, err := os.ReadFile(s.SetupTokenFile)
	want := strings.TrimSpace(string(b))
	if err != nil || want == "" {
		a.ok()
		return 403, "kurulum belirteci sunucuda bulunamadı; paneli yeniden başlatın (belirteç yeniden oluşturulur)"
	}
	given = strings.TrimSpace(given)
	if given == "" || subtle.ConstantTimeCompare([]byte(given), []byte(want)) != 1 {
		a.fail()
		return 403, "kurulum belirteci hatalı: sunucudaki kurulum belirteci dosyasına bakın"
	}
	a.ok()
	return 0, ""
}
