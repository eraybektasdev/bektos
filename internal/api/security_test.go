package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
	"github.com/bektos/bektos/internal/totp"
)

func TestTwoFactorAndPassword(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, sites.DryRun{}).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()

	var su struct{ Secret, URI string }
	rr := do(t, h, "POST", "/api/v1/2fa/setup", `{}`, ck)
	_ = json.Unmarshal(rr.Body.Bytes(), &su)
	if rr.Code != 200 || su.Secret == "" || !strings.HasPrefix(su.URI, "otpauth://totp/") {
		t.Fatalf("setup: %d %s", rr.Code, rr.Body)
	}
	// not active until a valid code is proven
	if rr := do(t, h, "POST", "/api/v1/login", `{"username":"admin","password":"correct-horse-battery"}`, nil); rr.Code != 200 {
		t.Fatalf("login must still work before enabling: %d", rr.Code)
	}
	if rr := do(t, h, "POST", "/api/v1/2fa/enable", `{"code":"000000"}`, ck); rr.Code != 400 {
		t.Fatalf("wrong code must not enable: %d", rr.Code)
	}
	code := func(off int64) string { c, _ := totp.Code(su.Secret, time.Now().Unix()/totp.Period+off); return c }
	rr = do(t, h, "POST", "/api/v1/2fa/enable", `{"code":"`+code(0)+`"}`, ck)
	var en struct {
		RecoveryCodes []string `json:"recovery_codes"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &en)
	if rr.Code != 200 || len(en.RecoveryCodes) != 8 {
		t.Fatalf("enable: %d %s", rr.Code, rr.Body)
	}

	login := func(body string) *httptest.ResponseRecorder { return do(t, h, "POST", "/api/v1/login", body, nil) }
	rr = login(`{"username":"admin","password":"correct-horse-battery"}`)
	if rr.Code != 401 || !strings.Contains(rr.Body.String(), `"need_code":true`) {
		t.Fatalf("password alone must ask for code: %d %s", rr.Code, rr.Body)
	}
	if rr := login(`{"username":"admin","password":"yanlis-parola-1"}`); rr.Code != 401 || strings.Contains(rr.Body.String(), "need_code") {
		t.Fatalf("wrong password must not reveal 2FA: %s", rr.Body)
	}
	if rr := login(`{"username":"admin","password":"correct-horse-battery","code":"111111"}`); rr.Code != 401 {
		t.Fatalf("wrong code: %d", rr.Code)
	}
	// the code used to enable cannot be replayed; the next step's code works once
	if rr := login(`{"username":"admin","password":"correct-horse-battery","code":"` + code(0) + `"}`); rr.Code != 401 {
		t.Fatalf("replayed code accepted: %d", rr.Code)
	}
	next := code(1)
	if rr := login(`{"username":"admin","password":"correct-horse-battery","code":"` + next + `"}`); rr.Code != 200 {
		t.Fatalf("valid code: %d %s", rr.Code, rr.Body)
	}
	if rr := login(`{"username":"admin","password":"correct-horse-battery","code":"` + next + `"}`); rr.Code != 401 {
		t.Fatalf("code reuse accepted: %d", rr.Code)
	}
	// recovery code: once only
	rc := `{"username":"admin","password":"correct-horse-battery","code":"` + en.RecoveryCodes[0] + `"}`
	if rr := login(rc); rr.Code != 200 {
		t.Fatalf("recovery: %d", rr.Code)
	}
	if rr := login(rc); rr.Code != 401 {
		t.Fatalf("recovery reused: %d", rr.Code)
	}

	// tokens cannot manage 2FA or the password
	tk := do(t, h, "POST", "/api/v1/tokens", `{"name":"x","scope":"full"}`, ck)
	var tok struct{ Token string }
	_ = json.Unmarshal(tk.Body.Bytes(), &tok)
	if rr := bearer(h, "POST", "/api/v1/2fa/disable", `{"password":"x","code":"1"}`, tok.Token); rr.Code != 403 {
		t.Fatalf("token reached 2fa: %d", rr.Code)
	}
	if rr := bearer(h, "POST", "/api/v1/password", `{"current":"x","new":"yeni-uzun-parola-1"}`, tok.Token); rr.Code != 403 {
		t.Fatalf("token reached password: %d", rr.Code)
	}

	// password change: needs current password + code, kills old sessions
	if rr := do(t, h, "POST", "/api/v1/password", `{"current":"correct-horse-battery","new":"yeni-uzun-parola-1"}`, ck); rr.Code != 401 {
		t.Fatalf("change without code: %d", rr.Code)
	}
	if rr := do(t, h, "POST", "/api/v1/password", `{"current":"correct-horse-battery","new":"kisa","code":"`+en.RecoveryCodes[1]+`"}`, ck); rr.Code != 400 {
		t.Fatalf("short password: %d", rr.Code)
	}
	rr = do(t, h, "POST", "/api/v1/password", `{"current":"correct-horse-battery","new":"yeni-uzun-parola-1","code":"`+en.RecoveryCodes[1]+`"}`, ck)
	if rr.Code != 200 {
		t.Fatalf("change: %d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "GET", "/api/v1/me", "", ck); rr.Code != 401 {
		t.Fatalf("old session must die: %d", rr.Code)
	}
	ck2 := rr.Result().Cookies()
	_ = ck2
	if rr := login(`{"username":"admin","password":"correct-horse-battery","code":"` + en.RecoveryCodes[2] + `"}`); rr.Code != 401 {
		t.Fatalf("old password works: %d", rr.Code)
	}

	// disable needs password + code
	nw := login(`{"username":"admin","password":"yeni-uzun-parola-1","code":"` + en.RecoveryCodes[2] + `"}`)
	if nw.Code != 200 {
		t.Fatalf("login new pw: %d %s", nw.Code, nw.Body)
	}
	ck3 := nw.Result().Cookies()
	if rr := do(t, h, "POST", "/api/v1/2fa/disable", `{"password":"yeni-uzun-parola-1","code":"bad"}`, ck3); rr.Code != 401 {
		t.Fatalf("disable wrong code: %d", rr.Code)
	}
	if rr := do(t, h, "POST", "/api/v1/2fa/disable", `{"password":"yeni-uzun-parola-1","code":"`+en.RecoveryCodes[3]+`"}`, ck3); rr.Code != 200 {
		t.Fatalf("disable: %d %s", rr.Code, rr.Body)
	}
	if rr := login(`{"username":"admin","password":"yeni-uzun-parola-1"}`); rr.Code != 200 {
		t.Fatalf("login after disable: %d", rr.Code)
	}
}

func TestClientIPProxyTrust(t *testing.T) {
	s := &Server{}
	mk := func(remote, xff string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
			r.Header.Set(proxyHeader, testProxySecret)
		}
		return r
	}
	if got := s.clientIP(mk("127.0.0.1:5000", "9.9.9.9")); got != "127.0.0.1" {
		t.Fatalf("untrusted XFF honored: %s", got)
	}
	s.TrustProxy = true
	s.ProxySecret = testProxySecret
	if got := s.clientIP(mk("127.0.0.1:5000", "6.6.6.6, 9.9.9.9")); got != "9.9.9.9" {
		t.Fatalf("want rightmost, got %s", got)
	}
	if got := s.clientIP(mk("[::1]:5000", "9.9.9.9")); got != "9.9.9.9" {
		t.Fatalf("ipv6 loopback: %s", got)
	}
	if got := s.clientIP(mk("203.0.113.5:5000", "9.9.9.9")); got != "203.0.113.5" {
		t.Fatalf("XFF from a non-loopback peer must be ignored: %s", got)
	}
}
