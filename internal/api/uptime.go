package api

import (
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/bektos/bektos/internal/store"
)

// Erişilebilirlik geçmişi (bkz. docs/uptime.md): izleyicinin her yoklaması kaydedilir; yüzde, yanıt süresi ve kesintiler buradan okunur.

// recordUptime tur sonucunu yazar; eski satırları saatte bir siler. Yazma hatası izlemeyi durdurmaz.
func (s *Server) recordUptime(now time.Time, build func() ([]string, []store.UptimeCheck)) {
	ds, cs := build()
	if len(ds) > 0 {
		_ = s.st.AddUptimeChecks(ds, now, cs)
	}
	s.watch.mu.Lock()
	due := now.Sub(s.watch.pruneLast) >= time.Hour
	if due {
		s.watch.pruneLast = now
	}
	s.watch.mu.Unlock()
	if due {
		_ = s.st.PruneUptime(now)
	}
}

func uptimeDays(r *http.Request) int {
	switch d, _ := strconv.Atoi(r.URL.Query().Get("days")); d {
	case 1, 7, 30:
		return d
	}
	return 1
}

// uptimeSite: GET /sites/{id}/uptime?days=1|7|30
func (s *Server) uptimeSite(w http.ResponseWriter, r *http.Request) {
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
	days := uptimeDays(r)
	now := time.Now()
	st, err := s.st.UptimeFor(site.Domain, now.Add(-time.Duration(days)*24*time.Hour), now, siteDownAfter)
	if err != nil {
		writeErr(w, 500, "geçmiş okunamadı")
		return
	}
	writeJSON(w, 200, map[string]any{"site_id": site.ID, "domain": site.Domain, "status": site.Status, "days": days, "stats": st,
		"note": "Ölçüm bu sunucudaki Caddy'ye dakikada bir yapılan yoklamadır; dış ağdan erişilebilirlik ölçülmez."})
}

type uptimeRow struct {
	SiteID int64   `json:"site_id"`
	Domain string  `json:"domain"`
	Status string  `json:"status"`
	Up     bool    `json:"up"`
	Pct24  float64 `json:"pct_24h"`
	Pct7   float64 `json:"pct_7d"`
	Pct30  float64 `json:"pct_30d"`
	AvgMS  int     `json:"avg_ms"`
	Checks int     `json:"checks_24h"`
	Down   int     `json:"incidents_7d"`
}

// uptimeAll: GET /uptime — siteler en kötüden iyiye (kesinti sürenler önce).
func (s *Server) uptimeAll(w http.ResponseWriter, r *http.Request) {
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
	rows := []uptimeRow{}
	for _, site := range list {
		row := uptimeRow{SiteID: site.ID, Domain: site.Domain, Status: site.Status, Up: true}
		d30, e := s.st.UptimeFor(site.Domain, now.Add(-30*24*time.Hour), now, siteDownAfter)
		if e != nil {
			writeErr(w, 500, "geçmiş okunamadı")
			return
		}
		d7, _ := s.st.UptimeFor(site.Domain, now.Add(-7*24*time.Hour), now, siteDownAfter)
		d1, _ := s.st.UptimeFor(site.Domain, now.Add(-24*time.Hour), now, siteDownAfter)
		row.Up, row.Pct24, row.Pct7, row.Pct30 = d30.Up, d1.Pct, d7.Pct, d30.Pct
		row.AvgMS, row.Checks, row.Down = d1.AvgMS, d1.Checks, len(d7.Incidents)
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Up != rows[j].Up {
			return !rows[i].Up
		}
		return rows[i].Pct24 < rows[j].Pct24
	})
	writeJSON(w, 200, map[string]any{"sites": rows, "note": "Ölçüm bu sunucudan yapılır; yalnız etkin siteler yoklanır."})
}
