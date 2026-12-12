package agent

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/remote"
	"github.com/bektos/bektos/internal/sites"
)

// syncHost serialises a (non thread safe) fake host and lets a test see every command, the time left on its context,
// and hold a command back: the agent's goroutines and the test then do not race.
type syncHost struct {
	mu     sync.Mutex
	inner  Host
	seen   []string
	left   map[string]time.Duration // command -> what was left of its context's deadline when it started
	before func(ctx context.Context, cmd string)
	files  map[string]string // WriteFile target -> content, read back by `cat` (the job state files)
}

func newSync(inner Host) *syncHost {
	return &syncHost{inner: inner, left: map[string]time.Duration{}, files: map[string]string{}}
}

func (h *syncHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	if h.before != nil {
		h.before(ctx, c)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seen = append(h.seen, c)
	if d, ok := ctx.Deadline(); ok {
		h.left[c] = time.Until(d)
	}
	if name == "cat" && len(args) == 2 && strings.HasPrefix(args[1], backupJobDir) {
		if s, ok := h.files[args[1]]; ok {
			return strings.TrimSpace(s), nil
		}
		return "", errNo
	}
	return h.inner.Run(ctx, stdin, name, args...)
}

func (h *syncHost) WriteFile(p string, d []byte, m os.FileMode) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.files[p] = string(d)
	return h.inner.WriteFile(p, d, m)
}

func (h *syncHost) Remove(p string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.inner.Remove(p)
}

func (h *syncHost) saw(sub string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.seen {
		if strings.Contains(c, sub) {
			return true
		}
	}
	return false
}

func (h *syncHost) leftFor(sub string) (time.Duration, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c, d := range h.left {
		if strings.Contains(c, sub) {
			return d, true
		}
	}
	return 0, false
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("zaman aşımı: %s", what)
}

func wpHost() *syncHost {
	return newSync(newBX(true, wpListing))
}

func bxOf(h *syncHost) *bxHost { return h.inner.(*bxHost) }

// ---- (2) the operation's clock starts when the agent lock is held, not while the operation queues for it ----

// A backup queued behind another operation used to spend its own 3 hour allowance waiting: backupOpCtx was created
// before l.mu.Lock().
func TestBackupClockStartsAfterTheLock(t *testing.T) {
	const wait = 400 * time.Millisecond
	for _, tc := range []struct {
		name string
		run  func(l *Linux) error
		cmd  string // a command that only runs while the lock is held
	}{
		{"backup", func(l *Linux) error { _, e := l.Backup("ornek.com"); return e }, "tar --acls -czf"},
		{"create (scope)", func(l *Linux) error {
			_, e := l.BackupAdmin("ornek.com", sites.BackupOp{Op: "create", Scope: sites.BackupScopeFiles})
			return e
		}, "tar --acls -czf"},
		{"restore", func(l *Linux) error { _, e := l.Restore("ornek.com", "20200101000000.tar.gz"); return e }, "tar --acls --no-same-owner -xzf"},
		{"restore_path", func(l *Linux) error {
			_, e := l.BackupAdmin("ornek.com", sites.BackupOp{Op: "restore_path", Name: "20200101000000.tar.gz", Path: "index.php"})
			return e
		}, "tar --acls -czf"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := wpHost()
			l := &Linux{H: h}
			l.mu.Lock() // another operation is running
			errc := make(chan error, 1)
			go func() { errc <- tc.run(l) }()
			time.Sleep(wait)
			l.mu.Unlock()
			if err := <-errc; err != nil {
				t.Fatal(err)
			}
			left, ok := h.leftFor(tc.cmd)
			if !ok {
				t.Fatalf("%q never ran", tc.cmd)
			}
			if left < backupOpLimit-wait/2 {
				t.Fatalf("only %v of the %v allowance was left after queueing %v: the clock ran while waiting for the lock", left, backupOpLimit, wait)
			}
		})
	}
}

// ---- (5) a restore holds the agent lock only for what touches the live site ----

