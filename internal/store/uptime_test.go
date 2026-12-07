package store

import (
	"path/filepath"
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
