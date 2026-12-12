package api

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// panicProv panics in every provisioner call that runs under the panel's createMu.
type panicProv struct{ sites.DryRun }

func (panicProv) Backup(string) (sites.BackupInfo, error)  { panic("sahte ajan istemcisi çöktü") }
func (panicProv) Ext(sites.ExtOp) (sites.ExtResult, error) { panic("sahte ajan istemcisi çöktü") }
func (panicProv) WPKit(string, sites.WPKitOp) (sites.WPKitResult, error) {
	panic("sahte ajan istemcisi çöktü")
}

func mustPanicAPI(t *testing.T, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal("sahte sağlayıcı çökmeliydi")
		}
	}()
	f()
}

// createMu serializes site creation, restores, suspensions and backups. These four call sites used to lock it and unlock it
// again after the agent call without a defer: a panic in between (net/http recovers handler panics; the scheduler's goroutine
// has no recover at all) left it locked, and every later create/restore/suspend hung forever.
func TestCreateMuIsReleasedWhenProvisionerPanics(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	srv := New(st, panicProv{})
	free := func(what string) {
		t.Helper()
		got := make(chan bool, 1)
		go func() {
			ok := srv.createMu.TryLock()
			if ok {
				srv.createMu.Unlock()
			}
			got <- ok
		}()
		select {
		case ok := <-got:
			if !ok {
				t.Fatalf("%s: createMu panikten sonra açık kaldı", what)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: createMu denetimi takıldı", what)
		}
	}
	site := store.Site{ID: 1, Domain: "a.example.com", Kind: "wordpress"}

	mustPanicAPI(t, func() { _, _ = srv.scheduledBackup(site, sites.BackupScopeAll) })
	free("zamanlı yedek")

	mustPanicAPI(t, func() {
		_, _ = srv.runWPPolicy(site, store.WPPolicy{Enabled: true, Core: "all"}, "zamanlayıcı", "", time.Now())
	})
	free("WP politika çalıştırma")

	// the HTTP handlers (backup create, suspend): called directly, so the panic reaches the test instead of net/http's recover
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if len(ck) == 0 {
		t.Fatal("oturum açılamadı")
	}
	if _, err := st.CreateSite("a.example.com", "wordpress", "active", 20001, "", ""); err != nil {
		t.Skip("site eklenemedi:", err)
	}
	for _, c := range []struct{ name, path, body string }{
		{"yedek oluşturma", "/api/v1/sites/1/backups", `{}`},
		{"askıya alma", "/api/v1/sites/1/suspend", `{}`},
	} {
		req := httptest.NewRequest("POST", c.path, strings.NewReader(c.body))
		req.Header.Set("Content-Type", "application/json")
		for _, k := range ck {
			req.AddCookie(k)
		}
		panicked := func() (p bool) {
			defer func() { p = recover() != nil }()
			h.ServeHTTP(httptest.NewRecorder(), req)
			return false
		}()
		t.Logf("%s: panik yayıldı=%v", c.name, panicked)
		free(c.name)
	}
}
