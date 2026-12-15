package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

const (
	cronState  = "/var/lib/bektos/cron" // root-only: the job list per site (source of truth)
	cronDir    = "/etc/cron.d"          // generated from the list; one file per site
	cronLogMax = 1 << 20                // the job log is truncated beyond 1 MiB
	cronRunDir = "/etc/bektos-cron"     // one root-owned script per job. Not under /etc/bektos (the firewall keeps that 0700; the site user must reach its script)
)

// Cron manages a site's scheduled commands. The agent regenerates /etc/cron.d/bektos-<id> from its own list,
// so only validated schedules and one-line commands ever reach cron, and every job runs as the site user.
func (l *Linux) Cron(domain string, op sites.CronOp) (res sites.CronResult, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return res, err
	}
	defer l.lockSite(domain)()
	ctx := context.Background()
	id := ident(domain)
	home := sitesRoot + "/" + domain
	kind, err := l.siteKind(ctx, home)
	if err != nil || kind == "static" {
		return res, fmt.Errorf("bu site için zamanlı görev yok")
	}
	if op.Op != "list" && op.Op != "log" {
		if err = l.guardSuspended(ctx, domain); err != nil {
			return res, err
		}
	}
	dir := home
	if kind == "wordpress" {
		dir = home + "/public"
	}
	logPath := home + "/cron.log"
	stateFile := cronState + "/" + domain + ".json"

	jobs := l.cronLoad(ctx, stateFile)
	save := func() error {
		if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0700", "-o", "root", "-g", "root", cronState); e != nil {
			return e
		}
		b, _ := json.Marshal(jobs)
		if e := l.H.WriteFile(stateFile, b, 0o600); e != nil {
			return e
		}
		if len(jobs) == 0 {
			l.cronUninstall(ctx, id)
			return nil
		}
		return l.cronInstall(ctx, id, home, dir, jobs)
	}
	has := func(jid string) int {
		for i, j := range jobs {
			if j.ID == jid {
				return i
			}
		}
		return -1
	}
	wpOn := func() bool { return has("wpcron") >= 0 }

	switch op.Op {
	case "list":
	case "log":
		if out, e := l.H.Run(ctx, "", "runuser", "-u", id, "--", "tail", "-c", "20000", "--", logPath); e == nil {
			res.Log = out
		}
	case "add":
		if op.Job == nil {
			return res, fmt.Errorf("görev eksik")
		}
		if len(jobs) >= sites.MaxCronJobs {
			return res, fmt.Errorf("en fazla %d zamanlı görev", sites.MaxCronJobs)
		}
		sch, e := sites.ValidateSchedule(op.Job.Schedule)
		if e != nil {
			return res, e
		}
		cmd, e := sites.ValidateCronCommand(op.Job.Command)
		if e != nil {
			return res, e
		}
		lab, e := sites.ValidateCronLabel(op.Job.Label)
		if e != nil {
			return res, e
		}
		jid, e := newCronID()
		if e != nil {
			return res, e
		}
		jobs = append(jobs, sites.CronJob{ID: jid, Schedule: sch, Command: cmd, Label: lab})
		if e := save(); e != nil {
			return res, e
		}
	case "delete":
		i := has(op.ID)
		if !sites.ValidCronID(op.ID) || i < 0 || op.ID == "wpcron" {
			return res, fmt.Errorf("görev bulunamadı")
		}
		jobs = append(jobs[:i], jobs[i+1:]...)
		if e := save(); e != nil {
			return res, e
		}
	case "wpcron":
		if kind != "wordpress" {
			return res, fmt.Errorf("yalnızca WordPress siteleri için")
		}
		setConst := func(v string) error { // the anchor exists in every wp-config.php, including the one the panel writes
			_, e := l.H.Run(ctx, "", "runuser", "-u", id, "--", "wp", "--path="+dir, "--skip-plugins", "--skip-themes",
				"config", "set", "DISABLE_WP_CRON", v, "--raw", "--anchor=require_once ABSPATH", "--placement=before")
			return e
		}
		if op.Enabled && !wpOn() {
			// the real cron job goes in first, so that once WordPress stops triggering itself something else runs it
			jobs = append(jobs, sites.CronJob{ID: "wpcron", Schedule: "*/5 * * * *", Label: "WordPress zamanlanmış görevleri",
				Command: "wp cron event run --due-now --path=" + dir})
			if e := save(); e != nil {
				return res, e
			}
			if e := setConst("true"); e != nil {
				jobs = jobs[:len(jobs)-1] // undo: leave things exactly as they were
				if e2 := save(); e2 != nil {
					return res, e2
				}
				return res, fmt.Errorf("wp-config.php güncellenemedi, hiçbir şey değiştirilmedi: %w", e)
			}
		} else if !op.Enabled && wpOn() {
			if e := setConst("false"); e != nil { // give the trigger back before removing the job
				return res, fmt.Errorf("wp-config.php güncellenemedi, hiçbir şey değiştirilmedi: %w", e)
			}
			jobs = append(jobs[:has("wpcron")], jobs[has("wpcron")+1:]...)
			if e := save(); e != nil {
				return res, e
			}
		}
	default:
		return res, fmt.Errorf("bilinmeyen işlem")
	}
	l.cronTrimLog(ctx, id, logPath)
	res.Jobs, res.WPCron = jobs, wpOn()
	if res.Jobs == nil {
		res.Jobs = []sites.CronJob{}
	}
	return res, nil
}

