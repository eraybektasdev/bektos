package agent

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// gateHost wraps the in-memory host so goroutines can use it, and can make one kind of command hang the way a wp-cli
// stuck in tenant code (a wp-config.php or mu-plugin that never returns) does: until the context ends or release closes.
type gateHost struct {
	mu      sync.Mutex
	h       *memHost
	hang    atomic.Value // string: command substring that hangs ("" = none)
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func newGate(h *memHost) *gateHost {
	g := &gateHost{h: h, entered: make(chan struct{}), release: make(chan struct{})}
	g.hang.Store("")
	return g
}

func (g *gateHost) arm(sub string) { g.hang.Store(sub) }

func (g *gateHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if sub, _ := g.hang.Load().(string); sub != "" && strings.Contains(name+" "+strings.Join(args, " "), sub) {
		g.once.Do(func() { close(g.entered) })
		select {
		case <-g.release:
		case <-ctx.Done():
		}
		return "", errors.New("killed")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.h.Run(ctx, stdin, name, args...)
}

func (g *gateHost) WriteFile(p string, d []byte, m os.FileMode) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.h.WriteFile(p, d, m)
}

func (g *gateHost) Remove(p string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.h.Remove(p)
}

func (g *gateHost) file(p string) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	v, ok := g.h.files[p]
	return v, ok
}

func waitCl(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("zaman aşımı: %s", what)
	}
}

// completes reports whether f returns within d.
func completes(f func(), d time.Duration) bool {
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// otherSiteOp is any operation that takes the agent lock (and a site lock) for a site other than the hanging one.
func otherSiteOp(l *Linux) func() {
	return func() { _, _ = l.Cron("diger.com", sites.CronOp{Op: "list"}) }
}

// WP-V-GUV-2: wp-cli loads wp-config.php and mu-plugins, which the site owner can write, and used to run under the agent-wide
// lock. A hang there froze every other site's operation. Now the hanging action holds its own site's lock only.
func TestWPKitHangHoldsOnlyItsOwnSiteLock(t *testing.T) {
	l, mem := wpSite()
	g := newGate(mem)
	l.H = g
	g.arm("plugin install")
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = l.WPKit("ornek.com", sites.WPKitOp{Op: "install", Kind: "plugin", Slug: "akismet"})
	}()
	waitCl(t, g.entered, "wp-cli komutu başlamadı")

	if !l.mu.TryLock() {
		t.Fatal("takılan wp-cli genel ajan kilidini tutuyor (başka sitelerin işlemleri donar)")
	}
	l.mu.Unlock()
	if !completes(otherSiteOp(l), 2*time.Second) {
		t.Fatal("başka sitenin işlemi takılan wp-cli yüzünden bekliyor")
	}
	// the same site stays excluded, as it was under the agent-wide lock: nothing else may change a site mid-update
	blocked := make(chan struct{})
	go func() { _, _ = l.Cron("ornek.com", sites.CronOp{Op: "list"}); close(blocked) }()
	select {
	case <-blocked:
		t.Fatal("aynı sitenin başka işlemi site kilidi tutulurken çalıştı")
	case <-time.After(200 * time.Millisecond):
	}
	if !completes(func() { l.sl.lock("diger.org")() }, time.Second) {
		t.Fatal("site kilitleri birbirinden bağımsız olmalı")
	}
	close(g.release)
	waitCl(t, blocked, "site kilidi bırakılınca aynı sitenin işlemi sürmedi")
	wg.Wait()
	if l.sl.held() != 0 {
		t.Fatalf("site kilit kayıtları sızdı: %d", l.sl.held())
	}
}

