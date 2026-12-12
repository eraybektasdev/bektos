package store

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestComputeUptime(t *testing.T) {
	now := time.Unix(100000, 0)
	since := now.Add(-time.Hour)
	mk := func(off int64, ok bool, ms int) UptimeCheck {
		return UptimeCheck{TS: since.Unix() + off, OK: ok, MS: ms, Err: map[bool]string{true: "", false: "HTTP 502"}[ok]}
	}
	list := []UptimeCheck{mk(0, true, 100), mk(60, true, 300), mk(120, false, 0), mk(180, false, 0), mk(240, true, 200), mk(300, false, 0), mk(360, true, 100)}
	st := ComputeUptime(list, since, now, 2)
	if st.Checks != 7 || st.Fails != 3 {
		t.Fatalf("%+v", st)
	}
	if len(st.Incidents) != 1 || st.Incidents[0].Minutes != 2 || st.Incidents[0].End == 0 {
		t.Fatalf("tek başına başarısızlık kesinti sayılmamalı: %+v", st.Incidents)
	}
	if !st.Up || st.AvgMS != 175 || st.P95MS != 300 {
		t.Fatalf("%+v", st)
	}
	// süren kesinti
	open := ComputeUptime(append(list[:2:2], mk(120, false, 0), mk(180, false, 0)), since, now, 2)
	if open.Up || len(open.Incidents) != 1 || open.Incidents[0].End != 0 {
		t.Fatalf("%+v", open)
	}
	if empty := ComputeUptime(nil, since, now, 2); empty.Checks != 0 || !empty.Up {
		t.Fatalf("%+v", empty)
	}
}

func TestUptimeStoreRoundTrip(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := s.AddUptimeChecks([]string{"a.com", "b.com"}, now, []UptimeCheck{{OK: true, MS: 50}, {OK: false, Err: "x"}}); err != nil {
		t.Fatal(err)
	}
	a, _ := s.UptimeFor("a.com", now.Add(-time.Hour), now, 2)
	b, _ := s.UptimeFor("b.com", now.Add(-time.Hour), now, 2)
	if a.Checks != 1 || a.Pct != 100 || b.Fails != 1 {
		t.Fatalf("%+v %+v", a, b)
	}
	if err := s.PruneUptime(now.Add(40 * 24 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	if a, _ = s.UptimeFor("a.com", now.Add(-time.Hour), now, 2); a.Checks != 0 {
		t.Fatal("eski satırlar silinmeli")
	}
}

// The uptime screen asks for 30 days, 7 days and 1 day of one site: one read must give exactly what three separate
// UptimeFor reads give.
func TestUptimeWindowsMatchesUptimeFor(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	for i := 0; i < 60; i++ { // one check every 12 hours over 30 days, a down stretch around day 5
		at := now.Add(-time.Duration(i) * 12 * time.Hour)
		ok := !(i >= 8 && i <= 11)
		if err := s.AddUptimeChecks([]string{"a.com"}, at, []UptimeCheck{{OK: ok, MS: 40 + i, Err: "x"}}); err != nil {
			t.Fatal(err)
		}
	}
	ws := []time.Duration{30 * 24 * time.Hour, 7 * 24 * time.Hour, 24 * time.Hour}
	got, err := s.UptimeWindows("a.com", now, 2, ws...)
	if err != nil || len(got) != 3 {
		t.Fatalf("%v %v", err, got)
	}
	for i, w := range ws {
		want, _ := s.UptimeFor("a.com", now.Add(-w), now, 2)
		if !reflect.DeepEqual(got[i], want) {
			t.Errorf("pencere %v: UptimeWindows %+v, UptimeFor %+v", w, got[i], want)
		}
	}
	if got[0].Checks <= got[1].Checks || got[1].Checks <= got[2].Checks {
		t.Errorf("pencereler iç içe daralmalı: %d %d %d", got[0].Checks, got[1].Checks, got[2].Checks)
	}
}