func (l *Linux) cronLoad(ctx context.Context, stateFile string) []sites.CronJob {
	out, err := l.H.Run(ctx, "", "cat", "--", stateFile)
	if err != nil || strings.TrimSpace(out) == "" {
		return nil
	}
	var jobs []sites.CronJob
	if json.Unmarshal([]byte(out), &jobs) != nil {
		return nil
	}
	return jobs
}

// cronTrimLog runs as the site user: cron.log lives in a directory that user controls, so a root-owned stat/truncate
// could be pointed at any file through a symlink. As the site user the worst a link can reach is what that user owns.
func (l *Linux) cronTrimLog(ctx context.Context, id, logPath string) {
	if out, e := l.H.Run(ctx, "", "runuser", "-u", id, "--", "stat", "-c", "%s", logPath); e == nil {
		if n, _ := strconv.ParseInt(strings.TrimSpace(out), 10, 64); n > cronLogMax {
			_, _ = l.H.Run(ctx, "", "runuser", "-u", id, "--", "truncate", "-s", "0", "--", logPath)
		}
	}
}

func newCronID() (string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// cronProps are the systemd limits every job runs under (the same family as the Node units, see appUnit): no new
// privileges, a private /tmp, a read-only system with only the site folder writable, no view of other users'
// processes, and bounded memory, CPU, task count and run time. One property per -p, no spaces, so that nothing in
// the line needs quoting. '%' is special in cron lines, hence the escaped CPUQuota.
const cronProps = "-p NoNewPrivileges=true -p PrivateTmp=true -p ProtectSystem=strict -p ProtectKernelTunables=true " +
	"-p ProtectControlGroups=true -p ProtectProc=invisible -p ProcSubset=pid -p MemoryMax=1G -p CPUQuota=100\\% " +
	"-p TasksMax=512 -p RuntimeMaxSec=3600"

// cronUnit is the transient unit name of one job. systemd refuses to start a second unit with the same name, so a job
// that is still running when its next time comes is skipped (and noted in the system log) instead of piling up.
func cronUnit(id, jid string) string { return "bektos-cron-" + id + "-" + jid }

func cronScriptPath(id, jid string) string { return cronRunDir + "/" + id + "-" + jid + ".sh" }

// cronFile renders /etc/cron.d content. Cron (running as root) starts each job through systemd-run as the site user,
// inside the limits above. The command itself never appears on this line: it lives in the job's script (cronScript),
// so there is nothing to quote and nothing a command can break out of. user, home and jid come from validated
// domains and generated ids; only those reach the line.
func cronFile(user, home string, jobs []sites.CronJob) string {
	var b strings.Builder
	b.WriteString("# Yönetici: bektOS (elle düzenlemeyin, yeniden yazılır)\nSHELL=/bin/sh\nPATH=/usr/local/bin:/usr/bin:/bin\nMAILTO=\"\"\n")
	for _, j := range jobs {
		fmt.Fprintf(&b, "%s root /usr/bin/systemd-run --quiet --wait --collect --no-ask-password --unit=%s -p User=%s -p Group=%s "+
			"-p Environment=HOME=%s -p Environment=PATH=/usr/local/bin:/usr/bin:/bin -p ReadWritePaths=%s -p ReadWritePaths=-%s %s /bin/sh %s >/dev/null 2>&1 || "+
			"logger -t bektos-cron %s/%s: basarisiz-ya-da-atlandi\n",
			j.Schedule, cronUnit(user, j.ID), user, user, home, home, sendmailState, cronProps, cronScriptPath(user, j.ID), user, j.ID)
	}
	return b.String()
}

// cronScript is what runs inside the sandbox, as the site user. The log is opened by that user (never by root), so a
// link planted at cron.log can only ever reach what the site user owns.
func cronScript(dir, logPath, command string) string {
	return "#!/bin/sh\nexec >> " + logPath + " 2>&1\ncd " + dir + " || exit 1\n" + command + "\n"
}

// cronInstall writes one script per job, then the cron.d file that names them, then drops scripts of jobs that are gone.
func (l *Linux) cronInstall(ctx context.Context, id, home, dir string, jobs []sites.CronJob) error {
	if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0755", "-o", "root", "-g", "root", cronRunDir); e != nil {
		return e
	}
	keep := []string{"-name", id + "-*.sh"}
	for _, j := range jobs {
		if e := l.H.WriteFile(cronScriptPath(id, j.ID), []byte(cronScript(dir, home+"/cron.log", j.Command)), 0o644); e != nil {
			return e
		}
		keep = append(keep, "!", "-name", id+"-"+j.ID+".sh")
	}
	if e := l.H.WriteFile(cronDir+"/bektos-"+id, []byte(cronFile(id, home, jobs)), 0o644); e != nil {
		return e
	}
	_, _ = l.H.Run(ctx, "", "find", append(append([]string{cronRunDir, "-maxdepth", "1"}, keep...), "-delete")...)
	return nil
}

