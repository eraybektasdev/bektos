package sites

import (
	"fmt"
	"regexp"
	"strconv"
)

// PHPSettings are the per-site PHP limits the panel manages. An empty/zero value means "no override" (PHP default).
type PHPSettings struct {
	MemoryLimit  string `json:"memory_limit"`        // e.g. 256M
	UploadMax    string `json:"upload_max_filesize"` // e.g. 64M
	PostMax      string `json:"post_max_size"`       // e.g. 64M, at least upload_max_filesize
	MaxExecution int    `json:"max_execution_time"`  // seconds
	MaxInputVars int    `json:"max_input_vars"`
}

// PHPDefaults are what PHP uses when a value is not overridden.
var PHPDefaults = PHPSettings{MemoryLimit: "128M", UploadMax: "2M", PostMax: "8M", MaxExecution: 30, MaxInputVars: 1000}

// PHPOp: info | set. set applies Settings and, when Version is given and differs, switches the site's PHP version.
type PHPOp struct {
	Op       string       `json:"op"`
	Version  string       `json:"version,omitempty"`
	Settings *PHPSettings `json:"settings,omitempty"`
}

type PHPResult struct {
	Version   string      `json:"version"`
	Installed []string    `json:"installed"`
	Settings  PHPSettings `json:"settings"` // overrides set for this site (empty = default)
	Defaults  PHPSettings `json:"defaults"`
	Steps     []string    `json:"steps,omitempty"`
}

var sizeRe = regexp.MustCompile(`^[1-9][0-9]{0,3}M$`)

func mb(s string) int { n, _ := strconv.Atoi(s[:len(s)-1]); return n }

// ValidatePHPSettings checks every value; nothing unvalidated ever reaches the pool file.
func ValidatePHPSettings(s PHPSettings) error {
	if s.MemoryLimit != "" && (!sizeRe.MatchString(s.MemoryLimit) || mb(s.MemoryLimit) < 32 || mb(s.MemoryLimit) > 4096) {
		return fmt.Errorf("bellek sınırı 32M ile 4096M arasında olmalı (ör. 256M)")
	}
	for _, v := range []struct{ n, s string }{{"yükleme sınırı", s.UploadMax}, {"POST sınırı", s.PostMax}} {
		if v.s != "" && (!sizeRe.MatchString(v.s) || mb(v.s) > 4096) {
			return fmt.Errorf("%s 1M ile 4096M arasında olmalı (ör. 64M)", v.n)
		}
	}
	if s.UploadMax != "" && s.PostMax != "" && mb(s.PostMax) < mb(s.UploadMax) {
		return fmt.Errorf("POST sınırı yükleme sınırından küçük olamaz")
	}
	if s.MaxExecution != 0 && (s.MaxExecution < 5 || s.MaxExecution > 600) {
		return fmt.Errorf("çalışma süresi 5 ile 600 saniye arasında olmalı")
	}
	if s.MaxInputVars != 0 && (s.MaxInputVars < 500 || s.MaxInputVars > 20000) {
		return fmt.Errorf("max_input_vars 500 ile 20000 arasında olmalı")
	}
	return nil
}
