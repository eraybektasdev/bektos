package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

func TestNormalizeCIDR(t *testing.T) {
	ok := map[string]string{
		"203.0.113.5": "203.0.113.5/32", " 203.0.113.5 ": "203.0.113.5/32", "10.1.2.3/8": "10.0.0.0/8", "192.168.1.0/24": "192.168.1.0/24",
		"2001:db8::1": "2001:db8::1/128", "2001:db8:abcd::7/32": "2001:db8::/32", "::ffff:1.2.3.4": "1.2.3.4/32", "::ffff:1.2.3.4/120": "1.2.3.0/24",
		"0.0.0.0/1": "0.0.0.0/1",
	}
	for in, want := range ok {
		if got, err := normalizeCIDR(in); err != nil || got != want {
			t.Errorf("%q -> %q, %v (beklenen %q)", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "  ", "abc", "1.2.3", "1.2.3.4/33", "1.2.3.4/-1", "1.2.3.4/", "0.0.0.0/0", "::/0", "::ffff:0:0/0", "::ffff:1.2.3.4/64",
		"fe80::1%eth0", "1.2.3.4 5.6.7.8", "1.2.3.4,5.6.7.8", "300.1.1.1", strings.Repeat("1", 70), "*", "1.2.3.4/24/8"} {
		if got, err := normalizeCIDR(bad); err == nil {
			t.Errorf("%q kabul edildi: %q", bad, got)
		}
	}
	if l, err := normalizeIPList([]string{"1.2.3.4", "1.2.3.4/32", "10.0.0.9/8"}); err != nil || len(l) != 2 {
		t.Errorf("yinelenen atılmalı: %v %v", l, err)
	}
	many := make([]string, maxTokenIPs+1)
	for i := range many {
		many[i] = "10.0.0." + string(rune('0'+i%10)) + "/32"
	}
	if _, err := normalizeIPList(many); err == nil {
		t.Error("üst sınır aşıldı ama kabul edildi")
	}
}

func TestIPAllowed(t *testing.T) {
	l := []string{"203.0.113.0/24", "2001:db8::/32", "198.51.100.7/32"}
	for ip, want := range map[string]bool{
		"203.0.113.9": true, "203.0.114.9": false, "198.51.100.7": true, "198.51.100.8": false, "2001:db8:1::5": true, "2001:db9::1": false,
		"::ffff:203.0.113.9": true, "::ffff:203.0.114.9": false, "": false, "garip": false, "203.0.113.9,1.1.1.1": false, "fe80::1%eth0": false,
	} {
		if got := ipAllowed(l, ip); got != want {
			t.Errorf("ipAllowed(%q) = %v", ip, got)
		}
	}
	if ipAllowed(nil, "203.0.113.9") {
		t.Error("boş liste ipAllowed için red (kısıtsızlığı çağıran ayrıca denetler)")
	}
	if ipAllowed([]string{"bozuk", "203.0.113.0/24"}, "198.51.100.7") || !ipAllowed([]string{"bozuk", "203.0.113.0/24"}, "203.0.113.1") {
		t.Error("bozuk kayıt atlanmalı, kalanlar çalışmalı")
	}
}

func TestParseExpiry(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	if v, err := parseExpiry("2026-06-01T12:00:01Z", now); err != nil || v != now.Add(time.Second).Unix() {
		t.Errorf("gelecek: %v %v", v, err)
	}
	if v, err := parseExpiry("2026-12-31T23:59:59+03:00", now); err != nil || v == 0 {
		t.Errorf("saat dilimi: %v %v", v, err)
	}
	for _, bad := range []string{"", "yarın", "2026-12-31", "2026-06-01T12:00:00Z", "2020-01-01T00:00:00Z", "2032-01-01T00:00:00Z", "1780315200"} {
		if _, err := parseExpiry(bad, now); err == nil {
			t.Errorf("%q kabul edildi", bad)
		}
	}
}

func TestPermCatalogAndNormalize(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range permCatalog {
		if p.Key == "" || p.Label == "" || p.Paths == "" || seen[p.Key] || !validResource(p.Key) {
			t.Errorf("katalog girdisi bozuk: %+v", p)
		}
		seen[p.Key] = true
	}
	// katalogdaki her kaynağa en az bir yol eşlenmeli ve yönetim uçları katalogda olmamalı
	reached := map[string]bool{}
	for _, p := range []string{"/api/v1/sites", "/api/v1/sites/1/files", "/api/v1/sites/1/db", "/api/v1/sites/1/backups", "/api/v1/security", "/api/v1/firewall",
		"/api/v1/mail", "/api/v1/dns", "/api/v1/apps", "/api/v1/system"} {
		reached[resourceOf(p)] = true
	}
	for _, p := range permCatalog {
		if !reached[p.Key] {
			t.Errorf("%s kaynağına eşlenen yol yok", p.Key)
		}
	}
	for _, k := range []string{"users", "tokens", "assistant", "password", "2fa", "open", ""} {
		if validResource(k) {
			t.Errorf("%q kaynak olamaz", k)
		}
	}
	if m, err := normalizePerms(map[string]string{"sites": "read", "files": "none", "dns": "write"}); err != nil || len(m) != 2 || m["files"] != "" {
		t.Errorf("none atılmalı: %v %v", m, err)
	}
	for _, bad := range []map[string]string{nil, {}, {"sites": "none"}, {"users": "write"}, {"sites": "admin"}, {"sites": ""}, {"": "read"}} {
		if _, err := normalizePerms(bad); err == nil {
			t.Errorf("%v kabul edildi", bad)
		}
	}
}

// bearerFrom: belirli istemci adresi (ve isteğe bağlı X-Forwarded-For) ile token isteği.
func bearerFrom(h http.Handler, method, path, body, token, remote, xff string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.RemoteAddr = remote
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
		req.Header.Set(proxyHeader, testProxySecret) // Caddy'nin eklediği paylaşılan sır (ProxySecret ayarlı testlerde geçerli)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

type tokenEnv struct {
	t  *testing.T
	st *store.Store
	s  *Server
	h  http.Handler
	ck []*http.Cookie
}

func newTokenEnv(t *testing.T) *tokenEnv {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, sites.DryRun{})
	h := s.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	return &tokenEnv{t, st, s, h, ck}
}

func (e *tokenEnv) mk(body string, want int) (string, int64) {
	e.t.Helper()
	rr := do(e.t, e.h, "POST", "/api/v1/tokens", body, e.ck)
	if rr.Code != want {
		e.t.Fatalf("%s -> %d %s", body, rr.Code, rr.Body)
	}
	var out struct {
		Token string
		Info  struct{ ID int64 }
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	return out.Token, out.Info.ID
}

func (e *tokenEnv) patch(id int64, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("PATCH", "/api/v1/tokens/"+fmtInt(id), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for _, c := range e.ck {
		req.AddCookie(c)
	}
	rr := httptest.NewRecorder()
	e.h.ServeHTTP(rr, req)
	return rr
}

func fmtInt(i int64) string { return strconv.FormatInt(i, 10) }

func (e *tokenEnv) auditText() string {
	return do(e.t, e.h, "GET", "/api/v1/audit", "", e.ck).Body.String()
}

func TestTokenExpiry(t *testing.T) {
	e := newTokenEnv(t)
	soon := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	for _, bad := range []string{
		`{"name":"x","scope":"read","expires_at":"yarın"}`,
		`{"name":"x","scope":"read","expires_at":"2020-01-01T00:00:00Z"}`,
		`{"name":"x","scope":"read","expires_at":"` + time.Now().Add(6*365*24*time.Hour).UTC().Format(time.RFC3339) + `"}`,
		`{"name":"x","scope":"read","expires_at":"` + time.Now().Add(-time.Second).UTC().Format(time.RFC3339) + `"}`,
	} {
		e.mk(bad, 400)
	}
	tok, id := e.mk(`{"name":"gecici","scope":"full","expires_at":"`+soon+`"}`, 201)
	forever, _ := e.mk(`{"name":"suresiz","scope":"read"}`, 201)
	if rr := bearer(e.h, "GET", "/api/v1/sites", "", tok); rr.Code != 200 {
		t.Fatalf("süresi dolmamış token çalışmalı: %d", rr.Code)
	}
	lst := do(t, e.h, "GET", "/api/v1/tokens", "", e.ck).Body.String()
	if !strings.Contains(lst, `"expires_at"`) || strings.Contains(lst, `"expired":true`) || strings.Contains(lst, tok) {
		t.Fatalf("liste: %s", lst)
	}

	// süre dolar: 401, kullanım zamanı güncellenmez, denetime tek kayıt düşer (tekrar tekrar değil)
	past := time.Now().Add(-time.Minute).Unix()
	if err := e.st.UpdateToken(id, store.TokenUpdate{ExpiresUnix: &past}); err != nil {
		t.Fatal(err)
	}
	before, _ := e.st.TokenByID(id)
	for i := 0; i < 5; i++ {
		rr := bearer(e.h, "GET", "/api/v1/sites", "", tok)
		if rr.Code != 401 || !strings.Contains(rr.Body.String(), "süresi dolmuş") {
			t.Fatalf("dolmuş token 401: %d %s", rr.Code, rr.Body)
		}
	}
	// geçerli bir sır olduğu için hız sınırına sayılmaz: 5 deneme sonra bile süresiz token çalışır
	if rr := bearer(e.h, "GET", "/api/v1/sites", "", forever); rr.Code != 200 {
		t.Fatalf("diğer token etkilenmemeli: %d", rr.Code)
	}
	// hiçbir uç dolmuş token'a açık değil: yazma, kapsam dışı ve açık uçlar da 401
	for _, c := range []struct{ m, p string }{{"POST", "/api/v1/sites"}, {"GET", "/api/v1/me"}, {"GET", "/api/v1/tokens"}, {"GET", "/api/v1/system"}} {
		if rr := bearer(e.h, c.m, c.p, `{}`, tok); rr.Code != 401 {
			t.Errorf("dolmuş token %s %s: %d", c.m, c.p, rr.Code)
		}
	}
	after, _ := e.st.TokenByID(id)
	if !after.LastUsed.Equal(before.LastUsed) {
		t.Errorf("reddedilen istek son kullanımı güncellememeli: %v -> %v", before.LastUsed, after.LastUsed)
	}
	if n := strings.Count(e.auditText(), "token.auth.failed"); n != 1 {
		t.Errorf("dolmuş token denetim kaydı bir kez yazılmalı: %d\n%s", n, e.auditText())
	}
	if !strings.Contains(do(t, e.h, "GET", "/api/v1/tokens", "", e.ck).Body.String(), `"expired":true`) {
		t.Error("liste dolmuş token'ı işaretlemeli")
	}

	// uzatma (PATCH): geçmiş/bozuk reddedilir; geçerli tarih token'ı yeniden açar; "" süreyi kaldırır
	for _, bad := range []string{`{"expires_at":"2020-01-01T00:00:00Z"}`, `{"expires_at":"x"}`, `{}`, `{"bilinmeyen":1}`} {
		if rr := e.patch(id, bad); rr.Code != 400 {
			t.Errorf("PATCH %s: %d", bad, rr.Code)
		}
	}
	if rr := bearer(e.h, "GET", "/api/v1/sites", "", tok); rr.Code != 401 {
		t.Fatalf("reddedilen PATCH süreyi uzatmamalı: %d", rr.Code)
	}
	if rr := e.patch(id, `{"expires_at":"`+soon+`"}`); rr.Code != 200 || !strings.Contains(rr.Body.String(), `"expires_at"`) {
		t.Fatalf("PATCH uzatma: %d %s", rr.Code, rr.Body)
	}
	if rr := bearer(e.h, "GET", "/api/v1/sites", "", tok); rr.Code != 200 {
		t.Fatalf("uzatılan token çalışmalı: %d", rr.Code)
	}
	if rr := e.patch(id, `{"expires_at":""}`); rr.Code != 200 || strings.Contains(rr.Body.String(), `"expires_at"`) {
		t.Fatalf("süre kaldırma: %d %s", rr.Code, rr.Body)
	}
	if rr := e.patch(9999, `{"expires_at":""}`); rr.Code != 404 {
		t.Errorf("olmayan token 404: %d", rr.Code)
	}
	if a := e.auditText(); !strings.Contains(a, "token.update") || !strings.Contains(a, "expires=none") {
		t.Errorf("güncelleme denetime yazılmalı: %s", a)
	}
}

func TestTokenIPRestriction(t *testing.T) {
	e := newTokenEnv(t)
	for _, bad := range []string{`"abc"`, `"0.0.0.0/0"`, `"::/0"`, `"1.2.3.4/40"`, `""`} {
		e.mk(`{"name":"x","scope":"read","allowed_ips":[`+bad+`]}`, 400)
	}
	e.mk(`{"name":"x","scope":"read","allowed_ips":"1.2.3.4"}`, 400) // liste olmalı
	tok, id := e.mk(`{"name":"ofis","scope":"full","allowed_ips":["203.0.113.0/24","2001:db8::/32","198.51.100.7"]}`, 201)
	open, _ := e.mk(`{"name":"acik","scope":"read"}`, 201)
	empty, _ := e.mk(`{"name":"bos","scope":"read","allowed_ips":[]}`, 201) // boş liste = kısıt yok

	const in4, out4 = "203.0.113.50:4000", "192.0.2.1:4000"
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, in4, ""); rr.Code != 200 {
		t.Fatalf("izinli IPv4: %d %s", rr.Code, rr.Body)
	}
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, "[2001:db8:5::1]:4000", ""); rr.Code != 200 {
		t.Fatalf("izinli IPv6: %d %s", rr.Code, rr.Body)
	}
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, "198.51.100.7:1", ""); rr.Code != 200 {
		t.Fatalf("tek IP: %d", rr.Code)
	}
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, out4, ""); rr.Code != 403 || !strings.Contains(rr.Body.String(), "IP adresinden") {
		t.Fatalf("izinsiz IP 403: %d %s", rr.Code, rr.Body)
	}
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, "[2001:db9::1]:4000", ""); rr.Code != 403 {
		t.Fatalf("izinsiz IPv6 403: %d", rr.Code)
	}
	// reddedilen istek ayrıntı sızdırmaz: var olmayan / yasak yollar da aynı 403'ü alır, açık uç dahil
	for _, p := range []string{"/api/v1/me", "/api/v1/tokens", "/api/v1/sites/999/files"} {
		if rr := bearerFrom(e.h, "GET", p, "", tok, out4, ""); rr.Code != 403 || !strings.Contains(rr.Body.String(), "IP adresinden") {
			t.Errorf("%s izinsiz IP: %d %s", p, rr.Code, rr.Body)
		}
	}
	// kısıtsız ve boş listeli token her IP'den çalışır
	for _, tk := range []string{open, empty} {
		if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tk, out4, ""); rr.Code != 200 {
			t.Errorf("kısıtsız token: %d", rr.Code)
		}
	}
	// X-Forwarded-For güvenilmediğinde (TrustProxy kapalı) hiçbir etkisi yok: sahte başlık izin vermez
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, out4, "203.0.113.50"); rr.Code != 403 {
		t.Fatalf("güvenilmeyen X-Forwarded-For izin vermemeli: %d", rr.Code)
	}
	// ve izinli adresten gelen istek sahte başlıkla reddedilmez
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, in4, "192.0.2.1"); rr.Code != 200 {
		t.Fatalf("güvenilmeyen X-Forwarded-For yok sayılmalı: %d", rr.Code)
	}
	// denetim: ret kaydı IP ile yazılır, aynı ret tekrar tekrar yazılmaz
	a := e.auditText()
	if n := strings.Count(a, "token.auth.failed"); n < 1 || !strings.Contains(a, "token:ofis") || !strings.Contains(a, "192.0.2.1") {
		t.Errorf("IP reddi denetime yazılmalı: %s", a)
	}
	if a := e.auditText(); strings.Count(a, `"izinli IP listesi dışında","ip":"192.0.2.1"`) != 1 {
		t.Errorf("aynı ret çoğaltılmamalı: %s", a)
	}

	// IP kısıtı PATCH ile değişir / kalkar; geçersiz değer mevcut kısıtı bozmaz
	if rr := e.patch(id, `{"allowed_ips":["bozuk"]}`); rr.Code != 400 {
		t.Fatalf("bozuk PATCH: %d", rr.Code)
	}
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, out4, ""); rr.Code != 403 {
		t.Fatalf("reddedilen PATCH kısıtı gevşetmemeli: %d", rr.Code)
	}
	if rr := e.patch(id, `{"allowed_ips":["192.0.2.0/24"]}`); rr.Code != 200 || !strings.Contains(rr.Body.String(), "192.0.2.0/24") {
		t.Fatalf("PATCH IP: %d %s", rr.Code, rr.Body)
	}
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, out4, ""); rr.Code != 200 {
		t.Fatalf("yeni IP çalışmalı: %d", rr.Code)
	}
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, in4, ""); rr.Code != 403 {
		t.Fatalf("eski IP artık reddedilmeli: %d", rr.Code)
	}
	if rr := e.patch(id, `{"allowed_ips":[]}`); rr.Code != 200 || strings.Contains(rr.Body.String(), "allowed_ips") {
		t.Fatalf("PATCH kısıt kaldırma: %d %s", rr.Code, rr.Body)
	}
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, "8.8.8.8:1", ""); rr.Code != 200 {
		t.Fatalf("kısıt kalkınca her IP: %d", rr.Code)
	}
}

