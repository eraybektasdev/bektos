package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

const testProxySecret = "test-proxy-secret-0123456789"

func newGuardServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := New(st, sites.DryRun{})
	return s, s.Handler()
}

func doFrom(h http.Handler, method, path, body, remote string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.RemoteAddr = remote
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

// API--GUV-2 / KURU-GUV-1 / KURU-SAG-5: ilk yönetici yalnız kurulum belirteciyle oluşturulur.
// Gerçek dosya sistemi kullanılır (belirteç dosyası, izinleri ve silinmesi).
func TestSetupRequiresToken(t *testing.T) {
	s, h := newGuardServer(t)
	s.SetupTokenFile = filepath.Join(t.TempDir(), "setup-token")
	made, err := s.EnsureSetupToken()
	if err != nil || !made {
		t.Fatalf("belirteç oluşturulmalı: %v %v", made, err)
	}
	fi, err := os.Stat(s.SetupTokenFile)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("belirteç dosyası 0600 olmalı: %v %v", fi, err)
	}
	raw, _ := os.ReadFile(s.SetupTokenFile)
	tok := strings.TrimSpace(string(raw))
	if len(tok) < 32 {
		t.Fatalf("belirteç kısa: %q", tok)
	}
	if again, _ := s.EnsureSetupToken(); again {
		t.Fatal("var olan belirteç yeniden üretilmemeli")
	}
	if rr := do(t, h, "GET", "/api/v1/setup", "", nil); !strings.Contains(rr.Body.String(), `"token_required":true`) {
		t.Fatalf("GET setup token_required göstermeli: %s", rr.Body)
	}
	body := func(tk string) string {
		return fmt.Sprintf(`{"username":"admin","password":"correct-horse-battery","setup_token":%q}`, tk)
	}
	if rr := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil); rr.Code != 403 {
		t.Fatalf("belirteçsiz setup 403 olmalı: %d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "POST", "/api/v1/setup", body("yanlis"), nil); rr.Code != 403 {
		t.Fatalf("yanlış belirteç 403 olmalı: %d", rr.Code)
	}
	if n, _ := s.st.UserCount(); n != 0 {
		t.Fatal("reddedilen setup kullanıcı oluşturmamalı")
	}
	if rr := do(t, h, "POST", "/api/v1/setup", body(tok), nil); rr.Code != 201 {
		t.Fatalf("doğru belirteç 201: %d %s", rr.Code, rr.Body)
	}
	if _, err := os.Stat(s.SetupTokenFile); !os.IsNotExist(err) {
		t.Fatalf("kurulumdan sonra belirteç silinmeli: %v", err)
	}
	if rr := do(t, h, "POST", "/api/v1/setup", body(tok), nil); rr.Code != 409 {
		t.Fatalf("ikinci setup 409: %d", rr.Code)
	}
	// Kullanıcı varken kalmış eski dosya açılışta silinir, yenisi üretilmez.
	_ = os.WriteFile(s.SetupTokenFile, []byte("eski\n"), 0o600)
	if made, err := s.EnsureSetupToken(); made || err != nil {
		t.Fatalf("kullanıcı varken üretilmemeli: %v %v", made, err)
	}
	if _, err := os.Stat(s.SetupTokenFile); !os.IsNotExist(err) {
		t.Fatal("kullanıcı varken eski belirteç silinmeli")
	}
}

// Belirteç tahmini de hız sınırına takılır; belirteç dosyası yoksa setup açılmaz.
func TestSetupTokenRateLimitedAndMissingFile(t *testing.T) {
	s, h := newGuardServer(t)
	s.SetupTokenFile = filepath.Join(t.TempDir(), "setup-token")
	if rr := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery","setup_token":"x"}`, nil); rr.Code != 403 {
		t.Fatalf("dosya yokken setup 403: %d", rr.Code)
	}
	if _, err := s.EnsureSetupToken(); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(s.SetupTokenFile)
	for i := 0; i < failIPLimit; i++ {
		do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery","setup_token":"yanlis"}`, nil)
	}
	b := fmt.Sprintf(`{"username":"admin","password":"correct-horse-battery","setup_token":%q}`, strings.TrimSpace(string(raw)))
	if rr := do(t, h, "POST", "/api/v1/setup", b, nil); rr.Code != 429 {
		t.Fatalf("10 yanlış belirteçten sonra 429: %d", rr.Code)
	}
}

