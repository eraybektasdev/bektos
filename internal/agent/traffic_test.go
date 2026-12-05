package agent

import (
	"fmt"
	"testing"
	"time"
)

func TestAggregateTraffic(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	ts := func(d int) float64 { return float64(now.AddDate(0, 0, -d).Unix()) }
	line := func(host string, d int, size int64, st int) string {
		return fmt.Sprintf(`{"level":"info","ts":%f,"msg":"handled request","request":{"host":"%s"},"size":%d,"status":%d}`, ts(d), host, size, st)
	}
	log := line("A.example.com", 0, 100, 200) + "\n" + line("a.example.com", 0, 50, 502) + "\n" + line("a.example.com:443", 1, 10, 200) + "\n" +
		line("a.example.com", 30, 999, 200) + "\n" + line("b.example.com", 2, 5, 404) + "\nnot json\n{}\n"
	got := aggregateTraffic(log, now, 7)
	if len(got) != 2 || got[0].Domain != "a.example.com" || got[0].Requests != 3 || got[0].Bytes != 160 || got[0].Errors != 1 {
		t.Fatalf("%+v", got)
	}
	if len(got[0].Days) != 7 || got[0].Days[6].Day != "2026-12-05" || got[0].Days[6].Requests != 2 || got[0].Days[5].Requests != 1 {
		t.Fatalf("günler: %+v", got[0].Days)
	}
}
