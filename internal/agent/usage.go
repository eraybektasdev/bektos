package agent

import (
	"context"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

// Usage measures disk (files and backups) and running processes for every site on the server.
// It only reads; `du` can take a few seconds on big sites, so callers cache the answer.
func (l *Linux) Usage() ([]sites.SiteUsage, error) {
	ctx := context.Background()
	out, err := l.H.Run(ctx, "", "ls", "-1", sitesRoot)
	if err != nil {
		return []sites.SiteUsage{}, nil // no sites yet
	}
	res := []sites.SiteUsage{}
	for _, name := range strings.Fields(out) {
		domain, e := sites.ValidateDomain(name)
		if e != nil || domain != name { // only entries that look like what the panel created
			continue
		}
		u := sites.SiteUsage{Domain: domain}
		u.DiskKB = l.duKB(ctx, sitesRoot+"/"+domain)
		u.BackupKB = l.duKB(ctx, backupRoot+"/"+domain)
		if ps, e := l.H.Run(ctx, "", "ps", "-u", ident(domain), "-o", "rss=,pcpu="); e == nil {
			for _, line := range strings.Split(ps, "\n") {
				f := strings.Fields(line)
				if len(f) != 2 {
					continue
				}
				rss, e1 := strconv.ParseInt(f[0], 10, 64)
				cpu, e2 := strconv.ParseFloat(f[1], 64)
				if e1 != nil || e2 != nil {
					continue
				}
				u.RSSKB += rss
				u.CPU += cpu
				u.Procs++
			}
		}
		res = append(res, u)
	}
	return res, nil
}

func (l *Linux) duKB(ctx context.Context, path string) int64 {
	out, err := l.H.Run(ctx, "", "du", "-sk", "-x", "--", path)
	if err != nil {
		return 0
	}
	f := strings.Fields(out)
	if len(f) == 0 {
		return 0
	}
	n, _ := strconv.ParseInt(f[0], 10, 64)
	return n
}
