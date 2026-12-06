package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

const (
	cronState  = "/var/lib/bektos/cron" // root-only: the job list per site (source of truth)
	cronDir    = "/etc/cron.d"          // generated from the list; one file per site
	cronLogMax = 1 << 20                // the job log is truncated beyond 1 MiB
)

// Cron manages a site's scheduled commands. The agent regenerates /etc/cron.d/bektos-<id> from its own list,
// so only validated schedules and one-line commands ever reach cron, and every job runs as the site user.
func (l *Linux) Cron(domain string, op sites.CronOp) (res sites.CronResult, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return res, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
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
			return l.H.Remove(cronDir + "/bektos-" + id)
		}
		return l.H.WriteFile(cronDir+"/bektos-"+id, []byte(cronFile(id, dir, logPath, jobs)), 0o644)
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

// cronFile renders /etc/cron.d content. '%' is special in cron lines (newline) and is escaped; the command
// runs in the site directory with its output appended to the site's cron.log.
func cronFile(user, dir, logPath string, jobs []sites.CronJob) string {
	var b strings.Builder
	b.WriteString("# Yönetici: bektOS (elle düzenlemeyin, yeniden yazılır)\nSHELL=/bin/sh\nPATH=/usr/local/bin:/usr/bin:/bin\n")
	for _, j := range jobs {
		cmd := strings.ReplaceAll(j.Command, "%", `\%`)
		fmt.Fprintf(&b, "%s %s cd %s && ( %s ) >> %s 2>&1\n", j.Schedule, user, dir, cmd, logPath)
	}
	return b.String()
}
