package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/bektos/bektos/internal/remote"
	"github.com/bektos/bektos/internal/sites"
)

// Backup, restore, single-file restore and remote copy as background jobs (BackupOp job_start / job_status), the same
// shape as the malware scan (scanjob.go) and the PHP install (phpinstall.go).
//
// Why: the panel's connection to the agent used to carry the whole operation. When it dropped (a proxy, a browser
// closing, a panel restart) the agent finished the work and nobody could read the outcome: the UI said "failed" for
// a backup that had succeeded, or the other way round for a restore. Now:
//   - job_start answers at once with the job (it has an id); starting the same operation for the same site again
//     attaches to the running job, a different one is refused while it runs
//   - job_status returns the latest job of a site (optionally pinned to an id) with its result once it is done
//   - the work is the same code as the synchronous calls (backupScopeRun, restoreRun, restorePathRun): same agent
//     lock, same limits. The lock wait is shown as the step "sırada" and is NOT part of the operation's own clock
//   - the state is kept in memory AND in a small root-only file per site and kind of job, so an agent restart is
//     reported as "interrupted, outcome unknown" instead of "no such job"
//   - the remote copy ("upload") has its own slot per site (it does not take the agent lock and must not block a
//     restore of the same site, nor be blocked by it)
const (
	bkJobKeepMax = 100
	bkJobKeepFor = 24 * time.Hour
)

// backupJobDir holds the job state files (a var for tests).
var backupJobDir = "/var/lib/bektos/backup-jobs"

// uploadIdleLimit: a remote copy is cut when it moved no data at all for this long. There is no fixed ceiling: a 50 GB
// archive over a slow link legitimately takes many hours, as long as it keeps moving (a var for tests).
var uploadIdleLimit = 10 * time.Minute

type bkJobs struct {
	mu   sync.Mutex
	m    map[string]*sites.BackupJob // slot:domain -> latest job
	pmu  sync.Mutex                  // serialises writing the state files (always writes the newest state)
	done chan struct{}               // closed when the latest started job ended (tests)
}

func bkSlot(kind string) string {
	if kind == sites.BackupJobUpload {
		return "upload"
	}
	return "main"
}

func bkKey(domain, slot string) string { return slot + ":" + domain }

func bkKindTR(kind string) string {
	switch kind {
	case sites.BackupJobBackup:
		return "yedekleme"
	case sites.BackupJobRestore:
		return "geri yükleme"
	case sites.BackupJobRestorePath:
		return "tekil geri yükleme"
	case sites.BackupJobUpload:
		return "uzak kopya yükleme"
	}
	return kind
}

// idleContext returns a context that is cancelled when touch has not been called for idle. Calling touch keeps it
// alive; there is no other deadline.
func idleContext(parent context.Context, idle time.Duration) (ctx context.Context, touch func(), cancel context.CancelFunc) {
	ctx, c := context.WithCancel(parent)
	t := time.AfterFunc(idle, c)
	return ctx, func() { t.Reset(idle) }, func() { t.Stop(); c() }
}

// uploadIdle copies one local archive to the configured remote storage with an activity-based deadline.
func (l *Linux) uploadIdle(domain, name string) error {
	cfg, ok, err := remote.Load(remoteConf)
	if err != nil {
		return fmt.Errorf("uzak yedek ayarı okunamadı: %w", err)
	}
	if !ok {
		return errors.New("uzak yedek ayarlı değil")
	}
	return runUpload(l.remoteFor(cfg), domain, name)
}

// runUpload sends the archive; the transfer lives as long as it moves data (r.Progress renews the deadline).
func runUpload(r *remote.Remote, domain, name string) error {
	ctx, touch, cancel := idleContext(context.Background(), uploadIdleLimit)
	defer cancel()
	r.Progress = touch
	err := r.Upload(ctx, domain, name)
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("uzak yükleme %v boyunca hiç ilerlemedi, iptal edildi: %w", uploadIdleLimit, err)
	}
	return err
}

func (j *bkJobs) pruneLocked(now time.Time) {
	for k, e := range j.m {
		if e.State != "running" && e.Finished != nil && now.Sub(*e.Finished) > bkJobKeepFor {
			delete(j.m, k)
		}
	}
	for len(j.m) > bkJobKeepMax {
		oldest, od := "", time.Time{}
		for k, e := range j.m {
			if e.State == "running" || e.Finished == nil {
				continue
			}
			if oldest == "" || e.Finished.Before(od) {
				oldest, od = k, *e.Finished
			}
		}
		if oldest == "" {
			return
		}
		delete(j.m, oldest)
	}
}

