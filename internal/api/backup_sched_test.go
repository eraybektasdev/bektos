package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// schedProv records the backup operations the API asks for; everything else is dry-run.
type schedProv struct {
	sites.DryRun
	plain    []string // Backup(domain) calls
	ops      []string // "<domain> <op> <scope|name|keep>"
	local    int      // how many local archives Backups() reports
	failFor  string   // domain whose backups fail
	body     string   // download payload
	shortBy  int      // BackupOpen promises this many bytes more than it delivers
	openErr  error
	setKeep  int
	adminErr error
}

func (p *schedProv) Backup(d string) (sites.BackupInfo, error) {
	if d == p.failFor {
		return sites.BackupInfo{}, fmt.Errorf("disk dolu")
	}
	p.plain = append(p.plain, d)
	return sites.BackupInfo{Name: "20260101000000.tar.gz", Scope: "all"}, nil
}
func (p *schedProv) Backups(d string) ([]sites.BackupInfo, error) {
	var out []sites.BackupInfo
	for i := 0; i < p.local; i++ {
		out = append(out, sites.BackupInfo{Name: fmt.Sprintf("2026010100000%d.tar.gz", i), Local: true})
	}
	return out, nil
}
func (p *schedProv) BackupAdmin(d string, op sites.BackupOp) (sites.BackupResult, error) {
	if p.adminErr != nil && op.Op != "set_keep" {
		return sites.BackupResult{}, p.adminErr
	}
	switch op.Op {
	case "create":
		if d == p.failFor {
			return sites.BackupResult{}, fmt.Errorf("disk dolu")
		}
		p.ops = append(p.ops, d+" create "+op.Scope)
		return sites.BackupResult{Backup: &sites.BackupInfo{Name: "20260101000001" + sites.BackupSuffix(op.Scope) + ".tar.gz", Scope: op.Scope}}, nil
	case "set_keep":
		p.setKeep = op.Keep
		p.ops = append(p.ops, fmt.Sprintf("%s set_keep %d", d, op.Keep))
		return sites.BackupResult{Keep: op.Keep}, nil
	case "entries":
		p.ops = append(p.ops, d+" entries "+op.Name+" "+op.Path)
		return sites.BackupResult{Scope: "all", Entries: []sites.BackupEntry{{Name: "wp-content", Dir: true}, {Name: "index.php"}}}, nil
	case "restore_path":
		p.ops = append(p.ops, d+" restore_path "+op.Name+" "+op.Path)
		return sites.BackupResult{Steps: []string{"geri yüklendi: " + op.Path}}, nil
	}
	return sites.BackupResult{}, fmt.Errorf("bilinmeyen")
}
func (p *schedProv) BackupOpen(d, n string) (io.ReadCloser, int64, error) {
	if p.openErr != nil {
		return nil, 0, p.openErr
	}
	p.ops = append(p.ops, d+" open "+n)
	return io.NopCloser(strings.NewReader(p.body)), int64(len(p.body) + p.shortBy), nil
}

type schedEnv struct {
	t    *testing.T
	st   *store.Store
	srv  *Server
	h    http.Handler
	prov *schedProv
	ck   []*http.Cookie
}

// sites: 1 wp.example.com (wordpress), 2 app.example.com (nextjs), 3 stat.example.com (static)
func newSchedEnv(t *testing.T) *schedEnv {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	prov := &schedProv{body: "ARCHIVE-BYTES"}
	srv := New(st, prov)
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	for _, b := range []string{`{"domain":"wp.example.com","kind":"wordpress","admin_email":"a@b.com"}`, `{"domain":"app.example.com","kind":"nextjs","repo_url":"https://github.com/a/b"}`, `{"domain":"stat.example.com","kind":"static"}`} {
		if rr := do(t, h, "POST", "/api/v1/sites", b, ck); rr.Code != 201 {
			t.Fatalf("site: %d %s", rr.Code, rr.Body)
		}
	}
	return &schedEnv{t: t, st: st, srv: srv, h: h, prov: prov, ck: ck}
}

func (e *schedEnv) do(m, p, body string) (int, string) {
	rr := do(e.t, e.h, m, p, body, e.ck)
	return rr.Code, rr.Body.String()
}

