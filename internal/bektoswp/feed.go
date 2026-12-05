// Package bektoswp builds bektOS's own WordPress vulnerability feed.
//
// Sources (all free, no API key):
//   - NVD (US National Vulnerability Database): CVEs whose CPE targets WordPress
//   - community advisories: hand-written JSON files in advisories/ (pull requests welcome)
//
// The output uses the same JSON shape the panel's vuln package parses.
package bektoswp

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/bektos/bektos/internal/vuln"
)

type Range struct {
	From    string `json:"from_version"`
	FromInc bool   `json:"from_inclusive"`
	To      string `json:"to_version"`
	ToInc   bool   `json:"to_inclusive"`
}

type CVSS struct {
	Score  float64 `json:"score"`
	Rating string  `json:"rating"`
}

type Software struct {
	Type        string           `json:"type"` // plugin | theme | core | any (plugin or theme)
	Slug        string           `json:"slug"`
	Affected    map[string]Range `json:"affected_versions"`
	Patched     []string         `json:"patched_versions,omitempty"`
	Remediation string           `json:"remediation,omitempty"`
}

type Record struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	CVE      string     `json:"cve,omitempty"`
	CVSS     *CVSS      `json:"cvss,omitempty"`
	Source   string     `json:"source"` // nvd | community
	Software []Software `json:"software"`
}

// Feed maps record id to record.
type Feed map[string]Record

func rangeKey(r Range) string {
	from, to := r.From, r.To
	if from == "" {
		from = "*"
	}
	if to == "" {
		to = "*"
	}
	lb, rb := "[", "]"
	if !r.FromInc {
		lb = "("
	}
	if !r.ToInc {
		rb = ")"
	}
	return lb + from + ", " + to + rb
}

func normSlug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "\\", "")
	return strings.ReplaceAll(s, "_", "-")
}

// Write validates the feed by parsing it with the panel's own parser and then
// atomically replaces path.
func (f Feed) Write(path string) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if _, err := vuln.ParseFeed(strings.NewReader(string(b))); err != nil {
		return fmt.Errorf("üretilen besleme geçersiz: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (f Feed) Stats() (total int, bySource map[string]int) {
	bySource = map[string]int{}
	for _, r := range f {
		bySource[r.Source]++
	}
	return len(f), bySource
}

func (f Feed) sortedIDs() []string {
	ids := make([]string, 0, len(f))
	for id := range f {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
