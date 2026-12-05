package sites

import (
	"fmt"
	"strings"
)

// SecurityOp: waf_status | waf (enable/disable the Caddy request filter) | scan (malware scan of one site) | quarantine
type SecurityOp struct {
	Op      string `json:"op"`
	Enabled bool   `json:"enabled,omitempty"`
	Path    string `json:"path,omitempty"` // quarantine: relative to the site's web root
}

type MalwareFinding struct {
	File     string `json:"file"` // relative to the web root
	Line     int    `json:"line,omitempty"`
	Rule     string `json:"rule"`
	Severity string `json:"severity"` // critical | high | medium
	Snippet  string `json:"snippet,omitempty"`
}

type SecurityResult struct {
	WAF          bool             `json:"waf"`
	Findings     []MalwareFinding `json:"findings"`
	CoreChecked  bool             `json:"core_checked"`  // WordPress core checksums were compared
	CoreModified []string         `json:"core_modified"` // core files that differ from the official release, or extras
	Clam         string           `json:"clamav"`        // skipped | clean | found
	Truncated    bool             `json:"truncated"`
	Steps        []string         `json:"steps,omitempty"`
}

const MaxFindings = 200

// CleanRelPath validates a path that must stay inside the web root.
func CleanRelPath(p string) (string, error) {
	if p == "" || len(p) > 500 || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\x00\r\n") {
		return "", fmt.Errorf("geçersiz dosya yolu")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "" {
			return "", fmt.Errorf("geçersiz dosya yolu")
		}
	}
	return p, nil
}
