package api

import (
	"errors"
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

// updProv: SysUpdates çağrılarını kaydeder; err doluysa (ör. PHP işi apt'i tutuyor) o hatayı döndürür.
type updProv struct {
	sites.DryRun
	mu  sync.Mutex
	ops []string
	err error
}

func (p *updProv) SysUpdates(op sites.UpdOp) (sites.UpdResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ops = append(p.ops, op.Op)
	if p.err != nil && op.Op != "list" {
		return sites.UpdResult{}, p.err
	}
	return sites.UpdResult{Pending: []sites.PkgUpdate{}}, nil
}

func (p *updProv) count(op string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, o := range p.ops {
		if o == op {
			n++
		}
	}
	return n
}

func auditHas(t *testing.T, st *store.Store, action string) bool {
	t.Helper()
	l, err := st.ListAudit(200)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range l {
		if a.Action == action {
			return true
		}
	}
	return false
}

// Denetim TEST-GAP-sysupdates: sistem güncellemelerini yalnız yönetici (ya da server yazma izinli token) başlatabilir;
// müşteri, bayi, izleyici, salt okunur ve izinsiz token sağlayıcıya hiç ulaşamaz.
func TestSysUpdatesAPIAccess(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	prov := &updProv{}
	s := New(st, prov)
	h := s.Handler()
	admin := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if len(admin) == 0 {
		t.Fatal("yönetici oturumu açılamadı")
	}
	sess := func(name, role string) []*http.Cookie {
		u, err := st.CreateUser(name, "x", role)
		if err != nil {
			t.Fatal(err)
		}
		tok := newToken()
		if err := st.CreateSession(hashToken(tok), u.ID, time.Hour); err != nil {
			t.Fatal(err)
		}
		return []*http.Cookie{{Name: cookieName, Value: tok}}
	}
	viewer, client := sess("izleyici", "viewer"), sess("musteri", "client")
	ru, err := st.CreateReseller("bayi", "x", "", store.ResellerLimits{MaxSites: 1}, store.Brand{})
	if err != nil {
		t.Fatal(err)
	}
	rtok := newToken()
	if err := st.CreateSession(hashToken(rtok), ru.ID, time.Hour); err != nil {
		t.Fatal(err)
	}
	reseller := []*http.Cookie{{Name: cookieName, Value: rtok}}

	bearer := func(scope string, perms map[string]string) string {
		raw := newToken()
		tk, err := st.CreateToken("t", hashToken(raw), scope)
		if err != nil {
			t.Fatal(err)
		}
		if perms != nil {
			_ = st.SetTokenPerms(tk.ID, perms)
		}
		return raw
	}
	callTok := func(tok, method, path string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code
	}

	denied := []struct {
		who  string
		code func(method, path string) int
	}{
		{"müşteri", func(m, p string) int { return do(t, h, m, p, `{}`, client).Code }},
		{"bayi", func(m, p string) int { return do(t, h, m, p, `{}`, reseller).Code }},
		{"izleyici", func(m, p string) int { return do(t, h, m, p, `{}`, viewer).Code }},
		{"salt okunur token", func(m, p string) int { return callTok(bearer("read", nil), m, p) }},
		{"yalnız sites izinli token", func(m, p string) int {
			return callTok(bearer("custom", map[string]string{"sites": "write", "server": "none"}), m, p)
		}},
		{"server okuma izinli token (yazma yok)", func(m, p string) int {
			return callTok(bearer("custom", map[string]string{"server": "read"}), m, p)
		}},
	}
	for _, d := range denied {
		for _, p := range []string{"/api/v1/updates/apply", "/api/v1/updates/check"} {
			if c := d.code("POST", p); c != 403 {
				t.Errorf("%s POST %s: %d (403 beklenir)", d.who, p, c)
			}
		}
	}
	if n := prov.count("apply") + prov.count("check"); n != 0 {
		t.Fatalf("yetkisiz çağrılar sağlayıcıya ulaştı: %d", n)
	}
	// müşteri/bayi güncelleme listesini de göremez; izleyici yalnız okur
	for _, c := range [][]*http.Cookie{client, reseller} {
		if code := do(t, h, "GET", "/api/v1/updates", "", c).Code; code != 403 {
			t.Errorf("müşteri/bayi GET /updates: %d", code)
		}
	}
	if code := do(t, h, "GET", "/api/v1/updates", "", viewer).Code; code != 200 {
		t.Errorf("izleyici listeyi okuyabilmeli: %d", code)
	}

	// yönetici: kontrol ve uygulama çalışır ve denetim kaydına düşer
	if c := do(t, h, "POST", "/api/v1/updates/check", `{}`, admin).Code; c != 200 {
		t.Fatalf("yönetici check: %d", c)
	}
	if c := do(t, h, "POST", "/api/v1/updates/apply", `{}`, admin).Code; c != 200 {
		t.Fatalf("yönetici apply: %d", c)
	}
	if prov.count("apply") != 1 || !auditHas(t, st, "sysupdates.apply") {
		t.Errorf("apply çağrılmadı ya da denetim kaydı yok: %v", prov.ops)
	}
	// uç yalnız tarayıcı oturumuyla çalışır (sessionOnly): server yazma izinli ve tam yetkili token bile başlatamaz
	for _, tok := range []string{bearer("custom", map[string]string{"server": "write"}), bearer("full", nil)} {
		if c := callTok(tok, "POST", "/api/v1/updates/apply"); c != 403 {
			t.Errorf("token ile apply: %d (403 beklenir)", c)
		}
	}
	if prov.count("apply") != 1 {
		t.Errorf("token çağrıları sağlayıcıya ulaştı: %v", prov.ops)
	}
}

// Ajan "PHP işlemi sürüyor (apt kilitli)" gibi bir hata döndürürse API bunu 400 olarak iletir ve BAŞARISIZ kaydı yazar
// (iki yönlü dışlamanın kendisi ajanda sınanır: agent/phpinstall_test.go).
func TestSysUpdatesAPIPassesBusyErrorAndAudits(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &updProv{err: errors.New("bir PHP kurulumu/kaldırması sürüyor (apt kilitli); bitince yeniden deneyin")}
	h := New(st, prov).Handler()
	admin := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	rr := do(t, h, "POST", "/api/v1/updates/apply", `{}`, admin)
	if rr.Code != 400 || !strings.Contains(rr.Body.String(), "apt kilitli") {
		t.Fatalf("meşgul hatası iletilmedi: %d %s", rr.Code, rr.Body)
	}
	if !auditHas(t, st, "sysupdates.apply.failed") {
		t.Error("başarısız uygulama denetim kaydına yazılmadı")
	}
	if auditHas(t, st, "sysupdates.apply") {
		t.Error("başarısız uygulama başarılı gibi kaydedildi")
	}
	// liste (yalnız simülasyon) kilitliyken de çalışır
	if c := do(t, h, "GET", "/api/v1/updates", "", admin).Code; c != 200 {
		t.Errorf("liste: %d", c)
	}
}