// Fetching a remote-only archive, listing it and checking its links happen before the lock is taken; nothing that
// touches the live site (safety backup, unpacking, swap) happens before.
func TestRestoreReadsArchiveBeforeTakingTheLock(t *testing.T) {
	h := wpHost()
	l := &Linux{H: h}
	l.mu.Lock() // another site's operation holds the agent lock
	errc := make(chan error, 1)
	go func() { _, e := l.Restore("ornek.com", "20200101000000.tar.gz"); errc <- e }()
	waitFor(t, "archive listing without the lock", func() bool { return h.saw("tar -tzf") })
	time.Sleep(50 * time.Millisecond)
	for _, live := range []string{"tar --acls -czf", "-xzf", "mv -T", "mv --"} {
		if h.saw(live) {
			t.Fatalf("%q ran before the lock was free", live)
		}
	}
	l.mu.Unlock()
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	if !h.saw("tar --acls -czf") || !h.saw("-xzf") {
		t.Fatalf("restore did not complete: %v", h.seen)
	}
}

// The archive is refused before the safety backup is taken (the link check moved ahead of it).
func TestRestoreRefusesBadArchiveBeforeSafetyBackup(t *testing.T) {
	h := wpHost()
	bxOf(h).failOn = "tar -tvzf"
	if _, err := (&Linux{H: h}).Restore("ornek.com", "20200101000000.tar.gz"); err == nil {
		t.Fatal("an archive whose links cannot be checked must be refused")
	}
	if h.saw("tar --acls -czf") {
		t.Fatalf("a safety backup was taken for an archive that was refused: %v", h.seen)
	}
}

// ---- (1) a host that truncates like the real Run ----

// capHost behaves like OSHost: Run keeps only a capBuf's worth and trims, RunLines streams everything.
type capHost struct{ *bkHost }

func (h capHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	out, err := h.bkHost.Run(ctx, stdin, name, args...)
	b := &capBuf{}
	_, _ = b.Write([]byte(out))
	return strings.TrimSpace(b.String()), err
}

func (h capHost) RunLines(ctx context.Context, name string, args []string, fn func(string) error) error {
	out, err := h.bkHost.Run(ctx, "", name, args...)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(out, "\n") {
		if e := fn(line); e != nil {
			return e
		}
	}
	return nil
}

// bigListing is more than 3 MiB of members with the given ones in the middle: beyond the first MiB Run keeps and far
// before the last 4 KiB it keeps.
// capHostX: capHost whose Run goes through the bx host (symlink/dir answers), still truncating like the real one.
type capHostX struct {
	capHost
	x *bxHost
}

func (h capHostX) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	out, err := h.x.Run(ctx, stdin, name, args...)
	b := &capBuf{}
	_, _ = b.Write([]byte(out))
	return strings.TrimSpace(b.String()), err
}

func (h capHostX) RunLines(ctx context.Context, name string, args []string, fn func(string) error) error {
	out, err := h.x.Run(ctx, "", name, args...)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(out, "\n") {
		if e := fn(line); e != nil {
			return e
		}
	}
	return nil
}

func bigListing(mid ...string) string {
	var sb strings.Builder
	for i := 0; i < 40000; i++ {
		if i == 20000 {
			for _, m := range mid {
				sb.WriteString(m + "\n")
			}
		}
		sb.WriteString("public/wp-content/uploads/2024/01/dosya-adi-epey-uzun-")
		sb.WriteString(strings.Repeat("0", 7))
		sb.WriteString(string(rune('a' + i%26)))
		sb.WriteString(".jpg\n")
	}
	return sb.String()
}

// The members the decisions depend on (db.sql, public/wp-config.php) come AFTER more than a MiB of listing: restore,
// the archive browser and the single-file restore must see them. Nothing in these paths may depend on a truncated
// command output.
func TestBackupPathsDoNotDependOnTruncatedOutput(t *testing.T) {
	listing := bigListing("db.sql", "public/wp-config.php", "public/index.php", "public/zz-mid.txt")
	if len(listing) < 2*runOutHead {
		t.Fatalf("fixture too small (%d)", len(listing))
	}
	probe := &bkHost{fakeHost: newFake(), wp: true, archives: "20200101000000.tar.gz", listing: listing}
	if got, _ := (capHost{probe}).Run(context.Background(), "", "tar", "-tzf", "x"); strings.Contains(got, "db.sql") || strings.Contains(got, "zz-mid.txt") {
		t.Fatal("the fixture must reproduce the real truncation (db.sql lies beyond the kept head and tail)")
	}
	mk := func() *Linux {
		x := newBX(true, listing)
		return &Linux{H: capHostX{capHost{x.bkHost}, x}}
	}
	if _, err := mk().Restore("ornek.com", "20200101000000.tar.gz"); err != nil {
		t.Fatalf("restore of a big good archive: %v", err)
	}
	res, err := mk().BackupAdmin("ornek.com", sites.BackupOp{Op: "entries", Name: "20200101000000.tar.gz"})
	if err != nil || res.Scope != sites.BackupScopeAll {
		t.Fatalf("entries must see db.sql and public/ in a big archive: %+v %v", res, err)
	}
	if _, err := mk().BackupAdmin("ornek.com", sites.BackupOp{Op: "restore_path", Name: "20200101000000.tar.gz", Path: "zz-mid.txt"}); err != nil {
		t.Fatalf("restore_path must find a member in the middle of a big listing: %v", err)
	}
}