// wait blocks until the latest started job has ended (tests).
func (j *bkJobs) wait() {
	j.mu.Lock()
	d := j.done
	j.mu.Unlock()
	if d != nil {
		<-d
	}
}

func sameBkJob(e *sites.BackupJob, op sites.BackupOp) bool {
	return e.Kind == op.Job && e.Scope == scopeOfJob(op) && e.Name == op.Name && e.Path == op.Path
}

func scopeOfJob(op sites.BackupOp) string {
	if op.Job == sites.BackupJobBackup {
		return sites.NormBackupScope(op.Scope)
	}
	return ""
}

func newJobID() (string, error) { return randHex(8) }

// bkJobStart starts the operation in the background, or attaches to the identical running one.
func (l *Linux) bkJobStart(domain string, op sites.BackupOp) (sites.BackupResult, error) {
	ctx := context.Background()
	slot := bkSlot(op.Job)
	if op.Job == sites.BackupJobUpload {
		if _, ok, err := remote.Load(remoteConf); err != nil || !ok {
			return sites.BackupResult{}, errors.New("uzak yedek ayarlı değil")
		}
		if _, e := l.H.Run(ctx, "", "test", "-f", backupRoot+"/"+domain+"/"+op.Name); e != nil {
			return sites.BackupResult{}, errors.New("yedek bu sunucuda yok; uzağa yüklenemez")
		}
	} else if _, e := l.H.Run(ctx, "", "test", "-d", sitesRoot+"/"+domain); e != nil {
		return sites.BackupResult{}, errors.New("site bulunamadı")
	}
	j := &l.bkj
	key := bkKey(domain, slot)
	jobID, err := newJobID() // before the lock, so that j.mu is never held on the error path
	if err != nil {
		return sites.BackupResult{}, err
	}
	j.mu.Lock()
	if j.m == nil {
		j.m = map[string]*sites.BackupJob{}
	}
	if e := j.m[key]; e != nil && e.State == "running" {
		defer j.mu.Unlock()
		if sameBkJob(e, op) {
			return sites.BackupResult{Job: copyBkJob(e)}, nil
		}
		return sites.BackupResult{}, fmt.Errorf("bu sitede %s işi sürüyor (%s); bitince yeniden deneyin", bkKindTR(e.Kind), e.Step)
	}
	now := time.Now().UTC()
	e := &sites.BackupJob{ID: jobID, Domain: domain, Kind: op.Job, Scope: scopeOfJob(op), Name: op.Name, Path: op.Path,
		State: "running", Started: now}
	switch op.Job {
	case sites.BackupJobBackup:
		e.Step = "sırada (ajan başka bir işlemi bitiriyor)"
	case sites.BackupJobUpload:
		e.Step = "uzağa yükleniyor"
	default:
		e.Step = "arşiv hazırlanıyor; ardından sıra bekleniyor"
	}
	j.m[key] = e
	j.pruneLocked(now)
	done := make(chan struct{})
	j.done = done
	snap := copyBkJob(e)
	j.mu.Unlock()
	l.bkJobPersist(key, domain, slot)
	go l.bkJobRun(key, e.ID, domain, slot, op, done)
	return sites.BackupResult{Job: snap}, nil
}

func copyBkJob(e *sites.BackupJob) *sites.BackupJob {
	c := *e
	return &c
}

