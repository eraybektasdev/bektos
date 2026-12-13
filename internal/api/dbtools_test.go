package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// dbtProv is an in-memory agent: it records every typed operation and applies the same shape checks as the agent.
type dbtProv struct {
	sites.DryRun
	ops    []sites.DBToolOp
	remote []sites.DBRemoteOp
	dumps  []string
	fail   string // op name that fails
	short  bool   // the dump stream is shorter than announced
}

func (p *dbtProv) DBTools(d string, op sites.DBToolOp) (sites.DBToolResult, error) {
	if err := sites.ValidateDBToolOp(op); err != nil {
		return sites.DBToolResult{}, err
	}
	p.ops = append(p.ops, op)
	if p.fail == op.Op {
		return sites.DBToolResult{Steps: []string{"güvenlik yedeği alındı (x.tar.gz)"}}, fmt.Errorf("döküm yüklenemedi")
	}
	r := sites.DBToolResult{DB: "wtest", Steps: []string{"tamam"}}
	switch op.Op {
	case "tables":
		r.Tables = []sites.DBTableInfo{{Name: "wp_posts", Engine: "InnoDB", Rows: 10, DataKB: 16, FreeKB: 4}}
	case "maintain":
		r.Results = []sites.DBTableResult{{Table: "wp_posts", Status: "ok", Message: "Tamam"}}
	case "privileges":
		r.Matrix = &sites.DBPrivMatrix{DBs: []sites.DBPrivDB{{Key: "main", Name: "wtest"}}, Users: []sites.DBPrivUser{{User: "wtest", Host: "localhost", Grants: map[string]string{"main": "all"}}}}
	case "remote_list":
		r.Remote = &sites.DBRemoteInfo{Entries: []sites.DBRemoteEntry{{DB: "main", User: "wtest", Host: "203.0.113.9", Address: "203.0.113.9", Managed: true}}, Max: sites.MaxRemoteEntries}
	case "remote_add":
		r.Password = "uzak-gizli-parola-123"
		r.Remote = &sites.DBRemoteInfo{Entries: []sites.DBRemoteEntry{}, Max: sites.MaxRemoteEntries}
	case "remote_del":
		r.Remote = &sites.DBRemoteInfo{Entries: []sites.DBRemoteEntry{}, Max: sites.MaxRemoteEntries}
	}
	return r, nil
}

func (p *dbtProv) DBDumpOpen(d, db string) (io.ReadCloser, int64, error) {
	p.dumps = append(p.dumps, d+"|"+db)
	if p.fail == "dump" {
		return nil, 0, fmt.Errorf("veritabanı bulunamadı")
	}
	body := "GZIPBYTES-0123456789"
	if p.short {
		return io.NopCloser(strings.NewReader(body[:5])), int64(len(body)), nil
	}
	return io.NopCloser(strings.NewReader(body)), int64(len(body)), nil
}

func (p *dbtProv) DBRemote(op sites.DBRemoteOp) (sites.DBRemoteStatus, error) {
	p.remote = append(p.remote, op)
	if p.fail == "server" {
		return sites.DBRemoteStatus{Steps: []string{"MariaDB yapılandırması yazıldı"}}, fmt.Errorf("MariaDB yeniden başlatılamadı, değişiklik geri alındı")
	}
	return sites.DBRemoteStatus{Listening: op.Op == "enable", Managed: op.Op == "enable", Steps: []string{"tamam"}}, nil
}

type dbtEnv struct {
	h          http.Handler
	prov       *dbtProv
	adm        []*http.Cookie
	st         *store.Store
	srv        *Server
	wp, other  *store.Site
	stat       *store.Site
	cl, vw     []*http.Cookie
	tokenFull  string
	tokenRead  string
	uploadsDir string
}

