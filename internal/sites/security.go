package sites

import (
	"fmt"
	"strings"
	"time"
)

// SecurityOp: waf_status | waf (enable/disable the Caddy request filter) | scan_start / scan_status (malware scan of
// one site as a background job; the result is read with scan_status) | scan (the same scan run synchronously, in-process
// only) | quarantine | core_repair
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
	Clam         string           `json:"clamav"`        // skipped | clean | found | error (tarama tamamlanamadı)
	Truncated    bool             `json:"truncated"`
	Incomplete   bool             `json:"incomplete"` // bir tarama adımı hata/zaman aşımıyla bitti: "bulgu yok" sonucu güvenilmez
	Steps        []string         `json:"steps,omitempty"`
	Job          *ScanJob         `json:"job,omitempty"` // scan_start / scan_status: the scan job; the other fields are the result once it is done
}

// ScanJob is a malware scan running (or finished) in the background. State: running | done | failed | none (the agent
// knows no scan of this site: never started, older than a day, or the agent restarted). A scan that hit its time
// ceiling is "done" with Incomplete set, not "failed".
type ScanJob struct {
	Domain   string     `json:"domain"`
	State    string     `json:"state"`
	Step     string     `json:"step,omitempty"` // what is running now
	Error    string     `json:"error,omitempty"`
	Started  time.Time  `json:"started"`
	Finished *time.Time `json:"finished,omitempty"`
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