func TestTokenIPBehindTrustedProxy(t *testing.T) {
	e := newTokenEnv(t)
	e.s.TrustProxy = true
	e.s.ProxySecret = testProxySecret
	tok, _ := e.mk(`{"name":"ofis","scope":"read","allowed_ips":["203.0.113.9"]}`, 201)
	// Caddy önde: eş yerel (loopback), gerçek istemci X-Forwarded-For'un en sağındaki değer
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, "127.0.0.1:5000", "203.0.113.9"); rr.Code != 200 {
		t.Fatalf("proxy ardında izinli istemci: %d", rr.Code)
	}
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, "127.0.0.1:5000", "198.51.100.1"); rr.Code != 403 {
		t.Fatalf("proxy ardında izinsiz istemci: %d", rr.Code)
	}
	// istemcinin kendi eklediği sol değer sahte: en sağdaki (proxy'nin eklediği) geçerlidir
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, "127.0.0.1:5000", "203.0.113.9, 198.51.100.1"); rr.Code != 403 {
		t.Fatalf("sol (sahte) X-Forwarded-For değeri izin vermemeli: %d", rr.Code)
	}
	// eş loopback değilse başlık hiç dikkate alınmaz
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, "192.0.2.77:5000", "203.0.113.9"); rr.Code != 403 {
		t.Fatalf("loopback olmayan eşin X-Forwarded-For'u yok sayılmalı: %d", rr.Code)
	}
	// çözülemeyen istemci adresi (bozuk başlık) reddedilir
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, "127.0.0.1:5000", "bozuk"); rr.Code != 403 {
		t.Fatalf("bozuk adres reddedilmeli: %d", rr.Code)
	}
}

