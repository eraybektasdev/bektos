package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Site başına yedek zamanlaması ve saklama ayarı. Satır yoksa site genel varsayılana (günlük, tam yedek,
// son 7) tabidir; satır varsa yalnızca o satır geçerlidir (kapalıysa otomatik yedek alınmaz).
// Zamanlar UTC'dir.

const (
	SchedHourly = "hourly"
	SchedDaily  = "daily"
	SchedWeekly = "weekly"

	MaxScheduleKeep = 60 // sites.MaxBackupKeep ile aynı (store sites paketini içe aktarmaz)
)

// HourlyEvery: "saatte bir" sıklığı için izinli aralıklar (saat); gün içinde hizalanır: 6 = 00,06,12,18.
var HourlyEvery = []int{1, 2, 3, 4, 6, 8, 12}

type BackupSchedule struct {
	SiteID     int64     `json:"site_id"`
	Enabled    bool      `json:"enabled"`
	Freq       string    `json:"freq"`    // hourly | daily | weekly
	Every      int       `json:"every"`   // hourly: kaç saatte bir (HourlyEvery)
	Hour       int       `json:"hour"`    // daily/weekly: 0-23 (UTC)
	Minute     int       `json:"minute"`  // 0-59 (UTC)
	Weekday    int       `json:"weekday"` // weekly: 0=Pazar … 6=Cumartesi
	Scope      string    `json:"scope"`   // all | files | db
	Keep       int       `json:"keep"`    // sunucuda saklanacak yedek sayısı
	LastRun    time.Time `json:"last_run"`
	LastStatus string    `json:"last_status"` // "" | ok | failed
	LastError  string    `json:"last_error,omitempty"`
	LastBackup string    `json:"last_backup,omitempty"`
}

// DefaultBackupSchedule: satır yokken arayüzün gösterdiği başlangıç değerleri (kapalı, günlük 03:00 UTC, tam, 7).
func DefaultBackupSchedule(siteID int64) BackupSchedule {
	return BackupSchedule{SiteID: siteID, Freq: SchedDaily, Every: 6, Hour: 3, Scope: "all", Keep: 7}
}

// Validate kontrol eder ve alanları normalleştirir (kullanılmayan alanlar varsayılana çekilir, böylece iki eşdeğer
// ayar aynı satırı üretir).
func (b *BackupSchedule) Validate() error {
	switch b.Freq {
	case SchedHourly:
		ok := false
		for _, e := range HourlyEvery {
			ok = ok || e == b.Every
		}
		if !ok {
			return fmt.Errorf("every: 1, 2, 3, 4, 6, 8 veya 12 saat olmalı")
		}
		b.Hour, b.Weekday = 0, 0
	case SchedDaily:
		b.Every, b.Weekday = 6, 0
	case SchedWeekly:
		b.Every = 6
		if b.Weekday < 0 || b.Weekday > 6 {
			return fmt.Errorf("weekday 0 (pazar) ile 6 (cumartesi) arasında olmalı")
		}
	default:
		return fmt.Errorf("freq: hourly, daily veya weekly olmalı")
	}
	if b.Freq != SchedHourly && (b.Hour < 0 || b.Hour > 23) {
		return fmt.Errorf("hour 0-23 olmalı")
	}
	if b.Minute < 0 || b.Minute > 59 {
		return fmt.Errorf("minute 0-59 olmalı")
	}
	switch b.Scope {
	case "":
		b.Scope = "all"
	case "all", "files", "db":
	default:
		return fmt.Errorf("scope: all, files veya db olmalı")
	}
	if b.Keep < 1 || b.Keep > MaxScheduleKeep {
		return fmt.Errorf("keep 1 ile %d arasında olmalı", MaxScheduleKeep)
	}
	return nil
}

// LastSlot: now'dan önceki (veya tam now'daki) en son planlı çalışma anı (UTC).
func (b BackupSchedule) LastSlot(now time.Time) time.Time {
	now = now.UTC()
	switch b.Freq {
	case SchedHourly:
		t := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), b.Minute, 0, 0, time.UTC)
		for i := 0; i < 48 && (t.After(now) || t.Hour()%b.Every != 0); i++ {
			t = t.Add(-time.Hour)
		}
		return t
	case SchedWeekly:
		t := time.Date(now.Year(), now.Month(), now.Day(), b.Hour, b.Minute, 0, 0, time.UTC)
		for i := 0; i < 8 && (t.After(now) || int(t.Weekday()) != b.Weekday); i++ {
			t = t.AddDate(0, 0, -1)
		}
		return t
	}
	t := time.Date(now.Year(), now.Month(), now.Day(), b.Hour, b.Minute, 0, 0, time.UTC)
	if t.After(now) {
		t = t.AddDate(0, 0, -1)
	}
	return t
}

