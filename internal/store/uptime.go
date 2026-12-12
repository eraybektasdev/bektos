package store

import (
	"sort"
	"time"
)

// Erişilebilirlik geçmişi: izleyici (internal/api/watch.go) her yoklamanın sonucunu buraya yazar; çalışma süresi yüzdesi,
// yanıt süresi ve kesinti listesi bu satırlardan hesaplanır. Ölçüm panelin kendi makinesindendir (dış nokta değil).

const UptimeKeep = 30 * 24 * time.Hour

type UptimeCheck struct {
	TS  int64  `json:"ts"`
	OK  bool   `json:"ok"`
	MS  int    `json:"ms"`
	Err string `json:"err,omitempty"`
}

type UptimeIncident struct {
	Start   int64  `json:"start"`
	End     int64  `json:"end"` // 0: sürüyor
	Minutes int    `json:"minutes"`
	Err     string `json:"err,omitempty"`
}

type UptimeBucket struct {
	T      int64   `json:"t"`
	Checks int     `json:"checks"`
	Fails  int     `json:"fails"`
	AvgMS  int     `json:"avg_ms"`
	Pct    float64 `json:"pct"`
}

type UptimeStats struct {
	Checks    int              `json:"checks"`
	Fails     int              `json:"fails"`
	Pct       float64          `json:"pct"` // 0-100; Checks==0 ise anlamsız
	AvgMS     int              `json:"avg_ms"`
	P95MS     int              `json:"p95_ms"`
	Up        bool             `json:"up"`
	Since     int64            `json:"since"` // son durum değişikliği
	Incidents []UptimeIncident `json:"incidents"`
	Series    []UptimeBucket   `json:"series"`
}

func (s *Store) migrateUptime() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS uptime_checks(
  domain TEXT NOT NULL, ts INTEGER NOT NULL, ok INTEGER NOT NULL, ms INTEGER NOT NULL DEFAULT 0, err TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS uptime_checks_domain_ts ON uptime_checks(domain, ts)`)
	return err
}

// AddUptimeChecks bir turdaki tüm yoklamaları tek işlemde yazar.
func (s *Store) AddUptimeChecks(domains []string, at time.Time, checks []UptimeCheck) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	for i, c := range checks {
		if _, err := tx.Exec(`INSERT INTO uptime_checks(domain,ts,ok,ms,err) VALUES(?,?,?,?,?)`, domains[i], at.Unix(), b2i(c.OK), c.MS, c.Err); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PruneUptime 30 günden eski satırları siler.
func (s *Store) PruneUptime(now time.Time) error {
	_, err := s.db.Exec(`DELETE FROM uptime_checks WHERE ts < ?`, now.Add(-UptimeKeep).Unix())
	return err
}

// UptimeFor domain için [since, now] aralığının özetini verir. fails: bir kesinti sayılması için art arda başarısız yoklama sayısı.
func (s *Store) UptimeFor(domain string, since, now time.Time, minFails int) (UptimeStats, error) {
	rows, err := s.db.Query(`SELECT ts,ok,ms,err FROM uptime_checks WHERE domain=? AND ts>=? ORDER BY ts`, domain, since.Unix())
	if err != nil {
		return UptimeStats{}, err
	}
	defer rows.Close()
	var list []UptimeCheck
	for rows.Next() {
		var c UptimeCheck
		var ok int
		if err := rows.Scan(&c.TS, &ok, &c.MS, &c.Err); err != nil {
			return UptimeStats{}, err
		}
		c.OK = ok == 1
		list = append(list, c)
	}
	return ComputeUptime(list, since, now, minFails), rows.Err()
}

// UptimeWindows: aynı alan adı için birden çok pencereyi (örn. 30 gün, 7 gün, 1 gün) TEK sorguyla hesaplar; en geniş
// pencereyi bir kez okur, daha dar olanları o dilimden çıkarır. Sonuç, her pencere için UptimeFor ile aynıdır.
func (s *Store) UptimeWindows(domain string, now time.Time, minFails int, windows ...time.Duration) ([]UptimeStats, error) {
	if len(windows) == 0 {
		return nil, nil
	}
	widest := windows[0]
	for _, w := range windows {
		if w > widest {
			widest = w
		}
	}
	rows, err := s.db.Query(`SELECT ts,ok,ms,err FROM uptime_checks WHERE domain=? AND ts>=? ORDER BY ts`, domain, now.Add(-widest).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []UptimeCheck
	for rows.Next() {
		var c UptimeCheck
		var ok int
		if err := rows.Scan(&c.TS, &ok, &c.MS, &c.Err); err != nil {
			return nil, err
		}
		c.OK = ok == 1
		list = append(list, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]UptimeStats, len(windows))
	for i, w := range windows {
		since := now.Add(-w)
		from := sort.Search(len(list), func(j int) bool { return list[j].TS >= since.Unix() }) // list is ordered by ts
		out[i] = ComputeUptime(list[from:], since, now, minFails)
	}
	return out, nil
}

// ComputeUptime saf hesap (testlenir): checks ts sırasına göredir.
func ComputeUptime(list []UptimeCheck, since, now time.Time, minFails int) UptimeStats {
	if minFails < 1 {
		minFails = 1
	}
	st := UptimeStats{Up: true, Incidents: []UptimeIncident{}, Series: []UptimeBucket{}}
	if len(list) == 0 {
		return st
	}
	var ms []int
	sum := 0
	run, runStart, runErr := 0, int64(0), ""
	var open *UptimeIncident
	for _, c := range list {
		st.Checks++
		if c.OK {
			sum += c.MS
			ms = append(ms, c.MS)
			if open != nil {
				open.End = c.TS
				open.Minutes = int((open.End - open.Start) / 60)
				st.Incidents = append(st.Incidents, *open)
				open = nil
				st.Since = c.TS
			}
			run = 0
			continue
		}
		st.Fails++
		if run == 0 {
			runStart, runErr = c.TS, c.Err
		}
		run++
		if run >= minFails && open == nil {
			open = &UptimeIncident{Start: runStart, Err: runErr}
			st.Since = runStart
		}
	}
	if open != nil {
		open.Minutes = int((now.Unix() - open.Start) / 60)
		st.Incidents = append(st.Incidents, *open)
		st.Up = false
	}
	if st.Since == 0 {
		st.Since = list[0].TS
	}
	st.Pct = float64(st.Checks-st.Fails) * 100 / float64(st.Checks)
	if n := len(ms); n > 0 {
		st.AvgMS = sum / n
		sort.Ints(ms)
		st.P95MS = ms[(n*95+99)/100-1]
	}
	// en çok 48 dilim
	span := now.Unix() - since.Unix()
	if span < 1 {
		span = 1
	}
	step := span / 48
	if step < 60 {
		step = 60
	}
	type acc struct{ n, f, ms, okn int }
	b := map[int64]*acc{}
	var keys []int64
	for _, c := range list {
		k := since.Unix() + (c.TS-since.Unix())/step*step
		a := b[k]
		if a == nil {
			a = &acc{}
			b[k] = a
			keys = append(keys, k)
		}
		a.n++
		if c.OK {
			a.ms += c.MS
			a.okn++
		} else {
			a.f++
		}
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	for _, k := range keys {
		a := b[k]
		ub := UptimeBucket{T: k, Checks: a.n, Fails: a.f, Pct: float64(a.n-a.f) * 100 / float64(a.n)}
		if a.okn > 0 {
			ub.AvgMS = a.ms / a.okn
		}
		st.Series = append(st.Series, ub)
	}
	return st
}