// API--GUV-1: loopback'ten gelen sahte X-Forwarded-For, vekil sırrı olmadan yok sayılır.
func TestClientIPRequiresProxySecret(t *testing.T) {
	s := &Server{TrustProxy: true}
	mk := func(remote, xff, secret string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		r.Header.Set("X-Forwarded-For", xff)
		if secret != "" {
			r.Header.Set(proxyHeader, secret)
		}
		return r
	}
	// sır yapılandırılmamış: TrustProxy açık olsa da başlık okunmaz (güvenli varsayılan)
	if got := s.clientIP(mk("127.0.0.1:5000", "203.0.113.7", "herhangi")); got != "127.0.0.1" {
		t.Fatalf("sır ayarlı değilken XFF okunmamalı: %s", got)
	}
	s.ProxySecret = testProxySecret
	// kiracı süreci 127.0.0.1:8443'e doğrudan bağlanıp kendi XFF'sini yollar: sır yok/yanlış
	if got := s.clientIP(mk("127.0.0.1:5000", "203.0.113.7", "")); got != "127.0.0.1" {
		t.Fatalf("sırsız XFF okunmamalı: %s", got)
	}
	if got := s.clientIP(mk("127.0.0.1:5000", "203.0.113.7", "yanlis-sir")); got != "127.0.0.1" {
		t.Fatalf("yanlış sırla XFF okunmamalı: %s", got)
	}
	// gerçek vekil: sağdan ilk güvenilmeyen (loopback atlamaları geçilir)
	if got := s.clientIP(mk("127.0.0.1:5000", "6.6.6.6, 9.9.9.9, 127.0.0.1", testProxySecret)); got != "9.9.9.9" {
		t.Fatalf("sağdan ilk güvenilmeyen 9.9.9.9 olmalı: %s", got)
	}
	if got := s.clientIP(mk("127.0.0.1:5000", "::1", testProxySecret)); got != "127.0.0.1" {
		t.Fatalf("yalnız vekil atlaması varsa eş adresi: %s", got)
	}
	// loopback olmayan eş sırrı bilse de vekil sayılmaz
	if got := s.clientIP(mk("198.51.100.4:5000", "9.9.9.9", testProxySecret)); got != "198.51.100.4" {
		t.Fatalf("loopback olmayan eş: %s", got)
	}
}

// Sahte XFF ile hız sınırı aşılamaz: sırsız istekler aynı (eş) adrese sayılır.
func TestSpoofedXFFDoesNotBypassLoginLimit(t *testing.T) {
	s, h := newGuardServer(t)
	s.TrustProxy = true
	s.ProxySecret = testProxySecret
	for i := 0; i < failIPLimit; i++ {
		hdr := map[string]string{"X-Forwarded-For": fmt.Sprintf("203.0.113.%d", i+1)}
		doFrom(h, "POST", "/api/v1/login", fmt.Sprintf(`{"username":"u%d","password":"yanlis-parola-1"}`, i), "127.0.0.1:4000", hdr)
	}
	hdr := map[string]string{"X-Forwarded-For": "203.0.113.200"}
	if rr := doFrom(h, "POST", "/api/v1/login", `{"username":"baska","password":"yanlis-parola-1"}`, "127.0.0.1:4000", hdr); rr.Code != 429 {
		t.Fatalf("sahte XFF ile sınır aşılmamalı: %d", rr.Code)
	}
}

