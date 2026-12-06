package api

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/store"
)

type overviewResp struct {
	Sites  []scanSummary  `json:"sites"`
	Totals map[string]int `json:"totals"`
}

func getOverview(t *testing.T, body string) overviewResp {
	t.Helper()
	var o overviewResp
	if err := json.Unmarshal([]byte(body), &o); err != nil {
		t.Fatalf("özet JSON: %v %s", err, body)
	}
	return o
}

func TestScanOverview(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, scanProv{}).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	for _, b := range []string{
		`{"domain":"a.com","kind":"wordpress","admin_email":"a@b.com"}`,
		`{"domain":"b.com","kind":"wordpress","admin_email":"a@b.com"}`,
		`{"domain":"c.com","kind":"static"}`,
	} {
		if rr := do(t, h, "POST", "/api/v1/sites", b, ck); rr.Code != 201 {
			t.Fatalf("site: %d %s", rr.Code, rr.Body)
		}
	}
	if rr := do(t, h, "GET", "/api/v1/security/scans", "", nil); rr.Code != 401 {
		t.Fatalf("oturumsuz 401: %d", rr.Code)
	}

	// hiç taranmamış: yalnızca WordPress siteleri, scanned=false
	o := getOverview(t, do(t, h, "GET", "/api/v1/security/scans", "", ck).Body.String())
	if len(o.Sites) != 2 || o.Totals["sites"] != 2 || o.Totals["never"] != 2 || o.Totals["scanned"] != 0 {
		t.Fatalf("taranmamış durum: %+v", o)
	}
	if o.Sites[0].Domain != "a.com" || o.Sites[0].Scanned || o.Sites[0].At != nil || o.Sites[0].Counts["critical"] != 0 {
		t.Fatalf("ilk satır: %+v", o.Sites[0])
	}

	// a.com taranır (scanProv: yüklemelerde PHP dosyası -> web shell bulgusu)
	if rr := do(t, h, "POST", "/api/v1/sites/1/scan", "{}", ck); rr.Code != 200 {
		t.Fatalf("scan: %d %s", rr.Code, rr.Body)
	}
	o = getOverview(t, do(t, h, "GET", "/api/v1/security/scans", "", ck).Body.String())
	a, b := o.Sites[0], o.Sites[1]
	if !a.Scanned || a.At == nil || a.Findings < 1 || a.Score >= 100 || a.Counts["critical"]+a.Counts["high"]+a.Counts["medium"]+a.Counts["low"]+a.Counts["info"] != a.Findings {
		t.Fatalf("taranmış satır: %+v", a)
	}
	if a.Core != "6.9" || a.VulnDB != "missing" {
		t.Fatalf("özet alanları: %+v", a)
	}
	if b.Scanned || o.Totals["scanned"] != 1 || o.Totals["never"] != 1 || o.Totals["findings"] != a.Findings {
		t.Fatalf("toplamlar: %+v / %+v", o.Totals, b)
	}
	// rapor gövdesi özette yok (bulgu metni, düzeltme önerisi sızmaz)
	if raw := do(t, h, "GET", "/api/v1/security/scans", "", ck).Body.String(); strings.Contains(raw, "\"fix\"") || strings.Contains(raw, "\"findings\":[") {
		t.Fatalf("özet ayrıntı taşımamalı: %s", raw)
	}

	// bozuk kayıtlı rapor: taranmış sayılır ama hata işaretlenir
	if err := st.SaveScan(2, "{bozuk"); err != nil {
		t.Fatal(err)
	}
	o = getOverview(t, do(t, h, "GET", "/api/v1/security/scans", "", ck).Body.String())
	if !o.Sites[1].Scanned || o.Sites[1].Error == "" || o.Sites[1].Findings != 0 {
		t.Fatalf("bozuk kayıt: %+v", o.Sites[1])
	}

	// site silinince raporu da gider
	if rr := do(t, h, "DELETE", "/api/v1/sites/1?confirm_domain=a.com", "", ck); rr.Code >= 300 {
		t.Fatalf("silme: %d %s", rr.Code, rr.Body)
	}
	o = getOverview(t, do(t, h, "GET", "/api/v1/security/scans", "", ck).Body.String())
	if len(o.Sites) != 1 || o.Sites[0].Domain != "b.com" {
		t.Fatalf("silinen site listede: %+v", o.Sites)
	}
}

