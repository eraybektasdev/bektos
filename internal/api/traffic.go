package api

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// Site başına trafik istatistikleri (bkz. docs/trafik.md). Ajan Caddy erişim günlüğünün YENİ satırlarını sayıp yalnız toplamları
// verir; burada günlük toplam tablosuna eklenir (90 gün). IP adresi, User-Agent ve sorgu dizgesi hiçbir aşamada saklanmaz ya da
// döndürülmez: bot/IP gizliliği için bu uçlarda IP listesi yoktur.

const (
	trafficEvery      = 5 * time.Minute // izleyici turunda toplama aralığı
	trafficReadMinAge = time.Minute     // ekran/uç okuması en çok dakikada bir toplamayı tetikler
	trafficTopPaths   = 20
)

const trafficNote = "Veri Caddy erişim günlüğünden 5 dakikada bir toplanır (günler UTC). Bant genişliği yanıt gövdesinin baytıdır. Erişim günlüğü yalnız Güvenlik duvarı sayfasında “WordPress giriş koruması” açılınca tutulur; kapalıyken yeni veri toplanmaz."

// collectTraffic günlüğün imleçten sonraki satırlarını sayıp toplam tablosuna ekler. minAge'den daha yeni bir toplama varsa hiçbir şey yapmaz.
// Hata izlemeyi durdurmaz; imleç ve toplamlar tek işlemde yazıldığından yarım sayım kalmaz.
func (s *Server) collectTraffic(now time.Time, minAge time.Duration) {
	w := &s.watch
	w.trafficMu.Lock()
	defer w.trafficMu.Unlock()
	if !w.trafficLast.IsZero() && now.Sub(w.trafficLast) < minAge {
		return
	}
	list, err := s.st.ListSites()
	if err != nil {
		return
	}
	known := map[string]bool{}
	var domains []string
	for _, x := range list {
		if d := strings.ToLower(x.Domain); d != "" && !strings.Contains(d, ",") {
			known[d] = true
			domains = append(domains, d)
		}
	}
	sort.Strings(domains)
	w.trafficLast = now
	if len(domains) == 0 {
		return
	}
	since := s.st.TrafficCursor()
	res, err := s.prov.Ext(sites.ExtOp{Op: "traffic.collect", Str: map[string]string{"since": since, "domains": strings.Join(domains, ",")}})
	if err != nil || len(res.Data) == 0 {
		return
	}
	var c sites.TrafficCollect
	if json.Unmarshal(res.Data, &c) != nil {
		return
	}
	if !c.Enabled {
		w.trafficState = 2
		return
	}
	w.trafficState = 1
	var rows []store.TrafficAdd
	for _, b := range c.Buckets {
		if !known[b.Domain] || b.Requests < 0 || b.Bytes < 0 {
			continue
		}
		if _, e := time.Parse("2006-01-02", b.Day); e != nil {
			continue
		}
		a := store.TrafficAdd{Domain: b.Domain, Day: b.Day, Requests: b.Requests, Bytes: b.Bytes, S2xx: b.S2xx, S3xx: b.S3xx, S4xx: b.S4xx, S5xx: b.S5xx}
		for _, p := range b.Paths {
			if p.Path != "" && p.Requests > 0 {
				a.Paths = append(a.Paths, store.TrafficPathRow{Path: p.Path, Requests: p.Requests, Bytes: p.Bytes})
			}
		}
		rows = append(rows, a)
	}
	var gapAt int64
	if c.Gap {
		gapAt = now.Unix()
	}
	cur, _ := strconv.ParseFloat(since, 64)
	if c.Last <= cur {
		c.Last = 0
	}
	if len(rows) == 0 && c.Last == 0 && gapAt == 0 {
		return
	}
	_ = s.st.AddTraffic(rows, c.Last, gapAt, now)
}

func trafficDays(r *http.Request) int {
	switch d, _ := strconv.Atoi(r.URL.Query().Get("days")); d {
	case 7, 30, 90:
		return d
	}
	return 7
}

