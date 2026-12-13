package agent

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// Malware scan as a background job (same pattern as the PHP install job, phpinstall.go).
//
// Why: a scan may run for hours on a big site (every grep rule and clamscan may take up to runLongLimit), but the
// panel's agent connection lasts 15 minutes. A synchronous call therefore ended with a generic error in the UI while the
// scan kept running on the agent, held scanMu and made every retry fail. Now:
//   - scan_start answers at once with the job; a second scan_start for the SAME site attaches to the running job (a
//     retry or a reloaded page loses nothing), a scan of another site is refused while one runs (one scan at a time)
//   - scan_status returns the job and, when it is done, the full result, for as long as the agent keeps it
//   - the whole scan has one ceiling (scanJobLimit); when it runs out the result is "incomplete", never "clean"
//   - the jobs live in memory: a restart of panel-agent ends a running scan and forgets finished ones (scan_status then
//     answers state "none")
const (
	scanKeepMax = 50             // finished results kept, newest first
	scanKeepFor = 24 * time.Hour // a finished result is dropped after this
)

// scanJobLimit is the ceiling of one whole scan (all grep rules, find, wp-cli, clamscan together); a var for tests.
var scanJobLimit = 3 * time.Hour

type scanEntry struct {
	job sites.ScanJob
	res sites.SecurityResult // filled when the job is done
}

type scanJobs struct {
	mu   sync.Mutex
	m    map[string]*scanEntry // by domain: the latest job of each site
	done chan struct{}         // closed when the latest started job ended (tests)
}

func (j *scanJobs) snapshotLocked(e *scanEntry) sites.SecurityResult {
	var r sites.SecurityResult
	if e.job.State == "done" {
		r = e.res
	}
	if r.Findings == nil {
		r.Findings = []sites.MalwareFinding{}
	}
	if r.CoreModified == nil {
		r.CoreModified = []string{}
	}
	if r.Clam == "" {
		r.Clam = "skipped"
	}
	job := e.job
	r.Job = &job
	return r
}

// pruneLocked drops finished results that are old or beyond the keep limit.
func (j *scanJobs) pruneLocked(now time.Time) {
	for d, e := range j.m {
		if e.job.State != "running" && e.job.Finished != nil && now.Sub(*e.job.Finished) > scanKeepFor {
			delete(j.m, d)
		}
	}
	for len(j.m) > scanKeepMax {
		oldest, od := "", time.Time{}
		for d, e := range j.m {
			if e.job.State == "running" || e.job.Finished == nil {
				continue
			}
			if oldest == "" || e.job.Finished.Before(od) {
				oldest, od = d, *e.job.Finished
			}
		}
		if oldest == "" {
			return
		}
		delete(j.m, oldest)
	}
}

// runningLocked is the site whose scan is running, "" if none.
func (j *scanJobs) runningLocked() string {
	for d, e := range j.m {
		if e.job.State == "running" {
			return d
		}
	}
	return ""
}

// wait blocks until the latest started job has ended (tests).
func (j *scanJobs) wait() {
	j.mu.Lock()
	d := j.done
	j.mu.Unlock()
	if d != nil {
		<-d
	}
}

// scanStart starts the scan of one site in the background, or attaches to the running scan of that site.
func (l *Linux) scanStart(domain string) (sites.SecurityResult, error) {
	ctx := context.Background()
	if _, _, err := l.scanTarget(ctx, domain); err != nil { // wrong domain / no scan for this kind: answer now
		return sites.SecurityResult{}, err
	}
	domain, _ = sites.ValidateDomain(domain)
	j := &l.scanj
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.m == nil {
		j.m = map[string]*scanEntry{}
	}
	if e := j.m[domain]; e != nil && e.job.State == "running" {
		return j.snapshotLocked(e), nil
	}
	if other := j.runningLocked(); other != "" {
		return sites.SecurityResult{}, fmt.Errorf("%s sitesinin güvenlik taraması sürüyor; aynı anda tek tarama çalışır, bitince yeniden deneyin", other)
	}
	handedOver := false      // the job goroutine owns scanMu from `go` on (scanJobRun unlocks); until then a panic must release it
	if !l.scanMu.TryLock() { // a synchronous scan (op "scan") holds it
		return sites.SecurityResult{}, errScanBusy
	}
	defer func() {
		if !handedOver {
			l.scanMu.Unlock()
		}
	}()
	now := time.Now().UTC()
	e := &scanEntry{job: sites.ScanJob{Domain: domain, State: "running", Step: "başlıyor", Started: now}}
	j.m[domain] = e
	j.pruneLocked(now)
	done := make(chan struct{})
	j.done = done
	snap := j.snapshotLocked(e)
	handedOver = true
	go l.scanJobRun(e, domain, done)
	return snap, nil
}

// scanJobRun runs the scan and records its end. It owns scanMu from scanStart until it returns.
func (l *Linux) scanJobRun(e *scanEntry, domain string, done chan struct{}) {
	defer close(done)
	defer l.scanMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), scanJobLimit)
	defer cancel()
	j := &l.scanj
	step := func(s string) {
		j.mu.Lock()
		e.job.Step = s
		j.mu.Unlock()
	}
	var res sites.SecurityResult
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("tarama sırasında beklenmeyen hata: %v", r)
			}
		}()
		res, err = l.scanRun(ctx, domain, step)
	}()
	now := time.Now().UTC()
	j.mu.Lock()
	defer j.mu.Unlock()
	e.job.Finished = &now
	if err != nil {
		e.job.State, e.job.Error = "failed", err.Error()
		return
	}
	e.job.State, e.job.Step = "done", "tamamlandı"
	e.res = res
}

// scanStatus returns the latest scan job of a site: running (with the stage), done (with the result), failed, or state
// "none" when the agent knows no scan of this site (never started, forgotten after a day, or the agent restarted).
func (l *Linux) scanStatus(domain string) (sites.SecurityResult, error) {
	domain, err := sites.ValidateDomain(domain)
	if err != nil {
		return sites.SecurityResult{}, err
	}
	j := &l.scanj
	j.mu.Lock()
	defer j.mu.Unlock()
	j.pruneLocked(time.Now().UTC())
	e := j.m[domain]
	if e == nil {
		e = &scanEntry{job: sites.ScanJob{Domain: domain, State: "none"}}
	}
	return j.snapshotLocked(e), nil
}