// bkJobRun does the work of one job and records its end.
func (l *Linux) bkJobRun(key, id, domain, slot string, op sites.BackupOp, done chan struct{}) {
	defer close(done)
	j := &l.bkj
	step := func(s string) {
		j.mu.Lock()
		if e := j.m[key]; e != nil && e.ID == id {
			e.Step = s
		}
		j.mu.Unlock()
		l.bkJobPersist(key, domain, slot)
	}
	var (
		info  *sites.BackupInfo
		steps []string
		err   error
	)
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("işlem sırasında beklenmeyen hata: %v", r)
			}
		}()
		switch op.Job {
		case sites.BackupJobBackup:
			var b sites.BackupInfo
			b, err = l.backupScopeRun(domain, op.Scope, func() { step("yedek alınıyor") })
			if err == nil {
				info = &b
			}
		case sites.BackupJobRestore:
			var r sites.Result
			r, err = l.restoreRun(domain, op.Name, func() { step("geri yükleniyor") })
			steps = r.Steps
		case sites.BackupJobRestorePath:
			var r sites.BackupResult
			r, err = l.restorePathRun(domain, op.Name, op.Path, func() { step("dosya geri yükleniyor") })
			steps = r.Steps
		case sites.BackupJobUpload:
			err = l.uploadIdle(domain, op.Name)
		}
	}()
	now := time.Now().UTC()
	j.mu.Lock()
	if e := j.m[key]; e != nil && e.ID == id {
		e.Finished, e.Step = &now, ""
		if err != nil {
			e.State, e.Error = "failed", err.Error()
			e.Steps = steps // what a half-done restore reported is worth keeping
		} else {
			e.State, e.Backup, e.Steps = "done", info, steps
		}
	}
	j.mu.Unlock()
	l.bkJobPersist(key, domain, slot)
}

func bkJobFile(domain, slot string) string { return backupJobDir + "/" + domain + "." + slot + ".json" }

// bkJobPersist writes the newest state of the job in the slot to its file (best effort: the memory copy is the truth).
func (l *Linux) bkJobPersist(key, domain, slot string) {
	j := &l.bkj
	j.pmu.Lock()
	defer j.pmu.Unlock()
	j.mu.Lock()
	e := j.m[key]
	var c *sites.BackupJob
	if e != nil {
		c = copyBkJob(e)
	}
	j.mu.Unlock()
	if c == nil {
		return
	}
	b, err := json.Marshal(c)
	if err != nil {
		return
	}
	ctx := context.Background()
	if _, err = l.H.Run(ctx, "", "install", "-d", "-m", "0700", "-o", "root", "-g", "root", backupJobDir); err == nil {
		err = l.H.WriteFile(bkJobFile(domain, slot), b, 0o600)
	}
	if err != nil {
		log.Printf("yedek işi durumu yazılamadı (%s): %v", domain, err)
	}
}

// bkJobLoad reads the stored state of a slot; nil when there is none or it is unusable.
func (l *Linux) bkJobLoad(domain, slot string) *sites.BackupJob {
	out, err := l.H.Run(context.Background(), "", "cat", "--", bkJobFile(domain, slot))
	if err != nil || strings.TrimSpace(out) == "" {
		return nil
	}
	var e sites.BackupJob
	if json.Unmarshal([]byte(out), &e) != nil || !sites.ValidBackupJobID(e.ID) || e.Domain != domain || !sites.ValidBackupJobKind(e.Kind) || bkSlot(e.Kind) != slot {
		return nil
	}
	return &e
}

// bkJobStatus returns the latest job of the site's slot. With a JobID that is no longer the latest (or unknown) the
// answer is state "none". A job the file says was running while the agent has no such job in memory died with the
// previous agent process.
func (l *Linux) bkJobStatus(domain string, op sites.BackupOp) (sites.BackupResult, error) {
	slot := bkSlot(op.Job)
	key := bkKey(domain, slot)
	j := &l.bkj
	j.mu.Lock()
	j.pruneLocked(time.Now().UTC())
	var c *sites.BackupJob
	if e := j.m[key]; e != nil {
		c = copyBkJob(e)
	}
	j.mu.Unlock()
	if c == nil {
		if f := l.bkJobLoad(domain, slot); f != nil {
			if f.State == "running" {
				now := time.Now().UTC()
				f.State, f.Finished, f.Step = "failed", &now, ""
				f.Error = "ajan yeniden başladı; işlem yarıda kaldı ve sonucu bilinmiyor. Yedek listesini ve siteyi elle kontrol edin, gerekirse işlemi yeniden başlatın"
			}
			j.mu.Lock()
			if j.m == nil {
				j.m = map[string]*sites.BackupJob{}
			}
			if _, raced := j.m[key]; !raced {
				j.m[key] = f
			}
			c = copyBkJob(j.m[key])
			j.mu.Unlock()
			l.bkJobPersist(key, domain, slot)
		}
	}
	if c == nil || (op.JobID != "" && c.ID != op.JobID) {
		return sites.BackupResult{Job: &sites.BackupJob{ID: op.JobID, Domain: domain, Kind: op.Job, State: "none"}}, nil
	}
	return sites.BackupResult{Job: c}, nil
}
