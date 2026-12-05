package agent

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

const caddyCerts = "/var/lib/caddy/.local/share/caddy/certificates"

// parseCertEnd reads `openssl x509 -noout -enddate -issuer` output.
func parseCertEnd(out string) (issuer string, end time.Time, err error) {
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "notAfter="):
			end, err = time.Parse("Jan _2 15:04:05 2006 MST", strings.TrimSpace(strings.TrimPrefix(line, "notAfter=")))
		case strings.HasPrefix(line, "issuer="):
			issuer = strings.TrimSpace(strings.TrimPrefix(line, "issuer="))
			for _, part := range strings.Split(issuer, ",") {
				if p := strings.TrimSpace(part); strings.HasPrefix(p, "O=") || strings.HasPrefix(p, "O = ") {
					issuer = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(p, "O ="), "O="))
					break
				}
			}
		}
	}
	if err == nil && end.IsZero() {
		err = fmt.Errorf("bitiş tarihi yok")
	}
	return
}

func certStatus(days int) string {
	switch {
	case days < 0:
		return "expired"
	case days < 14:
		return "expiring"
	}
	return "ok"
}

// SSL lists every site name served by Caddy with the state of its certificate.
func (l *Linux) SSL() ([]sites.CertInfo, error) {
	ctx := context.Background()
	names, err := l.H.Run(ctx, "", "ls", "-1", caddyDir)
	if err != nil {
		return nil, err
	}
	have := map[string]sites.CertInfo{}
	if files, e := l.H.Run(ctx, "", "find", caddyCerts, "-name", "*.crt", "-type", "f"); e == nil {
		for _, f := range strings.Fields(files) {
			if !strings.HasSuffix(f, ".crt") {
				continue
			}
			dom := strings.TrimSuffix(f[strings.LastIndex(f, "/")+1:], ".crt")
			out, e := l.H.Run(ctx, "", "openssl", "x509", "-noout", "-enddate", "-issuer", "-in", f)
			if e != nil {
				continue
			}
			iss, end, e := parseCertEnd(out)
			if e != nil {
				continue
			}
			d := int(time.Until(end).Hours() / 24)
			if time.Until(end) < 0 {
				d = -1 - int(-time.Until(end).Hours()/24)
			}
			have[dom] = sites.CertInfo{Domain: dom, Issuer: iss, NotAfter: end.UTC().Format(time.RFC3339), DaysLeft: d, Status: certStatus(d)}
		}
	}
	res := []sites.CertInfo{}
	for _, n := range strings.Fields(names) {
		if !strings.HasSuffix(n, ".caddy") {
			continue
		}
		dom := strings.TrimSuffix(n, ".caddy")
		if strings.HasPrefix(dom, "_") { // internal vhosts (the panel itself): the real name is the site address inside
			conf, e := l.H.Run(ctx, "", "cat", "--", caddyDir+"/"+n)
			dom = ""
			for _, line := range strings.Split(conf, "\n") {
				if f := strings.Fields(line); len(f) == 2 && f[1] == "{" && sites.ValidHostname(f[0]) {
					dom = f[0]
					break
				}
			}
			if e != nil || dom == "" {
				continue
			}
		}
		if c, ok := have[dom]; ok {
			res = append(res, c)
		} else {
			res = append(res, sites.CertInfo{Domain: dom, Status: "pending"})
		}
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Domain < res[j].Domain })
	return res, nil
}
