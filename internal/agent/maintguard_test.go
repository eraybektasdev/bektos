package agent

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// maintSim wraps a test host and keeps the state of the site's real .maintenance file: wp-cli switches it, the backup
// archive carries it (the archive of a guarded run is taken while the site is in maintenance mode, see holdMaintenance)
// and a restore brings it back with the files. It answers like the real wp-cli (status text, "already deactivated"
// error) and can script the HTTP status codes the guarded run sees.
type maintSim struct {
	Host
	path        string   // wp --path of the watched site
	file        bool     // public/.maintenance exists
	archived    bool     // the last archive was taken while the file existed
	http        []string // answers of successive http_code probes; the last one repeats
	httpN       int
	deactFails  bool // wp maintenance-mode deactivate itself fails (not the "already off" case)
	fileRemoved int  // times the file was removed directly (not through wp)
}

func (m *maintSim) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	out, err := m.Host.Run(ctx, stdin, name, args...)
	c := name + " " + strings.Join(args, " ")
	switch {
	case strings.Contains(c, "--path="+m.path+" ") && strings.Contains(c, "maintenance-mode "):
		switch {
		case strings.HasSuffix(c, "maintenance-mode status"):
			if m.file {
				return "Maintenance mode is active.", nil
			}
			return "Maintenance mode is not active.", nil
		case strings.HasSuffix(c, "maintenance-mode activate"):
			if err == nil {
				m.file = true
			}
		case strings.HasSuffix(c, "maintenance-mode deactivate"):
			if m.deactFails {
				return "", errNo
			}
			if !m.file {
				return "Error: Maintenance mode already deactivated.", errNo
			}
			m.file = false
			return "Success: Deactivated Maintenance mode.", nil
		}
	case name == "runuser" && strings.Contains(c, " rm ") && strings.Contains(c, m.path+"/.maintenance"):
		m.file = false
		m.fileRemoved++
	case name == "runuser" && strings.Contains(c, "sh -c") && strings.Contains(c, m.path+"/.maintenance") && strings.Contains(stdin, "$upgrading"):
		m.file = true // a refresh rewrites the file
	case name == "tar" && strings.Contains(c, "-czf"):
		m.archived = m.file
	case name == "tar" && strings.Contains(c, "-xzf"):
		m.file = m.archived // the restore brings back whatever the archive held
	case name == "curl" && strings.Contains(c, "http_code") && len(m.http) > 0:
		i := m.httpN
		if i >= len(m.http) {
			i = len(m.http) - 1
		}
		m.httpN++
		return m.http[i], nil
	}
	return out, err
}

const mtSite = "/srv/sites/ornek.com/public"

// The HTTP check of a search-replace runs after the maintenance mode was released early (so the site can answer); when
// it fails the restore puts the archive's .maintenance file back, and nothing switched the mode off again.
func TestWPKitReplaceHTTPFailureRollbackLeavesNoMaintenanceFile(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "search-replace", out: replTable})
	sim := &maintSim{Host: h, path: mtSite, http: []string{"200", "000"}}
	l.H = sim
	_, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "replace", Pairs: []sites.WPReplacePair{{Search: "https://canli.com", Replace: "https://t.com"}}})
	if err == nil || !strings.Contains(err.Error(), "geri yüklendi") {
		t.Fatalf("geri yükleme bekleniyordu: %v", err)
	}
	if !sim.archived {
		t.Fatal("test varsayımı: arşiv bakım modundayken alınmalıydı")
	}
	if sim.file {
		t.Fatalf(".maintenance geri yüklemeden sonra takılı kaldı (site 503 verir): %v", h.cmds)
	}
}

func TestWPKitReplaceFailedRestoreAlsoClearsMaintenance(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "search-replace", out: replTable})
	sim := &maintSim{Host: h, path: mtSite, http: []string{"200", "000"}}
	l.H = sim
	h.failOn = "mv -T --" // the restore cannot finish
	_, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "replace", Pairs: []sites.WPReplacePair{{Search: "https://canli.com", Replace: "https://t.com"}}})
	if err == nil || !strings.Contains(err.Error(), "DÖNÜLEMEDİ") {
		t.Fatalf("geri yükleme hatası bekleniyordu: %v", err)
	}
	if sim.file {
		t.Fatalf("geri yükleme başarısız olsa da .maintenance bırakılmamalı")
	}
}

func TestWPKitReplaceSuccessLeavesNoMaintenanceFile(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "search-replace", out: replTable})
	sim := &maintSim{Host: h, path: mtSite, http: []string{"200"}}
	l.H = sim
	if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "replace", Pairs: []sites.WPReplacePair{{Search: "https://canli.com", Replace: "https://t.com"}}}); err != nil {
		t.Fatal(err)
	}
	if sim.file {
		t.Fatal("başarıda .maintenance kalmamalı")
	}
}

func TestWPUpdateRollbackLeavesNoMaintenanceFile(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "bektos-ok", err: true})
	sim := &maintSim{Host: h, path: mtSite}
	l.H = sim
	if _, err := l.WPUpdate("ornek.com", "plugin", ""); err == nil {
		t.Fatal("geri alma bekleniyordu")
	}
	if !sim.archived || sim.file {
		t.Fatalf("arşiv bakımdayken alınmalı (%v), geri yüklemeden sonra dosya kalmamalı (%v)", sim.archived, sim.file)
	}
}