// Yanlış IP'den tekrarlanan (geçerli sırlı) istekler giriş hız sınırına sayılmaz: aynı IP'den yönetici girişi ve
// başka token'lar kilitlenmez; denetim kaydı ise yine tek satırdır.
func TestTokenIPDenialDoesNotLockOut(t *testing.T) {
	e := newTokenEnv(t)
	tok, _ := e.mk(`{"name":"ofis","scope":"read","allowed_ips":["203.0.113.9"]}`, 201)
	other, _ := e.mk(`{"name":"diger","scope":"read"}`, 201)
	for i := 0; i < 30; i++ {
		if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, "192.0.2.5:1", ""); rr.Code != 403 {
			t.Fatalf("istek %d: %d (429 olmamalı)", i, rr.Code)
		}
	}
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", other, "192.0.2.5:1", ""); rr.Code != 200 {
		t.Errorf("aynı IP'den başka token: %d", rr.Code)
	}
	if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", tok, "203.0.113.9:1", ""); rr.Code != 200 {
		t.Errorf("izinli adres: %d", rr.Code)
	}
	if n := strings.Count(e.auditText(), `"izinli IP listesi dışında","ip":"192.0.2.5"`); n != 1 {
		t.Errorf("denetim kaydı tek olmalı: %d", n)
	}
	// kötü token tahmini ise hâlâ hız sınırına takılır
	got429 := false
	for i := 0; i < 15; i++ {
		if rr := bearerFrom(e.h, "GET", "/api/v1/sites", "", "bk_yanlis", "192.0.2.6:1", ""); rr.Code == 429 {
			got429 = true
		}
	}
	if !got429 {
		t.Error("bilinmeyen token denemeleri hız sınırına takılmalı")
	}
}

