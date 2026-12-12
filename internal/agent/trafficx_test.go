package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

type trafficHost struct {
	*fakeHost
	cur, rolled string
	rolledName  string
	logOff      bool
}

func (h *trafficHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	switch {
	case name == "test" && strings.Contains(c, "-f") && h.logOff:
		return "", fmt.Errorf("yok")
	case name == "sh" && strings.Contains(c, "tail -n"):
		h.fakeHost.cmds = append(h.fakeHost.cmds, c)
		return h.cur, nil
	case name == "ls" && strings.Contains(c, "/var/log/caddy"):
		return "bektos-access.log\n" + h.rolledName + "\nother.txt", nil
	case name == "sh" && strings.Contains(c, "gzip -dcf"):
		h.fakeHost.cmds = append(h.fakeHost.cmds, c)
		return h.rolled, nil
	}
	return h.fakeHost.Run(ctx, stdin, name, args...)
}

func tl(ts float64, host, uri string, size int64, st int) string {
	h, _ := json.Marshal(host)
	u, _ := json.Marshal(uri)
	return fmt.Sprintf(`{"level":"info","ts":%.6f,"logger":"http.log.access.log0","msg":"handled request","request":{"remote_ip":"203.0.113.9","host":%s,"uri":%s,"headers":{"User-Agent":["bot"]}},"size":%d,"status":%d}`, ts, h, u, size, st)
}

