package bektoswp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const DefaultNVDBase = "https://services.nvd.nist.gov/rest/json/cves/2.0"

// CPE patterns: software that targets WordPress (plugins/themes), and WordPress core itself.
var nvdQueries = []string{
	"cpe:2.3:a:*:*:*:*:*:*:*:wordpress:*:*",
	"cpe:2.3:a:wordpress:wordpress:*:*:*:*:*:*:*:*",
}

type NVD struct {
	Base   string
	APIKey string        // optional; raises the rate limit
	Delay  time.Duration // pause between pages (NVD allows 5 requests / 30 s without a key)
	Client *http.Client
	Log    func(string)
}

type cpeMatch struct {
	Vulnerable            bool   `json:"vulnerable"`
	Criteria              string `json:"criteria"`
	VersionStartIncluding string `json:"versionStartIncluding"`
	VersionStartExcluding string `json:"versionStartExcluding"`
	VersionEndIncluding   string `json:"versionEndIncluding"`
	VersionEndExcluding   string `json:"versionEndExcluding"`
}

type metric struct {
	BaseSeverity string `json:"baseSeverity"`
	CvssData     struct {
		BaseScore    float64 `json:"baseScore"`
		BaseSeverity string  `json:"baseSeverity"`
	} `json:"cvssData"`
}

type nvdCVE struct {
	ID           string `json:"id"`
	Descriptions []struct {
		Lang  string `json:"lang"`
		Value string `json:"value"`
	} `json:"descriptions"`
	Metrics struct {
		V31 []metric `json:"cvssMetricV31"`
		V30 []metric `json:"cvssMetricV30"`
		V2  []metric `json:"cvssMetricV2"`
	} `json:"metrics"`
	Configurations []struct {
		Nodes []struct {
			CpeMatch []cpeMatch `json:"cpeMatch"`
		} `json:"nodes"`
	} `json:"configurations"`
}

type nvdPage struct {
	TotalResults    int `json:"totalResults"`
	Vulnerabilities []struct {
		Cve nvdCVE `json:"cve"`
	} `json:"vulnerabilities"`
}

func (n *NVD) logf(f string, a ...any) {
	if n.Log != nil {
		n.Log(fmt.Sprintf(f, a...))
	}
}

func (n *NVD) client() *http.Client {
	if n.Client != nil {
		return n.Client
	}
	return &http.Client{Timeout: 2 * time.Minute}
}

func (n *NVD) getPage(ctx context.Context, match string, start int) (nvdPage, error) {
	var page nvdPage
	u := fmt.Sprintf("%s?virtualMatchString=%s&resultsPerPage=2000&startIndex=%d", n.Base, url.QueryEscape(match), start)
	for attempt := 0; attempt < 6; attempt++ {
		req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
		req.Header.Set("User-Agent", "bektoswp")
		if n.APIKey != "" {
			req.Header.Set("apiKey", n.APIKey)
		}
		resp, err := n.client().Do(req)
		if err != nil {
			return page, err
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, 200<<20))
		resp.Body.Close()
		switch {
		case resp.StatusCode == 200 && rerr == nil:
			return page, json.Unmarshal(body, &page)
		case resp.StatusCode == 403 || resp.StatusCode == 429 || resp.StatusCode >= 500:
			// rate limited or temporarily unavailable: back off and retry
			wait := time.Duration(attempt+1) * 20 * time.Second
			if n.Delay == 0 {
				wait = 0
			}
			n.logf("NVD HTTP %d, %s sonra tekrar denenecek", resp.StatusCode, wait)
			select {
			case <-ctx.Done():
				return page, ctx.Err()
			case <-time.After(wait):
			}
		default:
			return page, fmt.Errorf("NVD HTTP %d", resp.StatusCode)
		}
	}
	return page, fmt.Errorf("NVD yanıt vermedi (hız sınırı?)")
}

// Fetch downloads every CVE matching the WordPress CPE patterns and converts it to records.
func (n *NVD) Fetch(ctx context.Context) (Feed, error) {
	feed := Feed{}
	for _, q := range nvdQueries {
		for start := 0; ; {
			page, err := n.getPage(ctx, q, start)
			if err != nil {
				return nil, err
			}
			for _, v := range page.Vulnerabilities {
				if rec, ok := convertCVE(v.Cve); ok {
					if old, exists := feed[rec.ID]; exists { // same CVE found by both queries
						rec.Software = append(old.Software, rec.Software...)
					}
					feed[rec.ID] = rec
				}
			}
			start += len(page.Vulnerabilities)
			n.logf("NVD: %d / %d", start, page.TotalResults)
			if len(page.Vulnerabilities) == 0 || start >= page.TotalResults {
				break
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(n.Delay):
			}
		}
	}
	return feed, nil
}

