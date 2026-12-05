package vuln

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// DefaultFeedURL is Wordfence Intelligence's production feed. It needs a free API key
// that each panel owner creates on wordfence.com (keys must not be shared).
// The URL is configurable because the feed version may change.
const DefaultFeedURL = "https://www.wordfence.com/api/intelligence/v3/vulnerabilities/production"

type Range struct {
	From    string `json:"from_version"`
	FromInc bool   `json:"from_inclusive"`
	To      string `json:"to_version"`
	ToInc   bool   `json:"to_inclusive"`
}

type Entry struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	CVE         string   `json:"cve,omitempty"`
	CVSS        float64  `json:"cvss"`
	Rating      string   `json:"rating,omitempty"`
	Type        string   `json:"type"` // plugin | theme | core
	Slug        string   `json:"slug"`
	Affected    []Range  `json:"-"`
	Patched     []string `json:"patched_versions,omitempty"`
	Remediation string   `json:"remediation,omitempty"`
}

type rawRecord struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	CVE   string `json:"cve"`
	CVSS  *struct {
		Score  float64 `json:"score"`
		Rating string  `json:"rating"`
	} `json:"cvss"`
	Software []struct {
		Type     string           `json:"type"`
		Slug     string           `json:"slug"`
		Affected map[string]Range `json:"affected_versions"`
		Patched  []string         `json:"patched_versions"`
		Remedy   string           `json:"remediation"`
	} `json:"software"`
}

// Index maps "type:slug" to the entries that mention it.
type Index struct {
	byKey map[string][]Entry
	Count int
	At    time.Time
}

// ParseFeed streams the feed (a JSON object keyed by record id) so that very large
// files are never held in memory as raw records.
func ParseFeed(r io.Reader) (*Index, error) {
	dec := json.NewDecoder(r)
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, fmt.Errorf("besleme biçimi tanınmadı (JSON nesnesi bekleniyordu)")
	}
	idx := &Index{byKey: map[string][]Entry{}, At: time.Now()}
	for dec.More() {
		if _, err := dec.Token(); err != nil { // record key
			return nil, err
		}
		var rec rawRecord
		if err := dec.Decode(&rec); err != nil {
			return nil, err
		}
		for _, sw := range rec.Software {
			e := Entry{ID: rec.ID, Title: rec.Title, CVE: rec.CVE, Type: strings.ToLower(sw.Type),
				Slug: strings.ToLower(sw.Slug), Patched: sw.Patched, Remediation: sw.Remedy}
			if rec.CVSS != nil {
				e.CVSS, e.Rating = rec.CVSS.Score, strings.ToLower(rec.CVSS.Rating)
			}
			for _, rg := range sw.Affected {
				e.Affected = append(e.Affected, rg)
			}
			k := e.Type + ":" + e.Slug
			idx.byKey[k] = append(idx.byKey[k], e)
		}
		idx.Count++
	}
	if idx.Count == 0 {
		return nil, fmt.Errorf("besleme boş")
	}
	return idx, nil
}

func inRange(v string, r Range) bool {
	if r.From != "" && r.From != "*" {
		c := Compare(v, r.From)
		if c < 0 || (c == 0 && !r.FromInc) {
			return false
		}
	}
	if r.To != "" && r.To != "*" {
		c := Compare(v, r.To)
		if c > 0 || (c == 0 && !r.ToInc) {
			return false
		}
	}
	return true
}

// Match returns the entries that affect the given software at the given version.
func (x *Index) Match(typ, slug, version string) []Entry {
	if x == nil || version == "" {
		return nil
	}
	var out []Entry
	typ, slug = strings.ToLower(typ), strings.ToLower(slug)
	cands := x.byKey[typ+":"+slug]
	if typ == "plugin" || typ == "theme" { // "any" = the source could not tell plugin from theme
		cands = append(append([]Entry{}, cands...), x.byKey["any:"+slug]...)
	}
	for _, e := range cands {
		for _, r := range e.Affected {
			if inRange(version, r) {
				out = append(out, e)
				break
			}
		}
	}
	return out
}

// Download fetches the feed with the given key, validates it by parsing, and only then
// atomically replaces the cache file.
func Download(url, key, cachePath string) (*Index, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(url, "https://") {
		return nil, fmt.Errorf("besleme adresi https olmalı")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "bektOS-panel")
	resp, err := (&http.Client{Timeout: 10 * time.Minute}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("besleme indirilemedi: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return nil, fmt.Errorf("API anahtarı reddedildi (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("besleme sunucusu HTTP %d döndü", resp.StatusCode)
	}
	tmp := cachePath + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	_, cerr := io.Copy(f, io.LimitReader(resp.Body, 500<<20))
	f.Close()
	if cerr != nil {
		os.Remove(tmp)
		return nil, cerr
	}
	idx, err := LoadFile(tmp)
	if err != nil {
		os.Remove(tmp)
		return nil, err
	}
	return idx, os.Rename(tmp, cachePath)
}

func LoadFile(path string) (*Index, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, _ := f.Stat()
	idx, err := ParseFeed(f)
	if idx != nil && st != nil {
		idx.At = st.ModTime()
	}
	return idx, err
}

// Holder keeps the current index for concurrent use.
type Holder struct {
	mu  sync.RWMutex
	idx *Index
}

func (h *Holder) Get() *Index  { h.mu.RLock(); defer h.mu.RUnlock(); return h.idx }
func (h *Holder) Set(i *Index) { h.mu.Lock(); h.idx = i; h.mu.Unlock() }