// trafficMeta: yanıtların ortak alanları (günlük açık mı, son toplama, son olası kayıp zamanı).
func (s *Server) trafficMeta() map[string]any {
	s.watch.trafficMu.Lock()
	st, at := s.watch.trafficState, s.watch.trafficLast
	s.watch.trafficMu.Unlock()
	m := map[string]any{"enabled": st == 1, "known": st != 0, "note": trafficNote}
	if !at.IsZero() {
		m["collected_at"] = at.Unix()
	}
	if g := s.st.TrafficGapAt(); g > 0 && time.Since(time.Unix(g, 0)) < store.TrafficKeepDays*24*time.Hour {
		m["gap_at"] = g
	}
	return m
}

type trafficSum struct {
	Requests int   `json:"requests"`
	Bytes    int64 `json:"bytes"`
	S2xx     int   `json:"s2xx"`
	S3xx     int   `json:"s3xx"`
	S4xx     int   `json:"s4xx"`
	S5xx     int   `json:"s5xx"`
	Other    int   `json:"other"` // 1xx, bağlantı kopması ve durum kodu olmayanlar
}

func sumOf(d store.TrafficDay) trafficSum {
	o := d.Requests - d.S2xx - d.S3xx - d.S4xx - d.S5xx
	if o < 0 {
		o = 0
	}
	return trafficSum{d.Requests, d.Bytes, d.S2xx, d.S3xx, d.S4xx, d.S5xx, o}
}

type trafficSeriesRow struct {
	Day string `json:"day"`
	trafficSum
}

type trafficPathOut struct {
	Path     string  `json:"path"`
	Requests int     `json:"requests"`
	Bytes    int64   `json:"bytes"`
	Share    float64 `json:"share"` // toplam isteğe oranı (0-100)
}

func trafficWindow(now time.Time, days int) (from, to string) {
	n := now.UTC()
	return n.AddDate(0, 0, -(days - 1)).Format("2006-01-02"), n.Format("2006-01-02")
}

// trafficSite: GET /sites/{id}/traffic?days=7|30|90
func (s *Server) trafficSite(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "geçersiz id")
		return
	}
	site, err := s.st.SiteByID(id)
	if err != nil {
		writeErr(w, 404, "site bulunamadı")
		return
	}
	now := time.Now()
	s.collectTraffic(now, trafficReadMinAge)
	days := trafficDays(r)
	from, to := trafficWindow(now, days)
	dom := strings.ToLower(site.Domain)
	rows, err := s.st.TrafficDays(dom, from, to)
	if err != nil {
		writeErr(w, 500, "trafik okunamadı")
		return
	}
	var tot store.TrafficDay
	series := make([]trafficSeriesRow, 0, len(rows))
	for _, d := range rows {
		tot.Requests += d.Requests
		tot.Bytes += d.Bytes
		tot.S2xx += d.S2xx
		tot.S3xx += d.S3xx
		tot.S4xx += d.S4xx
		tot.S5xx += d.S5xx
		series = append(series, trafficSeriesRow{d.Day, sumOf(d)})
	}
	paths := []trafficPathOut{}
	if ps, e := s.st.TrafficTopPaths(dom, from, to, trafficTopPaths); e == nil {
		for _, p := range ps {
			o := trafficPathOut{Path: p.Path, Requests: p.Requests, Bytes: p.Bytes}
			if tot.Requests > 0 {
				o.Share = float64(p.Requests) * 100 / float64(tot.Requests)
			}
			paths = append(paths, o)
		}
	}
	out := s.trafficMeta()
	out["site_id"], out["domain"], out["status"], out["days"], out["from"], out["to"] = site.ID, site.Domain, site.Status, days, from, to
	out["totals"], out["series"], out["top_paths"] = sumOf(tot), series, paths
	out["top_paths_note"] = "Yollar sorgu dizgesi olmadan sayılır; her gün için en çok istenen ilk 100 yol saklanır, liste bu yüzden yaklaşıktır."
	writeJSON(w, 200, out)
}

