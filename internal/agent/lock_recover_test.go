package agent

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// While some other operation holds the agent-wide lock, the whole WordPress toolkit flows still run to the end: backup,
// the change, the load check and the automatic restore take the site's lock only. A path that still reached for l.mu
// (a forgotten helper) would stall here although the hang test (sitelock_test.go) stops before it gets there.
func TestWPFlowsNeverNeedTheAgentWideLock(t *testing.T) {
	pair := []sites.WPReplacePair{{Search: "https://canli.com", Replace: "https://t.com"}}
	cases := []struct {
		name string
		mk   func() (*Linux, func())
	}{
		{"guncelleme", func() (*Linux, func()) {
			l, _ := newWPK()
			return l, func() { _, _ = l.WPUpdate("ornek.com", "all", "") }
		}},
		{"guncelleme geri yukleme", func() (*Linux, func()) {
			l, _ := newWPK(wpkRule{sub: "public eval echo", err: true})
			return l, func() { _, _ = l.WPUpdate("ornek.com", "plugin", "") }
		}},
		{"arama-degistirme", func() (*Linux, func()) {
			l, _ := newWPK(wpkRule{sub: "search-replace", out: replTable})
			return l, func() { _, _ = l.WPKit("ornek.com", sites.WPKitOp{Op: "replace", Pairs: pair}) }
		}},
		{"arama-degistirme geri yukleme", func() (*Linux, func()) {
			l, _ := newWPK(wpkRule{sub: "search-replace", out: "Error: boom", err: true})
			return l, func() { _, _ = l.WPKit("ornek.com", sites.WPKitOp{Op: "replace", Pairs: pair}) }
		}},
		{"eklenti kurma", func() (*Linux, func()) {
			l, _ := newWPK()
			return l, func() {
				_, _ = l.WPKit("ornek.com", sites.WPKitOp{Op: "install", Kind: "plugin", Slug: "akismet", Activate: true})
			}
		}},
		{"eklenti guncelleme", func() (*Linux, func()) {
			l, _ := newWPK(wpkRule{sub: "public eval echo", err: true})
			return l, func() { _, _ = extPlug(l, "plugin", "update", "akismet") }
		}},
		{"eklenti etkinlestirme geri alma", func() (*Linux, func()) {
			l, _ := newWPK(wpkRule{sub: "public eval echo", err: true})
			return l, func() { _, _ = extPlug(l, "plugin", "activate", "bad-plugin") }
		}},
		{"cekirdek onarimi", func() (*Linux, func()) {
			l, _ := newWPK(wpkRule{sub: "core version", out: "6.5.2"})
			return l, func() { _, _ = l.Security("ornek.com", sites.SecurityOp{Op: "core_repair"}) }
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l, run := c.mk()
			l.mu.Lock() // another operation (apt, Caddy reload...) is running
			defer l.mu.Unlock()
			if !completes(run, 5*time.Second) {
				t.Fatal("akış genel ajan kilidini bekliyor")
			}
		})
	}
}

// The lock order has to hold against the one other mutual exclusion the agent has: the PHP job / system update apt
// exclusion (phpJobs). The real entry points run side by side over the same sites; any ordering mistake stalls.
func TestPHPJobSystemUpdateAndSiteLocksDoNotDeadlock(t *testing.T) {
	l := &Linux{}
	quit := make(chan struct{})
	var wg sync.WaitGroup
	spin := func(f func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-quit:
					return
				default:
					f()
				}
			}
		}()
	}
	spin(func() { // Sistem güncellemeleri apply: apt exclusion, services (write), global
		if l.phpj.sysBegin() != nil {
			return
		}
		un := l.lockServices()
		l.mu.Lock()
		l.mu.Unlock()
		un()
		l.phpj.sysEnd()
	})
	spin(func() { // PHP removal job: takes the global lock for its apt run
		if err := l.runPHPJob("remove", "8.2", func(phpJobCtl) error {
			l.mu.Lock()
			defer l.mu.Unlock()
			return nil
		}); err == nil {
			l.phpj.wait()
		}
	})
	spin(func() { l.lockSiteWP("a.com")() })
	spin(func() { l.lockSiteWP("b.com")() })
	spin(func() { l.lockSite("a.com")() })
	spin(func() { l.lockSites("b.com", "a.com")() })
	time.Sleep(1500 * time.Millisecond)
	close(quit)
	fin := make(chan struct{})
	go func() { wg.Wait(); close(fin) }()
	select {
	case <-fin:
	case <-time.After(10 * time.Second):
		t.Fatal("PHP işi / sistem güncellemesi / site kilitleri kilitlendi")
	}
	if l.sl.held() != 0 {
		t.Fatalf("site kilit kayıtları sızdı: %d", l.sl.held())
	}
}

