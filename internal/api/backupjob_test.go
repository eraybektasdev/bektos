package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// bkJobProv imitates the agent's background backup jobs (BackupOp job_start / job_status). The test decides when the
// job ends, so "the panel connection is gone but the agent finished" can be staged.
type bkJobProv struct {
	fakeBackupProv
	mu       sync.Mutex
	main, up *sites.BackupJob
	seq      int
	starts   []sites.BackupOp
	startErr error
	autoDone bool   // the main job ends at its first status read (a small site)
	failMsg  string // the main job ends as failed with this message
	remoteOn bool
	upFail   string
}

func (p *bkJobProv) SupportsBackupJobs() bool { return true }

func (p *bkJobProv) Remote(op sites.RemoteOp) (sites.RemoteResult, error) {
	if op.Op == "status" {
		return sites.RemoteResult{Status: &sites.RemoteStatus{Configured: p.remoteOn, Bucket: "kova"}}, nil
	}
	return sites.RemoteResult{}, errors.New("eşzamanlı yükleme çağrılmamalı: " + op.Op)
}

func (p *bkJobProv) slot(kind string) **sites.BackupJob {
	if kind == sites.BackupJobUpload {
		return &p.up
	}
	return &p.main
}

func (p *bkJobProv) finishLocked(j *sites.BackupJob) {
	now := time.Now().UTC()
	j.Finished, j.Step = &now, ""
	if p.failMsg != "" && j.Kind != sites.BackupJobUpload {
		j.State, j.Error = "failed", p.failMsg
		return
	}
	if j.Kind == sites.BackupJobUpload && p.upFail != "" {
		j.State, j.Error = "failed", p.upFail
		return
	}
	j.State = "done"
	switch j.Kind {
	case sites.BackupJobBackup:
		j.Backup = &sites.BackupInfo{Name: "20260101000000.tar.gz", Size: 10, Local: true}
	case sites.BackupJobRestore, sites.BackupJobRestorePath:
		j.Steps = []string{"tamam"}
	}
}

// finish ends the running main job (the agent got there while nobody was waiting).
func (p *bkJobProv) finish() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.main != nil && p.main.State == "running" {
		p.finishLocked(p.main)
	}
}

func (p *bkJobProv) BackupAdmin(domain string, op sites.BackupOp) (sites.BackupResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch op.Op {
	case "job_start":
		if p.startErr != nil {
			return sites.BackupResult{}, p.startErr
		}
		s := p.slot(op.Job)
		if *s != nil && (*s).State == "running" && (*s).Kind == op.Job && (*s).Name == op.Name {
			c := **s
			return sites.BackupResult{Job: &c}, nil
		}
		p.seq++
		p.starts = append(p.starts, op)
		j := &sites.BackupJob{ID: strings.Repeat(strconv.Itoa(p.seq%10), 16), Domain: domain, Kind: op.Job, Name: op.Name, Path: op.Path,
			State: "running", Step: "yedek alınıyor", Started: time.Now().UTC()}
		*s = j
		if j.Kind == sites.BackupJobUpload {
			p.finishLocked(j) // the copy is quick
		}
		c := *j
		return sites.BackupResult{Job: &c}, nil
	case "job_status":
		s := p.slot(op.Job)
		j := *s
		if j == nil || (op.JobID != "" && j.ID != op.JobID) {
			return sites.BackupResult{Job: &sites.BackupJob{ID: op.JobID, Domain: domain, State: "none"}}, nil
		}
		if j.State == "running" && (p.autoDone || p.failMsg != "") && op.Job != sites.BackupJobUpload {
			p.finishLocked(j)
		}
		c := *j
		return sites.BackupResult{Job: &c}, nil
	}
	return p.fakeBackupProv.BackupAdmin(domain, op)
}

func fastBackupTimers(t *testing.T) {
	t.Helper()
	a, b, c := bkFastWait, bkPollEvery, bkWatchMax
	bkFastWait, bkPollEvery, bkWatchMax = 120*time.Millisecond, 10*time.Millisecond, 5*time.Second
	t.Cleanup(func() { bkFastWait, bkPollEvery, bkWatchMax = a, b, c })
}

