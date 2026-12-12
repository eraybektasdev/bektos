package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
	"github.com/bektos/bektos/internal/system"
)

type usageProv struct {
	sites.DryRun
	calls int
}

func (u *usageProv) Usage() ([]sites.SiteUsage, error) {
	u.calls++
	return []sites.SiteUsage{{Domain: "a.example.com", DiskKB: 100}}, nil
}

func TestMetricsAndUsageEndpoints(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &usageProv{}
	srv := New(st, prov)
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()

	if rr := do(t, h, "GET", "/api/v1/system/metrics", "", nil); rr.Code != 401 {
		t.Fatalf("giriş gerekli: %d", rr.Code)
	}
	var m struct {
		Samples []system.Sample `json:"samples"`
		Alerts  []system.Alert  `json:"alerts"`
	}
	rr := do(t, h, "GET", "/api/v1/system/metrics?hours=999", "", ck)
	if rr.Code != 200 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	json.Unmarshal(rr.Body.Bytes(), &m)
	if len(m.Samples) != 0 || m.Alerts == nil {
		t.Fatalf("boşken boş liste dönmeli: %+v", m)
	}

	// sampling: a full disk produces an alert, written to the audit log once, not every minute
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "stat"), []byte("cpu  1 0 1 8 0\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "meminfo"), []byte("MemTotal: 1000 kB\nMemAvailable: 50 kB\n"), 0o644)
	srv.mon.sampler = &system.Sampler{Proc: dir, DiskPath: dir}
	for i := 0; i < 3; i++ {
		srv.sampleOnce(time.Now().Add(time.Duration(i) * time.Minute))
	}
	rr = do(t, h, "GET", "/api/v1/system/metrics", "", ck)
	json.Unmarshal(rr.Body.Bytes(), &m)
	if len(m.Samples) != 3 {
		t.Fatalf("3 örnek beklenirdi: %d", len(m.Samples))
	}
	var mem int
	entries, _ := st.ListAudit(50)
	for _, e := range entries {
		if e.Action == "alert.memory.warn" {
			mem++
		}
	}
	if mem != 1 {
		t.Fatalf("bellek uyarısı denetim günlüğüne bir kez yazılmalı: %d", mem)
	}

	for i := 0; i < 3; i++ {
		if rr := do(t, h, "GET", "/api/v1/system/usage", "", ck); rr.Code != 200 {
			t.Fatalf("%d", rr.Code)
		}
	}
	if prov.calls != 1 {
		t.Fatalf("kullanım önbelleklenmeli: %d çağrı", prov.calls)
	}
	do(t, h, "GET", "/api/v1/system/usage?fresh=1", "", ck)
	if prov.calls != 2 {
		t.Fatal("fresh önbelleği atlamalı")
	}
}

// slowUsageProv blocks in Usage() and reports whether the monitor lock was free meanwhile.
type slowUsageProv struct {
	sites.DryRun
	in, release chan struct{}
}

func (p *slowUsageProv) Usage() ([]sites.SiteUsage, error) {
	close(p.in)
	<-p.release
	return []sites.SiteUsage{{Domain: "a.example.com", DiskKB: 1}}, nil
}

// A slow `du` pass must not hold the lock the minute sampler needs (metric alerts, history gaps).
func TestSiteUsageDoesNotBlockSampler(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &slowUsageProv{in: make(chan struct{}), release: make(chan struct{})}
	srv := New(st, prov)
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	done := make(chan struct{})
	go func() {
		do(t, h, "GET", "/api/v1/system/usage?fresh=1", "", ck)
		close(done)
	}()
	select {
	case <-prov.in:
	case <-time.After(5 * time.Second):
		t.Fatal("Usage çağrılmadı")
	}
	got := make(chan bool, 1)
	go func() {
		ok := srv.mon.mu.TryLock()
		if ok {
			srv.mon.mu.Unlock()
		}
		got <- ok
	}()
	if !<-got {
		t.Error("Usage() sürerken izleme kilidi (mon.mu) tutuluyor: dakikalık örnekleyici bekler")
	}
	close(prov.release)
	<-done
}