// API--GUV-3 / API--SAG-3: eşzamanlı yanlış girişler sınırdan fazla parola denemesi yapamaz.
func TestLoginRateLimitAtomic(t *testing.T) {
	s, h := newGuardServer(t)
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct-horse-battery"), bcrypt.MinCost)
	if _, err := s.st.CreateUser("admin", string(hash), "admin"); err != nil {
		t.Fatal(err)
	}
	const n = 40
	var wg sync.WaitGroup
	start := make(chan struct{})
	codes := make([]int, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			codes[i] = doFrom(h, "POST", "/api/v1/login", `{"username":"admin","password":"yanlis-parola-1"}`, "198.51.100.9:1", nil).Code
		}(i)
	}
	close(start)
	wg.Wait()
	tried := 0
	for _, c := range codes {
		switch c {
		case 401:
			tried++
		case 429:
		default:
			t.Fatalf("beklenmeyen kod %d", c)
		}
	}
	if tried > failIPLimit {
		t.Fatalf("eşzamanlı %d istekten %d tanesi parola denedi; en çok %d olmalı", n, tried, failIPLimit)
	}
}

// Kullanıcı adı başına sınır: çok adresten tek hesaba deneme durur, başka hesap etkilenmez.
func TestLoginPerUserLimit(t *testing.T) {
	_, h := newGuardServer(t)
	for i := 0; i < failUserLimit; i++ {
		rr := doFrom(h, "POST", "/api/v1/login", `{"username":"Admin","password":"yanlis-parola-1"}`, fmt.Sprintf("10.1.%d.%d:1", i/200, i%200+1), nil)
		if rr.Code != 401 {
			t.Fatalf("deneme %d: %d", i, rr.Code)
		}
	}
	if rr := doFrom(h, "POST", "/api/v1/login", `{"username":"admin","password":"yanlis-parola-1"}`, "10.9.9.9:1", nil); rr.Code != 429 {
		t.Fatalf("kullanıcı sınırı (büyük/küçük harf duyarsız) 429 olmalı: %d", rr.Code)
	}
	if rr := doFrom(h, "POST", "/api/v1/login", `{"username":"baska","password":"yanlis-parola-1"}`, "10.9.9.9:1", nil); rr.Code != 401 {
		t.Fatalf("başka hesap etkilenmemeli: %d", rr.Code)
	}
}

// API--GUV-4 / API--SAG-5 (küçük): IPv6 /64 tek anahtar; başarılı istek kayıt bırakmaz.
func TestRateLimitIPv6PrefixAndCleanup(t *testing.T) {
	_, h := newGuardServer(t)
	for i := 0; i < failIPLimit; i++ {
		doFrom(h, "POST", "/api/v1/login", fmt.Sprintf(`{"username":"u%d","password":"yanlis-parola-1"}`, i), fmt.Sprintf("[2001:db8:1:2::%x]:1", i+1), nil)
	}
	if rr := doFrom(h, "POST", "/api/v1/login", `{"username":"z","password":"yanlis-parola-1"}`, "[2001:db8:1:2:ffff::1]:1", nil); rr.Code != 429 {
		t.Fatalf("aynı /64'ten 429 olmalı: %d", rr.Code)
	}
	if rr := doFrom(h, "POST", "/api/v1/login", `{"username":"z","password":"yanlis-parola-1"}`, "[2001:db8:1:3::1]:1", nil); rr.Code != 401 {
		t.Fatalf("başka /64 etkilenmemeli: %d", rr.Code)
	}

	s2, h2 := newGuardServer(t)
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct-horse-battery"), bcrypt.MinCost)
	if _, err := s2.st.CreateUser("admin", string(hash), "admin"); err != nil {
		t.Fatal(err)
	}
	if rr := doFrom(h2, "POST", "/api/v1/login", `{"username":"admin","password":"correct-horse-battery"}`, "198.51.100.20:1", nil); rr.Code != 200 {
		t.Fatalf("giriş: %d %s", rr.Code, rr.Body)
	}
	s2.failMu.Lock()
	left := len(s2.fails)
	s2.failMu.Unlock()
	if left != 0 {
		t.Fatalf("başarılı giriş hız sınırı haritasında kayıt bırakmamalı: %d", left)
	}
	// salt okuyan denetim (token yolu) boş anahtar bırakmaz
	s2.rateLimited("198.51.100.21")
	if len(s2.fails) != 0 {
		t.Fatalf("rateLimited boş anahtar bırakmamalı: %d", len(s2.fails))
	}
}
