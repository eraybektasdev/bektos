package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/scan"
	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type scanProv struct{ sites.DryRun }

func (scanProv) WPInfo(string) (sites.WPInfo, error) {
	return sites.WPInfo{Core: "6.9", UploadsPHP: []string{"wp-content/uploads/x.php"}}, nil
}

func TestScanAndKey(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	srv := New(st, scanProv{})
	srv.FeedURL = "https://127.0.0.1:1/feed" // never touch the real network in tests
	h := srv.Handler()
	rr := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil)
	ck := rr.Result().Cookies()

	// key validation; the key must never be echoed back
	if rr := do(t, h, "PUT", "/api/v1/vuln/key", `{"key":"short"}`, ck); rr.Code != 400 {
		t.Fatalf("kısa anahtar 400: %d", rr.Code)
	}
	secret := "abcdef0123456789abcdef0123456789"
	if rr := do(t, h, "PUT", "/api/v1/vuln/key", `{"key":"`+secret+`"}`, ck); rr.Code != 200 || strings.Contains(rr.Body.String(), secret) {
		t.Fatalf("anahtar kaydı: %d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "GET", "/api/v1/vuln", "", ck); !strings.Contains(rr.Body.String(), `"key_set":true`) || strings.Contains(rr.Body.String(), secret) {
		t.Fatalf("durum anahtarı sızdırmamalı: %s", rr.Body)
	}
	if rr := do(t, h, "GET", "/api/v1/vuln", "", nil); rr.Code != 401 {
		t.Fatalf("yetkisiz 401: %d", rr.Code)
	}

	// scanning: wordpress only
	do(t, h, "POST", "/api/v1/sites", `{"domain":"a.com","kind":"wordpress","admin_email":"a@b.com"}`, ck)
	do(t, h, "POST", "/api/v1/sites", `{"domain":"b.com","kind":"static"}`, ck)
	if rr := do(t, h, "POST", "/api/v1/sites/2/scan", "{}", ck); rr.Code != 400 {
		t.Fatalf("WordPress dışı 400: %d", rr.Code)
	}
	if rr := do(t, h, "GET", "/api/v1/sites/1/scan", "", ck); rr.Code != 404 {
		t.Fatalf("taranmamış 404: %d", rr.Code)
	}
	rr = do(t, h, "POST", "/api/v1/sites/1/scan", "{}", ck)
	if rr.Code != 200 {
		t.Fatalf("scan: %d %s", rr.Code, rr.Body)
	}
	var rep scan.Report
	_ = json.Unmarshal(rr.Body.Bytes(), &rep)
	if rep.Score >= 100 || rep.Findings[0].Kind != "webshell" {
		t.Errorf("web shell bulgusu bekleniyordu: %+v", rep)
	}
	if rr := do(t, h, "GET", "/api/v1/sites/1/scan", "", ck); rr.Code != 200 || !strings.Contains(rr.Body.String(), "webshell") {
		t.Fatalf("son rapor: %d", rr.Code)
	}
	// update: runs in the background, needs no key, never overlaps itself
	release := make(chan struct{})
	srv.FeedPath = filepath.Join(t.TempDir(), "feed.json")
	srv.BuildFeed = func(ctx context.Context, progress func(string)) error {
		progress("sahte indirme")
		<-release
		return os.WriteFile(srv.FeedPath, []byte(`{"x":{"id":"CVE-X","title":"Test açığı","cvss":{"score":9.0,"rating":"critical"},
		 "software":[{"type":"core","slug":"wordpress","affected_versions":{"a":{"from_version":"*","from_inclusive":true,"to_version":"99","to_inclusive":true}}}]}}`), 0o600)
	}
	if rr := do(t, h, "POST", "/api/v1/vuln/update", "{}", ck); rr.Code != 202 {
		t.Fatalf("güncelleme 202 dönmeli: %d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "POST", "/api/v1/vuln/update", "{}", ck); rr.Code != 409 {
		t.Fatalf("çakışan güncelleme 409: %d", rr.Code)
	}
	// the build runs in a goroutine: wait (briefly) for its first progress message
	seen := ""
	for i := 0; i < 200; i++ {
		seen = do(t, h, "GET", "/api/v1/vuln", "", ck).Body.String()
		if strings.Contains(seen, `"updating":true`) && strings.Contains(seen, "sahte indirme") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(seen, `"updating":true`) || !strings.Contains(seen, "sahte indirme") {
		t.Fatalf("durum ilerlemeyi göstermeli: %s", seen)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if rr := do(t, h, "GET", "/api/v1/vuln", "", ck); strings.Contains(rr.Body.String(), `"updating":false`) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if rr := do(t, h, "GET", "/api/v1/vuln", "", ck); !strings.Contains(rr.Body.String(), `"loaded":true`) || !strings.Contains(rr.Body.String(), `"records":1`) {
		t.Fatalf("veritabanı yüklenmeli: %s", rr.Body)
	}
	rr = do(t, h, "POST", "/api/v1/sites/1/scan", "{}", ck)
	_ = json.Unmarshal(rr.Body.Bytes(), &rep)
	found := false
	for _, f := range rep.Findings {
		found = found || f.CVE == "" && f.Title == "Test açığı"
	}
	if !found || rep.VulnDB != "ok" {
		t.Fatalf("tarama yeni veritabanını kullanmalı: %+v", rep)
	}
}
