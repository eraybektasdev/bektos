// Package scan turns a WordPress inspection plus the vulnerability index into a report.
package scan

import (
	"sort"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/vuln"
)

type Finding struct {
	Severity string `json:"severity"` // critical | high | medium | low | info
	Kind     string `json:"kind"`     // vulnerability | integrity | outdated | webshell
	Subject  string `json:"subject"`  // e.g. "plugin foo 2.1.0"
	Title    string `json:"title"`
	CVE      string `json:"cve,omitempty"`
	Fix      string `json:"fix,omitempty"` // plain-language advice
	Link     string `json:"link,omitempty"`
}

type Report struct {
	Domain     string     `json:"domain"`
	At         time.Time  `json:"at"`
	Score      int        `json:"score"` // 100 = nothing found
	Findings   []Finding  `json:"findings"`
	Core       string     `json:"core"`
	Plugins    int        `json:"plugins"`
	Themes     int        `json:"themes"`
	VulnDB     string     `json:"vuln_db"` // "ok" | "missing"
	VulnDBAt   *time.Time `json:"vuln_db_at,omitempty"`
	VulnDBSize int        `json:"vuln_db_records,omitempty"`
}

func severity(rating string, score float64) string {
	switch rating {
	case "critical", "high", "medium", "low":
		return rating
	}
	switch {
	case score >= 9:
		return "critical"
	case score >= 7:
		return "high"
	case score >= 4:
		return "medium"
	case score > 0:
		return "low"
	}
	return "medium" // unknown severity: do not downplay
}

var penalty = map[string]int{"critical": 30, "high": 18, "medium": 8, "low": 3, "info": 0}

func Build(domain string, info sites.WPInfo, idx *vuln.Index, now time.Time) Report {
	r := Report{Domain: domain, At: now, Core: info.Core, Plugins: len(info.Plugins), Themes: len(info.Themes), VulnDB: "missing"}
	if idx != nil {
		r.VulnDB, r.VulnDBSize = "ok", idx.Count
		at := idx.At
		r.VulnDBAt = &at
	}
	add := func(f Finding) { r.Findings = append(r.Findings, f) }

	type sw struct{ typ, slug, ver, status, update string }
	all := []sw{{"core", "wordpress", info.Core, "active", info.CoreUpdate}}
	for _, p := range info.Plugins {
		all = append(all, sw{"plugin", p.Slug, p.Version, p.Status, p.UpdateVersion})
	}
	for _, t := range info.Themes {
		all = append(all, sw{"theme", t.Slug, t.Version, t.Status, t.UpdateVersion})
	}
	for _, s := range all {
		name := s.typ + " " + s.slug + " " + s.ver
		if s.typ == "core" {
			name = "WordPress " + s.ver
		}
		for _, e := range idx.Match(s.typ, s.slug, s.ver) {
			fix := "Güncelleyin."
			if len(e.Patched) > 0 {
				fix = "Şu sürüme veya üstüne güncelleyin: " + e.Patched[len(e.Patched)-1]
			} else if s.update == "" {
				fix = "Düzeltilmiş sürüm yok: eklentiyi/temayı kaldırmayı veya bir alternatif bulmayı düşünün."
			}
			if s.status == "inactive" {
				fix += " (Etkin değil, ama yine de kaldırmanız önerilir.)"
			}
			add(Finding{Severity: severity(e.Rating, e.CVSS), Kind: "vulnerability", Subject: name, Title: e.Title, CVE: e.CVE, Fix: fix})
		}
		if s.update != "" {
			add(Finding{Severity: "low", Kind: "outdated", Subject: name, Title: "Yeni sürüm mevcut: " + s.update, Fix: "Güncelleyin."})
		}
	}
	for _, f := range info.CoreModified {
		add(Finding{Severity: "high", Kind: "integrity", Subject: "WordPress çekirdeği", Title: "Değiştirilmiş veya fazladan çekirdek dosyası: " + f,
			Fix: "Çekirdeği yeniden yükleyin; bu dosya size ait değilse site ele geçirilmiş olabilir."})
	}
	for _, f := range info.PluginModified {
		add(Finding{Severity: "medium", Kind: "integrity", Subject: "eklenti dosyası", Title: "Resmi sürümden farklı: " + f, Fix: "Eklentiyi yeniden yükleyin."})
	}
	for _, f := range info.UploadsPHP {
		add(Finding{Severity: "critical", Kind: "webshell", Subject: "yükleme klasörü", Title: "Yüklemeler içinde PHP dosyası: " + f,
			Fix: "Bu dosya büyük olasılıkla zararlıdır. Siteyi yedekleyip dosyayı inceleyin ve şifreleri değiştirin."})
	}
	if idx == nil {
		add(Finding{Severity: "info", Kind: "vulnerability", Subject: "zafiyet veritabanı", Title: "Zafiyet verisi yüklenmemiş, bilinen açıklar kontrol edilemedi",
			Fix: "Ayarlardan Wordfence API anahtarınızı girip veritabanını güncelleyin."})
	}

	order := map[string]int{"critical": 0, "high": 1, "medium": 2, "low": 3, "info": 4}
	sort.SliceStable(r.Findings, func(i, j int) bool { return order[r.Findings[i].Severity] < order[r.Findings[j].Severity] })
	r.Score = 100
	for _, f := range r.Findings {
		r.Score -= penalty[f.Severity]
	}
	if r.Score < 0 {
		r.Score = 0
	}
	if r.Findings == nil {
		r.Findings = []Finding{}
	}
	return r
}