// hangPull wraps an apps host: the FIRST `docker pull` blocks until released (a slow download), everything else passes.
type hangPull struct {
	inner   *appsHost
	mu      sync.Mutex
	entered chan struct{}
	release chan struct{}
	pulls   int
}

func (h *hangPull) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "docker" && len(args) > 0 && args[0] == "pull" {
		h.mu.Lock()
		h.pulls++
		first := h.pulls == 1
		h.mu.Unlock()
		if first {
			close(h.entered)
			select {
			case <-h.release:
			case <-ctx.Done():
			}
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.inner.Run(ctx, stdin, name, args...)
}
func (h *hangPull) WriteFile(p string, d []byte, m os.FileMode) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.inner.WriteFile(p, d, m)
}
func (h *hangPull) Remove(p string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.inner.Remove(p)
}

// A Docker image download takes minutes on a slow link and used to run under the agent-wide lock.
func TestAppInstallPullRunsOutsideTheAgentLock(t *testing.T) {
	h := &hangPull{inner: &appsHost{fakeHost: newFake()}, entered: make(chan struct{}), release: make(chan struct{})}
	l := &Linux{H: h}
	done := make(chan error, 1)
	go func() {
		_, err := l.Apps(sites.AppOp{Op: "install", App: "n8n", Domain: "flow.example.com"})
		done <- err
	}()
	waitCl(t, h.entered, "docker pull başlamadı")
	if !l.mu.TryLock() {
		t.Fatal("görüntü indirilirken genel ajan kilidi tutuluyor")
	}
	l.mu.Unlock()
	if !completes(func() { _, _ = l.Apps(sites.AppOp{Op: "list"}) }, 2*time.Second) {
		t.Fatal("indirme sürerken başka işlem bekledi")
	}
	close(h.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("kurulum bitmedi")
	}
	if !h.inner.has("docker run") {
		t.Fatalf("kurulum tamamlanmadı: %v", h.inner.cmds)
	}
}

// The pre-download decides nothing: where the locked install would refuse anyway, nothing is downloaded.
func TestAppPrePullSkipsRefusedInstalls(t *testing.T) {
	h := &appsHost{fakeHost: newFake()}
	l := &Linux{H: h}
	h.files[caddyDir+"/flow.example.com.caddy"] = "x" // the name is taken
	if _, err := l.Apps(sites.AppOp{Op: "install", App: "n8n", Domain: "flow.example.com"}); err == nil {
		t.Fatal("hata bekleniyordu")
	}
	if _, err := l.Apps(sites.AppOp{Op: "install", App: "yok", Domain: "x.example.com"}); err == nil {
		t.Fatal("hata bekleniyordu")
	}
	if h.has("docker pull") {
		t.Fatalf("reddedilecek kurulum için imaj indirilmemeli: %v", h.cmds)
	}
}

// The wait for Caddy's certificate (up to 30 s) runs under the agent lock; it ends as soon as the context does.
func TestMailTLSCertWaitEndsWithContext(t *testing.T) {
	old := certWait
	certWait = 5 * time.Second
	defer func() { certWait = old }()
	l := &Linux{H: newFake()}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	st := &mState{}
	if !completes(func() { _ = l.mailTLS(ctx, st, "mail.example.com", func(string) {}) }, 2*time.Second) {
		t.Fatal("sertifika beklemesi bağlam iptal edilince bitmedi")
	}
	if !strings.Contains(st.TLS, "selfsigned") {
		t.Fatalf("sertifika bulunamayınca geçici sertifikaya düşmeli: %q", st.TLS)
	}
}
