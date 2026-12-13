package store

import (
	"errors"
	"sort"
	"strconv"
	"time"
)

// Site başına trafik günlük toplamları (bkz. docs/trafik.md). Ajan Caddy erişim günlüğünü okuyup yalnız toplamları verir;
// burada site + UTC gün başına tek satır ve en çok istenen yollar tutulur. IP, User-Agent ve sorgu dizgesi saklanmaz.

const (
	TrafficKeepDays = 90
	trafficPathsMax = 100 // gün başına site başına saklanan yol
	trafficCursorK  = "traffic_cursor"
	trafficGapK     = "traffic_gap_at"
)

type TrafficDay struct {
	Day      string `json:"day"`
	Requests int    `json:"requests"`
	Bytes    int64  `json:"bytes"`
	S2xx     int    `json:"s2xx"`
	S3xx     int    `json:"s3xx"`
	S4xx     int    `json:"s4xx"`
	S5xx     int    `json:"s5xx"`
}

type TrafficPathRow struct {
	Path     string `json:"path"`
	Requests int    `json:"requests"`
	Bytes    int64  `json:"bytes"`
}

// TrafficAdd is one site-day increment (counts of NEW requests, added to what is stored).
type TrafficAdd struct {
	Domain, Day            string
	Requests               int
	Bytes                  int64
	S2xx, S3xx, S4xx, S5xx int
	Paths                  []TrafficPathRow
}

func (s *Store) migrateTraffic() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS traffic_daily(
  domain TEXT NOT NULL, day TEXT NOT NULL,
  requests INTEGER NOT NULL DEFAULT 0, bytes INTEGER NOT NULL DEFAULT 0,
  s2 INTEGER NOT NULL DEFAULT 0, s3 INTEGER NOT NULL DEFAULT 0, s4 INTEGER NOT NULL DEFAULT 0, s5 INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(domain, day));
CREATE TABLE IF NOT EXISTS traffic_paths(
  domain TEXT NOT NULL, day TEXT NOT NULL, path TEXT NOT NULL,
  requests INTEGER NOT NULL DEFAULT 0, bytes INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(domain, day, path))`)
	return err
}

// TrafficCursor son sayılan günlük satırının zamanı ("0" = hiç toplanmadı).
func (s *Store) TrafficCursor() string {
	v, err := s.GetSetting(trafficCursorK)
	if err != nil || v == "" {
		return "0"
	}
	return v
}

// TrafficGapAt günlüğün dönmesiyle satır kaybı olabileceği son an (0 = yok).
func (s *Store) TrafficGapAt() int64 {
	v, _ := s.GetSetting(trafficGapK)
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

// AddTraffic artışları ve imleci TEK işlemde yazar: panel bu işlemden önce çökerse aynı satırlar yeniden sayılır, sonra çökerse sayılmaz.
// Eski satırlar (90 günden eski) aynı işlemde silinir. gapAt != 0 ise olası kayıp zamanı da işlenir.
func (s *Store) AddTraffic(rows []TrafficAdd, cursor float64, gapAt int64, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	touched := map[[2]string]bool{}
	for _, r := range rows {
		if _, err := tx.Exec(`INSERT INTO traffic_daily(domain,day,requests,bytes,s2,s3,s4,s5) VALUES(?,?,?,?,?,?,?,?)
ON CONFLICT(domain,day) DO UPDATE SET requests=requests+excluded.requests, bytes=bytes+excluded.bytes,
 s2=s2+excluded.s2, s3=s3+excluded.s3, s4=s4+excluded.s4, s5=s5+excluded.s5`,
			r.Domain, r.Day, r.Requests, r.Bytes, r.S2xx, r.S3xx, r.S4xx, r.S5xx); err != nil {
			return err
		}
		for _, p := range r.Paths {
			if _, err := tx.Exec(`INSERT INTO traffic_paths(domain,day,path,requests,bytes) VALUES(?,?,?,?,?)
ON CONFLICT(domain,day,path) DO UPDATE SET requests=requests+excluded.requests, bytes=bytes+excluded.bytes`,
				r.Domain, r.Day, p.Path, p.Requests, p.Bytes); err != nil {
				return err
			}
		}
		touched[[2]string{r.Domain, r.Day}] = true
	}
	for k := range touched { // yol tablosu şişmesin: en çok istenen trafficPathsMax yol kalır
		if _, err := tx.Exec(`DELETE FROM traffic_paths WHERE domain=? AND day=? AND path NOT IN