func collect(t *testing.T, h *trafficHost, since float64, domains string) sites.TrafficCollect {
	t.Helper()
	l := &Linux{H: h}
	r, err := l.Ext(sites.ExtOp{Op: "traffic.collect", Str: map[string]string{"since": fmt.Sprint(since), "domains": domains}})
	if err != nil {
		t.Fatal(err)
	}
	var out sites.TrafficCollect
	if err := json.Unmarshal(r.Data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTrafficCollectCounts(t *testing.T) {
	base := float64(time.Date(2026, 12, 5, 23, 59, 0, 0, time.UTC).Unix())
	h := &trafficHost{fakeHost: newFake()}
	h.cur = strings.Join([]string{
		tl(base, "A.example.com", "/index.php?token=SECRET&x=1", 100, 200),
		tl(base+1, "www.a.example.com", "/index.php", 50, 200),
		tl(base+2, "blog.a.example.com:443", "/yazi/1", 10, 301),
		tl(base+3, "a.example.com", "/yok", 5, 404),
		tl(base+4, "a.example.com", "/api", 7, 502),
		tl(base+5, "a.example.com", "/a\x01b", 1, 0),
		tl(base+90, "a.example.com", "/yarin", 3, 200), // ertesi gün (UTC)
		tl(base+6, "stranger.test", "/x", 1, 200),
		"not json", "{}",
	}, "\n")
	got := collect(t, h, 0, "a.example.com,b.example.com")
	if !got.Enabled || got.Gap || len(got.Buckets) != 2 || got.Lines != 8 {
		t.Fatalf("%+v", got)
	}
	d1 := got.Buckets[0]
	if d1.Domain != "a.example.com" || d1.Day != "2026-12-05" || d1.Requests != 6 || d1.Bytes != 173 || d1.S2xx != 2 || d1.S3xx != 1 || d1.S4xx != 1 || d1.S5xx != 1 {
		t.Fatalf("gün 1: %+v", d1)
	}
	if got.Buckets[1].Day != "2026-12-06" || got.Buckets[1].Requests != 1 {
		t.Fatalf("gün 2: %+v", got.Buckets[1])
	}
	// sorgu dizgesi atılır (token sızmaz), denetim karakteri temizlenir, en çok istenen yol başta
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "SECRET") || strings.Contains(string(raw), "203.0.113.9") || strings.Contains(string(raw), "bot") {
		t.Fatalf("sorgu/IP/UA sızdı: %s", raw)
	}
	if d1.Paths[0].Path != "/index.php" || d1.Paths[0].Requests != 2 {
		t.Fatalf("yollar: %+v", d1.Paths)
	}
	for _, p := range d1.Paths {
		if p.Path == "/ab" {
			goto ok
		}
	}
	t.Fatalf("denetim karakteri temizlenmedi: %+v", d1.Paths)
ok:
	if got.Last != base+90 {
		t.Fatalf("imleç: %v", got.Last)
	}
	// imleç: yalnız yeni satırlar, aynı satır iki kez sayılmaz
	again := collect(t, h, got.Last, "a.example.com")
	if again.Lines != 0 || len(again.Buckets) != 0 || again.Last != got.Last || again.Gap {
		t.Fatalf("%+v", again)
	}
	h.cur += "\n" + tl(base+100, "a.example.com", "/yeni", 9, 200)
	next := collect(t, h, got.Last, "a.example.com")
	if next.Lines != 1 || len(next.Buckets) != 1 || next.Buckets[0].Requests != 1 || next.Last != base+100 || next.Gap {
		t.Fatalf("%+v", next)
	}
}

func TestTrafficCollectDisabledAndCaps(t *testing.T) {
	h := &trafficHost{fakeHost: newFake(), logOff: true}
	if got := collect(t, h, 0, "a.com"); got.Enabled || len(got.Buckets) != 0 {
		t.Fatalf("%+v", got)
	}
	// 60 farklı yoldan yalnız en çok istenen 50'si saklanır; toplam doğru kalır
	h = &trafficHost{fakeHost: newFake()}
	var b strings.Builder
	for i := 0; i < 60; i++ {
		for j := 0; j <= i; j++ {
			b.WriteString(tl(1.8e9+float64(i), "a.com", fmt.Sprintf("/p%d", i), 1, 200) + "\n")
		}
	}
	h.cur = b.String()
	got := collect(t, h, 0, "a.com")
	if len(got.Buckets) != 1 || len(got.Buckets[0].Paths) != trafficPathsKeep || got.Buckets[0].Requests != 60*61/2 || got.Buckets[0].Paths[0].Path != "/p59" {
		t.Fatalf("%d yol, %d istek", len(got.Buckets[0].Paths), got.Buckets[0].Requests)
	}
	if p := trafficPath("/" + strings.Repeat("ü", 500)); len([]rune(p)) != trafficPathMaxLen+1 {
		t.Fatalf("uzun yol kısaltılmadı: %d", len([]rune(p)))
	}
	if trafficPath("http://x.com/a/b?q=1") != "/a/b" || trafficPath("*") != "/" || trafficPath("") != "/" {
		t.Fatal("mutlak URI")
	}
}

func TestTrafficCollectReadsRolledLog(t *testing.T) {
	since := float64(time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC).Unix())
	rollAt := time.Date(2026, 12, 6, 10, 5, 0, 0, time.UTC)
	h := &trafficHost{fakeHost: newFake(), rolledName: "bektos-access-2026-12-06T10-05-00.123.log.gz"}
	h.rolled = tl(since-5, "a.com", "/eski", 1, 200) + "\n" + tl(since+60, "a.com", "/dönmüş", 10, 200) + "\n" + tl(since+200, "a.com", "/dönmüş2", 10, 200)
	h.cur = tl(since+400, "a.com", "/yeni", 5, 200)
	got := collect(t, h, since, "a.com")
	if got.Gap || got.Lines != 3 || got.Buckets[0].Requests != 3 || got.Buckets[0].Bytes != 25 {
		t.Fatalf("dönmüş dosya okunmadı: %+v", got)
	}
	// dönme imleçten ÖNCEYSE dönmüş dosya hiç okunmaz
	h.rolledName = "bektos-access-2026-12-06T09-00-00.000.log.gz"
	h.fakeHost.cmds = nil
	collect(t, h, since, "a.com")
	if h.fakeHost.has("gzip") {
		t.Fatal("eski dönmüş dosya okundu")
	}
	// dönmüş dosya da imleçten sonrasını kapsamıyorsa boşluk işaretlenir
	h.rolledName = "bektos-access-2026-12-06T10-05-00.000.log.gz"
	h.rolled = tl(since+300, "a.com", "/g", 1, 200)
	h.cur = tl(since+400, "a.com", "/yeni", 5, 200)
	if got := collect(t, h, since, "a.com"); !got.Gap {
		t.Fatalf("boşluk işaretlenmedi: %+v", got)
	}
	if n, at := newestRolled("bektos-access.log\nbektos-access-2026-12-06T10-05-00.123.log.gz\nbektos-access-2026-12-05T10-05-00.log\nx"); n != "bektos-access-2026-12-06T10-05-00.123.log.gz" || !at.Equal(rollAt) {
		t.Fatalf("%s %v", n, at)
	}
}

