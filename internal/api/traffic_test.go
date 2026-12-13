package api

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type trafProv struct {
	sites.DryRun
	ops  []sites.ExtOp
	next sites.TrafficCollect
}

func (p *trafProv) Ext(op sites.ExtOp) (sites.ExtResult, error) {
	if op.Op != "traffic.collect" {
		return p.DryRun.Ext(op)
	}
	p.ops = append(p.ops, op)
	b, _ := json.Marshal(p.next)
	return sites.ExtResult{Data: b}, nil
}

func TestTrafficCollectAndEndpoints(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &trafProv{}
	srv := New(st, prov)
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	a, _ := st.CreateSite("a.example.com", "static", "active", 0, "", "")
	b, _ := st.CreateSite("b.example.com", "static", "active", 0, "", "")

	now := time.Now().UTC()
	today, yday := now.Format("2006-01-02"), now.AddDate(0, 0, -1).Format("2006-01-02")
	prov.next = sites.TrafficCollect{Enabled: true, Last: 1788000000.5, Lines: 9, Buckets: []sites.TrafficBucket{
		{Domain: "a.example.com", Day: today, Requests: 10, Bytes: 1000, S2xx: 6, S3xx: 1, S4xx: 2, S5xx: 1, Paths: []sites.TrafficPath{{Path: "/", Requests: 6, Bytes: 600}, {Path: "/x", Requests: 4, Bytes: 400}}},
		{Domain: "a.example.com", Day: yday, Requests: 4, Bytes: 40, S2xx: 4, Paths: []sites.TrafficPath{{Path: "/", Requests: 4, Bytes: 40}}},
		{Domain: "b.example.com", Day: today, Requests: 1, Bytes: 5, S2xx: 1},
		{Domain: "evil.example.net", Day: today, Requests: 99},         // bilinmeyen alan adı: atılır
		{Domain: "a.example.com", Day: "bozuk", Requests: 99},          // geçersiz gün: atılır
		{Domain: "a.example.com", Day: today, Requests: -5, Bytes: -1}, // negatif: atılır
	}}

	type resp struct {
		Enabled bool `json:"enabled"`
		Known   bool `json:"known"`
		Days    int  `json:"days"`
		GapAt   int64
		Totals  trafficSum         `json:"totals"`
		Series  []trafficSeriesRow `json:"series"`
		Paths   []trafficPathOut   `json:"top_paths"`
		Sites   []trafficRow       `json:"sites"`
	}
	get := func(path string, cookies any) (int, resp, string) {
		t.Helper()
		var rr = do(t, h, "GET", path, "", ck)
		if c, ok := cookies.(int); ok && c == 0 {
			rr = do(t, h, "GET", path, "", nil)
		}
		var r resp
		_ = json.Unmarshal(rr.Body.Bytes(), &r)
		return rr.Code, r, rr.Body.String()
	}

	code, r, raw := get(fmt.Sprintf("/api/v1/sites/%d/traffic?days=7", a.ID), nil)
	if code != 200 || !r.Enabled || r.Days != 7 || len(r.Series) != 7 {
		t.Fatalf("%d %s", code, raw)
	}
	if r.Totals.Requests != 14 || r.Totals.Bytes != 1040 || r.Totals.S2xx != 10 || r.Totals.S3xx != 1 || r.Totals.S4xx != 2 || r.Totals.S5xx != 1 || r.Totals.Other != 0 {
		t.Fatalf("toplam: %+v", r.Totals)
	}
	if last := r.Series[6]; last.Day != today || last.Requests != 10 || r.Series[5].Day != yday || r.Series[5].Requests != 4 || r.Series[0].Requests != 0 {
		t.Fatalf("seri: %+v", r.Series)
	}
	if len(r.Paths) != 2 || r.Paths[0].Path != "/" || r.Paths[0].Requests != 10 || r.Paths[0].Share < 71 || r.Paths[0].Share > 72 {
		t.Fatalf("yollar: %+v", r.Paths)
	}
	if len(prov.ops) != 1 || prov.ops[0].Str["since"] != "0" || prov.ops[0].Str["domains"] != "a.example.com,b.example.com" {
		t.Fatalf("ajana giden: %+v", prov.ops)
	}
	if st.TrafficCursor() != "1788000000.5" {
		t.Fatalf("imleç: %s", st.TrafficCursor())
	}
	// dakikada bir kez: ikinci okuma ajanı yeniden çağırmaz
	get(fmt.Sprintf("/api/v1/sites/%d/traffic", a.ID), nil)
	if len(prov.ops) != 1 {
		t.Fatalf("hız sınırı: %d çağrı", len(prov.ops))
	}
	// 30 / 90 gün, geçersiz değer 7'ye düşer
	if _, r, _ := get(fmt.Sprintf("/api/v1/sites/%d/traffic?days=30", a.ID), nil); len(r.Series) != 30 || r.Totals.Requests != 14 {
		t.Fatalf("30 gün: %d", len(r.Series))
	}
	if _, r, _ := get(fmt.Sprintf("/api/v1/sites/%d/traffic?days=90", a.ID), nil); len(r.Series) != 90 {
		t.Fatalf("90 gün: %d", len(r.Series))
	}
	if _, r, _ := get(fmt.Sprintf("/api/v1/sites/%d/traffic?days=5", a.ID), nil); r.Days != 7 {
		t.Fatalf("geçersiz gün sayısı: %d", r.Days)
	}
	if c, _, _ := get("/api/v1/sites/9999/traffic", nil); c != 404 {
		t.Fatalf("%d", c)
	}
	if c, _, _ := get(fmt.Sprintf("/api/v1/sites/%d/traffic", a.ID), 0); c != 401 {
		t.Fatalf("giriş gerekli: %d", c)
	}

	// özet: en çok istek alan önce, önceki dönem karşılaştırması yalnız tam günlerle (bugün hariç)
	d10 := now.AddDate(0, 0, -10).Format("2006-01-02") // 7 günlük görünümün önceki dönemi (bugün-14 .. bugün-8)
	if err := st.AddTraffic([]store.TrafficAdd{{Domain: "a.example.com", Day: d10, Requests: 2, S2xx: 2}}, 0, 0, now); err != nil {
		t.Fatal(err)
	}
	_, r, raw = get("/api/v1/traffic/sites?days=7", nil)
	if len(r.Sites) != 2 || r.Sites[0].Domain != "a.example.com" || r.Sites[0].Requests != 14 || r.Sites[1].Requests != 1 {
		t.Fatalf("özet: %s", raw)
	}
	// bugünün yarım günü (10) karşılaştırmaya girmez: son 7 tam gün = dün (4), önceki 7 tam gün = 2
	if a0 := r.Sites[0]; a0.CmpRequests == nil || *a0.CmpRequests != 4 || a0.PrevRequests == nil || *a0.PrevRequests != 2 || r.Sites[1].PrevRequests == nil || *r.Sites[1].PrevRequests != 0 {
		t.Fatalf("karşılaştırma: %s", raw)
	}
	// 90 günde önceki dönem saklama süresinin dışında: karşılaştırma null, sahte artış yok
	rr90 := do(t, h, "GET", "/api/v1/traffic/sites?days=90", "", ck)
	var r90 map[string]any
	_ = json.Unmarshal(rr90.Body.Bytes(), &r90)
	if r90["compare"] != nil || r90["compare_note"] == nil {
		t.Fatalf("90 gün karşılaştırma: %s", rr90.Body)
	}
	for _, x := range r90["sites"].([]any) {
		m := x.(map[string]any)
		if v, ok := m["prev_requests"]; !ok || v != nil || m["cmp_requests"] != nil {
			t.Fatalf("90 günde prev_requests null olmalı: %s", rr90.Body)
		}
	}
	if _, r30, raw30 := get("/api/v1/traffic/sites?days=30", nil); r30.Sites[0].CmpRequests == nil || *r30.Sites[0].CmpRequests != 6 || *r30.Sites[0].PrevRequests != 0 {
		t.Fatalf("30 gün karşılaştırma: %s", raw30)
	}
	for _, bad := range []string{"203.0.113.9", "remote_ip", "User-Agent", "evil.example.net"} {
		if strings.Contains(raw, bad) {
			t.Fatalf("yanıtta olmaması gereken: %s", bad)
		}
	}

	// ikinci tur: imleç ajana gider, toplamlar ÜSTÜNE eklenir, boş tur imleci değiştirmez
	prov.next = sites.TrafficCollect{Enabled: true} // yeni satır yok
	srv.collectTraffic(now.Add(2*time.Minute), time.Minute)
	if len(prov.ops) != 2 || prov.ops[1].Str["since"] != "1788000000.5" {
		t.Fatalf("imleç ajana gitmedi: %+v", prov.ops)
	}
	prov.next = sites.TrafficCollect{Enabled: true, Last: 1788000100, Buckets: []sites.TrafficBucket{{Domain: "a.example.com", Day: today, Requests: 6, Bytes: 60, S2xx: 6}}}
	srv.collectTraffic(now.Add(4*time.Minute), time.Minute)
	if _, r, _ := get(fmt.Sprintf("/api/v1/sites/%d/traffic", a.ID), nil); r.Totals.Requests != 20 || st.TrafficCursor() != "1788000100" {
		t.Fatalf("ekleme: %+v %s", r.Totals, st.TrafficCursor())
	}
	prov.next = sites.TrafficCollect{Enabled: true, Last: 1788000050} // imleçten eski: geri gitmez
	srv.collectTraffic(now.Add(6*time.Minute), time.Minute)
	if st.TrafficCursor() != "1788000100" {
		t.Fatalf("imleç geri gitti: %s", st.TrafficCursor())
	}

	// olası kayıp işaretlenir; günlük kapalıyken veri eklenmez
	prov.next = sites.TrafficCollect{Enabled: true, Gap: true, Last: 1788000200}
	srv.collectTraffic(now.Add(8*time.Minute), time.Minute)
	var raw2 map[string]any
	rr := do(t, h, "GET", fmt.Sprintf("/api/v1/sites/%d/traffic", a.ID), "", ck)
	_ = json.Unmarshal(rr.Body.Bytes(), &raw2)
	if raw2["gap_at"] == nil {
		t.Fatalf("gap_at yok: %s", rr.Body)
	}
	prov.next = sites.TrafficCollect{Enabled: false, Buckets: []sites.TrafficBucket{{Domain: "a.example.com", Day: today, Requests: 1000}}}
	srv.collectTraffic(now.Add(10*time.Minute), time.Minute)
	rr = do(t, h, "GET", fmt.Sprintf("/api/v1/sites/%d/traffic", a.ID), "", ck)
	_ = json.Unmarshal(rr.Body.Bytes(), &raw2)
	if raw2["enabled"] != false || raw2["known"] != true || raw2["totals"].(map[string]any)["requests"].(float64) != 20 {
		t.Fatalf("günlük kapalı: %s", rr.Body)
	}

	// müşteri yalnız kendi sitesini görür; eski sunucu geneli uç ona kapalı
	do(t, h, "POST", "/api/v1/users", `{"username":"musteri1","password":"correct-horse-battery","role":"client","sites":[`+strconv.FormatInt(b.ID, 10)+`]}`, ck)
	cc := do(t, h, "POST", "/api/v1/login", `{"username":"musteri1","password":"correct-horse-battery"}`, nil).Result().Cookies()
	rr = do(t, h, "GET", "/api/v1/traffic/sites", "", cc)
	var cr resp
	_ = json.Unmarshal(rr.Body.Bytes(), &cr)
	if rr.Code != 200 || len(cr.Sites) != 1 || cr.Sites[0].Domain != "b.example.com" {
		t.Fatalf("müşteri özeti: %d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "GET", fmt.Sprintf("/api/v1/sites/%d/traffic", b.ID), "", cc); rr.Code != 200 {
		t.Fatalf("müşteri kendi sitesi: %d", rr.Code)
	}
	if rr := do(t, h, "GET", fmt.Sprintf("/api/v1/sites/%d/traffic", a.ID), "", cc); rr.Code != 403 {
		t.Fatalf("müşteri başkasının sitesi: %d", rr.Code)
	}
	if rr := do(t, h, "GET", "/api/v1/traffic", "", cc); rr.Code != 403 {
		t.Fatalf("müşteri /traffic: %d", rr.Code)
	}

	// site silinince satırları da silinir
	if rr := do(t, h, "DELETE", fmt.Sprintf("/api/v1/sites/%d?confirm_domain=%s", b.ID, b.Domain), "", ck); rr.Code != 200 {
		t.Fatalf("silme: %d %s", rr.Code, rr.Body)
	}
	for _, d := range st.TrafficDomains() {
		if d == "b.example.com" {
			t.Fatal("silinen sitenin trafiği kaldı")
		}
	}
}

func TestTrafficTokenPermissions(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, &trafProv{next: sites.TrafficCollect{Enabled: true}}).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	a, _ := st.CreateSite("a.example.com", "static", "active", 0, "", "")
	mk := func(body string) string {
		rr := do(t, h, "POST", "/api/v1/tokens", body, ck)
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		if rr.Code != 201 {
			t.Fatalf("%d %s", rr.Code, rr.Body)
		}
		return out.Token
	}
	site := fmt.Sprintf("/api/v1/sites/%d/traffic", a.ID)
	read := mk(`{"name":"o","scope":"read"}`)
	if rr := bearer(h, "GET", site, "", read); rr.Code != 200 {
		t.Fatalf("read token: %d", rr.Code)
	}
	if rr := bearer(h, "GET", "/api/v1/traffic/sites", "", read); rr.Code != 200 {
		t.Fatalf("read token özet: %d", rr.Code)
	}
	onlySites := mk(`{"name":"s","scope":"custom","perms":{"sites":"read"}}`)
	if rr := bearer(h, "GET", site, "", onlySites); rr.Code != 200 {
		t.Fatalf("sites izni tek site trafiği: %d %s", rr.Code, rr.Body)
	}
	if rr := bearer(h, "GET", "/api/v1/traffic/sites", "", onlySites); rr.Code != 403 {
		t.Fatalf("özet için server izni gerekir: %d", rr.Code)
	}
	srvTok := mk(`{"name":"v","scope":"custom","perms":{"server":"read"}}`)
	if rr := bearer(h, "GET", "/api/v1/traffic/sites", "", srvTok); rr.Code != 200 {
		t.Fatalf("server izni özet: %d", rr.Code)
	}
	if rr := bearer(h, "GET", site, "", srvTok); rr.Code != 403 {
		t.Fatalf("server izni tek site trafiği vermez: %d", rr.Code)
	}
}