// ---- (4) jobs ----

func startJob(t *testing.T, l *Linux, op sites.BackupOp) *sites.BackupJob {
	t.Helper()
	op.Op = "job_start"
	res, err := l.BackupAdmin("ornek.com", op)
	if err != nil || res.Job == nil {
		t.Fatalf("job_start %+v: %+v %v", op, res, err)
	}
	return res.Job
}

func statusOf2(t *testing.T, l *Linux, op sites.BackupOp) *sites.BackupJob {
	t.Helper()
	op.Op = "job_status"
	res, err := l.BackupAdmin("ornek.com", op)
	if err != nil || res.Job == nil {
		t.Fatalf("job_status: %+v %v", res, err)
	}
	return res.Job
}

func TestBackupJobRunsAndKeepsItsResult(t *testing.T) {
	old := backupJobDir
	backupJobDir = "/var/lib/bektos/test-jobs"
	defer func() { backupJobDir = old }()
	h := wpHost()
	l := &Linux{H: h}
	l.mu.Lock() // make the job wait, so "running" can be observed
	j := startJob(t, l, sites.BackupOp{Job: sites.BackupJobBackup, Scope: "all"})
	if j.State != "running" || !sites.ValidBackupJobID(j.ID) || j.Kind != "backup" || !strings.Contains(j.Step, "sırada") {
		t.Fatalf("a queued job says so: %+v", j)
	}
	if s := statusOf2(t, l, sites.BackupOp{}); s.ID != j.ID || s.State != "running" {
		t.Fatalf("status while queued: %+v", s)
	}
	l.mu.Unlock()
	l.bkj.wait()
	s := statusOf2(t, l, sites.BackupOp{JobID: j.ID})
	if s.State != "done" || s.Backup == nil || !ValidBackupName(s.Backup.Name) || s.Finished == nil || s.Error != "" {
		t.Fatalf("finished job: %+v", s)
	}
	// the state was written to a file (root only) so that it survives an agent restart
	file := bkJobFile("ornek.com", "main")
	if h.files[file] == "" || !strings.Contains(h.files[file], j.ID) || !strings.Contains(h.files[file], `"done"`) {
		t.Fatalf("state file: %q", h.files[file])
	}
	if !h.saw("install -d -m 0700 -o root -g root " + backupJobDir) {
		t.Fatal("state directory must be root only")
	}
	if m := bxOf(h).fakeHost.modes[file]; m != 0o600 {
		t.Fatalf("state file mode %v", m)
	}
	// a job id the agent no longer holds answers "none", never somebody else's result
	if s := statusOf2(t, l, sites.BackupOp{JobID: "0123456789abcdef"}); s.State != "none" {
		t.Fatalf("unknown id: %+v", s)
	}
}

func TestBackupJobFailureIsReadable(t *testing.T) {
	h := wpHost()
	bxOf(h).failOn = "mysqldump"
	l := &Linux{H: h}
	startJob(t, l, sites.BackupOp{Job: sites.BackupJobBackup})
	l.bkj.wait()
	s := statusOf2(t, l, sites.BackupOp{})
	if s.State != "failed" || !strings.Contains(s.Error, "veritabanı dökümü") || s.Backup != nil {
		t.Fatalf("%+v", s)
	}
}