func newDBTEnv(t *testing.T) *dbtEnv {
	t.Helper()
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &dbtProv{}
	srv := New(st, prov)
	srv.ImportDir = filepath.Join(t.TempDir(), "in")
	h := srv.Handler()
	adm := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	a, _ := st.CreateSite("a.example.com", "wordpress", "active", 0, "", "")
	b, _ := st.CreateSite("b.example.com", "wordpress", "active", 0, "", "")
	c, _ := st.CreateSite("s.example.com", "static", "active", 0, "", "")
	for _, u := range []string{fmt.Sprintf(`{"username":"musteri","password":"correct-horse-battery","role":"client","sites":[%d]}`, a.ID), `{"username":"izleyici","password":"correct-horse-battery","role":"viewer"}`} {
		if r := do(t, h, "POST", "/api/v1/users", u, adm); r.Code >= 300 {
			t.Fatal(r.Code, r.Body)
		}
	}
	login := func(n string) []*http.Cookie {
		return do(t, h, "POST", "/api/v1/login", `{"username":"`+n+`","password":"correct-horse-battery"}`, nil).Result().Cookies()
	}
	mk := func(scope string) string {
		rr := do(t, h, "POST", "/api/v1/tokens", `{"name":"t-`+scope+`","scope":"`+scope+`"}`, adm)
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out.Token
	}
	return &dbtEnv{h: h, prov: prov, adm: adm, st: st, srv: srv, wp: a, other: b, stat: c, cl: login("musteri"), vw: login("izleyici"), tokenFull: mk("full"), tokenRead: mk("read"), uploadsDir: srv.ImportDir}
}

func (e *dbtEnv) url(s *store.Site, p string) string {
	return fmt.Sprintf("/api/v1/sites/%d/db/%s", s.ID, p)
}

func (e *dbtEnv) audits(t *testing.T) string {
	l, _ := e.st.ListAudit(200)
	var b strings.Builder
	for _, x := range l {
		b.WriteString(x.Action + " " + x.Detail + "\n")
	}
	return b.String()
}

func TestDBToolsValidateBeforeAgent(t *testing.T) {
	e := newDBTEnv(t)
	for _, c := range [][3]string{
		{"POST", "maintain", `{"action":"drop"}`}, {"POST", "maintain", `{"action":""}`}, {"POST", "maintain", `{"action":"optimize","db":"A;b"}`},
		{"POST", "maintain", `{"action":"optimize","tables":["wp_posts; DROP DATABASE x"]}`}, {"POST", "maintain", "{\"action\":\"check\",\"tables\":[\"a`b\"]}"},
		{"POST", "maintain", `{"action":"check","tables":["../x"]}`}, {"POST", "maintain", `{"action":"check","x":1}`},
		{"POST", "remote", `{"address":"%"}`}, {"POST", "remote", `{"address":"0.0.0.0/0"}`}, {"POST", "remote", `{"address":"10.0.0.0/8"}`}, {"POST", "remote", `{"address":"example.com"}`},
		{"POST", "remote", `{"address":"127.0.0.1"}`}, {"POST", "remote", `{"address":"1.2.3.4' OR '1"}`}, {"POST", "remote", `{"address":"203.0.113.9","db":"Mysql;"}`},
		{"POST", "import", `{"file":"../x.sql","confirm_domain":"a.example.com"}`}, {"POST", "import", `{"file":"d.txt","confirm_domain":"a.example.com"}`}, {"POST", "import", `{"file":"a/b.sql","confirm_domain":"a.example.com"}`},
		{"GET", "tables?db=a%3Bb", ""}, {"GET", "dump/download?db=a%20b", ""}, {"PUT", "uploads/x.exe", "x"}, {"PUT", "uploads/..%2Fx.sql", "x"}, {"PUT", "uploads/.hidden.sql", "x"},
		{"DELETE", "remote?address=&confirm=", ""}, {"DELETE", "remote?address=1.2.3.4", ""}, {"DELETE", "remote?address=1.2.3.4&confirm=other", ""},
	} {
		if r := do(t, e.h, c[0], e.url(e.wp, c[1]), c[2], e.adm); r.Code != 400 {
			t.Errorf("%s %s %s kabul edildi: %d %s", c[0], c[1], c[2], r.Code, r.Body)
		}
	}
	if len(e.prov.ops) != 0 || len(e.prov.dumps) != 0 {
		t.Fatalf("geçersiz istek ajana ulaştı: %v %v", e.prov.ops, e.prov.dumps)
	}
	if ents, _ := os.ReadDir(e.uploadsDir); len(ents) != 0 {
		t.Fatalf("geçersiz yükleme diske yazıldı: %v", ents)
	}
	// not a WordPress site
	for _, c := range [][2]string{{"GET", "tables"}, {"GET", "privileges"}, {"GET", "remote"}, {"GET", "dump/download"}} {
		if r := do(t, e.h, c[0], e.url(e.stat, c[1]), "", e.adm); r.Code != 400 {
			t.Errorf("WordPress olmayan site: %s %s %d", c[0], c[1], r.Code)
		}
	}
	if len(e.prov.ops) != 0 {
		t.Fatal("WordPress olmayan site ajana ulaştı")
	}
}

