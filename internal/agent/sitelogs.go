package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

type siteLogs struct {
	AccessEnabled bool     `json:"access_enabled"`
	Access        []string `json:"access"`
	Debug         string   `json:"debug,omitempty"`
}

type accessEntry struct {
	TS      float64 `json:"ts"`
	Size    int64   `json:"size"`
	Status  int     `json:"status"`
	Request struct {
		Host     string `json:"host"`
		Method   string `json:"method"`
		URI      string `json:"uri"`
		RemoteIP string `json:"remote_ip"`
	} `json:"request"`
}

// formatAccess keeps the newest `max` lines for one host as "time status method uri ip size", newest first.
func formatAccess(log, host string, max int) []string {
	var out []string
	sc := bufio.NewScanner(strings.NewReader(log))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var a accessEntry
		if json.Unmarshal(sc.Bytes(), &a) != nil || a.Request.Host != host || a.TS == 0 {
			continue
		}
		uri := a.Request.URI
		if len(uri) > 160 {
			uri = uri[:160] + "…"
		}
		out = append(out, fmt.Sprintf("%s  %d  %-6s %s  %s  %dB", time.Unix(int64(a.TS), 0).UTC().Format("2006-01-02 15:04:05"), a.Status, a.Request.Method, uri, a.Request.RemoteIP, a.Size))
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	if len(out) > max {
		out = out[:max]
	}
	return out
}

// extSiteLogs returns the site's recent requests (from the shared Caddy access log, when it is switched on) and,
// for WordPress, the tail of wp-content/debug.log read as the site's own user so a planted symlink cannot leak files.
func (l *Linux) extSiteLogs(op sites.ExtOp) (sites.ExtResult, error) {
	domain, err := sites.ValidateDomain(op.Domain)
	if err != nil {
		return sites.ExtResult{}, err
	}
	ctx := context.Background()
	res := siteLogs{Access: []string{}}
	if res.AccessEnabled = l.logEnabled(ctx); res.AccessEnabled {
		if out, e := l.H.Run(ctx, "", "tail", "-n", trafficLines, accessLogPath); e == nil {
			res.Access = formatAccess(out, domain, 200)
		}
	}
	home := sitesRoot + "/" + domain
	if k, e := l.siteKind(ctx, home); e == nil && k == "wordpress" {
		if out, e := l.H.Run(ctx, "", "runuser", "-u", ident(domain), "--", "tail", "-n", "200", "-q", "--", home+"/public/wp-content/debug.log"); e == nil {
			res.Debug = out
		}
	}
	return jsonResult(res)
}