func mustJSON(t *testing.T, body string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(body), v); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
}

func (e *schedEnv) token(body string) string {
	rr := do(e.t, e.h, "POST", "/api/v1/tokens", body, e.ck)
	var out struct{ Token string }
	decodeInto(e.t, rr.Body, &out)
	if out.Token == "" {
		e.t.Fatalf("token: %d %s", rr.Code, rr.Body)
	}
	return out.Token
}

func TestBackupScheduleDefaultsAndRoundTrip(t *testing.T) {
	e := newSchedEnv(t)
	e.srv.AutoBackup = true
	code, body := e.do("GET", "/api/v1/sites/1/backups/schedule", "")
	var v scheduleView
	mustJSON(t, body, &v)
	if code != 200 || v.Configured || v.Enabled || !v.GlobalAuto || v.Freq != "daily" || v.Keep != 7 || v.Scope != "all" || v.NextRun != nil {
		t.Fatalf("default view: %d %s", code, body)
	}
	put := `{"enabled":true,"freq":"weekly","weekday":1,"hour":2,"minute":30,"scope":"files","keep":14}`
	code, body = e.do("PUT", "/api/v1/sites/1/backups/schedule", put)
	if code != 200 {
		t.Fatalf("put: %d %s", code, body)
	}
	mustJSON(t, body, &v)
	if !v.Configured || !v.Enabled || v.Freq != "weekly" || v.Weekday != 1 || v.Hour != 2 || v.Minute != 30 || v.Scope != "files" || v.Keep != 14 || v.NextRun == nil || !v.NextRun.After(time.Now()) {
		t.Fatalf("saved view: %s", body)
	}
	if e.prov.setKeep != 14 {
		t.Fatalf("retention must reach the agent first: %v", e.prov.ops)
	}
	if sc, err := e.st.BackupScheduleOf(1); err != nil || sc.Keep != 14 || sc.LastRun.IsZero() {
		t.Fatalf("stored: %+v %v", sc, err)
	}
	if a, _ := e.st.ListAuditLike("backup.schedule", 5); len(a) != 1 || !strings.Contains(a[0].Detail, "wp.example.com") || !strings.Contains(a[0].Detail, "saklama=14") {
		t.Fatalf("audit: %+v", a)
	}
	// turning it off keeps the retention and records an audit line
	if code, body = e.do("PUT", "/api/v1/sites/1/backups/schedule", `{"enabled":false,"freq":"weekly","weekday":1,"hour":2,"scope":"files","keep":14}`); code != 200 || strings.Contains(body, `"next_run"`) {
		t.Fatalf("off: %d %s", code, body)
	}
	if a, _ := e.st.ListAuditLike("backup.schedule", 5); len(a) != 2 || !strings.Contains(a[0].Detail, "kapalı") {
		t.Fatalf("audit off: %+v", a)
	}
}