func TestPushRollbackLeavesNoMaintenanceFile(t *testing.T) {
	h := newPush()
	h.failOn = "search-replace"
	h.bkHost.archives = "20200101000000.tar.gz"
	h.bkHost.listing = "db.sql\npublic/wp-config.php"
	sim := &maintSim{Host: h, path: "/srv/sites/dst.com/public"}
	if _, err := (&Linux{H: sim}).Push("src.com", "dst.com", "all"); err == nil {
		t.Fatal("hata bekleniyordu")
	}
	if !sim.archived || sim.file {
		t.Fatalf("arşiv bakımdayken alınmalı (%v), geri yüklemeden sonra dosya kalmamalı (%v)", sim.archived, sim.file)
	}
}

// wp-cli's deactivate needs a working WordPress; when it fails the file must still go (as the site user, never as root
// through a path the tenant controls).
func TestMaintenanceReleaseFallsBackToRemovingTheFile(t *testing.T) {
	l, h := newWPK()
	sim := &maintSim{Host: h, path: mtSite, deactFails: true}
	l.H = sim
	if _, err := l.WPUpdate("ornek.com", "core", ""); err != nil {
		t.Fatal(err)
	}
	if sim.file || sim.fileRemoved != 1 {
		t.Fatalf("dosya silinmeliydi: var=%v silme=%d", sim.file, sim.fileRemoved)
	}
	rm := ""
	for _, c := range h.cmds {
		if strings.Contains(c, " rm ") && strings.Contains(c, ".maintenance") {
			rm = c
		}
	}
	if rm != "runuser -u "+ident("ornek.com")+" -- rm -f -- "+mtSite+"/.maintenance" {
		t.Fatalf("site kullanıcısıyla silinmeli: %q", rm)
	}
}

// ---- yenileme ----

// safeHost records the commands of a goroutine-safe fake (the refresh runs beside the operation).
type safeHost struct {
	Host
	mu     sync.Mutex
	cmds   []string
	stdins []string
	status string
}

func (s *safeHost) Run(_ context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	s.mu.Lock()
	s.cmds = append(s.cmds, c)
	s.stdins = append(s.stdins, stdin)
	s.mu.Unlock()
	if strings.HasSuffix(c, "maintenance-mode status") {
		return s.status, nil
	}
	return "", nil
}

func (s *safeHost) refreshes() (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, c := range s.cmds {
		if strings.Contains(c, "sh -c") && strings.Contains(c, ".maintenance") && strings.Contains(s.stdins[i], "$upgrading = ") {
			n++
		}
	}
	return n
}

func (s *safeHost) last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cmds[len(s.cmds)-1]
}

func withRefresh(d time.Duration, f func()) {
	old := maintRefreshEvery
	maintRefreshEvery = d
	defer func() { maintRefreshEvery = old }()
	f()
}

// WordPress ignores a .maintenance file older than 10 minutes (and an upgrade of its own deletes the file when it ends),
// so a long operation has to rewrite it for as long as it holds the mode.
func TestHoldMaintenanceRefreshesTheFileUntilReleased(t *testing.T) {
	s := &safeHost{status: "Maintenance mode is not active."}
	l := &Linux{H: s}
	withRefresh(5*time.Millisecond, func() {
		release, held := l.holdMaintenance(context.Background(), "ornek.com", func(string) {})
		if !held {
			t.Fatal("bakım modu açılmalıydı")
		}
		deadline := time.Now().Add(5 * time.Second)
		for s.refreshes() < 3 && time.Now().Before(deadline) {
			time.Sleep(2 * time.Millisecond)
		}
		if s.refreshes() < 3 {
			t.Fatalf("dosya yenilenmedi: %v", s.cmds)
		}
		release()
		release() // safe to call twice
		n := s.refreshes()
		time.Sleep(40 * time.Millisecond)
		if s.refreshes() != n {
			t.Fatal("bırakıldıktan sonra yenileme sürüyor")
		}
		if !strings.HasSuffix(s.last(), "maintenance-mode deactivate") {
			t.Fatalf("son komut kapatma olmalı: %s", s.last())
		}
		for _, c := range s.cmds {
			if strings.Contains(c, "sh -c") && !strings.HasPrefix(c, "runuser -u "+ident("ornek.com")+" -- sh -c") {
				t.Fatalf("yenileme site kullanıcısıyla çalışmalı: %s", c)
			}
		}
	})
}

func TestHoldMaintenanceAlreadyActiveIsNeverRefreshed(t *testing.T) {
	s := &safeHost{status: "Maintenance mode is active."}
	l := &Linux{H: s}
	withRefresh(5*time.Millisecond, func() {
		release, held := l.holdMaintenance(context.Background(), "ornek.com", func(string) {})
		time.Sleep(40 * time.Millisecond)
		release()
		if held || s.refreshes() != 0 {
			t.Fatalf("kullanıcının kendi bakım moduna dokunulmamalı: held=%v yenileme=%d", held, s.refreshes())
		}
	})
}

func TestHoldMaintenanceRefreshStopsWhenContextEnds(t *testing.T) {
	s := &safeHost{status: "Maintenance mode is not active."}
	l := &Linux{H: s}
	withRefresh(5*time.Millisecond, func() {
		ctx, cancel := context.WithCancel(context.Background())
		release, _ := l.holdMaintenance(ctx, "ornek.com", func(string) {})
		cancel()
		time.Sleep(30 * time.Millisecond)
		n := s.refreshes()
		time.Sleep(40 * time.Millisecond)
		if s.refreshes() != n {
			t.Fatal("iptal edilen bağlamda yenileme sürmemeli")
		}
		release()
		if !strings.HasSuffix(s.last(), "maintenance-mode deactivate") {
			t.Fatalf("kapatma yine de çalışmalı: %s", s.last())
		}
	})
}
