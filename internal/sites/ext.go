package sites

import "encoding/json"

// ExtOp is a small, typed-by-name request for features that do not need their own agent call:
// limits.get | limits.set | traffic | services | ... Op names are fixed in the agent; arguments are validated there.
type ExtOp struct {
	Op     string            `json:"op"`
	Domain string            `json:"domain,omitempty"`
	Num    map[string]int    `json:"num,omitempty"`
	Str    map[string]string `json:"str,omitempty"`
}

// ExtResult carries the operation's JSON payload.
type ExtResult struct {
	Data  json.RawMessage `json:"data,omitempty"`
	Steps []string        `json:"steps,omitempty"`
}

// SiteLimits are the per-site resource caps. Fields that do not apply to a site's kind stay 0.
type SiteLimits struct {
	Kind          string `json:"kind"`                     // wordpress | app
	MaxChildren   int    `json:"max_children,omitempty"`   // PHP workers running at once (wordpress)
	DBConnections int    `json:"db_connections,omitempty"` // simultaneous MariaDB connections (wordpress)
	MemoryMB      int    `json:"memory_mb,omitempty"`      // hard memory cap (apps; cgroup)
	CPUPercent    int    `json:"cpu_percent,omitempty"`    // 100 = one core (apps; cgroup)
	IOWeight      int    `json:"io_weight,omitempty"`      // 1-10000, default 100 (apps; cgroup)
}

// ValidateLimits checks ranges; zero means "leave unchanged / not applicable".
func ValidateLimits(l SiteLimits) error {
	bad := func(v, lo, hi int) bool { return v != 0 && (v < lo || v > hi) }
	switch {
	case bad(l.MaxChildren, 1, 64):
		return errStr("PHP işçi sayısı 1-64 olmalı")
	case bad(l.DBConnections, 1, 200):
		return errStr("veritabanı bağlantısı 1-200 olmalı")
	case bad(l.MemoryMB, 128, 65536):
		return errStr("bellek 128-65536 MB olmalı")
	case bad(l.CPUPercent, 10, 800):
		return errStr("işlemci yüzdesi 10-800 olmalı")
	case bad(l.IOWeight, 1, 10000):
		return errStr("G/Ç ağırlığı 1-10000 olmalı")
	}
	return nil
}

type errStr string

func (e errStr) Error() string { return string(e) }