// What the panel sees is the same restore, with its steps.
func TestRestoreJobReturnsSteps(t *testing.T) {
	h := wpHost()
	l := &Linux{H: h}
	startJob(t, l, sites.BackupOp{Job: sites.BackupJobRestore, Name: "20200101000000.tar.gz"})
	l.bkj.wait()
	s := statusOf2(t, l, sites.BackupOp{})
	if s.State != "done" || len(s.Steps) == 0 || !strings.Contains(strings.Join(s.Steps, "|"), "dosyalar geri yüklendi") {
		t.Fatalf("%+v", s)
	}
	startJob(t, l, sites.BackupOp{Job: sites.BackupJobRestorePath, Name: "20200101000000.tar.gz", Path: "index.php"})
	l.bkj.wait()
	if s := statusOf2(t, l, sites.BackupOp{}); s.State != "done" || s.Kind != "restore_path" || len(s.Steps) == 0 {
		t.Fatalf("%+v", s)
	}
}

func TestBackupJobAttachAndRefuse(t *testing.T) {
	h := wpHost()
	l := &Linux{H: h}
	l.mu.Lock()
	a := startJob(t, l, sites.BackupOp{Job: sites.BackupJobBackup, Scope: "files"})
	b := startJob(t, l, sites.BackupOp{Job: sites.BackupJobBackup, Scope: "files"}) // a retry, a reloaded page
	if a.ID != b.ID {
		t.Fatalf("the same operation must attach to the running job: %s != %s", a.ID, b.ID)
	}
	if _, err := l.BackupAdmin("ornek.com", sites.BackupOp{Op: "job_start", Job: sites.BackupJobRestore, Name: "20200101000000.tar.gz"}); err == nil || !strings.Contains(err.Error(), "sürüyor") {
		t.Fatalf("another operation on a busy site must be refused with the reason: %v", err)
	}
	if _, err := l.BackupAdmin("ornek.com", sites.BackupOp{Op: "job_start", Job: sites.BackupJobBackup, Scope: "all"}); err == nil {
		t.Fatal("a different scope is a different operation")
	}
	l.mu.Unlock()
	l.bkj.wait()
	if c := startJob(t, l, sites.BackupOp{Job: sites.BackupJobBackup, Scope: "files"}); c.ID == a.ID {
		t.Fatal("a finished job is not reused")
	}
	l.bkj.wait()
	// the finished job of the first run is gone from the slot now: its id no longer answers
	if s := statusOf2(t, l, sites.BackupOp{JobID: a.ID}); s.State != "none" {
		t.Fatalf("replaced job: %+v", s)
	}
}

func TestBackupJobValidatesEverything(t *testing.T) {
	l := &Linux{H: wpHost()}
	for _, op := range []sites.BackupOp{
		{Op: "job_start"},
		{Op: "job_start", Job: "rm"},
		{Op: "job_start", Job: sites.BackupJobBackup, Scope: "x; rm -rf /"},
		{Op: "job_start", Job: sites.BackupJobRestore, Name: "../../etc/passwd"},
		{Op: "job_start", Job: sites.BackupJobRestorePath, Name: "20200101000000.tar.gz", Path: "../x"},
		{Op: "job_start", Job: sites.BackupJobUpload, Name: "x"},
		{Op: "job_status", Job: "restore"},
		{Op: "job_status", JobID: "../../etc"},
	} {
		if _, err := l.BackupAdmin("ornek.com", op); err == nil {
			t.Errorf("%+v must be refused", op)
		}
	}
	if _, err := l.BackupAdmin("../x", sites.BackupOp{Op: "job_status"}); err == nil {
		t.Error("bad domain")
	}
	// no such site: answered at once, no job
	h := wpHost()
	bxOf(h).failOn = "test -d /srv/sites/yok.com"
	if _, err := (&Linux{H: h}).BackupAdmin("yok.com", sites.BackupOp{Op: "job_start", Job: sites.BackupJobBackup}); err == nil || !strings.Contains(err.Error(), "bulunamadı") {
		t.Fatalf("%v", err)
	}
}

// A job that was running when the agent died is reported as interrupted, never as "no such job" and never as running.
func TestBackupJobSurvivesAgentRestartAsInterrupted(t *testing.T) {
	h := wpHost()
	l := &Linux{H: h}
	l.mu.Lock() // freeze the job as "running"
	j := startJob(t, l, sites.BackupOp{Job: sites.BackupJobRestore, Name: "20200101000000.tar.gz"})
	waitFor(t, "state file written", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.files[bkJobFile("ornek.com", "main")] != "" })
	// "restart": a new agent process with the same disk
	l2 := &Linux{H: h}
	s := statusOf2(t, l2, sites.BackupOp{JobID: j.ID})
	if s.State != "failed" || !strings.Contains(s.Error, "yeniden başladı") || s.ID != j.ID {
		t.Fatalf("interrupted job: %+v", s)
	}
	if again := statusOf2(t, l2, sites.BackupOp{}); again.State != "failed" {
		t.Fatalf("stays failed: %+v", again)
	}
	l.mu.Unlock()
	l.bkj.wait()
	// and a finished job read after a restart is still the finished job
	l3 := &Linux{H: h}
	if s := statusOf2(t, l3, sites.BackupOp{}); s.ID != j.ID || (s.State != "done" && s.State != "failed") {
		t.Fatalf("%+v", s)
	}
	if st := statusOf2(t, &Linux{H: newSync(newFake())}, sites.BackupOp{}); st.State != "none" {
		t.Fatalf("nothing stored: %+v", st)
	}
}

