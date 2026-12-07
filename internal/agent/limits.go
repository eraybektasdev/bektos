package agent

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

var maxChildrenRe = regexp.MustCompile(`(?m)^pm\.max_children\s*=\s*(\d+)\s*$`)

func parseMaxChildren(conf string) int {
	if m := maxChildrenRe.FindStringSubmatch(conf); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

func withMaxChildren(conf string, n int) string {
	line := "pm.max_children = " + strconv.Itoa(n)
	if maxChildrenRe.MatchString(conf) {
		return maxChildrenRe.ReplaceAllString(conf, line)
	}
	return strings.TrimRight(conf, "\n") + "\n" + line + "\n"
}

func parseShowInt(out, key string) int {
	for _, line := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), key+"="); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
			if err != nil {
				return 0 // "infinity"
			}
			return int(n)
		}
	}
	return 0
}

// extLimits reads or changes a site's resource caps. WordPress: PHP worker count and MariaDB connections
// (a cap on concurrency, not CPU time). Node/Next apps run as their own systemd service, so memory, CPU and
// disk I/O are real cgroup limits.
func (l *Linux) extLimits(op sites.ExtOp) (res sites.ExtResult, err error) {
	domain, err := sites.ValidateDomain(op.Domain)
	if err != nil {
		return res, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	ctx := context.Background()
	id := ident(domain)
	home := sitesRoot + "/" + domain
	if op.Op == "limits.set" {
		if err = l.guardSuspended(ctx, domain); err != nil {
			return res, err
		}
	}
	kind, e := l.siteKind(ctx, home)
	if e != nil || kind == "static" {
		return res, fmt.Errorf("bu site için sınır ayarlanamaz")
	}
	out := sites.SiteLimits{Kind: kind}
	var steps []string
	set := op.Op == "limits.set"
	want := sites.SiteLimits{MaxChildren: op.Num["max_children"], DBConnections: op.Num["db_connections"],
		MemoryMB: op.Num["memory_mb"], CPUPercent: op.Num["cpu_percent"], IOWeight: op.Num["io_weight"]}
	if set {
		if err = sites.ValidateLimits(want); err != nil {
			return res, err
		}
	}
	if kind == "wordpress" {
		ver := l.poolVersion(ctx, id)
		if ver == "" {
			return res, fmt.Errorf("sitenin PHP havuzu bulunamadı")
		}
		path := poolFile(ver, id)
		conf, e := l.H.Run(ctx, "", "cat", "--", path)
		if e != nil {
			return res, fmt.Errorf("havuz dosyası okunamadı")
		}
		if set && want.MaxChildren != 0 {
			if e := l.H.WriteFile(path, []byte(withMaxChildren(conf, want.MaxChildren)), 0o644); e != nil {
				return res, e
			}
			if _, e := l.H.Run(ctx, "", "php-fpm"+ver, "-t"); e != nil {
				_ = l.H.WriteFile(path, []byte(conf), 0o644)
				return res, fmt.Errorf("PHP yapılandırması geçersiz: %s", shortErr(e))
			}
			if e := l.reloadPHP(ctx, ver); e != nil {
				_ = l.H.WriteFile(path, []byte(conf), 0o644)
				_ = l.reloadPHP(ctx, ver)
				return res, fmt.Errorf("PHP yeniden yüklenemedi: %s", shortErr(e))
			}
			conf = withMaxChildren(conf, want.MaxChildren)
			steps = append(steps, fmt.Sprintf("PHP işçi sayısı %d", want.MaxChildren))
		}
		if set && want.DBConnections != 0 {
			q := fmt.Sprintf("ALTER USER '%s'@'localhost' WITH MAX_USER_CONNECTIONS %d;\n", id, want.DBConnections)
			if _, e := l.H.Run(ctx, q, "mysql"); e != nil {
				return res, fmt.Errorf("veritabanı sınırı ayarlanamadı: %s", shortErr(e))
			}
			steps = append(steps, fmt.Sprintf("veritabanı bağlantı sınırı %d", want.DBConnections))
			// extra users must not be a way around the limit
			if extra, e := l.listExtraDBs(ctx, id); e == nil {
				for _, d := range extra {
					q := fmt.Sprintf("ALTER USER '%s'@'localhost' WITH MAX_USER_CONNECTIONS %d;\n", d.User, want.DBConnections)
					if _, e := l.H.Run(ctx, q, "mysql"); e != nil {
						return res, fmt.Errorf("ek veritabanı kullanıcısının sınırı ayarlanamadı: %s", shortErr(e))
					}
				}
			}
			// so must not the accounts allowed from a remote address
			if rem, e := l.remoteAccounts(ctx, id); e == nil {
				for _, a := range rem {
					q := fmt.Sprintf("ALTER USER '%s'@'%s' WITH MAX_USER_CONNECTIONS %d;\n", a.user, a.host, want.DBConnections)
					if _, e := l.H.Run(ctx, q, "mysql"); e != nil {
						return res, fmt.Errorf("uzak erişim hesabının sınırı ayarlanamadı: %s", shortErr(e))
					}
				}
			}
		}
		out.MaxChildren = parseMaxChildren(conf)
		q := fmt.Sprintf("SELECT max_user_connections FROM mysql.user WHERE User='%s' AND Host='localhost';\n", id)
		if o, e := l.H.Run(ctx, q, "mysql", "-N"); e == nil {
			out.DBConnections, _ = strconv.Atoi(strings.TrimSpace(o))
		}
	} else {
		unit := unitName(id)
		if set {
			var props []string
			if want.MemoryMB != 0 {
				props = append(props, "MemoryMax="+strconv.Itoa(want.MemoryMB)+"M")
			}
			if want.CPUPercent != 0 {
				props = append(props, "CPUQuota="+strconv.Itoa(want.CPUPercent)+"%")
			}
			if want.IOWeight != 0 {
				props = append(props, "IOWeight="+strconv.Itoa(want.IOWeight))
			}
			if len(props) > 0 {
				args := append([]string{"set-property", unit}, props...)
				if _, e := l.H.Run(ctx, "", "systemctl", args...); e != nil {
					return res, fmt.Errorf("sınırlar uygulanamadı: %s", shortErr(e))
				}
				steps = append(steps, strings.Join(props, " "))
			}
		}
		if o, e := l.H.Run(ctx, "", "systemctl", "show", unit, "-p", "MemoryMax", "-p", "CPUQuotaPerSecUSec", "-p", "IOWeight"); e == nil {
			out.MemoryMB = parseShowInt(o, "MemoryMax") / (1 << 20)
			out.CPUPercent = parseCPUQuota(o)
			out.IOWeight = parseShowInt(o, "IOWeight")
		}
	}
	return jsonResult(out, steps...)
}

// parseCPUQuota reads CPUQuotaPerSecUSec as `systemctl show` prints it ("1s" = 100%, "500ms" = 50%, "infinity" = none).
func parseCPUQuota(out string) int {
	for _, line := range strings.Split(out, "\n") {
		v, ok := strings.CutPrefix(strings.TrimSpace(line), "CPUQuotaPerSecUSec=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch {
		case strings.HasSuffix(v, "ms"):
			f, err := strconv.ParseFloat(strings.TrimSuffix(v, "ms"), 64)
			if err == nil {
				return int(f/10 + 0.5)
			}
		case strings.HasSuffix(v, "s"):
			f, err := strconv.ParseFloat(strings.TrimSuffix(v, "s"), 64)
			if err == nil {
				return int(f*100 + 0.5)
			}
		}
	}
	return 0
}
