package api

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type auditPage struct {
	Items []store.AuditEntry `json:"items"`
	Total int                `json:"total"`
	Page  int                `json:"page"`
	Per   int                `json:"per_page"`
	Pages int                `json:"pages"`
	Facet struct {
		Actors  []string `json:"actors"`
		Actions []string `json:"actions"`
		IPs     []string `json:"ips"`
	} `json:"facets"`
}

func getAudit(t *testing.T, h http.Handler, qs string, ck []*http.Cookie, want int) auditPage {
	t.Helper()
	rr := do(t, h, "GET", "/api/v1/audit"+qs, "", ck)
	if rr.Code != want {
		b := rr.Body.String()
		if len(b) > 200 {
			b = b[:200]
		}
		t.Fatalf("%s -> %d %s", qs, rr.Code, b)
	}
	var p auditPage
	if want == 200 && !strings.Contains(rr.Header().Get("Content-Type"), "csv") {
		if strings.HasPrefix(strings.TrimSpace(rr.Body.String()), "[") {
			_ = json.Unmarshal(rr.Body.Bytes(), &p.Items)
			p.Total = len(p.Items)
		} else if err := json.Unmarshal(rr.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func TestAuditQueryAPI(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, sites.DryRun{}).Handler()
	rr := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil)
	adm := rr.Result().Cookies()

	// Tohum kayıtlar: farklı kullanıcı/işlem/IP.
	st.AuditIP("ali", "site.create", "a.com (static)", "10.0.0.1")
	st.AuditIP("ali", "site.deploy.failed", "a.com", "10.0.0.1")
	st.AuditIP("veli", "backup.create", "data.com x.tar", "10.0.0.2")
	st.AuditIP("token:ajan", "site.delete", "mail.a.com", "2001:db8::1")
	st.AuditIP("zamanlayıcı", "backup.failed", "a.com", "")
	for i := 0; i < 120; i++ {
		st.AuditIP("toplu", "cron.add", fmt.Sprintf("job%d.org", i), "10.9.9.9")
	}

	// Eski davranış: parametresiz dizi, son 100.
	if p := getAudit(t, h, "", adm, 200); len(p.Items) != 100 {
		t.Fatalf("eski istemci 100 kayıt dizisi almalı: %d", len(p.Items))
	}

	// IP, setup girişinde de yazılır (httptest peer 192.0.2.1).
	p := getAudit(t, h, "?actor=admin&per_page=10", adm, 200)
	if p.Total != 1 || p.Items[0].Action != "setup" || p.Items[0].IP != "192.0.2.1" {
		t.Fatalf("setup kaydı IP ile yazılmalı: %+v", p)
	}

	// Sayfalama.
	p = getAudit(t, h, "?page=1&per_page=50", adm, 200)
	if p.Total != 126 || len(p.Items) != 50 || p.Pages != 3 || p.Page != 1 || p.Per != 50 {
		t.Fatalf("sayfa 1: %+v", p)
	}
	last := getAudit(t, h, "?page=3&per_page=50", adm, 200)
	if len(last.Items) != 26 {
		t.Fatalf("son sayfa 26 kayıt: %d", len(last.Items))
	}
	if p.Items[0].ID <= p.Items[49].ID || p.Items[49].ID <= last.Items[0].ID {
		t.Fatal("yeniden eskiye sıralı ve sayfalar çakışmamalı")
	}
	if over := getAudit(t, h, "?page=99&per_page=50", adm, 200); len(over.Items) != 0 || over.Total != 126 {
		t.Fatalf("aşan sayfa boş: %+v", over)
	}
	if asc := getAudit(t, h, "?order=asc&per_page=2", adm, 200); asc.Items[0].Action != "setup" {
		t.Fatalf("asc ilk kayıt setup: %+v", asc.Items)
	}

	// Süzgeçler.
	cases := []struct {
		qs   string
		want int
	}{
		{"?actor=ALI", 2},
		{"?actor=ali&status=failed", 1},
		{"?actor=ali&status=ok", 1},
		{"?action=site.*", 3},
		{"?action=site.create", 1},
		{"?action=backup.", 0},
		{"?ip=10.0.0.1", 2},
		{"?ip=2001:0db8:0:0:0:0:0:1", 1},
		{"?q=data.com", 1},
		{"?q=10.0.0.2", 1},   // q IP'de de arar
		{"?q=100%25", 0},     // % düz karakter
		{"?q=job_1", 0},      // _ düz karakter
		{"?domain=a.com", 3}, // mail.a.com tam sözcük değil
		{"?domain=a.com&status=failed", 2},
		{"?domain=a.com&actor=ali", 2},
	}
	for _, c := range cases {
		if got := getAudit(t, h, c.qs+"&per_page=200", adm, 200); got.Total != c.want || len(got.Items) != c.want {
			t.Errorf("%s: total=%d items=%d (beklenen %d)", c.qs, got.Total, len(got.Items), c.want)
		}
	}
	if got := getAudit(t, h, "?domain=a.com&per_page=2&page=2", adm, 200); got.Total != 3 || len(got.Items) != 1 || got.Pages != 2 {
		t.Fatalf("alan adı süzgeci sayfalanmalı: %+v", got)
	}
	// Eski domain davranışı: dizi.
	if got := getAudit(t, h, "?domain=a.com", adm, 200); len(got.Items) != 3 {
		t.Fatalf("domain dizi: %d", len(got.Items))
	}

	// Tarih aralığı.
	now := time.Now().UTC()
	y, tm := now.Add(-48*time.Hour).Format("2006-01-02"), now.Add(48*time.Hour).Format("2006-01-02")
	if got := getAudit(t, h, "?from="+y+"&to="+tm+"&per_page=1", adm, 200); got.Total != 126 {
		t.Fatalf("aralık içi: %d", got.Total)
	}
	if got := getAudit(t, h, "?to="+y+"&per_page=1", adm, 200); got.Total != 0 {
		t.Fatalf("geçmişte kayıt yok: %d", got.Total)
	}
	if got := getAudit(t, h, "?from="+tm+"&per_page=1", adm, 200); got.Total != 0 {
		t.Fatalf("gelecekte kayıt yok: %d", got.Total)
	}
	today := now.Format("2006-01-02")
	if got := getAudit(t, h, "?from="+today+"&to="+today+"&per_page=1", adm, 200); got.Total != 126 {
		t.Fatalf("to günü kapsar: %d", got.Total)
	}
	if got := getAudit(t, h, "?from="+now.Add(-time.Hour).Format(time.RFC3339)+"&per_page=1", adm, 200); got.Total != 126 {
		t.Fatalf("RFC3339: %d", got.Total)
	}

	// Facets.
	f := getAudit(t, h, "?facets=1&per_page=1", adm, 200)
	if len(f.Facet.Actors) < 5 || len(f.Facet.Actions) < 5 || len(f.Facet.IPs) != 5 {
		t.Fatalf("facets: %+v", f.Facet)
	}

	// Girdi doğrulama.
	for _, bad := range []string{"?page=0", "?page=x", "?page=-1", "?per_page=0", "?per_page=501", "?per_page=abc", "?status=bogus", "?ip=999.1.1.1", "?ip=a%3Bb",
		"?from=dun", "?to=2024-13-45", "?from=2030-01-02&to=2030-01-01", "?order=sideways", "?format=xml", "?q=" + strings.Repeat("a", 201), "?from=123"} {
		getAudit(t, h, bad, adm, 400)
	}
	// SQL enjeksiyonu denemesi yalnızca düz metin sayılır.
	if got := getAudit(t, h, "?actor="+"x%27%20OR%201%3D1%20--&per_page=5", adm, 200); got.Total != 0 {
		t.Fatalf("enjeksiyon: %d", got.Total)
	}
}

func TestAuditCSVExport(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, sites.DryRun{}).Handler()
	adm := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	st.AuditIP("ali", "site.create", "=HYPERLINK(\"http://evil\")", "10.0.0.1")
	st.AuditIP("ali", "site.deploy.failed", "virgül, \"tırnak\"\nsatır", "10.0.0.1")
	st.AuditIP("veli", "backup.create", "ok", "10.0.0.2")

	rr := do(t, h, "GET", "/api/v1/audit?format=csv&actor=ali", "", adm)
	if rr.Code != 200 || !strings.HasPrefix(rr.Header().Get("Content-Type"), "text/csv") || !strings.Contains(rr.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("%d %v", rr.Code, rr.Header())
	}
	rows, err := csv.NewReader(strings.NewReader(rr.Body.String())).ReadAll()
	if err != nil {
		t.Fatalf("geçerli CSV: %v\n%s", err, rr.Body)
	}
	if len(rows) != 3 || strings.Join(rows[0], ",") != "id,zaman_utc,kullanici,islem,durum,ip,ayrinti" {
		t.Fatalf("satırlar: %v", rows)
	}
	// Yeniden eskiye: önce failed kaydı.
	if rows[1][3] != "site.deploy.failed" || rows[1][4] != "failed" || rows[1][5] != "10.0.0.1" || rows[1][6] != "virgül, \"tırnak\"\nsatır" {
		t.Fatalf("failed satırı: %v", rows[1])
	}
	if rows[2][6] != `'=HYPERLINK("http://evil")` {
		t.Fatalf("formül etkisizleştirilmeli: %q", rows[2][6])
	}
	if _, err := time.Parse(time.RFC3339, rows[1][1]); err != nil {
		t.Fatal(err)
	}
	// Dışa aktarma denetim kaydına düşer.
	if p := getAudit(t, h, "?action=audit.export", adm, 200); p.Total != 1 || p.Items[0].Actor != "admin" || !strings.Contains(p.Items[0].Detail, "2 satır") || !strings.Contains(p.Items[0].Detail, "actor=ali") {
		t.Fatalf("export kaydı: %+v", p.Items)
	}
	// CSV de aynı doğrulamayı kullanır; alan adı süzgeci CSV'de de çalışır.
	if rr := do(t, h, "GET", "/api/v1/audit?format=csv&status=zzz", "", adm); rr.Code != 400 {
		t.Fatalf("csv doğrulama: %d", rr.Code)
	}
	if rr := do(t, h, "GET", "/api/v1/audit?format=csv&domain=evil", "", adm); rr.Code != 200 {
		t.Fatal(rr.Code)
	}
	// Kimlik doğrulama yoksa 401.
	if rr := do(t, h, "GET", "/api/v1/audit?format=csv", "", nil); rr.Code != 401 {
		t.Fatalf("anonim: %d", rr.Code)
	}
}

