package sites

import "regexp"

// ProtectOp: list | add | remove. Hash is a bcrypt hash made by the panel; the agent never sees a password.
type ProtectOp struct {
	Op   string `json:"op"`
	Path string `json:"path,omitempty"`
	User string `json:"user,omitempty"`
	Hash string `json:"hash,omitempty"`
}

type ProtectRule struct {
	Path string `json:"path"`
	User string `json:"user"`
}

type ProtectResult struct {
	Rules []ProtectRule `json:"rules"`
	Steps []string      `json:"steps,omitempty"`
}

var (
	protectPathRe = regexp.MustCompile(`^/[A-Za-z0-9._~/-]{0,100}$`)
	protectUserRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,40}$`)
	protectHashRe = regexp.MustCompile(`^\$2[aby]\$[0-9]{2}\$[./A-Za-z0-9]{53}$`)
)

// ValidProtectPath accepts a plain path ("/private", "/wp-admin/"); no wildcards, no "..".
func ValidProtectPath(p string) bool {
	for i := 0; i+1 < len(p); i++ {
		if p[i] == '.' && p[i+1] == '.' {
			return false
		}
	}
	return protectPathRe.MatchString(p)
}
func ValidProtectUser(u string) bool { return protectUserRe.MatchString(u) }
func ValidProtectHash(h string) bool { return protectHashRe.MatchString(h) }