func TestDBToolsTablesMaintainPrivileges(t *testing.T) {
	e := newDBTEnv(t)
	r := do(t, e.h, "GET", e.url(e.wp, "tables"), "", e.adm)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "wp_posts") || !strings.Contains(r.Body.String(), `"limits"`) {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if o := e.prov.ops[0]; o.Op != "tables" || o.DB != "" {
		t.Fatalf("%+v", o)
	}
	do(t, e.h, "GET", e.url(e.wp, "tables?db=shop"), "", e.adm)
	if o := e.prov.ops[1]; o.DB != "shop" {
		t.Fatalf("ek veritabanı seçilmedi: %+v", o)
	}
	for _, act := range []string{"check", "analyze", "optimize"} {
		if r := do(t, e.h, "POST", e.url(e.wp, "maintain"), `{"action":"`+act+`","tables":["wp_posts"]}`, e.adm); r.Code != 200 || !strings.Contains(r.Body.String(), `"results"`) {
			t.Fatalf("%s: %d %s", act, r.Code, r.Body)
		}
	}
	// repair needs the domain typed back
	n := len(e.prov.ops)
	for _, b := range []string{`{"action":"repair"}`, `{"action":"repair","confirm_domain":"b.example.com"}`, `{"action":"repair","confirm_domain":""}`} {
		if r := do(t, e.h, "POST", e.url(e.wp, "maintain"), b, e.adm); r.Code != 400 || !strings.Contains(r.Body.String(), "confirm_domain") {
			t.Errorf("onaysız onarım: %s %d", b, r.Code)
		}
	}
	if len(e.prov.ops) != n {
		t.Fatal("onaysız onarım ajana ulaştı")
	}
	if r := do(t, e.h, "POST", e.url(e.wp, "maintain"), `{"action":"repair","confirm_domain":"a.example.com"}`, e.adm); r.Code != 200 || e.prov.ops[len(e.prov.ops)-1].Action != "repair" {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if r := do(t, e.h, "GET", e.url(e.wp, "privileges"), "", e.adm); r.Code != 200 || !strings.Contains(r.Body.String(), `"grants":{"main":"all"}`) {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	a := e.audits(t)
	if !strings.Contains(a, "db.maintain a.example.com repair main") || !strings.Contains(a, "db.maintain a.example.com optimize main 1 tablo") {
		t.Fatalf("denetim kaydı:\n%s", a)
	}
	// agent failures are audited and reach the user with their steps
	e.prov.fail = "maintain"
	r = do(t, e.h, "POST", e.url(e.wp, "maintain"), `{"action":"check"}`, e.adm)
	if r.Code != 400 || !strings.Contains(r.Body.String(), "güvenlik yedeği") || !strings.Contains(e.audits(t), "db.maintain.failed") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
}

func TestDBToolsSuspendedSiteWritesRefused(t *testing.T) {
	e := newDBTEnv(t)
	if err := e.st.SetSiteStatus(e.wp.ID, "suspended"); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][3]string{{"POST", "maintain", `{"action":"optimize"}`}, {"POST", "remote", `{"address":"203.0.113.9"}`}, {"PUT", "uploads/d.sql", "SELECT 1;"}, {"POST", "import", `{"file":"d.sql","confirm_domain":"a.example.com"}`}} {
		if r := do(t, e.h, c[0], e.url(e.wp, c[1]), c[2], e.adm); r.Code != 400 || !strings.Contains(r.Body.String(), "askıda") {
			t.Errorf("askıdaki siteye yazıldı: %s %s %d", c[0], c[1], r.Code)
		}
	}
	if len(e.prov.ops) != 0 {
		t.Fatal("ajana ulaştı")
	}
	if r := do(t, e.h, "GET", e.url(e.wp, "tables"), "", e.adm); r.Code != 200 {
		t.Fatal("okuma askıda da çalışmalı:", r.Code)
	}
}

func TestDBToolsUploadAndImport(t *testing.T) {
	e := newDBTEnv(t)
	put := func(s *store.Site, name, body string, ck []*http.Cookie) *httptest.ResponseRecorder {
		return do(t, e.h, "PUT", e.url(s, "uploads/"+name), body, ck)
	}
	if r := put(e.wp, "yedek.sql", "CREATE TABLE a(x int);\n", e.adm); r.Code != 200 || !strings.Contains(r.Body.String(), `"size":23`) {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	staged := filepath.Join(e.uploadsDir, sites.StagedSQLName(e.wp.ID, "yedek.sql"))
	if b, err := os.ReadFile(staged); err != nil || string(b) != "CREATE TABLE a(x int);\n" {
		t.Fatalf("hazırlanan dosya: %v %q", err, b)
	}
	if st, _ := os.Stat(staged); st.Mode().Perm()&0o077 != 0 {
		t.Errorf("yüklenen dosya yalnız sahibine açık olmalı: %v", st.Mode())
	}
	empty := httptest.NewRequest("PUT", e.url(e.wp, "uploads/bos.sql"), strings.NewReader(""))
	empty.Header.Set("Content-Type", "application/json")
	for _, c := range e.adm {
		empty.AddCookie(c)
	}
	rrEmpty := httptest.NewRecorder()
	e.h.ServeHTTP(rrEmpty, empty)
	if rrEmpty.Code != 400 {
		t.Errorf("boş yükleme: %d", rrEmpty.Code)
	}
	if left, _ := filepath.Glob(filepath.Join(e.uploadsDir, ".upload-*")); len(left) != 0 {
		t.Errorf("geçici dosya kaldı: %v", left)
	}
	// the list shows this site's dumps only, with the name the user gave
	put(e.other, "baska.sql.gz", "x", e.adm)
	r := do(t, e.h, "GET", e.url(e.wp, "uploads"), "", e.adm)
	if !strings.Contains(r.Body.String(), "yedek.sql") || strings.Contains(r.Body.String(), "baska") || strings.Contains(r.Body.String(), "sql-") {
		t.Fatalf("%s", r.Body)
	}
	// import: the domain must be typed back, the file must exist for THIS site
	n := len(e.prov.ops)
	for _, b := range []string{`{"file":"yedek.sql"}`, `{"file":"yedek.sql","confirm_domain":"b.example.com"}`, `{"file":"yedek.sql","wipe":true}`} {
		if r := do(t, e.h, "POST", e.url(e.wp, "import"), b, e.adm); r.Code != 400 || !strings.Contains(r.Body.String(), "confirm_domain") {
			t.Errorf("onaysız içe aktarma: %s %d", b, r.Code)
		}
	}
	if r := do(t, e.h, "POST", e.url(e.wp, "import"), `{"file":"baska.sql.gz","confirm_domain":"a.example.com"}`, e.adm); r.Code != 400 || !strings.Contains(r.Body.String(), "bulunamadı") {
		t.Errorf("başka sitenin dökümü kullanılamaz: %d %s", r.Code, r.Body)
	}
	if r := do(t, e.h, "POST", e.url(e.wp, "import"), `{"file":"yok.sql","confirm_domain":"a.example.com"}`, e.adm); r.Code != 400 {
		t.Errorf("olmayan dosya: %d", r.Code)
	}
	if len(e.prov.ops) != n {
		t.Fatal("onaysız istek ajana ulaştı")
	}
	r = do(t, e.h, "POST", e.url(e.wp, "import"), `{"db":"shop","file":"yedek.sql","wipe":true,"confirm_domain":"a.example.com"}`, e.adm)
	if r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if o := e.prov.ops[len(e.prov.ops)-1]; o.Op != "import" || o.DB != "shop" || !o.Wipe || o.File != sites.StagedSQLName(e.wp.ID, "yedek.sql") {
		t.Fatalf("ajana giden: %+v", o)
	}
	if !strings.Contains(e.audits(t), "db.import a.example.com shop yedek.sql (önce sil)") {
		t.Fatalf("denetim:\n%s", e.audits(t))
	}
	// a failed import is audited and returns the steps (the safety backup name)
	e.prov.fail = "import"
	r = do(t, e.h, "POST", e.url(e.wp, "import"), `{"file":"yedek.sql","confirm_domain":"a.example.com"}`, e.adm)
	if r.Code != 400 || !strings.Contains(r.Body.String(), "güvenlik yedeği") || !strings.Contains(e.audits(t), "db.import.failed") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	// delete a waiting upload
	if r := do(t, e.h, "DELETE", e.url(e.wp, "uploads/yedek.sql"), "", e.adm); r.Code != 200 {
		t.Fatal(r.Code)
	}
	if _, err := os.Stat(staged); err == nil {
		t.Fatal("dosya silinmedi")
	}
	// upload name with the wrong extension never reaches the disk; the size limit applies
	if r := put(e.wp, "x.sql.exe", "x", e.adm); r.Code != 400 {
		t.Errorf("uzantı: %d", r.Code)
	}
}

func TestDBToolsDumpDownload(t *testing.T) {
	e := newDBTEnv(t)
	r := do(t, e.h, "GET", e.url(e.wp, "dump/download?db=shop"), "", e.adm)
	if r.Code != 200 || r.Body.String() != "GZIPBYTES-0123456789" || r.Header().Get("Content-Length") != "20" || r.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(r.Header().Get("Content-Disposition"), "a.example.com-shop-") || !strings.Contains(r.Header().Get("Content-Disposition"), ".sql.gz") {
		t.Fatalf("%d %q %v", r.Code, r.Body, r.Header())
	}
	if e.prov.dumps[0] != "a.example.com|shop" {
		t.Fatalf("%v", e.prov.dumps)
	}
	if !strings.Contains(e.audits(t), "db.dump.download a.example.com shop") {
		t.Fatalf("denetim:\n%s", e.audits(t))
	}
	// holds customer data: no tokens (read or full), no viewer, no client of another site
	for _, tk := range []string{e.tokenFull, e.tokenRead} {
		if r := bearer(e.h, "GET", e.url(e.wp, "dump/download"), "", tk); r.Code != 403 {
			t.Errorf("token döküm indirebilir: %d", r.Code)
		}
	}
	if r := do(t, e.h, "GET", e.url(e.wp, "dump/download"), "", e.vw); r.Code != 403 {
		t.Errorf("izleyici döküm indirebilir: %d", r.Code)
	}
	if r := do(t, e.h, "GET", e.url(e.other, "dump/download"), "", e.cl); r.Code != 403 {
		t.Errorf("müşteri başkasının dökümünü indirebilir: %d", r.Code)
	}
	if r := do(t, e.h, "GET", e.url(e.wp, "dump/download"), "", e.cl); r.Code != 200 {
		t.Errorf("müşteri kendi dökümünü indirebilmeli: %d", r.Code)
	}
	if r := do(t, e.h, "GET", e.url(e.wp, "dump/download"), "", nil); r.Code != 401 {
		t.Errorf("oturumsuz: %d", r.Code)
	}
	// agent refusal is a clean error and is audited
	e.prov.fail = "dump"
	if r := do(t, e.h, "GET", e.url(e.wp, "dump/download?db=yok"), "", e.adm); r.Code != 400 || !strings.Contains(e.audits(t), "db.dump.failed") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	// a short stream must not look like a complete dump: the connection is aborted
	e.prov.fail, e.prov.short = "", true
	defer func() {
		if rec := recover(); rec != http.ErrAbortHandler {
			t.Fatalf("kısa akışta bağlantı kesilmeli: %v", rec)
		}
	}()
	do(t, e.h, "GET", e.url(e.wp, "dump/download"), "", e.adm)
}

func TestDBToolsRemoteAllowlist(t *testing.T) {
	e := newDBTEnv(t)
	r := do(t, e.h, "GET", e.url(e.wp, "remote"), "", e.adm)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "203.0.113.9") || strings.Contains(r.Body.String(), "password") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	r = do(t, e.h, "POST", e.url(e.wp, "remote"), `{"db":"shop","address":" 203.0.113.0/24 "}`, e.adm)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "uzak-gizli-parola-123") || r.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %s %v", r.Code, r.Body, r.Header())
	}
	if o := e.prov.ops[len(e.prov.ops)-1]; o.Op != "remote_add" || o.DB != "shop" || o.Address != "203.0.113.0/24" {
		t.Fatalf("%+v", o)
	}
	if a := e.audits(t); !strings.Contains(a, "db.remote.add a.example.com shop 203.0.113.0/24") || strings.Contains(a, "uzak-gizli-parola") {
		t.Fatalf("parola denetim kaydına yazılmamalı:\n%s", a)
	}
	// a token must never receive the password
	for _, tk := range []string{e.tokenFull, e.tokenRead} {
		if r := bearer(e.h, "POST", e.url(e.wp, "remote"), `{"address":"203.0.113.9"}`, tk); r.Code != 403 {
			t.Errorf("token uzak hesap açabilir: %d", r.Code)
		}
	}
	if r := bearer(e.h, "GET", e.url(e.wp, "remote"), "", e.tokenRead); r.Code != 200 {
		t.Errorf("token listeyi okuyabilmeli: %d", r.Code)
	}
	if r := do(t, e.h, "POST", e.url(e.wp, "remote"), `{"address":"203.0.113.9"}`, e.vw); r.Code != 403 {
		t.Errorf("izleyici: %d", r.Code)
	}
	if r := do(t, e.h, "POST", e.url(e.other, "remote"), `{"address":"203.0.113.9"}`, e.cl); r.Code != 403 {
		t.Errorf("müşteri başkasının sitesi: %d", r.Code)
	}
	if r := do(t, e.h, "DELETE", e.url(e.wp, "remote?address=203.0.113.9&confirm=203.0.113.9"), "", e.adm); r.Code != 200 || e.prov.ops[len(e.prov.ops)-1].Op != "remote_del" {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if !strings.Contains(e.audits(t), "db.remote.delete a.example.com main 203.0.113.9") {
		t.Fatalf("denetim:\n%s", e.audits(t))
	}
}

