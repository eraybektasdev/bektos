package bektoswp

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"
)

//go:embed advisories/*.json
var embeddedAdvisories embed.FS

// Advisory is the simple, human-writable format for community-reported issues.
//
//	{"id":"BWP-2026-0001","title":"...","type":"plugin","slug":"foo",
//	 "affected":">=1.0.0 <2.5.1","patched":["2.5.1"],"severity":"high","cvss":8.8,"cve":"CVE-...","references":["https://..."]}
type Advisory struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Type        string   `json:"type"`
	Slug        string   `json:"slug"`
	Affected    string   `json:"affected"`
	Patched     []string `json:"patched"`
	Severity    string   `json:"severity"`
	CVSS        float64  `json:"cvss"`
	CVE         string   `json:"cve"`
	Remediation string   `json:"remediation"`
	References  []string `json:"references"`
}

var (
	idRe   = regexp.MustCompile(`^BWP-[A-Z0-9]+-[0-9]{1,6}(-[0-9]{1,4})?$`)
	slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)
	verRe  = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]{0,39}$`)
)

// ParseConstraints turns ">=1.0.0 <2.5.1" (or "=1.2", or "*") into a Range.
func ParseConstraints(expr string) (Range, error) {
	expr = strings.TrimSpace(expr)
	if expr == "*" {
		return Range{From: "*", To: "*"}, nil
	}
	var r Range
	toks := strings.FieldsFunc(expr, func(c rune) bool { return c == ' ' || c == ',' })
	if len(toks) == 0 || len(toks) > 2 {
		return r, fmt.Errorf("sürüm aralığı en fazla iki koşul içerebilir: %q", expr)
	}
	for _, t := range toks {
		op := ""
		for _, o := range []string{"<=", ">=", "<", ">", "="} {
			if strings.HasPrefix(t, o) {
				op = o
				break
			}
		}
		v := strings.TrimPrefix(t, op)
		if op == "" || !verRe.MatchString(v) {
			return r, fmt.Errorf("geçersiz koşul %q", t)
		}
		switch op {
		case ">":
			r.From, r.FromInc = v, false
		case ">=":
			r.From, r.FromInc = v, true
		case "<":
			r.To, r.ToInc = v, false
		case "<=":
			r.To, r.ToInc = v, true
		case "=":
			r.From, r.FromInc, r.To, r.ToInc = v, true, v, true
		}
	}
	return r, nil
}

func (a Advisory) Validate() error {
	switch {
	case !idRe.MatchString(a.ID):
		return fmt.Errorf("id geçersiz (BWP-2026-0001 biçiminde olmalı): %q", a.ID)
	case strings.TrimSpace(a.Title) == "" || len(a.Title) > 300:
		return fmt.Errorf("başlık gerekli (en fazla 300 karakter)")
	case a.Type != "plugin" && a.Type != "theme" && a.Type != "core":
		return fmt.Errorf("type plugin, theme veya core olmalı")
	case a.Type != "core" && !slugRe.MatchString(a.Slug):
		return fmt.Errorf("slug geçersiz: %q", a.Slug)
	case a.Severity != "" && a.Severity != "critical" && a.Severity != "high" && a.Severity != "medium" && a.Severity != "low":
		return fmt.Errorf("severity critical/high/medium/low olmalı")
	}
	if _, err := ParseConstraints(a.Affected); err != nil {
		return err
	}
	return nil
}

func (a Advisory) record() Record {
	rg, _ := ParseConstraints(a.Affected)
	slug := a.Slug
	if a.Type == "core" {
		slug = "wordpress"
	}
	rec := Record{ID: a.ID, Title: a.Title, CVE: a.CVE, Source: "community",
		Software: []Software{{Type: a.Type, Slug: slug, Affected: map[string]Range{rangeKey(rg): rg}, Patched: a.Patched, Remediation: a.Remediation}}}
	if a.Severity != "" || a.CVSS > 0 {
		rec.CVSS = &CVSS{Score: a.CVSS, Rating: a.Severity}
	}
	return rec
}

// LoadAdvisories reads and validates every *.json file in dir of fsys.
func LoadAdvisories(fsys fs.FS, dir string) ([]Advisory, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	var out []Advisory
	seen := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := fs.ReadFile(fsys, path.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var a Advisory
		if err := json.Unmarshal(b, &a); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if err := a.Validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if seen[a.ID] {
			return nil, fmt.Errorf("%s: yinelenen id %s", e.Name(), a.ID)
		}
		seen[a.ID] = true
		out = append(out, a)
	}
	return out, nil
}
