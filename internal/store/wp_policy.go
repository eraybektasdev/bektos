package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// WordPress güncelleme politikası (site başına): hangi güncellemeler zamanlı olarak otomatik uygulanır. Satır yoksa
// site hiçbir şeyi otomatik güncellemez. Zamanlar UTC'dir; her çalışma yedek alır ve site bozulursa geri yükler.

const (
	WPCoreOff   = "off"   // çekirdeğe dokunma
	WPCoreMinor = "minor" // yalnız küçük sürüm (güvenlik/bakım: 6.7.1 → 6.7.2)
	WPCoreAll   = "all"   // her yeni sürüm (büyük sürüm dahil)
)

type WPPolicy struct {
	SiteID     int64     `json:"site_id"`
	Enabled    bool      `json:"enabled"`
	Core       string    `json:"core"`    // off | minor | all
	Plugins    bool      `json:"plugins"` // eklentileri güncelle
	Themes     bool      `json:"themes"`  // temaları güncelle
	Freq       string    `json:"freq"`    // daily | weekly
	Hour       int       `json:"hour"`    // 0-23 (UTC)
	Weekday    int       `json:"weekday"` // weekly: 0=Pazar … 6=Cumartesi
	LastRun    time.Time `json:"last_run"`
	LastStatus string    `json:"last_status"` // "" | ok | nothing | failed | skipped
	LastMsg    string    `json:"last_msg,omitempty"`
}

// DefaultWPPolicy: satır yokken arayüzün gösterdiği başlangıç değerleri (kapalı, yalnız küçük sürüm, günlük 04:00 UTC).
func DefaultWPPolicy(siteID int64) WPPolicy {
	return WPPolicy{SiteID: siteID, Core: WPCoreMinor, Freq: SchedDaily, Hour: 4}
}

// Validate kontrol eder ve kullanılmayan alanları normalleştirir. Açık bir politika en az bir şeyi güncellemelidir.
func (p *WPPolicy) Validate() error {
	switch p.Core {
	case WPCoreOff, WPCoreMinor, WPCoreAll:
	default:
		return fmt.Errorf("core: off, minor veya all olmalı")
	}
	switch p.Freq {
	case SchedDaily:
		p.Weekday = 0
	case SchedWeekly:
		if p.Weekday < 0 || p.Weekday > 6 {
			return fmt.Errorf("weekday 0 (pazar) ile 6 (cumartesi) arasında olmalı")
		}
	default:
		return fmt.Errorf("freq: daily veya weekly olmalı")
	}
	if p.Hour < 0 || p.Hour > 23 {
		return fmt.Errorf("hour 0-23 olmalı")
	}
	if p.Enabled && p.Core == WPCoreOff && !p.Plugins && !p.Themes {
		return fmt.Errorf("açık bir politika çekirdek, eklenti ya da temalardan en az birini güncellemeli")
	}
	return nil
}

// LastSlot: now'dan önceki (veya tam now'daki) en son planlı çalışma anı (UTC).
func (p WPPolicy) LastSlot(now time.Time) time.Time {
	now = now.UTC()
	t := time.Date(now.Year(), now.Month(), now.Day(), p.Hour, 0, 0, 0, time.UTC)
	if p.Freq == SchedWeekly {
		for i := 0; i < 8 && (t.After(now) || int(t.Weekday()) != p.Weekday); i++ {
			t = t.AddDate(0, 0, -1)
		}
		return t
	}
	if t.After(now) {
		t = t.AddDate(0, 0, -1)
	}
	return t
}

// NextSlot: now'dan sonraki ilk planlı çalışma anı.
func (p WPPolicy) NextSlot(now time.Time) time.Time {
	step := 24 * time.Hour
	if p.Freq == SchedWeekly {
		step = 7 * 24 * time.Hour
	}
	return p.LastSlot(now).Add(step)
}

// Due: açık ve son çalışmadan sonra planlı bir an geçmişse true. LastRun sıfırsa true dönmez: kaydederken LastRun
// "şimdi"ye çekilir, ilk çalışma bir sonraki planlı anda olur (geçmiş anlar için hemen güncelleme yapılmaz).
func (p WPPolicy) Due(now time.Time) bool {
	if !p.Enabled || p.LastRun.IsZero() {
		return false
	}
	return p.LastRun.Before(p.LastSlot(now))
}