// The same holds for the other tenant-code paths moved off the agent-wide lock: the guarded update, the plugin/theme tools
// and the security core repair.
func TestWPUpdateToolsAndCoreRepairHoldOnlySiteLock(t *testing.T) {
	cases := []struct {
		name, hang string
		run        func(l *Linux)
	}{
		{"wpupdate", "plugin update", func(l *Linux) { _, _ = l.WPUpdate("ornek.com", "plugin", "") }},
		{"extwp", "plugin activate", func(l *Linux) {
			_, _ = l.Ext(sites.ExtOp{Op: "wp.plugin", Domain: "ornek.com", Str: map[string]string{"action": "activate", "slug": "akismet"}})
		}},
		{"core_repair", "core version", func(l *Linux) { _, _ = l.Security("ornek.com", sites.SecurityOp{Op: "core_repair"}) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l, mem := wpSite()
			g := newGate(mem)
			l.H = g
			g.arm(c.hang)
			done := make(chan struct{})
			go func() { c.run(l); close(done) }()
			waitCl(t, g.entered, "wp-cli komutu başlamadı")
			if !l.mu.TryLock() {
				t.Fatal("genel ajan kilidi tutuluyor")
			}
			l.mu.Unlock()
			if !completes(otherSiteOp(l), 2*time.Second) {
				t.Fatal("başka sitenin işlemi bekliyor")
			}
			close(g.release)
			waitCl(t, done, "işlem bitmedi")
		})
	}
}

// Service restarts (MariaDB, apt upgrades) still wait for a running wp-cli action and hold new ones back, as they did when
// the agent-wide lock covered both: a database restart in the middle of a restore would leave a half-loaded dump.
func TestServiceRestartExcludesWPActionsButNotOtherWork(t *testing.T) {
	l, mem := wpSite()
	g := newGate(mem)
	l.H = g
	g.arm("plugin install")
	go func() { _, _ = l.WPKit("ornek.com", sites.WPKitOp{Op: "install", Kind: "plugin", Slug: "akismet"}) }()
	waitCl(t, g.entered, "wp-cli komutu başlamadı")

	got := make(chan struct{})
	go func() { l.lockServices()(); close(got) }()
	select {
	case <-got:
		t.Fatal("servis yeniden başlatma, süren wp-cli işlemini beklemedi")
	case <-time.After(200 * time.Millisecond):
	}
	// a writer is pending: a NEW wp action waits behind it (no starvation), but plain site work on other sites is free
	if !completes(otherSiteOp(l), 2*time.Second) {
		t.Fatal("bekleyen servis kilidi sıradan site işlemlerini tutuyor")
	}
	close(g.release)
	waitCl(t, got, "servis kilidi wp-cli bitince alınamadı")
}

// extSuspend used to hold the agent-wide lock through the ~150 s health wait. The global lock is let go once the site is
// live again; the site's own lock stays until the answer is ready.
func TestSuspendOffReleasesGlobalLockBeforeHealthWait(t *testing.T) {
	l, mem := wpSite()
	if _, err := l.Ext(suspendOp("suspend.on")); err != nil {
		t.Fatal(err)
	}
	g := newGate(mem)
	l.H = g
	g.arm("http_code")
	type out struct {
		res sites.ExtResult
		err error
	}
	done := make(chan out, 1)
	go func() { r, e := l.Ext(suspendOp("suspend.off")); done <- out{r, e} }()
	waitCl(t, g.entered, "sağlık denetimi başlamadı")

	if !l.mu.TryLock() {
		t.Fatal("sağlık beklemesi genel ajan kilidini tutuyor")
	}
	l.mu.Unlock()
	if !completes(otherSiteOp(l), 2*time.Second) {
		t.Fatal("başka sitenin işlemi sağlık beklemesine takıldı")
	}
	// the site is live: its suspension record is already gone (a crash or cancel during the wait must not leave it "suspended")
	for _, e := range []string{"json", "caddy", "pool"} {
		if _, ok := g.file("/var/lib/bektos/suspended/ornek.com." + e); ok {
			t.Errorf("site canlı ama askı durum dosyası duruyor: %s", e)
		}
	}
	if v, _ := g.file("/etc/caddy/sites/ornek.com.caddy"); !strings.Contains(v, "php_fastcgi") {
		t.Error("asıl vhost geri yazılmadı")
	}
	same := make(chan struct{})
	go func() { _, _ = l.Ext(suspendOp("suspend.status")); close(same) }()
	select {
	case <-same:
		t.Fatal("aynı sitenin başka işlemi site kilidi tutulurken çalıştı")
	case <-time.After(200 * time.Millisecond):
	}
	close(g.release)
	r := <-done
	if r.err != nil {
		t.Fatal(r.err)
	}
	if !strings.Contains(strings.Join(r.res.Steps, "|"), "UYARI") { // the killed probe reads as 0: advisory only
		t.Errorf("sağlık uyarısı bekleniyordu: %v", r.res.Steps)
	}
	waitCl(t, same, "site kilidi bırakılmadı")
}