func TestTrafficCompareWindows(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 30, 0, 0, time.UTC)
	cf, ct, pf, pt, ok := trafficCompare(now, 7)
	if !ok || cf != "2026-11-30" || ct != "2026-12-06" || pf != "2026-11-23" || pt != "2026-11-29" {
		t.Fatalf("7: %s %s %s %s %v", cf, ct, pf, pt, ok)
	}
	cf, ct, pf, pt, ok = trafficCompare(now, 30)
	if !ok || cf != "2026-11-07" || ct != "2026-12-06" || pf != "2026-10-08" || pt != "2026-11-06" {
		t.Fatalf("30: %s %s %s %s %v", cf, ct, pf, pt, ok)
	}
	// önceki pencerenin ilk günü saklanan en eski günden (bugün-90) eski olamaz
	if old := now.AddDate(0, 0, -store.TrafficKeepDays).Format("2006-01-02"); pf < old {
		t.Fatalf("30 günlük önceki dönem saklama dışında: %s < %s", pf, old)
	}
	if _, _, _, _, ok := trafficCompare(now, 90); ok {
		t.Fatal("90 günde karşılaştırma olmamalı")
	}
}

// Toplama sürerken silinen sitenin satırları yeniden yazılmamalı (yetim satır, aynı adla açılan yeni siteye miras).
type trafBlockProv struct {
	sites.DryRun
	entered, release chan struct{}
	next             sites.TrafficCollect
}