(SELECT path FROM traffic_paths WHERE domain=? AND day=? ORDER BY requests DESC, path ASC LIMIT ?)`, k[0], k[1], k[0], k[1], trafficPathsMax); err != nil {
			return err
		}
	}
	cut := now.UTC().AddDate(0, 0, -TrafficKeepDays).Format("2006-01-02")
	for _, t := range []string{"traffic_daily", "traffic_paths"} {
		if _, err := tx.Exec(`DELETE FROM `+t+` WHERE day < ?`, cut); err != nil {
			return err
		}
	}
	if cursor > 0 {
		if _, err := tx.Exec(`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, trafficCursorK, strconv.FormatFloat(cursor, 'f', -1, 64)); err != nil {
			return err
		}
	}
	if gapAt > 0 {
		if _, err := tx.Exec(`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, trafficGapK, strconv.FormatInt(gapAt, 10)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// TrafficDays domain için [fromDay, toDay] arasındaki her günü (veri olmayanlar sıfır) eskiden yeniye verir.
func (s *Store) TrafficDays(domain, fromDay, toDay string) ([]TrafficDay, error) {
	rows, err := s.db.Query(`SELECT day,requests,bytes,s2,s3,s4,s5 FROM traffic_daily WHERE domain=? AND day>=? AND day<=? ORDER BY day`, domain, fromDay, toDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	have := map[string]TrafficDay{}
	for rows.Next() {
		var d TrafficDay
		if err := rows.Scan(&d.Day, &d.Requests, &d.Bytes, &d.S2xx, &d.S3xx, &d.S4xx, &d.S5xx); err != nil {
			return nil, err
		}
		have[d.Day] = d
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	from, e1 := time.Parse("2006-01-02", fromDay)
	to, e2 := time.Parse("2006-01-02", toDay)
	if e1 != nil || e2 != nil {
		return nil, errors.New("geçersiz gün")
	}
	out := []TrafficDay{}
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		k := d.Format("2006-01-02")
		x, ok := have[k]
		if !ok {
			x = TrafficDay{Day: k}
		}
		out = append(out, x)
	}
	return out, nil
}

// TrafficTopPaths aralıktaki yolları gün toplamlarından birleştirir (en çok istenen önce).
func (s *Store) TrafficTopPaths(domain, fromDay, toDay string, limit int) ([]TrafficPathRow, error) {
	rows, err := s.db.Query(`SELECT path,SUM(requests),SUM(bytes) FROM traffic_paths WHERE domain=? AND day>=? AND day<=? GROUP BY path ORDER BY SUM(requests) DESC, path ASC LIMIT ?`, domain, fromDay, toDay, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TrafficPathRow{}
	for rows.Next() {
		var p TrafficPathRow
		if err := rows.Scan(&p.Path, &p.Requests, &p.Bytes); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// TrafficTotals her alan adının aralık toplamını verir (özet tablosu için tek sorgu).
func (s *Store) TrafficTotals(fromDay, toDay string) (map[string]TrafficDay, error) {
	rows, err := s.db.Query(`SELECT domain,SUM(requests),SUM(bytes),SUM(s2),SUM(s3),SUM(s4),SUM(s5) FROM traffic_daily WHERE day>=? AND day<=? GROUP BY domain`, fromDay, toDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]TrafficDay{}
	for rows.Next() {
		var d TrafficDay
		var dom string
		if err := rows.Scan(&dom, &d.Requests, &d.Bytes, &d.S2xx, &d.S3xx, &d.S4xx, &d.S5xx); err != nil {
			return nil, err
		}
		out[dom] = d
	}
	return out, rows.Err()
}

// DeleteTraffic bir alan adının tüm trafik satırlarını siler (site silinince).
func (s *Store) DeleteTraffic(domain string) {
	_, _ = s.db.Exec(`DELETE FROM traffic_daily WHERE domain=?`, domain)
	_, _ = s.db.Exec(`DELETE FROM traffic_paths WHERE domain=?`, domain)
}

// TrafficDomains saklanan alan adları (testler için).
func (s *Store) TrafficDomains() []string {
	rows, err := s.db.Query(`SELECT DISTINCT domain FROM traffic_daily`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d string
		if rows.Scan(&d) == nil {
			out = append(out, d)
		}
	}
	sort.Strings(out)
	return out
}