type trafficRow struct {
	SiteID int64  `json:"site_id"`
	Domain string `json:"domain"`
	Status string `json:"status"`
	trafficSum
	// Karşılaştırma yalnız TAM günlerle yapılır (bugün yarım olduğundan hariç): cmp_requests bugün hariç son N tam günün,
	// prev_requests ondan önceki N tam günün istek sayısıdır. Önceki dönem saklama süresinin (90 gün) dışına taşıyorsa
	// (days=90) ikisi de null'dır: o aralıkta veri silinmiş olduğundan karşılaştırma anlamsız olurdu.
	CmpRequests  *int `json:"cmp_requests"`
	PrevRequests *int `json:"prev_requests"`
}

// trafficCompare karşılaştırma pencerelerini verir: [cf, ct] bugün hariç son days tam gün, [pf, pt] ondan önceki days tam gün.
// Önceki pencerenin ilk günü saklanan en eski günden (bugün-TrafficKeepDays) eskiyse ok=false.
func trafficCompare(now time.Time, days int) (cf, ct, pf, pt string, ok bool) {
	n := now.UTC()
	day := func(back int) string { return n.AddDate(0, 0, -back).Format("2006-01-02") }
	if 2*days > store.TrafficKeepDays {
		return "", "", "", "", false
	}
	return day(days), day(1), day(2 * days), day(days + 1), true
}

const trafficCompareNote = "Önceki döneme göre değişim yalnız tam günlerle hesaplanır: bugün hariç son N tam gün, ondan önceki N tam günle karşılaştırılır. 90 günlük görünümde önceki dönem 90 günlük saklama süresinin dışında kaldığından karşılaştırma yoktur (null)."

// trafficSites: GET /traffic/sites?days=7|30|90 — siteler en çok istek alandan başlayarak.
func (s *Server) trafficSites(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListSites()
	if err != nil {
		writeErr(w, 500, "siteler okunamadı")
		return
	}
	if own, scoped := s.scopedSiteIDs(userOf(r)); scoped {
		list = filterSites(list, idSet(own))
	} else if set, ok := r.Context().Value(tokenSitesKey{}).(map[int64]bool); ok {
		list = filterSites(list, set)
	}
	now := time.Now()
	s.collectTraffic(now, trafficReadMinAge)
	days := trafficDays(r)
	from, to := trafficWindow(now, days)
	cur, err := s.st.TrafficTotals(from, to)
	if err != nil {
		writeErr(w, 500, "trafik okunamadı")
		return
	}
	cf, ct, pf, pt, cmpOK := trafficCompare(now, days)
	var cmp, prev map[string]store.TrafficDay
	if cmpOK {
		var e1, e2 error
		cmp, e1 = s.st.TrafficTotals(cf, ct)
		prev, e2 = s.st.TrafficTotals(pf, pt)
		if e1 != nil || e2 != nil {
			writeErr(w, 500, "trafik okunamadı")
			return
		}
	}
	rows := []trafficRow{}
	for _, x := range list {
		d := strings.ToLower(x.Domain)
		row := trafficRow{SiteID: x.ID, Domain: x.Domain, Status: x.Status, trafficSum: sumOf(cur[d])}
		if cmpOK {
			c, p := cmp[d].Requests, prev[d].Requests
			row.CmpRequests, row.PrevRequests = &c, &p
		}
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Requests != rows[j].Requests {
			return rows[i].Requests > rows[j].Requests
		}
		return rows[i].Domain < rows[j].Domain
	})
	out := s.trafficMeta()
	out["sites"], out["days"], out["from"], out["to"] = rows, days, from, to
	out["compare_note"] = trafficCompareNote
	if cmpOK {
		out["compare"] = map[string]string{"from": cf, "to": ct, "prev_from": pf, "prev_to": pt}
	} else {
		out["compare"] = nil
	}
	writeJSON(w, 200, out)
}
