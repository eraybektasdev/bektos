package store

import (
	"path/filepath"
	"testing"
	"time"
)

func utc(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestScheduleValidate(t *testing.T) {
	ok := []BackupSchedule{
		{Freq: SchedDaily, Hour: 3, Keep: 7},
		{Freq: SchedHourly, Every: 6, Minute: 30, Keep: 1, Scope: "files"},
		{Freq: SchedWeekly, Weekday: 6, Hour: 23, Minute: 59, Keep: 60, Scope: "db"},
	}
	for _, b := range ok {
		if err := b.Validate(); err != nil {
			t.Errorf("%+v: %v", b, err)
		}
	}
	bad := []BackupSchedule{
		{Freq: "monthly", Keep: 7}, {Freq: ""}, {Freq: SchedHourly, Every: 5, Keep: 7}, {Freq: SchedHourly, Every: 0, Keep: 7},
		{Freq: SchedDaily, Hour: 24, Keep: 7}, {Freq: SchedDaily, Hour: -1, Keep: 7}, {Freq: SchedDaily, Minute: 60, Keep: 7},
		{Freq: SchedWeekly, Weekday: 7, Keep: 7}, {Freq: SchedDaily, Keep: 0}, {Freq: SchedDaily, Keep: 61},
		{Freq: SchedDaily, Keep: 7, Scope: "everything"}, {Freq: SchedDaily, Keep: 7, Scope: "--all"},
	}
	for _, b := range bad {
		if err := b.Validate(); err == nil {
			t.Errorf("accepted %+v", b)
		}
	}
	// unused fields are normalised so equal settings are stored equally
	b := BackupSchedule{Freq: SchedDaily, Every: 99, Weekday: 4, Keep: 7}
	if err := b.Validate(); err != nil || b.Every != 6 || b.Weekday != 0 || b.Scope != "all" {
		t.Fatalf("%+v %v", b, err)
	}
}

func TestScheduleSlots(t *testing.T) {
	daily := BackupSchedule{Freq: SchedDaily, Hour: 3, Minute: 30, Keep: 7}
	for _, c := range []struct{ now, last, next string }{
		{"2026-03-10 12:00", "2026-03-10 03:30", "2026-03-11 03:30"},
		{"2026-03-10 03:30", "2026-03-10 03:30", "2026-03-11 03:30"},
		{"2026-03-10 03:29", "2026-03-09 03:30", "2026-03-10 03:30"},
		{"2026-01-01 00:00", "2025-12-31 03:30", "2026-01-01 03:30"},
	} {
		if got := daily.LastSlot(utc(c.now)); !got.Equal(utc(c.last)) {
			t.Errorf("daily last %s: %v want %s", c.now, got, c.last)
		}
		if got := daily.NextSlot(utc(c.now)); !got.Equal(utc(c.next)) {
			t.Errorf("daily next %s: %v want %s", c.now, got, c.next)
		}
	}
	// 2026-03-10 is a Tuesday (2); weekly on Sunday (0) 02:00
	weekly := BackupSchedule{Freq: SchedWeekly, Weekday: 0, Hour: 2, Keep: 7}
	if got := weekly.LastSlot(utc("2026-03-10 12:00")); !got.Equal(utc("2026-03-08 02:00")) {
		t.Errorf("weekly last: %v", got)
	}
	if got := weekly.NextSlot(utc("2026-03-10 12:00")); !got.Equal(utc("2026-03-15 02:00")) {
		t.Errorf("weekly next: %v", got)
	}
	// the planned day today but the hour has not come yet: previous week
	if got := weekly.LastSlot(utc("2026-03-08 01:59")); !got.Equal(utc("2026-03-01 02:00")) {
		t.Errorf("weekly before the hour: %v", got)
	}
	hourly := BackupSchedule{Freq: SchedHourly, Every: 6, Minute: 15, Keep: 7}
	for _, c := range []struct{ now, last, next string }{
		{"2026-03-10 07:00", "2026-03-10 06:15", "2026-03-10 12:15"},
		{"2026-03-10 06:14", "2026-03-10 00:15", "2026-03-10 06:15"},
		{"2026-03-10 00:20", "2026-03-10 00:15", "2026-03-10 06:15"},
		{"2026-03-10 23:59", "2026-03-10 18:15", "2026-03-11 00:15"},
	} {
		if got := hourly.LastSlot(utc(c.now)); !got.Equal(utc(c.last)) {
			t.Errorf("hourly last %s: %v want %s", c.now, got, c.last)
		}
		if got := hourly.NextSlot(utc(c.now)); !got.Equal(utc(c.next)) {
			t.Errorf("hourly next %s: %v want %s", c.now, got, c.next)
		}
	}
	every := BackupSchedule{Freq: SchedHourly, Every: 1, Minute: 0, Keep: 7}
	if got := every.LastSlot(utc("2026-03-10 07:45")); !got.Equal(utc("2026-03-10 07:00")) {
		t.Errorf("every hour: %v", got)
	}
}

func TestScheduleDue(t *testing.T) {
	b := BackupSchedule{Enabled: true, Freq: SchedDaily, Hour: 3, Keep: 7, LastRun: utc("2026-03-10 03:00")}
	if b.Due(utc("2026-03-10 12:00")) {
		t.Fatal("ran at the slot already")
	}
	if !b.Due(utc("2026-03-11 03:00")) || b.Due(utc("2026-03-11 02:59")) {
		t.Fatal("due exactly at the next slot")
	}
	// downtime: several slots missed means one catch-up run, not one per slot
	if !b.Due(utc("2026-03-15 12:00")) {
		t.Fatal("catch-up")
	}
	b.LastRun = utc("2026-03-15 12:01")
	if b.Due(utc("2026-03-15 12:02")) {
		t.Fatal("must not run again right after a catch-up")
	}
	b.Enabled = false
	b.LastRun = utc("2026-03-01 00:00")
	if b.Due(utc("2026-03-15 12:00")) {
		t.Fatal("disabled schedules never run")
	}
	b.Enabled, b.LastRun = true, time.Time{}
	if b.Due(utc("2026-03-15 12:00")) {
		t.Fatal("a schedule that never ran waits for its first slot")
	}
}

func TestScheduleStore(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	site, err := s.CreateSite("a.example.com", "wordpress", "active", 0, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.BackupScheduleOf(site.ID); err != ErrNotFound {
		t.Fatalf("no row yet: %v", err)
	}
	now := utc("2026-03-10 12:00")
	b := BackupSchedule{SiteID: site.ID, Enabled: true, Freq: SchedWeekly, Weekday: 2, Hour: 4, Minute: 5, Scope: "files", Keep: 9}
	if err := s.SetBackupSchedule(b, now); err != nil {
		t.Fatal(err)
	}
	got, err := s.BackupScheduleOf(site.ID)
	if err != nil || !got.Enabled || got.Freq != SchedWeekly || got.Weekday != 2 || got.Hour != 4 || got.Minute != 5 || got.Scope != "files" || got.Keep != 9 {
		t.Fatalf("%+v %v", got, err)
	}
	if !got.LastRun.Equal(now) {
		t.Fatalf("first enable must anchor LastRun to now, got %v", got.LastRun)
	}
	// run result is kept when the settings change; LastRun is not reset while it stays enabled
	later := utc("2026-03-17 04:05")
	if err := s.MarkBackupRun(site.ID, later, false, "", "disk dolu\nsatır2"); err != nil {
		t.Fatal(err)
	}
	b.Keep = 3
	if err := s.SetBackupSchedule(b, utc("2026-03-17 09:00")); err != nil {
		t.Fatal(err)
	}
	got, _ = s.BackupScheduleOf(site.ID)
	if got.Keep != 3 || got.LastStatus != "failed" || got.LastError != "disk dolu satır2" || !got.LastRun.Equal(later) {
		t.Fatalf("settings change must keep the run result: %+v", got)
	}
	// disabling and enabling again re-anchors: no backup for slots missed while it was off
	b.Enabled = false
	_ = s.SetBackupSchedule(b, utc("2026-03-18 00:00"))
	b.Enabled = true
	reon := utc("2026-03-30 00:00")
	_ = s.SetBackupSchedule(b, reon)
	if got, _ = s.BackupScheduleOf(site.ID); !got.LastRun.Equal(reon) {
		t.Fatalf("re-enable must anchor: %v", got.LastRun)
	}
	if err := s.MarkBackupRun(site.ID, reon, true, "20260330000000.tar.gz", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.BackupScheduleOf(site.ID); got.LastStatus != "ok" || got.LastBackup != "20260330000000.tar.gz" || got.LastError != "" {
		t.Fatalf("%+v", got)
	}
	if err := s.SetBackupSchedule(BackupSchedule{SiteID: site.ID, Freq: "x", Keep: 7}, now); err == nil {
		t.Fatal("invalid schedule stored")
	}
	if l, _ := s.ListBackupSchedules(); len(l) != 1 {
		t.Fatalf("list: %v", l)
	}
	// the row goes with the site
	if err := s.DeleteSite(site.ID); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.ListBackupSchedules(); len(l) != 0 {
		t.Fatalf("row survived the site: %v", l)
	}
}