func bkAuditHas(st *store.Store, action, actor, sub string) bool {
	items, _ := st.ListAudit(100)
	for _, e := range items {
		if e.Action == action && (actor == "" || e.Actor == actor) && strings.Contains(e.Detail, sub) {
			return true
		}
	}
	return false
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("zaman aşımı: %s", what)
}

func bkSetup(t *testing.T, prov *bkJobProv) (*store.Store, *Server, http.Handler, []*http.Cookie, string) {
	t.Helper()
	fastBackupTimers(t)
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	srv := New(st, prov)
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	site, err := st.CreateSite("yedek.example.com", "wordpress", "active", 0, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return st, srv, h, ck, "/api/v1/sites/" + strconv.FormatInt(site.ID, 10) + "/backups"
}

func jsonOf(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("json: %v: %s", err, body)
	}
	return m
}

// A small site: the job ends within the wait and the answer is the old synchronous one (200 + the backup, the remote copy).
func TestBackupJobFinishesWithinWait(t *testing.T) {
	prov := &bkJobProv{autoDone: true, remoteOn: true}
	st, srv, h, ck, base := bkSetup(t, prov)
	rr := do(t, h, "POST", base, `{}`, ck)
	if rr.Code != 200 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	m := jsonOf(t, rr.Body.String())
	if m["name"] != "20260101000000.tar.gz" || m["remote"] != true || m["remote_error"] != "" || m["scope"] != "all" {
		t.Fatalf("body %v", m)
	}
	srv.notifyWG.Wait()
	if !bkAuditHas(st, "backup.create", "admin", "20260101000000.tar.gz") || !bkAuditHas(st, "backup.remote", "admin", "yedek.example.com") {
		t.Fatal("create + remote copy must be audited under the user who asked")
	}
	if len(prov.starts) != 2 || prov.starts[0].Job != "backup" || prov.starts[1].Job != "upload" {
		t.Fatalf("a backup job, then an upload job (no synchronous upload call): %+v", prov.starts)
	}
}

// The panel connection (or the browser's request) is gone, the agent finishes anyway: the outcome is readable and the
// panel's own steps (audit, remote copy) still happen.
func TestBackupJobOutlivesTheRequest(t *testing.T) {
	prov := &bkJobProv{remoteOn: true}
	st, srv, h, ck, base := bkSetup(t, prov)

	// the request is abandoned before the job ends
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("POST", base, strings.NewReader(`{}`)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	for _, c := range ck {
		req.AddCookie(c)
	}
	done := make(chan struct{})
	go func() { h.ServeHTTP(httptest.NewRecorder(), req); close(done) }()
	waitUntil(t, "job started", func() bool { prov.mu.Lock(); defer prov.mu.Unlock(); return len(prov.starts) == 1 })
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the handler must return when the client gave up")
	}

	rr := do(t, h, "GET", base+"/job", "", ck)
	m := jsonOf(t, rr.Body.String())
	job, _ := m["job"].(map[string]any)
	if rr.Code != 200 || job["state"] != "running" || job["step"] != "yedek alınıyor" || len(job["id"].(string)) != 16 {
		t.Fatalf("running: %d %s", rr.Code, rr.Body)
	}
	if bkAuditHas(st, "backup.create", "", "") {
		t.Fatal("nothing is audited before the backup exists")
	}

	prov.finish() // the agent completes it
	waitUntil(t, "panel steps done", func() bool { return bkAuditHas(st, "backup.remote", "admin", "yedek.example.com") })
	rr = do(t, h, "GET", base+"/job", "", ck)
	m = jsonOf(t, rr.Body.String())
	job, _ = m["job"].(map[string]any)
	if rr.Code != 200 || job["state"] != "done" || m["name"] != "20260101000000.tar.gz" || m["remote"] != true {
		t.Fatalf("done: %d %s", rr.Code, rr.Body)
	}
	if !bkAuditHas(st, "backup.create", "admin", "20260101000000.tar.gz") {
		t.Fatal("backup.create must be audited by the watcher under the requesting user")
	}
	srv.notifyWG.Wait()
}

