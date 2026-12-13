package store

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestTrafficStore(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	if s.TrafficCursor() != "0" || s.TrafficGapAt() != 0 {
		t.Fatal("başlangıç")
	}
	add := func(d string, req int, cursor float64, gap int64) {
		t.Helper()
		err := s.AddTraffic([]TrafficAdd{{Domain: "a.com", Day: d, Requests: req, Bytes: int64(req) * 10, S2xx: req - 1, S5xx: 1,
			Paths: []TrafficPathRow{{Path: "/", Requests: req, Bytes: 5}, {Path: "/x", Requests: 1, Bytes: 1}}}}, cursor, gap, now)
		if err != nil {
			t.Fatal(err)
		}
	}
	add("2026-12-06", 5, 1788696000.123456, 0)
	add("2026-12-06", 3, 1788696100.5, 1788696000) // üstüne eklenir
	add("2026-12-05", 2, 0, 0)                     // imleç 0: değişmez
	if c := s.TrafficCursor(); c != "1788696100.5" {
		t.Fatalf("imleç: %s", c)
	}
	if s.TrafficGapAt() != 1788696000 {
		t.Fatal("boşluk işareti")
	}
	days, err := s.TrafficDays("a.com", "2026-12-04", "2026-12-06")
	if err != nil || len(days) != 3 || days[0].Requests != 0 || days[1].Requests != 2 || days[2].Requests != 8 || days[2].Bytes != 80 || days[2].S2xx != 6 || days[2].S5xx != 2 {
		t.Fatalf("%v %+v", err, days)
	}
	paths, _ := s.TrafficTopPaths("a.com", "2026-12-05", "2026-12-06", 10)
	if len(paths) != 2 || paths[0].Path != "/" || paths[0].Requests != 10 || paths[1].Requests != 3 {
		t.Fatalf("%+v", paths)
	}
	tot, _ := s.TrafficTotals("2026-12-05", "2026-12-06")
	if tot["a.com"].Requests != 10 || len(tot) != 1 {
		t.Fatalf("%+v", tot)
	}
	// yol sınırı
	var many []TrafficPathRow
	for i := 0; i < trafficPathsMax+30; i++ {
		many = append(many, TrafficPathRow{Path: fmt.Sprintf("/p%03d", i), Requests: i + 1})
	}
	if err := s.AddTraffic([]TrafficAdd{{Domain: "b.com", Day: "2026-12-06", Requests: 1, Paths: many}}, 0, 0, now); err != nil {
		t.Fatal(err)
	}
	bp, _ := s.TrafficTopPaths("b.com", "2026-12-06", "2026-12-06", 1000)
	if len(bp) != trafficPathsMax || bp[0].Path != fmt.Sprintf("/p%03d", trafficPathsMax+29) {
		t.Fatalf("%d yol, ilk %s", len(bp), bp[0].Path)
	}
	// 90 günden eski satırlar silinir
	old := now.AddDate(0, 0, -TrafficKeepDays-1).Format("2006-01-02")
	add(old, 1, 0, 0)
	if d, _ := s.TrafficDays("a.com", old, old); d[0].Requests != 0 {
		t.Fatal("eski gün silinmeli")
	}
	keep := now.AddDate(0, 0, -TrafficKeepDays).Format("2006-01-02")
	add(keep, 1, 0, 0)
	if d, _ := s.TrafficDays("a.com", keep, keep); d[0].Requests != 1 {
		t.Fatal("90. gün korunmalı")
	}
	s.DeleteTraffic("a.com")
	if got := s.TrafficDomains(); len(got) != 1 || got[0] != "b.com" {
		t.Fatalf("%v", got)
	}
	if _, err := s.TrafficDays("a.com", "x", "y"); err == nil {
		t.Fatal("geçersiz gün")
	}
}