// A panic inside the work must end the job as failed and release the agent lock.
func TestBackupJobPanicFailsAndReleasesLock(t *testing.T) {
	h := wpHost()
	h.before = func(_ context.Context, c string) {
		if strings.HasPrefix(c, "mysqldump") {
			panic("boom")
		}
	}
	l := &Linux{H: h}
	startJob(t, l, sites.BackupOp{Job: sites.BackupJobBackup})
	l.bkj.wait()
	if s := statusOf2(t, l, sites.BackupOp{}); s.State != "failed" || !strings.Contains(s.Error, "beklenmeyen") {
		t.Fatalf("%+v", s)
	}
	if !l.mu.TryLock() {
		t.Fatal("the agent lock stayed held after a panic")
	}
	l.mu.Unlock()
}

// The job keeps going when nobody asks about it (the connection that started it is long gone).
func TestBackupJobDoesNotNeedAWatcher(t *testing.T) {
	h := wpHost()
	l := &Linux{H: h}
	startJob(t, l, sites.BackupOp{Job: sites.BackupJobBackup})
	waitFor(t, "the archive is published without any status call", func() bool { return h.saw("mv -- ") })
	l.bkj.wait()
}

// ---- (3) the remote copy is cut by silence, not by a fixed ceiling ----

func TestIdleContext(t *testing.T) {
	ctx, touch, cancel := idleContext(context.Background(), 150*time.Millisecond)
	defer cancel()
	for i := 0; i < 8; i++ { // 8 x 60 ms = 480 ms: three idle windows, never silent for one
		time.Sleep(60 * time.Millisecond)
		touch()
		if ctx.Err() != nil {
			t.Fatalf("cut while it kept moving (after %d touches)", i)
		}
	}
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("silence did not end the context")
	}
	// cancel() is safe after the timer fired and stops the timer otherwise
	c2, _, cancel2 := idleContext(context.Background(), time.Hour)
	cancel2()
	if c2.Err() == nil {
		t.Fatal("cancel must cancel")
	}
}

// trickleStore reads the body in small pieces with pauses (a slow link that keeps moving), or not at all (a stuck one).
type trickleStore struct {
	*memObjStore
	pieces int
	pause  time.Duration
}

func (s *trickleStore) Put(ctx context.Context, k string, r io.Reader, size int64) error {
	buf := make([]byte, 1)
	for i := 0; i < s.pieces; i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.pause):
		}
		if _, err := r.Read(buf); err != nil {
			return err
		}
	}
	return s.memObjStore.Put(ctx, k, r, size)
}

func uploadFixture(t *testing.T, st remote.ObjectStore) *remote.Remote {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "ornek.com"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ornek.com", "20200101000000.tar.gz"), []byte(strings.Repeat("veri", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	return &remote.Remote{Store: st, Cfg: remote.Config{Keep: 3}, Dir: dir}
}

// An upload that takes many times the idle limit but keeps moving is not cut; with a fixed ceiling (the old 3 hour
// backupOpLimit, here the idle limit) it would have been.
func TestUploadThatKeepsMovingOutlivesTheIdleLimit(t *testing.T) {
	old := uploadIdleLimit
	uploadIdleLimit = 200 * time.Millisecond
	defer func() { uploadIdleLimit = old }()
	r := uploadFixture(t, &trickleStore{memObjStore: &memObjStore{objs: map[string][]byte{}}, pieces: 12, pause: 60 * time.Millisecond}) // 720 ms in all
	// the store only reads one byte per piece; the wrapper reports each read
	if err := runUpload(r, "ornek.com", "20200101000000.tar.gz"); err != nil {
		t.Fatalf("a transfer that keeps moving must finish: %v", err)
	}
}