func TestScanOverviewAccess(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, scanProv{}).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	do(t, h, "POST", "/api/v1/sites", `{"domain":"a.com","kind":"wordpress","admin_email":"a@b.com"}`, ck)
	do(t, h, "POST", "/api/v1/sites", `{"domain":"b.com","kind":"wordpress","admin_email":"a@b.com"}`, ck)
	do(t, h, "POST", "/api/v1/sites/1/scan", "{}", ck)

	login := func(user, role string, body string) []*http.Cookie {
		if rr := do(t, h, "POST", "/api/v1/users", body, ck); rr.Code != 201 && rr.Code != 200 {
			t.Fatalf("kullanıcı %s: %d %s", user, rr.Code, rr.Body)
		}
		rr := do(t, h, "POST", "/api/v1/login", `{"username":"`+user+`","password":"correct-horse-battery"}`, nil)
		if rr.Code != 200 {
			t.Fatalf("giriş %s: %d", user, rr.Code)
		}
		return rr.Result().Cookies()
	}
	viewer := login("izleyici", "viewer", `{"username":"izleyici","password":"correct-horse-battery","role":"viewer"}`)
	client := login("musteri1", "client", `{"username":"musteri1","password":"correct-horse-battery","role":"client","sites":[1]}`)
	if rr := do(t, h, "GET", "/api/v1/security/scans", "", viewer); rr.Code != 200 {
		t.Fatalf("izleyici okuyabilmeli: %d", rr.Code)
	}
	if rr := do(t, h, "GET", "/api/v1/security/scans", "", client); rr.Code != 403 {
		t.Fatalf("müşteri genel özeti göremez: %d", rr.Code)
	}
	// müşteri kendi sitesinin raporunu GET /sites/{id}/scan ile okur, başkasınınkini okuyamaz
	if rr := do(t, h, "GET", "/api/v1/sites/1/scan", "", client); rr.Code != 200 {
		t.Fatalf("müşteri kendi raporu: %d", rr.Code)
	}
	if rr := do(t, h, "GET", "/api/v1/sites/2/scan", "", client); rr.Code != 403 {
		t.Fatalf("müşteri başkasının raporu: %d", rr.Code)
	}

	mk := func(body string) string {
		rr := do(t, h, "POST", "/api/v1/tokens", body, ck)
		if rr.Code != 201 {
			t.Fatalf("token %s: %d %s", body, rr.Code, rr.Body)
		}
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out.Token
	}
	read := mk(`{"name":"r","scope":"read"}`)
	full := mk(`{"name":"f","scope":"full"}`)
	cRead := mk(`{"name":"cr","scope":"custom","perms":{"security":"read"}}`)
	cNone := mk(`{"name":"cn","scope":"custom","perms":{"sites":"read"}}`)
	scoped := mk(`{"name":"s","scope":"full","sites":[1]}`)
	for name, tk := range map[string]string{"read": read, "full": full, "custom security:read": cRead} {
		if rr := bearer(h, "GET", "/api/v1/security/scans", "", tk); rr.Code != 200 {
			t.Errorf("%s: %d", name, rr.Code)
		}
	}
	if rr := bearer(h, "GET", "/api/v1/security/scans", "", cNone); rr.Code != 403 {
		t.Errorf("güvenlik izni olmayan özel token: %d", rr.Code)
	}
	if rr := bearer(h, "GET", "/api/v1/security/scans", "", scoped); rr.Code != 403 {
		t.Errorf("siteye kısıtlı token genel özeti göremez: %d", rr.Code)
	}
	// yalnızca okuma: yazma yolu yok
	if rr := bearer(h, "POST", "/api/v1/security/scans", "{}", full); rr.Code == 200 {
		t.Errorf("POST kabul edilmemeli: %d", rr.Code)
	}
}