func (p *trafBlockProv) Ext(op sites.ExtOp) (sites.ExtResult, error) {
	if op.Op != "traffic.collect" {
		return p.DryRun.Ext(op)
	}
	close(p.entered)
	<-p.release
	b, _ := json.Marshal(p.next)
	return sites.ExtResult{Data: b}, nil
}

func TestTrafficDeleteDuringCollect(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	today := time.Now().UTC().Format("2006-01-02")
	prov := &trafBlockProv{entered: make(chan struct{}), release: make(chan struct{}), next: sites.TrafficCollect{Enabled: true, Last: 1788000000, Buckets: []sites.TrafficBucket{
		{Domain: "gone.example.com", Day: today, Requests: 5, S2xx: 5},
		{Domain: "keep.example.com", Day: today, Requests: 3, S2xx: 3},
	}}}
	srv := New(st, prov)
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	gone, _ := st.CreateSite("gone.example.com", "static", "active", 0, "", "")
	st.CreateSite("keep.example.com", "static", "active", 0, "", "")

	collected := make(chan struct{})
	go func() { srv.collectTraffic(time.Now(), 0); close(collected) }()
	<-prov.entered // alan adı listesi alındı, ajan çağrısı sürüyor
	deleted := make(chan int)
	go func() {
		deleted <- do(t, h, "DELETE", fmt.Sprintf("/api/v1/sites/%d?confirm_domain=%s", gone.ID, gone.Domain), "", ck).Code
	}()
	time.Sleep(100 * time.Millisecond) // eski kodda silme bu arada biterdi
	close(prov.release)
	<-collected
	if c := <-deleted; c != 200 {
		t.Fatalf("silme: %d", c)
	}
	doms := st.TrafficDomains()
	if len(doms) != 1 || doms[0] != "keep.example.com" {
		t.Fatalf("silinen sitenin trafiği yeniden yazıldı: %v", doms)
	}
}