// A retry (or a reloaded page) while the job runs attaches to it: one job, one watcher.
func TestBackupJobRetryAttaches(t *testing.T) {
	prov := &bkJobProv{}
	_, srv, h, ck, base := bkSetup(t, prov)
	for i := 0; i < 2; i++ {
		rr := do(t, h, "POST", base, `{}`, ck)
		if rr.Code != 202 || !strings.Contains(rr.Body.String(), `"state":"running"`) {
			t.Fatalf("running -> 202: %d %s", rr.Code, rr.Body)
		}
	}
	if len(prov.starts) != 1 {
		t.Fatalf("one job: %+v", prov.starts)
	}
	srv.bkw.mu.Lock()
	n := len(srv.bkw.m)
	srv.bkw.mu.Unlock()
	if n != 1 {
		t.Fatalf("one watcher per site: %d", n)
	}
	prov.finish()
	srv.notifyWG.Wait()
	// the same request pinned to a job the agent no longer holds: none, never somebody else's result
	rr := do(t, h, "GET", base+"/job?id=ffffffffffffffff", "", ck)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"state":"none"`) {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "GET", base+"/job?id=../x", "", ck); rr.Code != 400 {
		t.Fatalf("a malformed id: %d", rr.Code)
	}
}

func TestBackupJobFailureIsReported(t *testing.T) {
	prov := &bkJobProv{failMsg: "disk dolu"}
	st, srv, h, ck, base := bkSetup(t, prov)
	rr := do(t, h, "POST", base, `{}`, ck)
	if rr.Code != 500 || !strings.Contains(rr.Body.String(), "yedek alınamadı: disk dolu") {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	srv.notifyWG.Wait()
	if !bkAuditHas(st, "backup.failed", "admin", "yedek.example.com") {
		t.Fatal("failure must be audited")
	}
	rr = do(t, h, "GET", base+"/job", "", ck)
	m := jsonOf(t, rr.Body.String())
	job, _ := m["job"].(map[string]any)
	if job["state"] != "failed" || !strings.Contains(m["error"].(string), "disk dolu") {
		t.Fatalf("%s", rr.Body)
	}
}

// A refused start (unknown site, another operation running) is an immediate, explained error.
func TestBackupJobStartRefusedSurfaces(t *testing.T) {
	prov := &bkJobProv{startErr: errors.New("bu sitede geri yükleme işi sürüyor")}
	st, _, h, ck, base := bkSetup(t, prov)
	rr := do(t, h, "POST", base, `{}`, ck)
	if rr.Code != 500 || !strings.Contains(rr.Body.String(), "geri yükleme işi sürüyor") {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if !bkAuditHas(st, "backup.failed", "admin", "yedek.example.com") {
		t.Fatal("audited")
	}
}

func TestBackupJobRemoteFailureDoesNotFailTheBackup(t *testing.T) {
	prov := &bkJobProv{autoDone: true, remoteOn: true, upFail: "uzak yükleme 10m0s boyunca hiç ilerlemedi"}
	st, srv, h, ck, base := bkSetup(t, prov)
	rr := do(t, h, "POST", base, `{}`, ck)
	m := jsonOf(t, rr.Body.String())
	if rr.Code != 200 || m["remote"] != false || !strings.Contains(m["remote_error"].(string), "ilerlemedi") || m["name"] == "" {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	srv.notifyWG.Wait()
	if !bkAuditHas(st, "backup.create", "admin", "") || !bkAuditHas(st, "backup.remote.failed", "admin", "yedek.example.com") {
		t.Fatal("backup stays a success, the failed copy is audited")
	}
}

func TestRestoreJobAPI(t *testing.T) {
	prov := &bkJobProv{}
	st, srv, h, ck, base := bkSetup(t, prov)
	rp := base + "/20260101000000.tar.gz/restore"
	if rr := do(t, h, "POST", rp, `{"confirm_domain":"baska.com"}`, ck); rr.Code != 400 || len(prov.starts) != 0 {
		t.Fatalf("the confirmation still applies: %d", rr.Code)
	}
	rr := do(t, h, "POST", rp, `{"confirm_domain":"yedek.example.com"}`, ck)
	if rr.Code != 202 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	prov.finish()
	waitUntil(t, "restore audited", func() bool { return bkAuditHas(st, "backup.restore", "admin", "20260101000000.tar.gz") })
	rr = do(t, h, "GET", base+"/job", "", ck)
	m := jsonOf(t, rr.Body.String())
	if rr.Code != 200 || m["steps"] == nil || m["job"].(map[string]any)["state"] != "done" || m["job"].(map[string]any)["kind"] != "restore" {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	// small restore answered within the wait
	prov2 := &bkJobProv{autoDone: true}
	_, srv2, h2, ck2, base2 := bkSetup(t, prov2)
	rr = do(t, h2, "POST", base2+"/20260101000000.tar.gz/restore", `{"confirm_domain":"yedek.example.com"}`, ck2)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"steps":["tamam"]`) {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	// single-file restore
	prov3 := &bkJobProv{autoDone: true}
	st3, srv3, h3, ck3, base3 := bkSetup(t, prov3)
	rr = do(t, h3, "POST", base3+"/20260101000000.tar.gz/restore-path", `{"path":"wp-content/a.jpg","confirm_domain":"yedek.example.com"}`, ck3)
	if rr.Code != 200 || prov3.starts[0].Job != "restore_path" || prov3.starts[0].Path != "wp-content/a.jpg" {
		t.Fatalf("%d %s %+v", rr.Code, rr.Body, prov3.starts)
	}
	srv.notifyWG.Wait()
	srv2.notifyWG.Wait()
	srv3.notifyWG.Wait()
	if !bkAuditHas(st3, "backup.restore_path", "admin", "wp-content/a.jpg") {
		t.Fatal("single-file restore audited")
	}
}

