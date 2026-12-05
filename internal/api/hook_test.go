package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type hookProv struct {
	sites.DryRun
	mu sync.Mutex
	n  int
}

func (p *hookProv) Deploy(sites.Request) (sites.Result, error) {
	p.mu.Lock()
	p.n++
	p.mu.Unlock()
	return sites.Result{}, nil
}
func (p *hookProv) count() int { p.mu.Lock(); defer p.mu.Unlock(); return p.n }

func post(h http.Handler, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestWebhookDeploy(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &hookProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	r := do(t, h, "POST", "/api/v1/sites", `{"domain":"app.example.com","kind":"node","repo_url":"https://github.com/o/r","branch":"main"}`, ck)
	if r.Code >= 300 {
		t.Skip("site oluşturulamadı", r.Code, r.Body)
	}
	path := "/api/v1/hooks/deploy/1"
	if w := post(h, path, `{}`, map[string]string{"X-Gitlab-Token": "x"}); w.Code != 404 {
		t.Fatal("kapalıyken 404 beklenir:", w.Code)
	}
	en := do(t, h, "POST", "/api/v1/sites/1/hook", "{}", ck)
	var o struct{ Secret string }
	json.Unmarshal(en.Body.Bytes(), &o)
	if en.Code != 200 || len(o.Secret) < 20 {
		t.Fatal(en.Code, en.Body)
	}
	if g := do(t, h, "GET", "/api/v1/sites/1/hook", "", ck); strings.Contains(g.Body.String(), o.Secret) {
		t.Fatal("gizli anahtar tekrar gösterildi")
	}
	body := `{"ref":"refs/heads/main"}`
	mac := hmac.New(sha256.New, []byte(o.Secret))
	mac.Write([]byte(body))
	good := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	if w := post(h, path, body, map[string]string{"X-Hub-Signature-256": "sha256=00"}); w.Code != 404 {
		t.Fatal("kötü imza:", w.Code)
	}
	if w := post(h, path, body, nil); w.Code != 404 {
		t.Fatal("imzasız:", w.Code)
	}
	if prov.count() != 0 {
		t.Fatal("yetkisiz istek yayın başlattı")
	}
	other := `{"ref":"refs/heads/dev"}`
	m2 := hmac.New(sha256.New, []byte(o.Secret))
	m2.Write([]byte(other))
	if w := post(h, path, other, map[string]string{"X-Hub-Signature-256": "sha256=" + hex.EncodeToString(m2.Sum(nil))}); w.Code != 202 || !strings.Contains(w.Body.String(), "ignored") {
		t.Fatal("başka dal yok sayılmalı:", w.Code, w.Body)
	}
	if w := post(h, path, body, map[string]string{"X-Hub-Signature-256": good}); w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	if w := post(h, path, `{}`, map[string]string{"X-Gitlab-Token": o.Secret}); w.Code != 202 {
		t.Fatal("gitlab:", w.Code)
	}
	for i := 0; i < 50 && prov.count() < 2; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if prov.count() != 2 {
		t.Fatalf("yayın sayısı %d", prov.count())
	}
	do(t, h, "DELETE", "/api/v1/sites/1/hook", "", ck)
	if w := post(h, path, body, map[string]string{"X-Hub-Signature-256": good}); w.Code != 404 {
		t.Fatal("kapatılınca 404:", w.Code)
	}
}