func bestMetric(c nvdCVE) (float64, string) {
	for _, ms := range [][]metric{c.Metrics.V31, c.Metrics.V30, c.Metrics.V2} {
		if len(ms) > 0 {
			sev := ms[0].CvssData.BaseSeverity
			if sev == "" {
				sev = ms[0].BaseSeverity
			}
			return ms[0].CvssData.BaseScore, strings.ToLower(sev)
		}
	}
	return 0, ""
}

func title(c nvdCVE) string {
	for _, d := range c.Descriptions {
		if d.Lang == "en" {
			t := strings.TrimSpace(strings.ReplaceAll(d.Value, "\n", " "))
			if len(t) > 220 {
				t = t[:220] + "…"
			}
			return t
		}
	}
	return c.ID
}

// cpeParts splits a CPE 2.3 string: vendor, product, version, target software.
func cpeParts(criteria string) (vendor, product, version, targetSW string, ok bool) {
	p := strings.Split(criteria, ":")
	if len(p) < 13 || p[0] != "cpe" || p[2] != "a" {
		return
	}
	return strings.ToLower(p[3]), strings.ToLower(p[4]), p[5], strings.ToLower(p[10]), true
}

// slugsFor maps an NVD product name to WordPress slugs. NVD names often carry a
// "_plugin"/"_theme" suffix that the wordpress.org slug lacks, so both are emitted.
func slugsFor(product string) (typ string, slugs []string) {
	s := normSlug(product)
	switch {
	case strings.HasSuffix(s, "-theme"):
		return "theme", []string{s, strings.TrimSuffix(s, "-theme")}
	case strings.HasSuffix(s, "-plugin"):
		return "plugin", []string{s, strings.TrimSuffix(s, "-plugin")}
	}
	return "any", []string{s}
}

func convertCVE(c nvdCVE) (Record, bool) {
	type key struct{ typ, slug string }
	sw := map[key]*Software{}
	var order []key
	add := func(k key, r Range) {
		s := sw[k]
		if s == nil {
			s = &Software{Type: k.typ, Slug: k.slug, Affected: map[string]Range{}}
			sw[k] = s
			order = append(order, k)
		}
		s.Affected[rangeKey(r)] = r
	}
	for _, conf := range c.Configurations {
		for _, node := range conf.Nodes {
			for _, m := range node.CpeMatch {
				if !m.Vulnerable {
					continue
				}
				vendor, product, version, target, ok := cpeParts(m.Criteria)
				if !ok {
					continue
				}
				var rg Range
				switch {
				case m.VersionStartIncluding != "" || m.VersionStartExcluding != "" || m.VersionEndIncluding != "" || m.VersionEndExcluding != "":
					rg = Range{From: m.VersionStartIncluding, FromInc: m.VersionStartIncluding != "", To: m.VersionEndIncluding, ToInc: m.VersionEndIncluding != ""}
					if m.VersionStartExcluding != "" {
						rg.From, rg.FromInc = m.VersionStartExcluding, false
					}
					if m.VersionEndExcluding != "" {
						rg.To, rg.ToInc = m.VersionEndExcluding, false
					}
				case version == "*":
					rg = Range{From: "*", FromInc: true, To: "*", ToInc: true} // all versions
				case version == "-":
					continue // "not applicable"
				default:
					rg = Range{From: version, FromInc: true, To: version, ToInc: true}
				}
				if vendor == "wordpress" && product == "wordpress" {
					// NVD often records ancient core CVEs as "all versions" (no upper bound).
					// For core that would flag every current release, so only bounded ranges count.
					if rg.To == "" || rg.To == "*" {
						continue
					}
					add(key{"core", "wordpress"}, rg)
					continue
				}
				if target != "wordpress" {
					continue
				}
				typ, slugs := slugsFor(product)
				for _, s := range slugs {
					add(key{typ, s}, rg)
				}
			}
		}
	}
	if len(order) == 0 {
		return Record{}, false
	}
	score, rating := bestMetric(c)
	rec := Record{ID: c.ID, CVE: c.ID, Title: title(c), Source: "nvd"}
	if score > 0 || rating != "" {
		rec.CVSS = &CVSS{Score: score, Rating: rating}
	}
	for _, k := range order {
		rec.Software = append(rec.Software, *sw[k])
	}
	return rec, true
}