// The panel restarted while the agent worked: no watcher is left, but the agent's record is still readable.
func TestBackupJobReadableAfterPanelRestart(t *testing.T) {
	prov := &bkJobProv{}
	st, srv, h, ck, base := bkSetup(t, prov)
	if rr := do(t, h, "POST", base, `{}`, ck); rr.Code != 202 {
		t.Fatalf("%d", rr.Code)
	}
	prov.finish()
	srv.notifyWG.Wait()
	srv2 := New(st, prov) // a fresh panel process: no watcher memory
	h2 := srv2.Handler()
	rr := do(t, h2, "GET", base+"/job", "", ck)
	m := jsonOf(t, rr.Body.String())
	if rr.Code != 200 || m["job"].(map[string]any)["state"] != "done" || m["name"] != "20260101000000.tar.gz" {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
}

// Without job support (dry-run, or an old agent) the old synchronous behavior stays and the status route says so.
func TestBackupJobUnsupportedProviderKeepsSyncPath(t *testing.T) {
	fastBackupTimers(t)
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &fakeBackupProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if _, err := st.CreateSite("yedek.example.com", "wordpress", "active", 0, "", ""); err != nil {
		t.Fatal(err)
	}
	if rr := do(t, h, "POST", "/api/v1/sites/1/backups", `{}`, ck); rr.Code != 200 || len(prov.made) != 1 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "GET", "/api/v1/sites/1/backups/job", "", ck); rr.Code != 404 {
		t.Fatalf("%d", rr.Code)
	}
}

// A read-only token may look at a job but not start one.
func TestBackupJobStatusIsReadable(t *testing.T) {
	prov := &bkJobProv{}
	_, _, h, ck, base := bkSetup(t, prov)
	rr := do(t, h, "POST", "/api/v1/tokens", `{"name":"okur","scope":"read"}`, ck)
	var out struct{ Token string }
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	if r := bearer(h, "GET", base+"/job", "", out.Token); r.Code != 200 {
		t.Fatalf("read token: %d %s", r.Code, r.Body)
	}
	if r := bearer(h, "POST", base, `{}`, out.Token); r.Code != 403 {
		t.Fatalf("read token must not start a backup: %d", r.Code)
	}
}