func TestDBRemoteServerSwitchAdminOnly(t *testing.T) {
	e := newDBTEnv(t)
	put := func(body string, ck []*http.Cookie) *httptest.ResponseRecorder {
		return do(t, e.h, "PUT", "/api/v1/system/db-remote", body, ck)
	}
	if r := do(t, e.h, "GET", "/api/v1/system/db-remote", "", e.adm); r.Code != 200 || !strings.Contains(r.Body.String(), `"listening":false`) {
		t.Fatalf("varsayılan kapalı olmalı: %d %s", r.Code, r.Body)
	}
	// nobody but a signed-in admin
	for name, ck := range map[string][]*http.Cookie{"müşteri": e.cl, "izleyici": e.vw, "oturumsuz": nil} {
		if r := put(`{"enabled":true,"confirm":"mariadb"}`, ck); r.Code != 401 && r.Code != 403 {
			t.Errorf("%s anahtarı değiştirebilir: %d", name, r.Code)
		}
		if r := do(t, e.h, "GET", "/api/v1/system/db-remote", "", ck); r.Code != 401 && r.Code != 403 {
			t.Errorf("%s anahtarı okuyabilir: %d", name, r.Code)
		}
	}
	for _, tk := range []string{e.tokenFull, e.tokenRead} {
		if r := bearer(e.h, "PUT", "/api/v1/system/db-remote", `{"enabled":true,"confirm":"mariadb"}`, tk); r.Code != 403 {
			t.Errorf("token anahtarı değiştirebilir: %d", r.Code)
		}
	}
	if len(e.prov.remote) != 1 { // only the admin's GET
		t.Fatalf("yetkisiz istek ajana ulaştı: %+v", e.prov.remote)
	}
	// the restart must be confirmed
	for _, b := range []string{`{"enabled":true}`, `{"enabled":true,"confirm":"evet"}`, `{"enabled":false}`} {
		if r := put(b, e.adm); r.Code != 400 || !strings.Contains(r.Body.String(), "mariadb") {
			t.Errorf("onaysız: %s %d", b, r.Code)
		}
	}
	if len(e.prov.remote) != 1 {
		t.Fatal("onaysız istek ajana ulaştı")
	}
	if r := put(`{"enabled":true,"confirm":"mariadb"}`, e.adm); r.Code != 200 || e.prov.remote[1].Op != "enable" || !strings.Contains(r.Body.String(), `"listening":true`) {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if r := put(`{"enabled":false,"drop_entries":true,"confirm":"mariadb"}`, e.adm); r.Code != 200 || e.prov.remote[2].Op != "disable" || !e.prov.remote[2].DropEntries {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	a := e.audits(t)
	if !strings.Contains(a, "server.db-remote.enable") || !strings.Contains(a, "server.db-remote.disable drop_entries=true") {
		t.Fatalf("denetim:\n%s", a)
	}
	e.prov.fail = "server"
	r := put(`{"enabled":true,"confirm":"mariadb"}`, e.adm)
	if r.Code != 400 || !strings.Contains(r.Body.String(), "geri alındı") || !strings.Contains(e.audits(t), "server.db-remote.enable.failed") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
}

func TestDBToolsTokenPermissions(t *testing.T) {
	e := newDBTEnv(t)
	// a read-only token reads tables/privileges/remote list but cannot maintain or import
	for _, p := range []string{"tables", "privileges", "remote", "uploads"} {
		if r := bearer(e.h, "GET", e.url(e.wp, p), "", e.tokenRead); r.Code != 200 {
			t.Errorf("salt okunur token %s okuyabilmeli: %d", p, r.Code)
		}
	}
	if r := bearer(e.h, "POST", e.url(e.wp, "maintain"), `{"action":"optimize"}`, e.tokenRead); r.Code != 403 {
		t.Errorf("salt okunur token bakım yapamaz: %d", r.Code)
	}
	if r := bearer(e.h, "POST", e.url(e.wp, "maintain"), `{"action":"optimize"}`, e.tokenFull); r.Code != 200 {
		t.Errorf("tam token bakım yapabilmeli: %d", r.Code)
	}
	// import and upload are for browser sessions only
	if r := bearer(e.h, "POST", e.url(e.wp, "import"), `{"file":"d.sql","confirm_domain":"a.example.com"}`, e.tokenFull); r.Code != 403 {
		t.Errorf("token içe aktaramaz: %d", r.Code)
	}
	if r := bearer(e.h, "PUT", e.url(e.wp, "uploads/d.sql"), "x", e.tokenFull); r.Code != 403 {
		t.Errorf("token döküm yükleyemez: %d", r.Code)
	}
	// custom token: only with the database resource
	mk := func(perms string) string {
		rr := do(t, e.h, "POST", "/api/v1/tokens", `{"name":"ozel","scope":"custom","perms":`+perms+`}`, e.adm)
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out.Token
	}
	if tk := mk(`{"database":"write"}`); tk != "" {
		if r := bearer(e.h, "GET", e.url(e.wp, "privileges"), "", tk); r.Code != 200 {
			t.Errorf("database izni: %d", r.Code)
		}
	}
	if tk := mk(`{"backups":"write"}`); tk != "" {
		if r := bearer(e.h, "GET", e.url(e.wp, "privileges"), "", tk); r.Code != 403 {
			t.Errorf("database izni olmayan token: %d", r.Code)
		}
	}
}

func TestOpenAPIListsDBToolsRoutes(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, sites.DryRun{}).Handler()
	rr := do(t, h, "GET", "/api/v1/openapi.json", "", nil)
	for _, want := range []string{"/api/v1/sites/{id}/db/tables", "/api/v1/sites/{id}/db/maintain", "/api/v1/sites/{id}/db/privileges", "/api/v1/sites/{id}/db/dump/download",
		"/api/v1/sites/{id}/db/uploads", "/api/v1/sites/{id}/db/uploads/{name}", "/api/v1/sites/{id}/db/import", "/api/v1/sites/{id}/db/remote", "/api/v1/system/db-remote"} {
		if !strings.Contains(rr.Body.String(), want) {
			t.Errorf("%s şemada yok", want)
		}
	}
}