// A suspension that fails before going live must still release both locks (the early release is not reached).
func TestSuspendOffFailureReleasesLocks(t *testing.T) {
	l, mem := wpSite()
	if _, err := l.Ext(suspendOp("suspend.on")); err != nil {
		t.Fatal(err)
	}
	delete(mem.files, "/var/lib/bektos/suspended/ornek.com.caddy") // the saved vhost is gone: suspendOff refuses
	if _, err := l.Ext(suspendOp("suspend.off")); err == nil {
		t.Fatal("hata bekleniyordu")
	}
	if !l.mu.TryLock() {
		t.Fatal("başarısız işlem genel kilidi bırakmadı")
	}
	l.mu.Unlock()
	if l.sl.held() != 0 {
		t.Fatal("site kilidi bırakılmadı")
	}
}

// Lock order: [services writer] -> site locks (sorted) -> [services reader | global]. Every combination that can meet in
// the agent runs in parallel, over overlapping sites, in both directions (Clone a->b and b->a, a PHP/system-update style
// writer, the suspend-style hold-and-release). Any ordering mistake shows up as a stall here.
func TestLockOrderingHasNoDeadlock(t *testing.T) {
	l := &Linux{}
	var wg sync.WaitGroup
	stop := time.After(1500 * time.Millisecond)
	quit := make(chan struct{})
	go func() { <-stop; close(quit) }()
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
	spin(func() { l.lockSites("a.com", "b.com")() })
	spin(func() { l.lockSites("B.com", "a.com")() }) // reverse, mixed case: same keys
	spin(func() { l.lockSites("a.com", "A.COM.")() })
	spin(func() { l.lockSite("a.com")() })
	spin(func() { l.lockSite("b.com")() })
	spin(func() { l.lockSiteWP("a.com")() })
	spin(func() { l.lockSiteWP("b.com")() })
	spin(func() { l.lockServices()(); l.mu.Lock(); l.mu.Unlock() }) // system update / MariaDB switch: services, then global
	spin(func() { l.mu.Lock(); l.mu.Unlock() })                     // global-only (firewall, mail, php removal...)
	spin(func() {                                                   // suspend / sftpx: site lock, global, early global release, site lock last
		u := l.sl.lock("a.com")
		g := l.holdGlobal()
		g.release()
		g.release()
		u()
	})
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		t.Fatal("kilitler kilitlendi (sıra hatası)")
	}
	if l.sl.held() != 0 {
		t.Fatalf("site kilit kayıtları sızdı: %d", l.sl.held())
	}
}

// Two real operations that lock the same pair of sites in opposite directions (clone and push) finish.
func TestCloneAndPushOppositeDirectionsDoNotDeadlock(t *testing.T) {
	l := &Linux{H: &gateHost{h: newMem(nil), entered: make(chan struct{}), release: make(chan struct{})}}
	l.H.(*gateHost).hang.Store("")
	if !completes(func() {
		var wg sync.WaitGroup
		for i := 0; i < 20; i++ {
			wg.Add(2)
			go func() { defer wg.Done(); _, _ = l.Clone("a.com", "b.com", "", false) }()
			go func() { defer wg.Done(); _, _ = l.Push("b.com", "a.com", "code") }()
		}
		wg.Wait()
	}, 20*time.Second) {
		t.Fatal("karşılıklı klon/aktarım kilitlendi")
	}
}