func (s *Store) migrateWPPolicies() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS wp_update_policies(
  site_id INTEGER PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
  enabled INTEGER NOT NULL DEFAULT 0, core TEXT NOT NULL DEFAULT 'minor',
  plugins INTEGER NOT NULL DEFAULT 0, themes INTEGER NOT NULL DEFAULT 0,
  freq TEXT NOT NULL DEFAULT 'daily', hour INTEGER NOT NULL DEFAULT 4, weekday INTEGER NOT NULL DEFAULT 0,
  last_run INTEGER NOT NULL DEFAULT 0, last_status TEXT NOT NULL DEFAULT '', last_msg TEXT NOT NULL DEFAULT '')`)
	return err
}

const wpPolCols = `site_id,enabled,core,plugins,themes,freq,hour,weekday,last_run,last_status,last_msg`

func scanWPPolicy(sc interface{ Scan(...any) error }) (WPPolicy, error) {
	var p WPPolicy
	var en, pl, th int
	var lr int64
	err := sc.Scan(&p.SiteID, &en, &p.Core, &pl, &th, &p.Freq, &p.Hour, &p.Weekday, &lr, &p.LastStatus, &p.LastMsg)
	p.Enabled, p.Plugins, p.Themes = en == 1, pl == 1, th == 1
	if lr > 0 {
		p.LastRun = time.Unix(lr, 0).UTC()
	}
	return p, err
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// WPPolicyOf: sitenin politikası; satır yoksa ErrNotFound.
func (s *Store) WPPolicyOf(siteID int64) (WPPolicy, error) {
	p, err := scanWPPolicy(s.db.QueryRow(`SELECT `+wpPolCols+` FROM wp_update_policies WHERE site_id=?`, siteID))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// SetWPPolicy kaydeder (Validate burada da çalışır). Son çalışma bilgileri korunur; politika ilk kez (ya da kapalıyken)
// açılırsa LastRun "şimdi" olur.
func (s *Store) SetWPPolicy(p WPPolicy, now time.Time) error {
	if err := p.Validate(); err != nil {
		return err
	}
	old, err := s.WPPolicyOf(p.SiteID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	last := old.LastRun
	if p.Enabled && (errors.Is(err, ErrNotFound) || !old.Enabled || last.IsZero()) {
		last = now
	}
	var lr int64
	if !last.IsZero() {
		lr = last.Unix()
	}
	_, err = s.db.Exec(`INSERT INTO wp_update_policies(`+wpPolCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(site_id) DO UPDATE SET enabled=excluded.enabled, core=excluded.core, plugins=excluded.plugins, themes=excluded.themes,
  freq=excluded.freq, hour=excluded.hour, weekday=excluded.weekday, last_run=excluded.last_run`,
		p.SiteID, b2i(p.Enabled), p.Core, b2i(p.Plugins), b2i(p.Themes), p.Freq, p.Hour, p.Weekday, lr, old.LastStatus, old.LastMsg)
	return err
}

// ListWPPolicies: tüm satırlar (zamanlayıcı her dakika bakar; arayüz toplu tabloyu çizer).
func (s *Store) ListWPPolicies() ([]WPPolicy, error) {
	rows, err := s.db.Query(`SELECT ` + wpPolCols + ` FROM wp_update_policies`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WPPolicy
	for rows.Next() {
		p, err := scanWPPolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// MarkWPPolicyRun yazar: çalışmanın sonucu (ok | nothing | failed | skipped) ve kısa ileti. Çalışma anı LastRun olur.
func (s *Store) MarkWPPolicyRun(siteID int64, at time.Time, status, msg string) error {
	if len(msg) > 500 {
		msg = msg[:500]
	}
	msg = strings.Map(func(r rune) rune {
		if r < 32 {
			return ' '
		}
		return r
	}, msg)
	_, err := s.db.Exec(`UPDATE wp_update_policies SET last_run=?, last_status=?, last_msg=? WHERE site_id=?`, at.Unix(), status, msg, siteID)
	return err
}