func TestAuditTokenAccessAndActorIP(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, sites.DryRun{}).Handler()
	adm := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	mk := func(body string) string {
		rr := do(t, h, "POST", "/api/v1/tokens", body, adm)
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		if out.Token == "" {
			t.Fatalf("token: %d %s", rr.Code, rr.Body)
		}
		return out.Token
	}
	srv := mk(`{"name":"srv","scope":"custom","perms":{"server":"read"}}`)
	sitesOnly := mk(`{"name":"so","scope":"custom","perms":{"sites":"read"}}`)
	read := mk(`{"name":"ro","scope":"read"}`)
	if _, e := st.CreateSite("a.com", "static", "active", 0, "", ""); e != nil {
		t.Fatal(e)
	}
	scoped := mk(`{"name":"sc","scope":"full","sites":[1]}`)

	for _, qs := range []string{"?page=1", "?format=csv", "?q=x"} {
		if rr := bearer(h, "GET", "/api/v1/audit"+qs, "", srv); rr.Code != 200 {
			t.Errorf("server:read token %s: %d", qs, rr.Code)
		}
		if rr := bearer(h, "GET", "/api/v1/audit"+qs, "", read); rr.Code != 200 {
			t.Errorf("salt okunur token %s: %d", qs, rr.Code)
		}
		for name, tok := range map[string]string{"sites-only": sitesOnly, "site-scoped": scoped} {
			if rr := bearer(h, "GET", "/api/v1/audit"+qs, "", tok); rr.Code != 403 {
				t.Errorf("%s token %s reddedilmeli: %d", name, qs, rr.Code)
			}
		}
	}
	// Token ile yapılan işlem token adı + istemci IP'siyle kaydedilir (X-Forwarded-For güvenilmez, peer kullanılır).
	req := httptest.NewRequest("POST", "/api/v1/sites", strings.NewReader(`{"domain":"b.com","kind":"static"}`))
	req.Header.Set("Authorization", "Bearer "+mk(`{"name":"yaz","scope":"full"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", "6.6.6.6")
	req.RemoteAddr = "203.0.113.7:5555"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 201 {
		t.Fatalf("site: %d %s", rec.Code, rec.Body)
	}
	p := getAudit(t, h, "?actor=token:yaz&action=site.create", adm, 200)
	if p.Total != 1 || p.Items[0].IP != "203.0.113.7" {
		t.Fatalf("token IP: %+v", p.Items)
	}
}

func TestAuditMigrationAddsIP(t *testing.T) {
	// Eski şema (ip sütunu yok) açılışta yükseltilir; eski satırlar IP'siz kalır.
	path := filepath.Join(t.TempDir(), "old.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	st.Audit("a", "x", "y")
	st2, err := store.Open(path)
	if err != nil {
		t.Fatalf("ikinci açılış: %v", err)
	}
	l, total, err := st2.QueryAudit(store.AuditFilter{})
	if err != nil || total != 1 || l[0].IP != "" {
		t.Fatalf("%v %d %+v", err, total, l)
	}
}

// Denetim ekranı: ekran kayıt defterinde, yalnız yönetici/izleyiciye açık; sunucu tarafı sayfalama ve süzgeç kullanır,
// yerleşik (istemci tarafı, 100 kayıtlık) sayfa ve menü öğesi page.js'ten kalkmıştır.
func TestAuditScreenGuards(t *testing.T) {
	b, err := os.ReadFile("../../web/app/screens/audit_log.js")
	if err != nil {
		t.Skip("web kaynağı yok")
	}
	src := string(b)
	for _, want := range []string{`format: "csv"`, `per_page: per`, `gen.current !== my`, `rangeBad`, `/audit?`, `facets: 1`} {
		if !strings.Contains(src, want) {
			t.Errorf("audit_log.js: %q yok", want)
		}
	}
	idx, _ := os.ReadFile("../../web/app/screens/index.js")
	if !regexp.MustCompile(`\n  audit:[^\n]*roles: \["viewer"\]`).Match(idx) {
		t.Error("audit ekranı kayıt defterinde viewer rolüyle olmalı (müşteriye kapalı)")
	}
	pg, _ := os.ReadFile("../../web/app/page.js")
	if strings.Contains(string(pg), `page === "audit"`) || strings.Contains(string(pg), `id: "audit"`) {
		t.Error("page.js'te yerleşik denetim sayfası/menü öğesi kalmış")
	}
	en, _ := os.ReadFile("../../web/app/en.json")
	for _, k := range []string{`"CSV olarak indir"`, `"Tüm kullanıcılar"`, `"Süzgeçleri temizle"`} {
		if !strings.Contains(string(en), k) {
			t.Errorf("en.json: %s çevirisi yok", k)
		}
	}
}
