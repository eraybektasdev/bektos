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
			// Caddy keeps one directory per issuer, so an old (e.g. expired) certificate of another CA can sit next to
			// the valid one: the one that lasts longest describes the site.
			if prev, ok := have[dom]; ok && prev.NotAfter >= end.UTC().Format(time.RFC3339) {
				continue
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

// extSSLRetry: ssl.retry. Caddy'yi doğrulayıp yeniden yükler; bu, bekleyen alan adları için sertifika
// edinmeyi yeniden tetikler. Mevcut sertifika deposuna dokunulmaz. Alan adı doğrulanır, kabuk kullanılmaz.
func (l *Linux) extSSLRetry(op sites.ExtOp) (sites.ExtResult, error) {
	domain, err := sites.ValidateDomain(op.Domain)
	if err != nil {
		return sites.ExtResult{}, err
	}
	defer l.lockSite(domain)()
	ctx := context.Background()
	if _, e := l.H.Run(ctx, "", "test", "-f", caddyDir+"/"+domain+".caddy"); e != nil {
		return sites.ExtResult{}, fmt.Errorf("site bulunamadı")
	}
	if err := l.guardSuspended(ctx, domain); err != nil {
		return sites.ExtResult{}, err
	}
	steps := []string{"Caddy yapılandırması doğrulanıyor"}
	if err := l.caddyReload(ctx); err != nil {
		return sites.ExtResult{}, err
	}
	steps = append(steps, "Caddy yeniden yüklendi; sertifika doğrulaması yeniden tetiklendi")
	info := sites.CertInfo{Domain: domain, Status: "pending"}
	if all, e := l.SSL(); e == nil {
		for _, c := range all {
			if c.Domain == domain {
				info = c
			}
		}
	}
	return jsonResult(info, steps...)
}