// NextSlot: now'dan sonraki ilk planlı çalışma anı.
func (b BackupSchedule) NextSlot(now time.Time) time.Time {
	step := time.Hour
	switch b.Freq {
	case SchedDaily:
		step = 24 * time.Hour
	case SchedWeekly:
		step = 7 * 24 * time.Hour
	}
	t := b.LastSlot(now).Add(step)
	if b.Freq == SchedHourly { // saat hizalaması (saat%every) gün sınırında kayabilir: ileri doğru ara
		for i := 0; i < 48 && (t.Hour()%b.Every != 0 || !t.After(now.UTC())); i++ {
			t = t.Add(time.Hour)
		}
	}
	return t
}

// Due: açık ve son çalışmadan sonra planlı bir an geçmişse true. LastRun sıfırsa (hiç çalışmadı) true dönmez;
// kaydederken LastRun "şimdi"ye çekilir ve ilk çalışma bir sonraki planlı anda olur.
func (b BackupSchedule) Due(now time.Time) bool {
	if !b.Enabled || b.LastRun.IsZero() {
		return false
	}
	return b.LastRun.Before(b.LastSlot(now))
}

func (s *Store) migrateBackupSchedules() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS backup_schedules(
  site_id INTEGER PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
  enabled INTEGER NOT NULL DEFAULT 0, freq TEXT NOT NULL, every INTEGER NOT NULL DEFAULT 6,
  hour INTEGER NOT NULL DEFAULT 3, minute INTEGER NOT NULL DEFAULT 0, weekday INTEGER NOT NULL DEFAULT 0,
  scope TEXT NOT NULL DEFAULT 'all', keep INTEGER NOT NULL DEFAULT 7,
  last_run INTEGER NOT NULL DEFAULT 0, last_status TEXT NOT NULL DEFAULT '',
  last_error TEXT NOT NULL DEFAULT '', last_backup TEXT NOT NULL DEFAULT '')`)
	return err
}

const schedCols = `site_id,enabled,freq,every,hour,minute,weekday,scope,keep,last_run,last_status,last_error,last_backup`

func scanSchedule(sc interface{ Scan(...any) error }) (BackupSchedule, error) {
	var b BackupSchedule
	var en int
	var lr int64
	err := sc.Scan(&b.SiteID, &en, &b.Freq, &b.Every, &b.Hour, &b.Minute, &b.Weekday, &b.Scope, &b.Keep, &lr, &b.LastStatus, &b.LastError, &b.LastBackup)
	b.Enabled = en == 1
	if lr > 0 {
		b.LastRun = time.Unix(lr, 0).UTC()
	}
	return b, err
}

// BackupScheduleOf: sitenin zamanlaması; satır yoksa ErrNotFound.
func (s *Store) BackupScheduleOf(siteID int64) (BackupSchedule, error) {
	b, err := scanSchedule(s.db.QueryRow(`SELECT `+schedCols+` FROM backup_schedules WHERE site_id=?`, siteID))
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, err
}

// SetBackupSchedule kaydeder (Validate çağıran tarafta yapılmış olmalı; burada yine denetlenir). Son çalışma bilgileri
// korunur; zamanlama ilk kez (ya da kapalıyken) açılırsa LastRun "şimdi" olur: geçmiş planlı anlar için hemen yedek alınmaz.
func (s *Store) SetBackupSchedule(b BackupSchedule, now time.Time) error {
	if err := b.Validate(); err != nil {
		return err
	}
	old, err := s.BackupScheduleOf(b.SiteID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	last := old.LastRun
	if b.Enabled && (errors.Is(err, ErrNotFound) || !old.Enabled || last.IsZero()) {
		last = now
	}
	var lr int64
	if !last.IsZero() {
		lr = last.Unix()
	}
	en := 0
	if b.Enabled {
		en = 1
	}
	_, err = s.db.Exec(`INSERT INTO backup_schedules(`+schedCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(site_id) DO UPDATE SET enabled=excluded.enabled, freq=excluded.freq, every=excluded.every, hour=excluded.hour,
  minute=excluded.minute, weekday=excluded.weekday, scope=excluded.scope, keep=excluded.keep, last_run=excluded.last_run`,
		b.SiteID, en, b.Freq, b.Every, b.Hour, b.Minute, b.Weekday, b.Scope, b.Keep, lr, old.LastStatus, old.LastError, old.LastBackup)
	return err
}

// ListBackupSchedules: tüm satırlar (zamanlayıcı her dakika bakar).
func (s *Store) ListBackupSchedules() ([]BackupSchedule, error) {
	rows, err := s.db.Query(`SELECT ` + schedCols + ` FROM backup_schedules`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BackupSchedule
	for rows.Next() {
		b, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// MarkBackupRun zamanlı çalışmanın sonucunu yazar.
func (s *Store) MarkBackupRun(siteID int64, at time.Time, ok bool, backup, errMsg string) error {
	st := "failed"
	if ok {
		st = "ok"
	}
	if len(errMsg) > 500 {
		errMsg = errMsg[:500]
	}
	errMsg = strings.Map(func(r rune) rune {
		if r < 32 {
			return ' '
		}
		return r
	}, errMsg)
	_, err := s.db.Exec(`UPDATE backup_schedules SET last_run=?, last_status=?, last_error=?, last_backup=? WHERE site_id=?`,
		at.Unix(), st, errMsg, backup, siteID)
	return err
}