func TestBackupScheduleValidation(t *testing.T) {
	e := newSchedEnv(t)
	bad := map[string]string{
		"freq":      `{"enabled":true,"freq":"monthly","keep":7}`,
		"every":     `{"enabled":true,"freq":"hourly","every":5,"keep":7}`,
		"hour":      `{"enabled":true,"freq":"daily","hour":25,"keep":7}`,
		"minute":    `{"enabled":true,"freq":"daily","minute":60,"keep":7}`,
		"weekday":   `{"enabled":true,"freq":"weekly","weekday":9,"keep":7}`,
		"keep low":  `{"enabled":true,"freq":"daily","keep":0}`,
		"keep high": `{"enabled":true,"freq":"daily","keep":61}`,
		"scope":     `{"enabled":true,"freq":"daily","scope":"x","keep":7}`,
		"unknown":   `{"enabled":true,"freq":"daily","keep":7,"evil":1}`,
		"not json":  `nope`,
	}
	for name, b := range bad {
		if code, body := e.do("PUT", "/api/v1/sites/1/backups/schedule", b); code != 400 {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
	if len(e.prov.ops) != 0 {
		t.Fatalf("an invalid request must not reach the agent: %v", e.prov.ops)
	}
	// database-only needs a database
	if code, _ := e.do("PUT", "/api/v1/sites/2/backups/schedule", `{"enabled":true,"freq":"daily","scope":"db","keep":7}`); code != 400 {
		t.Fatalf("db scope on an app: %d", code)
	}
	if code, _ := e.do("PUT", "/api/v1/sites/3/backups/schedule", `{"enabled":true,"freq":"daily","scope":"db","keep":7}`); code != 400 {
		t.Fatalf("db scope on a static site: %d", code)
	}
	if code, _ := e.do("PUT", "/api/v1/sites/2/backups/schedule", `{"enabled":true,"freq":"hourly","every":2,"scope":"files","keep":7}`); code != 200 {
		t.Fatalf("files scope on an app: %d", code)
	}
	if code, _ := e.do("PUT", "/api/v1/sites/99/backups/schedule", `{"enabled":true,"freq":"daily","keep":7}`); code != 404 {
		t.Fatalf("unknown site: %d", code)
	}
	if code, _ := e.do("GET", "/api/v1/sites/abc/backups/schedule", ""); code != 400 {
		t.Fatalf("bad id: %d", code)
	}
}

func TestBackupScheduleLoweringKeepNeedsConfirmation(t *testing.T) {
	e := newSchedEnv(t)
	e.prov.local = 6
	put := `{"enabled":true,"freq":"daily","hour":3,"keep":3}`
	code, body := e.do("PUT", "/api/v1/sites/1/backups/schedule", put)
	if code != 409 || !strings.Contains(body, `"confirm_required":"prune"`) || !strings.Contains(body, `"will_delete":3`) {
		t.Fatalf("must ask first: %d %s", code, body)
	}
	if _, err := e.st.BackupScheduleOf(1); err == nil || len(e.prov.ops) != 0 {
		t.Fatal("nothing may change before the caller confirms")
	}
	code, body = e.do("PUT", "/api/v1/sites/1/backups/schedule", `{"enabled":true,"freq":"daily","hour":3,"keep":3,"confirm_prune":true}`)
	if code != 200 || e.prov.setKeep != 3 {
		t.Fatalf("confirmed: %d %s", code, body)
	}
	// enough room: no question
	e.prov.local = 2
	if code, _ := e.do("PUT", "/api/v1/sites/1/backups/schedule", put); code != 200 {
		t.Fatalf("no excess: %d", code)
	}
}

func TestBackupScheduleAgentFailureStoresNothing(t *testing.T) {
	e := newSchedEnv(t)
	e.prov.adminErr = nil
	// make set_keep fail via a provisioner that errors
	bad := &schedProvKeepFail{schedProv: e.prov}
	e.srv.prov = bad
	if code, body := e.do("PUT", "/api/v1/sites/1/backups/schedule", `{"enabled":true,"freq":"daily","keep":7}`); code != 500 {
		t.Fatalf("%d %s", code, body)
	}
	if _, err := e.st.BackupScheduleOf(1); err == nil {
		t.Fatal("the schedule must not be stored when the agent refused the retention")
	}
}

type schedProvKeepFail struct{ *schedProv }

func (p *schedProvKeepFail) BackupAdmin(d string, op sites.BackupOp) (sites.BackupResult, error) {
	if op.Op == "set_keep" {
		return sites.BackupResult{}, fmt.Errorf("yazılamadı")
	}
	return p.schedProv.BackupAdmin(d, op)
}

func TestCreateBackupScope(t *testing.T) {
	e := newSchedEnv(t)
	for _, c := range []struct {
		site, body string
		code       int
	}{
		{"1", `{}`, 200}, {"1", `{"scope":"all"}`, 200}, {"1", `{"scope":"files"}`, 200}, {"1", `{"scope":"db"}`, 200},
		{"1", `{"scope":"x"}`, 400}, {"1", `{"scope":"db","evil":1}`, 400}, {"2", `{"scope":"db"}`, 400}, {"3", `{"scope":"db"}`, 400}, {"3", `{"scope":"files"}`, 200},
	} {
		if code, body := e.do("POST", "/api/v1/sites/"+c.site+"/backups", c.body); code != c.code {
			t.Errorf("site %s %q: %d %s", c.site, c.body, code, body)
		}
	}
	if strings.Join(e.prov.plain, ",") != "wp.example.com,wp.example.com" { // {} and "all" use the plain call
		t.Errorf("plain: %v", e.prov.plain)
	}
	if got := strings.Join(e.prov.ops, ";"); got != "wp.example.com create files;wp.example.com create db;stat.example.com create files" {
		t.Errorf("ops: %s", got)
	}
	_, body := e.do("POST", "/api/v1/sites/1/backups", `{"scope":"db"}`)
	if !strings.Contains(body, `"scope":"db"`) || !strings.Contains(body, "-db.tar.gz") {
		t.Errorf("response must carry the scope: %s", body)
	}
	// a read-only token cannot create a scoped backup either
	tok := e.token(`{"name":"okur","scope":"read"}`)
	if rr := bearer(e.h, "POST", "/api/v1/sites/1/backups", `{"scope":"files"}`, tok); rr.Code != 403 {
		t.Errorf("read token: %d", rr.Code)
	}
}

func TestBackupFilesAndRestorePath(t *testing.T) {
	e := newSchedEnv(t)
	base := "/api/v1/sites/1/backups/20260101000000.tar.gz"
	code, body := e.do("GET", base+"/files?path=wp-content/uploads", "")
	if code != 200 || !strings.Contains(body, `"wp-content"`) || !strings.Contains(body, `"scope":"all"`) {
		t.Fatalf("files: %d %s", code, body)
	}
	if e.prov.ops[len(e.prov.ops)-1] != "wp.example.com entries 20260101000000.tar.gz wp-content/uploads" {
		t.Fatalf("op: %v", e.prov.ops)
	}
	for _, q := range []string{"?path=../etc", "?path=a//b", "?path=%2Fetc", "?path=a%00b"} {
		if code, _ := e.do("GET", base+"/files"+q, ""); code != 400 {
			t.Errorf("%s: %d", q, code)
		}
	}
	if code, _ := e.do("GET", "/api/v1/sites/1/backups/evil.tar.gz/files", ""); code != 400 {
		t.Errorf("bad name: %d", code)
	}

	n := len(e.prov.ops)
	rp := base + "/restore-path"
	for name, b := range map[string]string{
		"no confirm":    `{"path":"index.php"}`,
		"wrong confirm": `{"path":"index.php","confirm_domain":"baska.com"}`,
		"no path":       `{"confirm_domain":"wp.example.com"}`,
		"traversal":     `{"path":"../../etc/passwd","confirm_domain":"wp.example.com"}`,
		"glob":          `{"path":"wp-content/*","confirm_domain":"wp.example.com"}`,
		"unknown field": `{"path":"a","confirm_domain":"wp.example.com","x":1}`,
	} {
		if code, _ := e.do("POST", rp, b); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if len(e.prov.ops) != n {
		t.Fatalf("a refused request reached the agent: %v", e.prov.ops[n:])
	}
	code, body = e.do("POST", rp, `{"path":"wp-content/uploads/a.jpg","confirm_domain":"WP.example.com"}`)
	if code != 200 || !strings.Contains(body, "geri yüklendi") {
		t.Fatalf("restore: %d %s", code, body)
	}
	if e.prov.ops[len(e.prov.ops)-1] != "wp.example.com restore_path 20260101000000.tar.gz wp-content/uploads/a.jpg" {
		t.Fatalf("op: %v", e.prov.ops)
	}
	if a, _ := e.st.ListAuditLike("backup.restore_path", 5); len(a) != 1 || !strings.Contains(a[0].Detail, "wp-content/uploads/a.jpg") {
		t.Fatalf("audit: %+v", a)
	}
	// apps have no single-file restore
	if code, _ := e.do("POST", "/api/v1/sites/2/backups/20260101000000.tar.gz/restore-path", `{"path":"a","confirm_domain":"app.example.com"}`); code != 400 {
		t.Errorf("app site: %d", code)
	}
	// a static site does
	if code, _ := e.do("POST", "/api/v1/sites/3/backups/20260101000000.tar.gz/restore-path", `{"path":"index.html","confirm_domain":"stat.example.com"}`); code != 200 {
		t.Errorf("static site: %d", code)
	}
	// suspended sites are refused
	if code, _ := e.do("POST", "/api/v1/sites/1/suspend", `{}`); code != 200 {
		t.Fatalf("suspend: %d", code)
	}
	if code, _ := e.do("POST", rp, `{"path":"index.php","confirm_domain":"wp.example.com"}`); code != 400 {
		t.Errorf("suspended: %d", code)
	}
	// a read-only token may browse but not restore
	tok := e.token(`{"name":"okur","scope":"read"}`)
	if rr := bearer(e.h, "GET", base+"/files", "", tok); rr.Code != 200 {
		t.Errorf("read token browse: %d", rr.Code)
	}
	if rr := bearer(e.h, "POST", rp, `{"path":"index.php","confirm_domain":"wp.example.com"}`, tok); rr.Code != 403 {
		t.Errorf("read token restore: %d", rr.Code)
	}
	// a token limited to the files resource cannot touch backups at all
	ft := e.token(`{"name":"dosya","scope":"custom","perms":{"files":"write"}}`)
	if rr := bearer(e.h, "GET", base+"/files", "", ft); rr.Code != 403 {
		t.Errorf("files-only token: %d", rr.Code)
	}
	// a token with backups:write on a different site is stopped by the site limit
	st := e.token(`{"name":"site2","scope":"custom","perms":{"backups":"write"},"sites":[2]}`)
	if rr := bearer(e.h, "POST", rp, `{"path":"index.php","confirm_domain":"wp.example.com"}`, st); rr.Code != 403 {
		t.Errorf("site-limited token: %d", rr.Code)
	}
	if rr := bearer(e.h, "PUT", "/api/v1/sites/1/backups/schedule", `{"enabled":true,"freq":"daily","keep":7}`, st); rr.Code != 403 {
		t.Errorf("site-limited token schedule: %d", rr.Code)
	}
}

func TestBackupDownload(t *testing.T) {
	e := newSchedEnv(t)
	url := "/api/v1/sites/1/backups/20260101000000.tar.gz/download"
	rr := do(t, e.h, "GET", url, "", e.ck)
	if rr.Code != 200 || rr.Body.String() != "ARCHIVE-BYTES" {
		t.Fatalf("%d %q", rr.Code, rr.Body)
	}
	hd := rr.Header()
	if hd.Get("Content-Type") != "application/gzip" || hd.Get("Content-Length") != "13" || hd.Get("Cache-Control") != "no-store" ||
		!strings.Contains(hd.Get("Content-Disposition"), "attachment") || !strings.Contains(hd.Get("Content-Disposition"), "wp.example.com-20260101000000.tar.gz") {
		t.Fatalf("headers: %v", hd)
	}
	if a, _ := e.st.ListAuditLike("backup.download", 5); len(a) != 1 || !strings.Contains(a[0].Detail, "20260101000000.tar.gz") {
		t.Fatalf("audit: %+v", a)
	}
	if code, _ := e.do("GET", "/api/v1/sites/1/backups/evil.tar.gz/download", ""); code != 400 {
		t.Fatalf("bad name: %d", code)
	}
	// the archive holds database passwords: tokens (even full ones) cannot download it
	full := e.token(`{"name":"tam","scope":"full"}`)
	if rr := bearer(e.h, "GET", url, "", full); rr.Code != 403 {
		t.Fatalf("full token: %d", rr.Code)
	}
	read := e.token(`{"name":"okur","scope":"read"}`)
	if rr := bearer(e.h, "GET", url, "", read); rr.Code != 403 {
		t.Fatalf("read token: %d", rr.Code)
	}
	// without a session
	if rr := do(t, e.h, "GET", url, "", nil); rr.Code != 401 {
		t.Fatalf("anonymous: %d", rr.Code)
	}
	// agent error is reported, not an empty file
	e.prov.openErr = fmt.Errorf("yedek bulunamadı")
	if rr := do(t, e.h, "GET", url, "", e.ck); rr.Code != 500 || !strings.Contains(rr.Body.String(), "yedek bulunamadı") {
		t.Fatalf("open error: %d %s", rr.Code, rr.Body)
	}
}

func TestBackupDownloadRoles(t *testing.T) {
	e := newSchedEnv(t)
	for _, u := range []string{`{"username":"izle","password":"uzun-bir-parola-1","role":"viewer"}`, `{"username":"musteri","password":"uzun-bir-parola-1","role":"client","sites":[1]}`} {
		if rr := do(t, e.h, "POST", "/api/v1/users", u, e.ck); rr.Code != 201 {
			t.Fatalf("user: %d %s", rr.Code, rr.Body)
		}
	}
	login := func(name string) []*http.Cookie {
		rr := do(t, e.h, "POST", "/api/v1/login", fmt.Sprintf(`{"username":%q,"password":"uzun-bir-parola-1"}`, name), nil)
		return rr.Result().Cookies()
	}
	vw, cl := login("izle"), login("musteri")
	url := "/api/v1/sites/1/backups/20260101000000.tar.gz/download"
	if rr := do(t, e.h, "GET", url, "", vw); rr.Code != 403 {
		t.Fatalf("viewer must not download: %d", rr.Code)
	}
	if rr := do(t, e.h, "GET", "/api/v1/sites/1/backups/schedule", "", vw); rr.Code != 200 {
		t.Fatalf("viewer may read the schedule: %d", rr.Code)
	}
	if rr := do(t, e.h, "PUT", "/api/v1/sites/1/backups/schedule", `{"enabled":true,"freq":"daily","keep":7}`, vw); rr.Code != 403 {
		t.Fatalf("viewer must not change it: %d", rr.Code)
	}
	if rr := do(t, e.h, "GET", url, "", cl); rr.Code != 200 {
		t.Fatalf("client downloads own site: %d", rr.Code)
	}
	if rr := do(t, e.h, "GET", "/api/v1/sites/3/backups/20260101000000.tar.gz/download", "", cl); rr.Code != 403 {
		t.Fatalf("client must not download another site: %d", rr.Code)
	}
	if rr := do(t, e.h, "PUT", "/api/v1/sites/1/backups/schedule", `{"enabled":true,"freq":"daily","keep":7}`, cl); rr.Code != 200 {
		t.Fatalf("client sets own schedule: %d", rr.Code)
	}
	if rr := do(t, e.h, "PUT", "/api/v1/sites/3/backups/schedule", `{"enabled":true,"freq":"daily","keep":7}`, cl); rr.Code != 403 {
		t.Fatalf("client must not set another site's schedule: %d", rr.Code)
	}
}

func (e *schedEnv) enable(site int, put string) {
	e.t.Helper()
	if code, body := e.do("PUT", fmt.Sprintf("/api/v1/sites/%d/backups/schedule", site), put); code != 200 {
		e.t.Fatalf("enable: %d %s", code, body)
	}
}

func TestRunDueBackups(t *testing.T) {
	e := newSchedEnv(t)
	e.enable(1, `{"enabled":true,"freq":"daily","hour":3,"scope":"db","keep":5}`)
	e.enable(2, `{"enabled":true,"freq":"hourly","every":6,"scope":"files","keep":5}`)
	sc, _ := e.st.BackupScheduleOf(1)
	anchor := sc.LastRun
	e.prov.ops = nil

	// right after saving nothing is due: no backup for slots in the past
	if n := e.srv.runDueBackups(anchor.Add(time.Minute)); n != 0 {
		t.Fatalf("nothing due yet: %d", n)
	}
	// two days later both are due; each runs with its own scope
	now := anchor.Add(48 * time.Hour)
	if n := e.srv.runDueBackups(now); n != 2 {
		t.Fatalf("due: %d %v", n, e.prov.ops)
	}
	got := strings.Join(e.prov.ops, ";")
	if !strings.Contains(got, "wp.example.com create db") || !strings.Contains(got, "app.example.com create files") {
		t.Fatalf("scopes: %s", got)
	}
	if len(e.prov.plain) != 0 {
		t.Fatalf("scoped schedules must not use the plain call: %v", e.prov.plain)
	}
	sc, _ = e.st.BackupScheduleOf(1)
	if sc.LastStatus != "ok" || sc.LastBackup != "20260101000001-db.tar.gz" || !sc.LastRun.Equal(now) {
		t.Fatalf("result: %+v", sc)
	}
	if a, _ := e.st.ListAuditLike("backup.create", 5); len(a) != 2 || a[0].Actor != "zamanlayıcı" {
		t.Fatalf("audit: %+v", a)
	}
	// ran: not due again in the same minute or the next
	if n := e.srv.runDueBackups(now.Add(time.Minute)); n != 0 {
		t.Fatalf("ran twice: %d", n)
	}

	// failure: recorded, audited, one attempt per slot (no retry storm)
	e.prov.failFor = "wp.example.com"
	later := now.Add(48 * time.Hour)
	if n := e.srv.runDueBackups(later); n < 1 {
		t.Fatal("must try")
	}
	sc, _ = e.st.BackupScheduleOf(1)
	if sc.LastStatus != "failed" || !strings.Contains(sc.LastError, "disk dolu") || !sc.LastRun.Equal(later) {
		t.Fatalf("failure: %+v", sc)
	}
	before := len(e.prov.ops)
	if n := e.srv.runDueBackups(later.Add(time.Minute)); n != 0 || len(e.prov.ops) != before {
		t.Fatalf("retried within the same slot: %d", n)
	}
	if a, _ := e.st.ListAuditLike("backup.failed", 5); len(a) != 1 {
		t.Fatalf("failure audit: %+v", a)
	}
	// the failure event reaches the notification box
	nl, _, _ := e.st.ListNotifications(1, 10, 0, false)
	found := false
	for _, n := range nl {
		found = found || (n.Kind == "backup_failed" && n.Site == "wp.example.com")
	}
	if !found {
		t.Fatalf("no failure notification: %+v", nl)
	}
}

func TestRunDueBackupsSkipsSuspendedAndResumesLater(t *testing.T) {
	e := newSchedEnv(t)
	e.enable(1, `{"enabled":true,"freq":"daily","hour":3,"keep":7}`)
	sc, _ := e.st.BackupScheduleOf(1)
	if code, _ := e.do("POST", "/api/v1/sites/1/suspend", `{}`); code != 200 {
		t.Fatal("suspend")
	}
	now := sc.LastRun.Add(72 * time.Hour)
	if n := e.srv.runDueBackups(now); n != 0 || len(e.prov.plain) != 0 {
		t.Fatalf("suspended site backed up: %d", n)
	}
	if code, _ := e.do("POST", "/api/v1/sites/1/resume", `{}`); code != 200 {
		t.Fatal("resume")
	}
	if n := e.srv.runDueBackups(now.Add(time.Minute)); n != 1 || len(e.prov.plain) != 1 {
		t.Fatalf("one catch-up after resume: %d %v", n, e.prov.plain)
	}
	// disabled schedules never run
	e.enable(1, `{"enabled":false,"freq":"daily","hour":3,"keep":7}`)
	if n := e.srv.runDueBackups(now.Add(30 * 24 * time.Hour)); n != 0 {
		t.Fatalf("disabled: %d", n)
	}
}

func TestGlobalDailyBackupSkipsSitesWithOwnSchedule(t *testing.T) {
	e := newSchedEnv(t)
	e.enable(1, `{"enabled":false,"freq":"daily","hour":3,"keep":7}`) // switched off for this site
	e.enable(2, `{"enabled":true,"freq":"daily","hour":3,"keep":7}`)  // has its own
	e.prov.ops = nil
	e.srv.backupAll()
	if got := strings.Join(e.prov.plain, ","); got != "stat.example.com" {
		t.Fatalf("only the site without a schedule row follows the global default: %q", got)
	}
}

func TestScheduleRowGoesWithTheSite(t *testing.T) {
	e := newSchedEnv(t)
	e.enable(1, `{"enabled":true,"freq":"daily","keep":7}`)
	if code, _ := e.do("DELETE", "/api/v1/sites/1?confirm_domain=wp.example.com", ""); code != 200 {
		t.Fatal("delete")
	}
	if l, _ := e.st.ListBackupSchedules(); len(l) != 0 {
		t.Fatalf("%v", l)
	}
}

// A stream that ends before the promised size must abort the connection, never pass as a complete archive.
func TestBackupDownloadShortStreamAborts(t *testing.T) {
	e := newSchedEnv(t)
	e.prov.shortBy = 5
	defer func() {
		if r := recover(); r != http.ErrAbortHandler {
			t.Fatalf("want ErrAbortHandler, got %v", r)
		}
	}()
	do(t, e.h, "GET", "/api/v1/sites/1/backups/20260101000000.tar.gz/download", "", e.ck)
	t.Fatal("a short archive was served as complete")
}
