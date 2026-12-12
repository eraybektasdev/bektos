package agent

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

var instRe = regexp.MustCompile(`^Inst (\S+) \[([^\]]+)\] \(([^ ]+) ([^)]*)\)`)
var pkgNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9+.\-:]{0,100}$`)

// parseInst reads `apt-get -s upgrade` output. A package counts as a security update when any of the
// archives that carry the new version is a "-security" pocket.
func parseInst(out string) []sites.PkgUpdate {
	var r []sites.PkgUpdate
	for _, line := range strings.Split(out, "\n") {
		m := instRe.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		r = append(r, sites.PkgUpdate{Name: m[1], From: m[2], To: m[3], Security: strings.Contains(m[4], "-security")})
	}
	sort.Slice(r, func(i, j int) bool {
		if r[i].Security != r[j].Security {
			return r[i].Security
		}
		return r[i].Name < r[j].Name
	})
	return r
}

func (l *Linux) pendingUpdates(ctx context.Context) ([]sites.PkgUpdate, error) {
	out, err := l.H.Run(ctx, "", "apt-get", "-s", "upgrade")
	if err != nil {
		return nil, fmt.Errorf("paket listesi okunamadı: %s", shortErr(err))
	}
	return parseInst(out), nil
}

// SysUpdates shows and installs operating-system updates. Only security updates are installed by the panel,
// and only by name from what apt itself reported, never from user input.
//
// check/apply run apt, so they exclude a PHP install/removal job in both directions (phpJobs.sysBegin). The PHP job
// is checked BEFORE l.mu: a PHP removal holds l.mu for its whole apt run, and waiting there would hang the request
// instead of refusing it. "list" only simulates (`apt-get -s`, no dpkg lock) and does not take l.mu.
func (l *Linux) SysUpdates(op sites.UpdOp) (res sites.UpdResult, err error) {
	if op.Op == "check" || op.Op == "apply" {
		if err = l.phpj.sysBegin(); err != nil {
			return res, err
		}
		defer l.phpj.sysEnd()
		if op.Op == "apply" { // packages restart MariaDB/PHP-FPM: wait for wp-cli work on any site, and hold new ones back
			defer l.lockServices()()
		}
		l.mu.Lock()
		defer l.mu.Unlock()
	}
	ctx := context.Background()
	add := func(s string) { res.Steps = append(res.Steps, s) }
	switch op.Op {
	case "list":
	case "check":
		if _, e := l.H.Run(ctx, "", "env", "DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_SUSPEND=1", "apt-get", "-o", "DPkg::Lock::Timeout=120", "update", "-qq"); e != nil {
			return res, fmt.Errorf("paket listesi yenilenemedi: %s", shortErr(e))
		}
		add("paket listeleri yenilendi")
	case "apply":
		pend, e := l.pendingUpdates(ctx)
		if e != nil {
			return res, e
		}
		var names []string
		for _, p := range pend {
			if p.Security && pkgNameRe.MatchString(p.Name) {
				names = append(names, p.Name)
			}
		}
		if len(names) == 0 {
			add("bekleyen güvenlik güncellemesi yok")
			break
		}
		args := append([]string{"DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_SUSPEND=1", "apt-get", "-o", "DPkg::Lock::Timeout=120", "install", "-y", "--only-upgrade",
			"-o", "Dpkg::Options::=--force-confold", "--"}, names...)
		if _, e := l.H.Run(ctx, "", "env", args...); e != nil {
			return res, fmt.Errorf("güncelleme tamamlanamadı: %s", shortErr(e))
		}
		add(fmt.Sprintf("%d güvenlik güncellemesi kuruldu", len(names)))
	default:
		return res, fmt.Errorf("bilinmeyen işlem")
	}
	pend, e := l.pendingUpdates(ctx)
	if e != nil {
		return res, e
	}
	res.Pending = pend
	if res.Pending == nil {
		res.Pending = []sites.PkgUpdate{}
	}
	_, ne := l.H.Run(ctx, "", "test", "-e", "/var/run/reboot-required")
	res.RebootRequired = ne == nil
	return res, nil
}
