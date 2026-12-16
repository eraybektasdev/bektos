package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

func TestNewerVersion(t *testing.T) {
	cases := []struct {
		cur, latest string
		want        bool
	}{
		{"v0.1.1", "v0.1.2", true},
		{"v0.1.1", "v0.2.0", true},
		{"v0.9.9", "v1.0.0", true},
		{"v0.1.10", "v0.1.9", false}, // sayısal karşılaştırma, metin değil
		{"v0.1.9", "v0.1.10", true},
		{"v0.1.1", "v0.1.1", false},
		{"v0.2.0", "v0.1.9", false},
		{"dev", "v9.9.9", false},        // geliştirme derlemesi bildirim almaz
		{"v0.1.1", "v0.1.2-rc1", false}, // ön sürüm önerilmez
		{"v0.1.1", "", false},
		{"v0.1.1", "latest", false},
		{"v0.1", "v0.1.2", false},
	}
	for _, c := range cases {
		if got := newerVersion(c.cur, c.latest); got != c.want {
			t.Errorf("newerVersion(%q,%q)=%v, beklenen %v", c.cur, c.latest, got, c.want)
		}
	}
}

func versionServer(t *testing.T, body string, code int, hits *int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(hits, 1)
		if r.Header.Get("User-Agent") != "bektos-panel" {
			t.Errorf("User-Agent genel olmalı, gelen %q", r.Header.Get("User-Agent"))
		}
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Errorf("kimlik bilgisi gönderilmemeli")
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
}

func getVersion(t *testing.T, s *Server, cookies []*http.Cookie) map[string]any {
	t.Helper()
	w := do(t, s.Handler(), "GET", "/api/v1/version", "", cookies)
	if w.Code != 200 {
		t.Fatalf("GET /version: %d %s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestVersionEndpoint(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, sites.DryRun{})
	admin := do(t, s.Handler(), "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()

	if w := do(t, s.Handler(), "GET", "/api/v1/version", "", nil); w.Code != 401 {
		t.Fatalf("oturumsuz istek 401 olmalı, gelen %d", w.Code)
	}

	var hits int32
	srv := versionServer(t, `{"tag_name":"v0.1.2","html_url":"https://github.com/eraybektasdev/bektos/releases/tag/v0.1.2","draft":false,"prerelease":false}`, 200, &hits)
	defer srv.Close()
	s.VersionURL = srv.URL
	s.Version, s.UpdateCheck = "v0.1.1", true
	s.checkVersionNow()
	v := getVersion(t, s, admin)
	if v["update_available"] != true || v["latest"] != "v0.1.2" || v["version"] != "v0.1.1" {
		t.Fatalf("yeni sürüm bildirilmedi: %v", v)
	}
	if v["release_url"] != "https://github.com/eraybektasdev/bektos/releases/tag/v0.1.2" {
		t.Fatalf("sürüm bağlantısı: %v", v["release_url"])
	}

	// güncel sürümde bildirim yok
	s.Version = "v0.1.2"
	if getVersion(t, s, admin)["update_available"] != false {
		t.Fatal("aynı sürümde bildirim olmamalı")
	}
	// kontrol kapalıyken önbellekteki sonuç bile bildirim üretmez
	s.Version, s.UpdateCheck = "v0.1.1", false
	if v := getVersion(t, s, admin); v["update_available"] != false || v["check_enabled"] != false {
		t.Fatalf("kontrol kapalıyken bildirim: %v", v)
	}
}

func TestVersionCheckRejectsBadResponses(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	s := New(st, sites.DryRun{})
	s.Version, s.UpdateCheck = "v0.1.1", true
	cases := map[string]struct {
		body string
		code int
	}{
		"http hatası":  {`{}`, 500},
		"bozuk json":   {`<html>`, 200},
		"ön sürüm":     {`{"tag_name":"v0.2.0-rc1","prerelease":true}`, 200},
		"taslak":       {`{"tag_name":"v0.2.0","draft":true}`, 200},
		"garip etiket": {`{"tag_name":"latest"}`, 200},
	}
	for name, c := range cases {
		var hits int32
		srv := versionServer(t, c.body, c.code, &hits)
		s.VersionURL = srv.URL
		s.checkVersionNow()
		srv.Close()
		s.verMu.Lock()
		st := s.verState
		s.verMu.Unlock()
		if st.Err == "" || st.Latest != "" {
			t.Errorf("%s: hata kaydedilmeli ve sürüm boş kalmalı: %+v", name, st)
		}
		if newerVersion(s.Version, st.Latest) {
			t.Errorf("%s: bildirim üretmemeli", name)
		}
	}
	// geçici hata, önceki başarılı sonucu silmez
	var hits int32
	ok := versionServer(t, `{"tag_name":"v0.1.2","html_url":"https://evil.example/x"}`, 200, &hits)
	s.VersionURL = ok.URL
	s.checkVersionNow()
	ok.Close()
	s.verMu.Lock()
	got := s.verState
	s.verMu.Unlock()
	if got.Latest != "v0.1.2" || got.URL != "" {
		t.Fatalf("GitHub dışı bağlantı atılmalı: %+v", got)
	}
	s.VersionURL = "http://127.0.0.1:1/yok"
	s.checkVersionNow()
	s.verMu.Lock()
	got = s.verState
	s.verMu.Unlock()
	if got.Latest != "v0.1.2" || got.Err == "" {
		t.Fatalf("geçici hata önceki sonucu silmemeli: %+v", got)
	}
}