// Süre, IP, kaynak matrisi ve site kısıtı birlikte VE'lenir; biri diğerini gevşetmez.
func TestTokenLimitsCombine(t *testing.T) {
	e := newTokenEnv(t)
	for _, d := range []string{"a.com", "b.com"} {
		if rr := do(t, e.h, "POST", "/api/v1/sites", `{"domain":"`+d+`","kind":"static"}`, e.ck); rr.Code != 201 {
			t.Fatalf("site: %d", rr.Code)
		}
	}
	soon := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	tok, id := e.mk(`{"name":"k","scope":"custom","perms":{"sites":"read","backups":"write","files":"none"},"sites":[1],"allowed_ips":["203.0.113.0/24"],"expires_at":"`+soon+`"}`, 201)
	from := func(m, p, b string) int { return bearerFrom(e.h, m, p, b, tok, "203.0.113.4:1", "").Code }
	for _, c := range []struct {
		m, p string
		want int
	}{
		{"GET", "/api/v1/sites", 200}, {"GET", "/api/v1/sites/1/backups", 200}, {"POST", "/api/v1/sites/1/backups", 200},
		{"GET", "/api/v1/sites/2/backups", 403}, {"GET", "/api/v1/sites/1/files", 403}, {"POST", "/api/v1/sites", 403},
		{"GET", "/api/v1/tokens", 403}, {"GET", "/api/v1/tokens/resources", 403}, {"GET", "/api/v1/users", 403},
	} {
		got := from(c.m, c.p, `{}`)
		switch {
		case c.want == 403 && got != 403:
			t.Errorf("%s %s 403 olmalı: %d", c.m, c.p, got)
		case c.want == 200 && c.m == "GET" && got != 200:
			t.Errorf("%s %s: %d", c.m, c.p, got)
		case c.want == 200 && c.m == "POST" && got == 403:
			t.Errorf("%s %s izinli olmalı: %d", c.m, c.p, got)
		}
	}
	// kendi sınırlarını değiştirmeye çalışmak (PATCH) token ile mümkün değil
	if rr := bearerFrom(e.h, "PATCH", "/api/v1/tokens/"+fmtInt(id), `{"allowed_ips":[],"expires_at":""}`, tok, "203.0.113.4:1", ""); rr.Code != 403 {
		t.Errorf("token kendi sınırını değiştirememeli: %d", rr.Code)
	}
	// izinli IP + dolmuş süre → 401; yanlış IP + geçerli süre → 403
	past := time.Now().Add(-time.Second).Unix()
	_ = e.st.UpdateToken(id, store.TokenUpdate{ExpiresUnix: &past})
	if got := from("GET", "/api/v1/sites", ""); got != 401 {
		t.Errorf("dolmuş: %d", got)
	}
	// PATCH ile matris daraltılır ve hemen etkili olur
	_ = e.st.UpdateToken(id, store.TokenUpdate{ExpiresUnix: new(int64)})
	if rr := e.patch(id, `{"perms":{"sites":"read"}}`); rr.Code != 200 {
		t.Fatalf("perms PATCH: %d %s", rr.Code, rr.Body)
	}
	if got := from("POST", "/api/v1/sites/1/backups", `{}`); got != 403 {
		t.Errorf("daraltılan matris yazmaya izin vermemeli: %d", got)
	}
	if got := from("GET", "/api/v1/sites/1/logs", ""); got == 403 || got == 401 {
		t.Errorf("okuma sürmeli: %d", got)
	}
	// site kısıtı PATCH ile gevşetilemez / etkilenmez
	if got := from("GET", "/api/v1/sites/2/logs", ""); got != 403 {
		t.Errorf("site kısıtı korunmalı: %d", got)
	}
}

