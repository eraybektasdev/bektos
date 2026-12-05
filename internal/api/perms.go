package api

import (
	"net/http"
	"strings"
)

// Resources a token can be limited to. Everything not listed here (users, tokens, 2FA, passwords,
// the assistant's settings) is never reachable with a custom token.
var permResources = []string{"sites", "files", "database", "backups", "security", "firewall", "mail", "dns", "apps", "server"}

func validPerm(v string) bool { return v == "none" || v == "read" || v == "write" }

func validResource(r string) bool {
	for _, x := range permResources {
		if x == r {
			return true
		}
	}
	return false
}

// resourceOf maps an API path to the resource it belongs to ("" = not available to custom tokens).
func resourceOf(path string) string {
	p := strings.Trim(strings.TrimPrefix(path, "/api/v1"), "/")
	seg := strings.Split(p, "/")
	switch seg[0] {
	case "me", "health", "openapi.json":
		return "open"
	case "sites":
		if len(seg) >= 3 {
			switch seg[2] {
			case "files":
				return "files"
			case "db":
				return "database"
			case "backups":
				return "backups"
			case "scan", "malware-scan", "quarantine", "core-repair":
				return "security"
			}
		}
		return "sites"
	case "import":
		return "sites"
	case "remote":
		return "backups"
	case "security", "vuln":
		if p == "vuln/key" {
			return ""
		}
		return "security"
	case "firewall", "mail", "dns", "apps":
		return seg[0]
	case "system", "updates", "ssl", "audit", "notify", "traffic", "services":
		return "server"
	}
	return ""
}

// readish: reads, plus the scans that only look.
func readish(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	return r.Method == http.MethodPost && (strings.HasSuffix(r.URL.Path, "/scan") || strings.HasSuffix(r.URL.Path, "/malware-scan"))
}

func permAllows(perms map[string]string, r *http.Request) bool {
	res := resourceOf(r.URL.Path)
	if res == "open" {
		return true
	}
	if res == "" {
		return false
	}
	switch perms[res] {
	case "write":
		return true
	case "read":
		return readish(r)
	}
	return false
}
