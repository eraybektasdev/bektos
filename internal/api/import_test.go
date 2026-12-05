package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type importProv struct {
	sites.DryRun
	imported, deprov []string
	fail             bool
}

func (p *importProv) Import(d string, op sites.ImportOp) (sites.Result, error) {
	p.imported = append(p.imported, d+":"+op.File)
	if p.fail {
		return sites.Result{}, errString("arşivde wp-config.php bulunamadı")
	}
	return sites.Result{Steps: []string{"içe aktarma tamam"}}, nil
}
func (p *importProv) Deprovision(d string) error { p.deprov = append(p.deprov, d); return nil }

func TestImportUploadAndSite(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &importProv{}
	srv := New(st, prov)
	srv.ImportDir = filepath.Join(t.TempDir(), "in")
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()

	put := func(name string, body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest("PUT", "/api/v1/import/files/"+name, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		for _, c := range ck {
			req.AddCookie(c)
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}
	if rr := put("../x.tar.gz", []byte("x")); rr.Code != 400 && rr.Code != 404 && rr.Code != 307 {
		t.Fatalf("yol geçişi reddedilmeli: %d", rr.Code)
	}
	if rr := put("evil.sh", []byte("x")); rr.Code != 400 {
		t.Fatalf("uzantı reddedilmeli: %d", rr.Code)
	}
	if rr := put("site.tar.gz", []byte("içerik")); rr.Code != 200 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if _, err := os.Stat(filepath.Join(srv.ImportDir, "site.tar.gz")); err != nil {
		t.Fatal(err)
	}
	if rr := do(t, h, "GET", "/api/v1/import/files", "", ck); rr.Code != 200 || !bytes.Contains(rr.Body.Bytes(), []byte("site.tar.gz")) {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	// failure rolls the new site back
	prov.fail = true
	body := `{"file":"site.tar.gz","domain":"yeni.example.com","admin_email":"a@b.com"}`
	if rr := do(t, h, "POST", "/api/v1/import", body, ck); rr.Code != 400 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if len(prov.deprov) != 1 {
		t.Fatalf("başarısız içe aktarma siteyi geri almalı: %v", prov.deprov)
	}
	if l, _ := st.ListSites(); len(l) != 0 {
		t.Fatal("site kaydı kalmamalı")
	}
	prov.fail = false
	if rr := do(t, h, "POST", "/api/v1/import", body, ck); rr.Code != http.StatusCreated {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if _, err := os.Stat(filepath.Join(srv.ImportDir, "site.tar.gz")); err == nil {
		t.Fatal("başarılı içe aktarmadan sonra arşiv silinmeli")
	}
	if rr := do(t, h, "POST", "/api/v1/import", `{"file":"yok.tar.gz","domain":"b.example.com","admin_email":"a@b.com"}`, ck); rr.Code != 400 {
		t.Fatalf("%d", rr.Code)
	}
}