// 1 MiB'tan uzun (şişirilmiş başlıklı) bir satır sayımı durdurmamalı: hem o satır hem sonrakiler sayılır, imleç son satıra ilerler.
func TestTrafficCollectLongLineDoesNotStall(t *testing.T) {
	base := float64(time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC).Unix())
	huge := fmt.Sprintf(`{"level":"info","ts":%.6f,"request":{"remote_ip":"203.0.113.9","host":"a.com","uri":"/buyuk","headers":{"X-Pad":[%q]}},"size":4,"status":431}`, base+1, strings.Repeat("A", 3<<20))
	h := &trafficHost{fakeHost: newFake()}
	h.cur = strings.Join([]string{
		tl(base, "a.com", "/once", 1, 200),
		huge,
		`{"ts":` + strings.Repeat("9", 2<<20), // bozuk ve uzun: atlanır, sayım sürer
		tl(base+2, "a.com", "/sonra", 2, 200),
		tl(base+3, "a.com", "/sonra", 3, 200) + "\r",
	}, "\n")
	got := collect(t, h, 0, "a.com")
	if got.Lines != 4 || len(got.Buckets) != 1 || got.Buckets[0].Requests != 4 || got.Buckets[0].Bytes != 10 || got.Buckets[0].S4xx != 1 || got.Last != base+3 || got.Gap {
		t.Fatalf("uzun satırdan sonra sayım durdu: lines=%d last=%v buckets=%+v", got.Lines, got.Last, got.Buckets)
	}
	// sonraki tur aynı satırda takılmaz: yalnız yeni satır sayılır
	h.cur += "\n" + tl(base+4, "a.com", "/yeni", 1, 200)
	if next := collect(t, h, got.Last, "a.com"); next.Lines != 1 || next.Last != base+4 {
		t.Fatalf("ikinci tur: %+v", next)
	}
}

// Belgelenen sınır (docs/trafik.md): imleç yalnız zaman damgasıdır; imleçle AYNI ya da daha eski ts'li satırların hepsi atlanır.
// Bu test bu davranışı sabitler: değişirse belge de güncellenmeli.
func TestTrafficCollectCursorBoundaryDocumented(t *testing.T) {
	base := float64(time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC).Unix())
	h := &trafficHost{fakeHost: newFake()}
	h.cur = tl(base, "a.com", "/1", 1, 200) + "\n" + tl(base+1, "a.com", "/2", 1, 200)
	got := collect(t, h, 0, "a.com")
	if got.Last != base+1 || got.Lines != 2 {
		t.Fatalf("%+v", got)
	}
	// tail anından sonra yazılan: imleçle aynı ts'li iki satır ve imleçten biraz eski (sıra dışı) bir satır kaçar; yenisi sayılır
	h.cur += "\n" + tl(base+1, "a.com", "/ayni", 1, 200) + "\n" + tl(base+1, "a.com", "/ayni", 1, 200) + "\n" + tl(base+0.5, "a.com", "/gec", 1, 200) + "\n" + tl(base+2, "a.com", "/3", 1, 200)
	next := collect(t, h, got.Last, "a.com")
	if next.Lines != 1 || next.Last != base+2 || next.Gap {
		t.Fatalf("imleç sınırı belgeyle uyuşmuyor: %+v", next)
	}
}

func TestTrafficAggSkipsUptimeProbe(t *testing.T) {
	g := newTrafficAgg(0, []string{"a.test"})
	g.add(`{"ts":1700000000,"size":10,"status":200,"request":{"host":"a.test","uri":"/","headers":{"User-Agent":["bektOS-uptime/1"]}}}` + "\n" +
		`{"ts":1700000001,"size":10,"status":200,"request":{"host":"a.test","uri":"/","headers":{"User-Agent":["curl/8"]}}}` + "\n")
	n := 0
	for _, b := range g.buckets() {
		n += b.Requests
	}
	if n != 1 {
		t.Fatalf("uptime yoklaması sayıldı: %d istek", n)
	}
}

func TestFormatAccessSkipsUptimeProbe(t *testing.T) {
	log := `{"ts":1700000000,"size":1,"status":200,"request":{"host":"a.test","method":"GET","uri":"/","remote_ip":"127.0.0.1","headers":{"User-Agent":["bektOS-uptime/1"]}}}` + "\n" +
		`{"ts":1700000001,"size":1,"status":200,"request":{"host":"a.test","method":"GET","uri":"/x","remote_ip":"1.2.3.4","headers":{"User-Agent":["curl/8"]}}}` + "\n"
	got := formatAccess(log, "a.test", 10)
	if len(got) != 1 || !strings.Contains(got[0], "/x") {
		t.Fatalf("uptime yoklaması listede: %v", got)
	}
}