func TestUpdateTokenPermsValidation(t *testing.T) {
	e := newTokenEnv(t)
	_, custom := e.mk(`{"name":"c","scope":"custom","perms":{"sites":"read"}}`, 201)
	_, full := e.mk(`{"name":"f","scope":"full"}`, 201)
	for _, bad := range []string{`{"perms":{}}`, `{"perms":{"sites":"none"}}`, `{"perms":{"users":"write"}}`, `{"perms":{"sites":"root"}}`, `{"perms":{"tokens":"read"}}`} {
		if rr := e.patch(custom, bad); rr.Code != 400 {
			t.Errorf("%s: %d", bad, rr.Code)
		}
	}
	if rr := e.patch(full, `{"perms":{"sites":"read"}}`); rr.Code != 400 {
		t.Errorf("full token'a matris verilemez: %d", rr.Code)
	}
	if rr := e.patch(custom, `{"perms":{"dns":"write","mail":"read","files":"none"}}`); rr.Code != 200 || !strings.Contains(rr.Body.String(), `"dns":"write"`) || strings.Contains(rr.Body.String(), "files") {
		t.Errorf("geçerli PATCH: %d %s", rr.Code, rr.Body)
	}
	// oturum dışı (token) ve oturumsuz erişim yok
	if rr := do(t, e.h, "PATCH", "/api/v1/tokens/"+fmtInt(custom), `{"expires_at":""}`, nil); rr.Code != 401 {
		t.Errorf("oturumsuz PATCH: %d", rr.Code)
	}
	if rr := do(t, e.h, "GET", "/api/v1/tokens/resources", "", nil); rr.Code != 401 {
		t.Errorf("oturumsuz resources: %d", rr.Code)
	}
	rr := do(t, e.h, "GET", "/api/v1/tokens/resources", "", e.ck)
	var res struct {
		Resources []permInfo `json:"resources"`
		ClientIP  string     `json:"client_ip"`
		MaxIPs    int        `json:"max_ips"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil || len(res.Resources) != len(permCatalog) || res.ClientIP == "" || res.MaxIPs != maxTokenIPs {
		t.Errorf("resources: %d %s", rr.Code, rr.Body)
	}
}

// Salt okunur kullanıcı (viewer) token sınırlarını değiştiremez; müşteri rolü de.
func TestTokenAccessAdminOnly(t *testing.T) {
	e := newTokenEnv(t)
	_, id := e.mk(`{"name":"c","scope":"read"}`, 201)
	if rr := do(t, e.h, "POST", "/api/v1/users", `{"username":"izle","password":"correct-horse-battery","role":"viewer"}`, e.ck); rr.Code != 201 {
		t.Fatalf("viewer: %d %s", rr.Code, rr.Body)
	}
	vc := do(t, e.h, "POST", "/api/v1/login", `{"username":"izle","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if len(vc) == 0 {
		t.Fatal("viewer girişi")
	}
	for _, c := range []struct{ m, p, b string }{
		{"PATCH", "/api/v1/tokens/" + fmtInt(id), `{"expires_at":""}`}, {"GET", "/api/v1/tokens/resources", ""}, {"GET", "/api/v1/tokens", ""},
	} {
		if rr := do(t, e.h, c.m, c.p, c.b, vc); rr.Code != 403 {
			t.Errorf("viewer %s %s: %d", c.m, c.p, rr.Code)
		}
	}
}