func TestUploadThatStopsMovingIsCutByTheIdleLimit(t *testing.T) {
	old := uploadIdleLimit
	uploadIdleLimit = 150 * time.Millisecond
	defer func() { uploadIdleLimit = old }()
	r := uploadFixture(t, &trickleStore{memObjStore: &memObjStore{objs: map[string][]byte{}}, pieces: 3, pause: time.Hour}) // never reads
	start := time.Now()
	err := runUpload(r, "ornek.com", "20200101000000.tar.gz")
	if err == nil || !strings.Contains(err.Error(), "ilerlemedi") {
		t.Fatalf("want the idle explanation, got %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("took %v", time.Since(start))
	}
}

// The remote copy has its own slot: it neither waits for nor blocks a backup/restore of the same site, and a missing
// remote setting or archive is answered at once.
func TestUploadJobHasItsOwnSlot(t *testing.T) {
	l := remoteLinux(t)
	l.H = wpHost()
	if _, err := l.BackupAdmin("ornek.com", sites.BackupOp{Op: "job_start", Job: sites.BackupJobUpload, Name: "20200101000000.tar.gz"}); err == nil || !strings.Contains(err.Error(), "ayarlı değil") {
		t.Fatalf("no remote configured: %v", err)
	}
	if _, err := l.Remote(sites.RemoteOp{Op: "set", Config: remoteForm("")}); err != nil {
		t.Fatal(err)
	}
	l.mu.Lock() // a restore of the same site is queued/running
	r := startJob(t, l, sites.BackupOp{Job: sites.BackupJobRestore, Name: "20200101000000.tar.gz"})
	u := startJob(t, l, sites.BackupOp{Job: sites.BackupJobUpload, Name: "20200101000000.tar.gz"})
	if u.ID == r.ID || u.Kind != "upload" {
		t.Fatalf("separate jobs: %+v %+v", r, u)
	}
	l.bkj.mu.Lock()
	d := l.bkj.done
	l.bkj.mu.Unlock()
	<-d // the upload job ended on its own (the archive is not on this test machine's disk), without the agent lock
	us := statusOf2(t, l, sites.BackupOp{Job: sites.BackupJobUpload})
	if us.State != "failed" || us.Error == "" {
		t.Fatalf("the upload job reports its own outcome: %+v", us)
	}
	if ms := statusOf2(t, l, sites.BackupOp{}); ms.ID != r.ID || ms.State != "running" {
		t.Fatalf("the restore slot is untouched: %+v", ms)
	}
	l.mu.Unlock()
	l.bkj.wait()
}

// The job ops over the real agent protocol (unix socket, JSON): the job and its result survive the encoding, the panel
// client says it supports jobs, and the agent still validates what it receives.
func TestBackupJobOverTheSocket(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "bkj") // unix socket paths are short on macOS
	if err != nil {
		t.Skip("geçici dizin yok")
	}
	defer os.RemoveAll(dir)
	ln, err := net.Listen("unix", filepath.Join(dir, "a.sock"))
	if err != nil {
		t.Skipf("unix socket: %v", err)
	}
	defer ln.Close()
	l := &Linux{H: wpHost()}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go handle(c, l)
		}
	}()
	c := Client{Socket: filepath.Join(dir, "a.sock")}
	if !c.SupportsBackupJobs() {
		t.Fatal("the agent client must announce job support: the panel falls back to the synchronous calls otherwise")
	}
	res, err := c.BackupAdmin("ornek.com", sites.BackupOp{Op: "job_start", Job: sites.BackupJobBackup, Scope: "files"})
	if err != nil || res.Job == nil || res.Job.State != "running" || res.Job.Scope != "files" {
		t.Fatalf("%+v %v", res, err)
	}
	l.bkj.wait()
	res, err = c.BackupAdmin("ornek.com", sites.BackupOp{Op: "job_status", JobID: res.Job.ID})
	if err != nil || res.Job == nil || res.Job.State != "done" || res.Job.Backup == nil || !ValidBackupName(res.Job.Backup.Name) || res.Job.Finished == nil {
		t.Fatalf("%+v %v", res.Job, err)
	}
	if _, err := c.BackupAdmin("ornek.com", sites.BackupOp{Op: "job_start", Job: "rm -rf"}); err == nil {
		t.Fatal("the agent must refuse an unknown job kind")
	}
}