// siteLocks keys ignore case and a trailing dot, so "A.com" and "a.com" are one lock and lockSites does not wait on itself.
func TestSiteLockKeyNormalised(t *testing.T) {
	l := &Linux{}
	if !completes(func() { l.lockSites("Ornek.COM", "ornek.com.", " ornek.com ")() }, time.Second) {
		t.Fatal("aynı alan adının farklı yazımları kendi kendini kilitledi")
	}
	un := l.sl.lock("Ornek.com")
	if completes(func() { l.sl.lock("ornek.com")() }, 100*time.Millisecond) {
		t.Fatal("farklı yazım aynı kilidi paylaşmalı")
	}
	un()
}

// Releasing twice must not unlock a lock somebody else holds now (a fatal runtime error that no recover can catch).
func TestLockReleaseIsIdempotent(t *testing.T) {
	l := &Linux{}
	un := l.lockSite("a.com")
	un()
	l.mu.Lock() // another holder
	un()        // late second release: no-op
	if l.mu.TryLock() {
		t.Fatal("ikinci bırakma başkasının kilidini açtı")
	}
	l.mu.Unlock()
	w := l.lockSiteWP("a.com")
	w()
	w()
	s := l.lockSites("a.com", "b.com")
	s()
	s()
}

// A panic inside a locked section must leave the locks free (the handler recovers the panic; a lock still held would
// freeze every later operation). These were the windows that locked and unlocked without defer.
type panicHost struct {
	armed atomic.Bool
	inner Host
}

func (p *panicHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if p.armed.Load() {
		panic("sahte ana makine çöktü")
	}
	return p.inner.Run(ctx, stdin, name, args...)
}
func (p *panicHost) WriteFile(path string, d []byte, m os.FileMode) error {
	return p.inner.WriteFile(path, d, m)
}
func (p *panicHost) Remove(path string) error { return p.inner.Remove(path) }

func mustPanic(t *testing.T, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal("sahte ana makine çökmeliydi")
		}
	}()
	f()
}

func TestPanicInLockedSectionLeavesAgentLockFree(t *testing.T) {
	t.Run("mailUsage", func(t *testing.T) {
		ph := &panicHost{inner: newMem(nil)}
		l := &Linux{H: ph}
		ph.armed.Store(true)
		mustPanic(t, func() { _, _ = l.mailUsage() })
		if !l.mu.TryLock() {
			t.Fatal("mailUsage panikte genel kilidi tuttu")
		}
		l.mu.Unlock()
		if !mailUsageMu.TryLock() {
			t.Fatal("mailUsage panikte ölçüm kilidini tuttu")
		}
		mailUsageMu.Unlock()
	})
	t.Run("phpRemoveStart", func(t *testing.T) {
		ph := &panicHost{inner: newMem(nil)}
		l := &Linux{H: ph}
		ph.armed.Store(true)
		mustPanic(t, func() { _ = l.phpRemoveStart(context.Background(), "8.2") })
		if !l.mu.TryLock() {
			t.Fatal("PHP kaldırma ön denetimi panikte genel kilidi tuttu")
		}
		l.mu.Unlock()
	})
	t.Run("site islemleri", func(t *testing.T) {
		ph := &panicHost{inner: newMem(nil)}
		l := &Linux{H: ph}
		ph.armed.Store(true)
		mustPanic(t, func() { _, _ = l.Cron("ornek.com", sites.CronOp{Op: "list"}) })
		mustPanic(t, func() { _, _ = l.WPKit("ornek.com", sites.WPKitOp{Op: "install", Kind: "plugin", Slug: "akismet"}) })
		mustPanic(t, func() { _, _ = l.Ext(suspendOp("suspend.on")) })
		mustPanic(t, func() { _, _ = l.Security("ornek.com", sites.SecurityOp{Op: "core_repair"}) })
		if !l.mu.TryLock() {
			t.Fatal("panik genel kilidi açık bıraktı")
		}
		l.mu.Unlock()
		if !l.svc.TryLock() {
			t.Fatal("panik servis kilidinin okuma tarafını açık bıraktı")
		}
		l.svc.Unlock()
		if l.sl.held() != 0 {
			t.Fatalf("panik site kilidini açık bıraktı (%d)", l.sl.held())
		}
	})
}
