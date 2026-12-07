package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestWPPolicyValidate(t *testing.T) {
	ok := []WPPolicy{
		{Enabled: true, Core: WPCoreMinor, Freq: SchedDaily, Hour: 4},
		{Enabled: true, Core: WPCoreOff, Plugins: true, Freq: SchedWeekly, Weekday: 6, Hour: 23},
		{Enabled: false, Core: WPCoreOff, Freq: SchedDaily}, // kapalı politika boş olabilir
		{Enabled: true, Core: WPCoreAll, Themes: true, Freq: SchedDaily},
	}
	for _, p := range ok {
		if err := p.Validate(); err != nil {
			t.Errorf("%+v: %v", p, err)
		}
	}
	bad := []WPPolicy{
		{Core: "major", Freq: SchedDaily}, {Core: "", Freq: SchedDaily}, {Core: WPCoreMinor, Freq: "hourly"}, {Core: WPCoreMinor, Freq: ""},
		{Core: WPCoreMinor, Freq: SchedDaily, Hour: 24}, {Core: WPCoreMinor, Freq: SchedDaily, Hour: -1}, {Core: WPCoreMinor, Freq: SchedWeekly, Weekday: 7},
		{Enabled: true, Core: WPCoreOff, Freq: SchedDaily}, // hiçbir şey güncellemeyen açık politika
	}
	for _, p := range bad {
		if err := p.Validate(); err == nil {
			t.Errorf("accepted %+v", p)
		}
	}
	p := WPPolicy{Core: WPCoreMinor, Freq: SchedDaily, Weekday: 4}
	if err := p.Validate(); err != nil || p.Weekday != 0 {
		t.Fatalf("günlükte gün normalleşmeli: %+v %v", p, err)
	}
}

func TestWPPolicySlotsAndDue(t *testing.T) {
	d := WPPolicy{Enabled: true, Core: WPCoreMinor, Freq: SchedDaily, Hour: 4}
	if got := d.LastSlot(utc("2026-12-06 03:59")); !got.Equal(utc("2026-12-05 04:00")) {
		t.Fatalf("%v", got)
	}
	if got := d.LastSlot(utc("2026-12-06 04:00")); !got.Equal(utc("2026-12-06 04:00")) {
		t.Fatalf("%v", got)
	}
	if got := d.NextSlot(utc("2026-12-06 05:00")); !got.Equal(utc("2026-12-07 04:00")) {
		t.Fatalf("%v", got)
	}
	d.LastRun = utc("2026-12-05 04:00")
	if d.Due(utc("2026-12-06 03:59")) || !d.Due(utc("2026-12-06 04:01")) {
		t.Fatal("günlük zamanlama")
	}
	w := WPPolicy{Enabled: true, Core: WPCoreMinor, Freq: SchedWeekly, Weekday: 1, Hour: 2} // pazartesi 02:00
	if got := w.LastSlot(utc("2026-12-06 12:00")); !got.Equal(utc("2026-11-30 02:00")) {    // 6 Aralık 2026 pazar
		t.Fatalf("%v", got)
	}
	w.LastRun = utc("2026-11-30 02:00")
	if w.Due(utc("2026-12-06 12:00")) || !w.Due(utc("2026-12-07 02:01")) {
		t.Fatal("haftalık zamanlama")
	}
	if (WPPolicy{Enabled: false, LastRun: utc("2020-01-01 00:00"), Freq: SchedDaily}).Due(utc("2026-12-06 12:00")) {
		t.Fatal("kapalı politika çalışmamalı")
	}
	if (WPPolicy{Enabled: true, Freq: SchedDaily}).Due(utc("2026-12-06 12:00")) {
		t.Fatal("hiç çalışmamış politika hemen çalışmamalı")
	}
}

func TestWPPolicyStore(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	site, _ := st.CreateSite("a.example.com", "wordpress", "active", 0, "", "")
	if _, err := st.WPPolicyOf(site.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
	now := utc("2026-12-06 12:00")
	p := WPPolicy{SiteID: site.ID, Enabled: true, Core: WPCoreMinor, Plugins: true, Freq: SchedDaily, Hour: 4}
	if err := st.SetWPPolicy(p, now); err != nil {
		t.Fatal(err)
	}
	got, err := st.WPPolicyOf(site.ID)
	if err != nil || !got.Enabled || got.Core != WPCoreMinor || !got.Plugins || got.Themes || !got.LastRun.Equal(now) {
		t.Fatalf("ilk açılışta LastRun şimdi olmalı: %+v %v", got, err)
	}
	if err := st.MarkWPPolicyRun(site.ID, now.Add(time.Hour), "failed", "bir\nhata"); err != nil {
		t.Fatal(err)
	}
	p.Themes = true
	if err := st.SetWPPolicy(p, now.Add(2*time.Hour)); err != nil { // sonuç bilgisi ve LastRun korunur
		t.Fatal(err)
	}
	got, _ = st.WPPolicyOf(site.ID)
	if got.LastStatus != "failed" || got.LastMsg != "bir hata" || !got.LastRun.Equal(now.Add(time.Hour)) || !got.Themes {
		t.Fatalf("%+v", got)
	}
	if err := st.SetWPPolicy(WPPolicy{SiteID: site.ID, Enabled: true, Core: "evil", Freq: SchedDaily}, now); err == nil {
		t.Fatal("geçersiz politika kaydedildi")
	}
	if l, _ := st.ListWPPolicies(); len(l) != 1 {
		t.Fatalf("%v", l)
	}
	if err := st.DeleteSite(site.ID); err != nil {
		t.Fatal(err)
	}
	if l, _ := st.ListWPPolicies(); len(l) != 0 {
		t.Fatal("site silinince politika da silinmeli")
	}
}