// cronUninstall removes a site's cron file and every script of it.
func (l *Linux) cronUninstall(ctx context.Context, id string) {
	_ = l.H.Remove(cronDir + "/bektos-" + id)
	_, _ = l.H.Run(ctx, "", "find", cronRunDir, "-maxdepth", "1", "-name", id+"-*.sh", "-delete")
}

// CronReconcile rewrites the cron files of sites that still have the old format (commands inline, running as the site
// user without limits). Called once when the agent starts. Sites without a cron file (suspended) are left alone.
func (l *Linux) CronReconcile() int {
	ctx := context.Background()
	out, err := l.H.Run(ctx, "", "find", cronState, "-maxdepth", "1", "-name", "*.json")
	if err != nil {
		return 0
	}
	n := 0
	for _, f := range strings.Fields(out) {
		domain := strings.TrimSuffix(path.Base(f), ".json")
		if _, e := sites.ValidateDomain(domain); e != nil {
			continue
		}
		id := ident(domain)
		cur, e := l.H.Run(ctx, "", "cat", "--", cronDir+"/bektos-"+id)
		if e != nil || strings.TrimSpace(cur) == "" || strings.Contains(cur, cronRunDir+"/") {
			continue // suspended, gone, or already converted
		}
		if l.cronReconcileOne(ctx, domain, f) {
			n++
		}
	}
	return n
}

func (l *Linux) cronReconcileOne(ctx context.Context, domain, stateFile string) bool {
	defer l.lockSite(domain)()
	jobs := l.cronLoad(ctx, stateFile)
	home := sitesRoot + "/" + domain
	kind, err := l.siteKind(ctx, home)
	if err != nil || kind == "static" || len(jobs) == 0 {
		return false
	}
	dir := home
	if kind == "wordpress" {
		dir = home + "/public"
	}
	return l.cronInstall(ctx, ident(domain), home, dir, jobs) == nil
}
