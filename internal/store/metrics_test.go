package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/system"
)

func TestMetricsStoreAndPrune(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	keep := 7 * 24 * time.Hour
	now := time.Now().Unix()
	old := now - int64(keep.Seconds()) - 100
	for _, ts := range []int64{old, now - 120, now - 60, now} {
		if err := st.AddMetric(system.Sample{TS: ts, CPU: 12.5, MemUsed: 1, MemTotal: 2, DiskUsed: 3, DiskTotal: 4}, keep); err != nil {
			t.Fatal(err)
		}
	}
	all, err := st.Metrics(0)
	if err != nil || len(all) != 3 {
		t.Fatalf("eski kayıt silinmeli: %d %v", len(all), err)
	}
	recent, _ := st.Metrics(now - 90)
	if len(recent) != 2 || recent[0].TS > recent[1].TS || recent[1].CPU != 12.5 || recent[1].DiskTotal != 4 {
		t.Fatalf("%+v", recent)
	}
	// same second again replaces instead of failing
	if err := st.AddMetric(system.Sample{TS: now, CPU: 99}, keep); err != nil {
		t.Fatal(err)
	}
}
