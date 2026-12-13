package sites

import "strings"

// TrafficDay is one day of requests for a site name.
type TrafficDay struct {
	Day      string `json:"day"` // YYYY-MM-DD (UTC)
	Requests int    `json:"requests"`
	Bytes    int64  `json:"bytes"`
	Errors   int    `json:"errors"` // 5xx responses
}

type SiteTraffic struct {
	Domain   string       `json:"domain"`
	Requests int          `json:"requests"`
	Bytes    int64        `json:"bytes"`
	Errors   int          `json:"errors"`
	Days     []TrafficDay `json:"days"`
}

type TrafficResult struct {
	Enabled bool          `json:"enabled"` // the access log is switched on
	Sites   []SiteTraffic `json:"sites"`
	Note    string        `json:"note,omitempty"`
}

type ServiceState struct {
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

// ---- Site başına trafik istatistikleri (bkz. docs/trafik.md) ----
// Ajan Caddy erişim günlüğünü okur ve yalnız toplamları döndürür; IP adresi, User-Agent ve sorgu dizgesi hiçbir yerde saklanmaz.

// TrafficPath is one path's share of a site's day (query string already dropped).
type TrafficPath struct {
	Path     string `json:"path"`
	Requests int    `json:"requests"`
	Bytes    int64  `json:"bytes"`
}

// TrafficBucket is one site's requests for one UTC day counted from new log lines.
type TrafficBucket struct {
	Domain   string        `json:"domain"` // sitenin ana alan adı (www ve alt alan adları buna katılır)
	Day      string        `json:"day"`    // YYYY-MM-DD (UTC)
	Requests int           `json:"requests"`
	Bytes    int64         `json:"bytes"` // yanıt gövdesi (Caddy "size")
	S2xx     int           `json:"s2xx"`
	S3xx     int           `json:"s3xx"`
	S4xx     int           `json:"s4xx"`
	S5xx     int           `json:"s5xx"`
	Paths    []TrafficPath `json:"paths,omitempty"`
}

// TrafficCollect is the agent's answer to "traffic.collect": only lines newer than the caller's cursor are counted.
type TrafficCollect struct {
	Enabled bool            `json:"enabled"` // erişim günlüğü açık
	Buckets []TrafficBucket `json:"buckets"`
	Last    float64         `json:"last"`  // sayılan en yeni satırın zamanı (sonraki imleç)
	Lines   int             `json:"lines"` // sayılan satır (bilinmeyen alan adları dahil)
	Gap     bool            `json:"gap"`   // imleçten sonraki bazı satırlar günlük dönmesiyle kaybolmuş olabilir
	Note    string          `json:"note,omitempty"`
}

// TrafficOwner maps a Host header to the site it belongs to: the site's own name, www. and any subdomain of it
// (the longest matching site wins, so a subdomain that is a site of its own keeps its traffic). "" = no site.
func TrafficOwner(host string, domains []string) string {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if i := strings.LastIndex(host, ":"); i > 0 && !strings.Contains(host[i:], "]") {
		host = host[:i]
	}
	best := ""
	for _, d := range domains {
		if d == "" || len(d) <= len(best) {
			continue
		}
		if host == d || strings.HasSuffix(host, "."+d) {
			best = d
		}
	}
	return best
}
