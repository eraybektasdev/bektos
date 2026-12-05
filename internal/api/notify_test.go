package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

func TestNotifyWebhook(t *testing.T) {
	var hits atomic.Int32
	var last atomic.Value
	rx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		last.Store(string(b))
		hits.Add(1)
		if strings.Contains(r.URL.Path, "fail") {
			w.WriteHeader(500)
		}
	}))
	defer rx.Close()
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	srv := New(st, sites.DryRun{})
	srv.notifyAllowLocal = true
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()

	if rr := do(t, h, "PUT", "/api/v1/notify", `{"url":"ftp://x/y"}`, ck); rr.Code != 400 {
		t.Fatalf("şema reddedilmeli: %d", rr.Code)
	}
	if rr := do(t, h, "PUT", "/api/v1/notify", `{"url":"`+rx.URL+`/fail"}`, ck); rr.Code != 400 {
		t.Fatalf("test mesajı başarısızsa kaydedilmemeli: %d", rr.Code)
	}
	if v, _ := st.GetSetting(notifyKey); v != "" {
		t.Fatal("kaydedilmemeliydi")
	}
	rr := do(t, h, "PUT", "/api/v1/notify", `{"url":"`+rx.URL+`/gizli-token"}`, ck)
	if rr.Code != 200 || strings.Contains(rr.Body.String(), "gizli-token") {
		t.Fatalf("adresin yolu (token) geri döndürülmemeli: %d %s", rr.Code, rr.Body)
	}
	before := hits.Load()
	srv.notify("CPU yüksek")
	for i := 0; i < 50 && hits.Load() == before; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if hits.Load() == before || !strings.Contains(last.Load().(string), "CPU yüksek") {
		t.Fatalf("bildirim gitmedi: %v", last.Load())
	}
	// changes need a browser session
	tk := do(t, h, "POST", "/api/v1/tokens", `{"name":"a","scope":"full"}`, ck).Body.String()
	i := strings.Index(tk, `"token":"`)
	token := tk[i+9 : i+9+strings.Index(tk[i+9:], `"`)]
	req := httptest.NewRequest("DELETE", "/api/v1/notify", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 403 && w.Code != 401 {
		t.Fatalf("token ile silinememeli: %d", w.Code)
	}
	if rr := do(t, h, "DELETE", "/api/v1/notify", "", ck); rr.Code != 200 {
		t.Fatal(rr.Code)
	}
}

func TestNotifyBlocksInternalAddresses(t *testing.T) {
	rx := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer rx.Close()
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	srv := New(st, sites.DryRun{}) // allowLocal false: the loopback receiver must be unreachable
	if err := srv.postWebhook(t.Context(), rx.URL, "x"); err == nil {
		t.Fatal("loopback adresine gönderilmemeli")
	}
	if _, err := validWebhook("http://example.com/x", false); err == nil {
		t.Fatal("http reddedilmeli")
	}
}

type failBackup struct{ sites.DryRun }

func (failBackup) Backup(string) (sites.BackupInfo, error) {
	return sites.BackupInfo{}, errString("disk dolu")
}

func TestBackupFailureNotifies(t *testing.T) {
	var got atomic.Value
	rx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.Store(string(b))
	}))
	defer rx.Close()
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	srv := New(st, failBackup{})
	srv.notifyAllowLocal = true
	_ = st.SetSetting(notifyKey, rx.URL+"/x")
	if _, err := st.CreateSite("a.example.com", "wordpress", "active", 0, "", ""); err != nil {
		t.Fatal(err)
	}
	srv.backupAll()
	for i := 0; i < 50 && got.Load() == nil; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if got.Load() == nil || !strings.Contains(got.Load().(string), "a.example.com") {
		t.Fatalf("yedek hatası bildirilmedi: %v", got.Load())
	}
}
