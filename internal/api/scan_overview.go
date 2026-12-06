package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/bektos/bektos/internal/scan"
	"github.com/bektos/bektos/internal/store"
)

// scanSummary: bir WordPress sitesinin son zafiyet taramasının özeti (ayrıntı için GET /sites/{id}/scan).
type scanSummary struct {
	SiteID   int64          `json:"site_id"`
	Domain   string         `json:"domain"`
	Status   string         `json:"status"`
	Scanned  bool           `json:"scanned"`
	At       *time.Time     `json:"at,omitempty"`
	Score    int            `json:"score"`
	Findings int            `json:"findings"`
	Counts   map[string]int `json:"counts"` // critical | high | medium | low | info
	Core     string         `json:"core,omitempty"`
	Plugins  int            `json:"plugins"`
	Themes   int            `json:"themes"`
	VulnDB   string         `json:"vuln_db,omitempty"`
	Error    string         `json:"error,omitempty"` // kayıtlı rapor okunamadıysa
}

func emptyCounts() map[string]int {
	return map[string]int{"critical": 0, "high": 0, "medium": 0, "low": 0, "info": 0}
}

// summarizeScan: kayıtlı rapor JSON'unu özetler; bozuk kayıt "okunamadı" olarak işaretlenir, tarama yapılmamış sayılmaz.
func summarizeScan(site store.Site, row store.ScanRow) scanSummary {
	at := row.At
	out := scanSummary{SiteID: site.ID, Domain: site.Domain, Status: site.Status, Scanned: true, At: &at, Counts: emptyCounts()}
	var rep scan.Report
	if err := json.Unmarshal([]byte(row.Report), &rep); err != nil {
		out.Error = "kayıtlı rapor okunamadı"
		return out
	}
	if !rep.At.IsZero() {
		at = rep.At
		out.At = &at
	}
	out.Score, out.Core, out.Plugins, out.Themes, out.VulnDB = rep.Score, rep.Core, rep.Plugins, rep.Themes, rep.VulnDB
	out.Findings = len(rep.Findings)
	for _, f := range rep.Findings {
		if _, ok := out.Counts[f.Severity]; ok {
			out.Counts[f.Severity]++
		}
	}
	return out
}

// scanOverview: tüm WordPress sitelerinin son tarama özeti (taranmamışlar scanned=false). Salt okunur.
// Müşteri rolü ve siteye kısıtlı token genel listeyi göremez (yol denetimi reddeder); burada ikinci kat olarak süzülür.
func (s *Server) scanOverview(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListSites()
	if err != nil {
		writeErr(w, 500, "liste alınamadı")
		return
	}
	if u := userOf(r); u.Role == "client" {
		own, _ := s.st.UserSites(u.ID)
		set := map[int64]bool{}
		for _, id := range own {
			set[id] = true
		}
		list = filterSites(list, set)
	} else if set, ok := r.Context().Value(tokenSitesKey{}).(map[int64]bool); ok {
		list = filterSites(list, set)
	}
	rows, err := s.st.ListScans()
	if err != nil {
		writeErr(w, 500, "raporlar okunamadı")
		return
	}
	byID := map[int64]store.ScanRow{}
	for _, x := range rows {
		byID[x.SiteID] = x
	}
	out := []scanSummary{}
	tot := map[string]int{"sites": 0, "scanned": 0, "never": 0, "findings": 0, "critical": 0, "high": 0, "medium": 0, "low": 0}
	for i := len(list) - 1; i >= 0; i-- { // ListSites yeniden eskiye döner; burada eskiden yeniye
		site := list[i]
		if site.Kind != "wordpress" {
			continue
		}
		tot["sites"]++
		row, ok := byID[site.ID]
		if !ok {
			tot["never"]++
			out = append(out, scanSummary{SiteID: site.ID, Domain: site.Domain, Status: site.Status, Counts: emptyCounts()})
			continue
		}
		sm := summarizeScan(site, row)
		tot["scanned"]++
		tot["findings"] += sm.Findings
		for _, k := range []string{"critical", "high", "medium", "low"} {
			tot[k] += sm.Counts[k]
		}
		out = append(out, sm)
	}
	writeJSON(w, 200, map[string]any{"sites": out, "totals": tot})
}
