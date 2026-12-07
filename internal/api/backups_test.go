package api

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type fakeBackupProv struct {
	sites.DryRun
	made, restored, deleted []string
	fail                    bool
	updates                 []string
	fileOps                 []sites.FileOp
	dbOps                   []string
	clones                  []string
	pushes                  []string
}

func (f *fakeBackupProv) Backup(d string) (sites.BackupInfo, error) {
	if f.fail {
		return sites.BackupInfo{}, fmt.Errorf("disk dolu")
	}
	f.made = append(f.made, d)
	return sites.BackupInfo{Name: "20260101000000.tar.gz", Size: 10}, nil
}
func (f *fakeBackupProv) Backups(d string) ([]sites.BackupInfo, error) {
	return []sites.BackupInfo{{Name: "20260101000000.tar.gz", Size: 10}}, nil
}
func (f *fakeBackupProv) Restore(d, n string) (sites.Result, error) {
	f.restored = append(f.restored, d+" "+n)
	return sites.Result{Steps: []string{"tamam"}}, nil
}
func (f *fakeBackupProv) DeleteBackup(d, n string) error {
	f.deleted = append(f.deleted, d+" "+n)
	return nil
}

func TestBackupEndpoints(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &fakeBackupProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if rr := do(t, h, "POST", "/api/v1/sites", `{"domain":"yedek.example.com","kind":"nextjs","repo_url":"https://github.com/a/b"}`, ck); rr.Code != 201 {
		t.Fatalf("create: %d %s", rr.Code, rr.Body)
	}
	base := "/api/v1/sites/1/backups"
	code := func(method, path, body string) (int, string) {
		rr := do(t, h, method, path, body, ck)
		return rr.Code, rr.Body.String()
	}

	if c, _ := code("POST", base, `{}`); c != 200 || len(prov.made) != 1 {
		t.Fatalf("create: %d %v", c, prov.made)
	}
	if c, b := code("GET", base, ""); c != 200 || !strings.Contains(b, "20260101000000.tar.gz") {
		t.Fatalf("list: %d %s", c, b)
	}
	rp := base + "/20260101000000.tar.gz/restore"
	if c, _ := code("POST", rp, `{}`); c != 400 || len(prov.restored) != 0 {
		t.Fatalf("restore without confirm must be refused: %d", c)
	}
	if c, _ := code("POST", rp, `{"confirm_domain":"baska.com"}`); c != 400 || len(prov.restored) != 0 {
		t.Fatalf("wrong confirm must be refused: %d", c)
	}
	if c, _ := code("POST", rp, `{"confirm_domain":"yedek.example.com"}`); c != 200 || len(prov.restored) != 1 {
		t.Fatalf("restore: %d %v", c, prov.restored)
	}
	if c, _ := code("POST", base+"/evil.tar.gz/restore", `{"confirm_domain":"yedek.example.com"}`); c != 400 {
		t.Fatalf("bad name must be 400: %d", c)
	}
	if c, _ := code("DELETE", base+"/20260101000000.tar.gz", ""); c != 200 || len(prov.deleted) != 1 {
		t.Fatalf("delete: %d", c)
	}
	// a read-only token may list but not create or restore
	tok := func() string {
		rr := do(t, h, "POST", "/api/v1/tokens", `{"name":"okur","scope":"read"}`, ck)
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out.Token
	}()
	if rr := bearer(h, "GET", base, "", tok); rr.Code != 200 {
		t.Fatalf("read token list: %d", rr.Code)
	}
	if rr := bearer(h, "POST", base, `{}`, tok); rr.Code != 403 {
		t.Fatalf("read token must not create backups: %d", rr.Code)
	}
	prov.fail = true
	if c, b := code("POST", base, `{}`); c != 500 || !strings.Contains(b, "disk dolu") {
		t.Fatalf("failure should surface: %d %s", c, b)
	}
}

func (f *fakeBackupProv) WPUpdate(d, target, slug string) (sites.Result, error) {
	f.updates = append(f.updates, d+" "+target+" "+slug)
	if f.fail {
		return sites.Result{Steps: []string{"yedek alındı"}}, fmt.Errorf("site yüklenemedi, geri yüklendi")
	}
	return sites.Result{Steps: []string{"tamam"}}, nil
}

func TestUpdateEndpoint(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &fakeBackupProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	do(t, h, "POST", "/api/v1/sites", `{"domain":"wp.example.com","kind":"wordpress","admin_email":"a@b.com"}`, ck)
	do(t, h, "POST", "/api/v1/sites", `{"domain":"app.example.com","kind":"nextjs","repo_url":"https://github.com/a/b"}`, ck)

	if rr := do(t, h, "POST", "/api/v1/sites/1/update", `{"target":"plugin","slug":"akismet"}`, ck); rr.Code != 200 || len(prov.updates) != 1 || prov.updates[0] != "wp.example.com plugin akismet" {
		t.Fatalf("update: %d %s %v", rr.Code, rr.Body, prov.updates)
	}
	if rr := do(t, h, "POST", "/api/v1/sites/2/update", `{"target":"all"}`, ck); rr.Code != 400 || len(prov.updates) != 1 {
		t.Fatalf("app site must be refused: %d", rr.Code)
	}
	tok := func() string {
		rr := do(t, h, "POST", "/api/v1/tokens", `{"name":"okur","scope":"read"}`, ck)
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out.Token
	}()
	if rr := bearer(h, "POST", "/api/v1/sites/1/update", `{"target":"all"}`, tok); rr.Code != 403 || len(prov.updates) != 1 {
		t.Fatalf("read token must not update: %d", rr.Code)
	}
	prov.fail = true
	rr := do(t, h, "POST", "/api/v1/sites/1/update", `{"target":"all"}`, ck)
	if rr.Code != 500 || !strings.Contains(rr.Body.String(), "geri yüklendi") || !strings.Contains(rr.Body.String(), "yedek alındı") {
		t.Fatalf("failure must report rollback and steps: %d %s", rr.Code, rr.Body)
	}
}

func (f *fakeBackupProv) Files(d string, op sites.FileOp) (sites.FileResult, error) {
	f.fileOps = append(f.fileOps, op)
	if op.Path == "/nope" {
		return sites.FileResult{}, fmt.Errorf("bulunamadı: /nope")
	}
	if op.Op == "list" {
		return sites.FileResult{Entries: []sites.FileEntry{{Name: "wp-content", Type: "dir"}}}, nil
	}
	return sites.FileResult{Data: []byte("<script>alert(1)</script>")}, nil
}

func TestFileManagerEndpoints(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &fakeBackupProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	do(t, h, "POST", "/api/v1/sites", `{"domain":"wp.example.com","kind":"wordpress","admin_email":"a@b.com"}`, ck)
	do(t, h, "POST", "/api/v1/sites", `{"domain":"app.example.com","kind":"nextjs","repo_url":"https://github.com/a/b"}`, ck)
	b := "/api/v1/sites/1/files"

	if rr := do(t, h, "GET", b+"?path=/", "", ck); rr.Code != 200 || !strings.Contains(rr.Body.String(), "wp-content") {
		t.Fatalf("list: %d %s", rr.Code, rr.Body)
	}
	rr := do(t, h, "GET", b+"/content?path=/x.html", "", ck)
	if rr.Code != 200 || rr.Header().Get("Content-Type") != "application/octet-stream" ||
		!strings.HasPrefix(rr.Header().Get("Content-Disposition"), "attachment") || rr.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("download must be an opaque attachment: %d %v", rr.Code, rr.Header())
	}
	if rr := do(t, h, "GET", b+"/content?path=/nope", "", ck); rr.Code != 400 || !strings.Contains(rr.Body.String(), "bulunamadı") {
		t.Fatalf("error passthrough: %d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "PUT", b+"/content", `{"path":"/a.txt","data":"aGVsbG8="}`, ck); rr.Code != 200 || string(prov.fileOps[len(prov.fileOps)-1].Data) != "hello" {
		t.Fatalf("write: %d %s", rr.Code, rr.Body)
	}
	for _, c := range [][3]string{{"POST", "/mkdir", `{"path":"/d"}`}, {"POST", "/rename", `{"path":"/a","to":"/b"}`}} {
		if rr := do(t, h, c[0], b+c[1], c[2], ck); rr.Code != 200 {
			t.Fatalf("%s: %d %s", c[1], rr.Code, rr.Body)
		}
	}
	if rr := do(t, h, "DELETE", b+"?path=/d", "", ck); rr.Code != 200 || prov.fileOps[len(prov.fileOps)-1].Op != "trash" {
		t.Fatalf("delete goes to the trash: %d %v", rr.Code, prov.fileOps[len(prov.fileOps)-1])
	}
	if rr := do(t, h, "DELETE", b+"?path=/d&permanent=1", "", ck); rr.Code != 200 || prov.fileOps[len(prov.fileOps)-1].Op != "delete" {
		t.Fatalf("permanent delete: %d", rr.Code)
	}
	if rr := do(t, h, "GET", "/api/v1/sites/2/files?path=/", "", ck); rr.Code != 200 {
		t.Fatalf("Node/Next sites have a file manager now: %d", rr.Code)
	}
	tok := func() string {
		rr := do(t, h, "POST", "/api/v1/tokens", `{"name":"okur","scope":"read"}`, ck)
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out.Token
	}()
	n := len(prov.fileOps)
	if rr := bearer(h, "PUT", b+"/content", `{"path":"/a","data":"eA=="}`, tok); rr.Code != 403 {
		t.Fatalf("read token must not write: %d", rr.Code)
	}
	if rr := bearer(h, "DELETE", b+"?path=/a", "", tok); rr.Code != 403 {
		t.Fatalf("read token must not delete: %d", rr.Code)
	}
	if len(prov.fileOps) != n {
		t.Fatal("read token reached the provisioner")
	}
}

func (f *fakeBackupProv) DB(d, op string) (sites.DBResult, error) {
	f.dbOps = append(f.dbOps, op)
	if f.fail {
		return sites.DBResult{Steps: []string{"güvenlik yedeği alındı"}}, fmt.Errorf("silme yarıda kaldı")
	}
	if op == "info" {
		return sites.DBResult{Info: &sites.DBInfo{Name: "x", SizeKB: 10, Revisions: 3}}, nil
	}
	return sites.DBResult{Steps: []string{"3 eski sürüm silindi"}}, nil
}

func TestDatabaseEndpoints(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &fakeBackupProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	do(t, h, "POST", "/api/v1/sites", `{"domain":"wp.example.com","kind":"wordpress","admin_email":"a@b.com"}`, ck)
	do(t, h, "POST", "/api/v1/sites", `{"domain":"app.example.com","kind":"nextjs","repo_url":"https://github.com/a/b"}`, ck)
	if rr := do(t, h, "GET", "/api/v1/sites/1/db", "", ck); rr.Code != 200 || !strings.Contains(rr.Body.String(), `"revisions":3`) {
		t.Fatalf("info: %d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "POST", "/api/v1/sites/1/db/clean", `{"op":"revisions"}`, ck); rr.Code != 200 || prov.dbOps[len(prov.dbOps)-1] != "revisions" {
		t.Fatalf("clean: %d %s", rr.Code, rr.Body)
	}
	n := len(prov.dbOps)
	for _, bad := range []string{`{"op":"info"}`, `{"op":"drop"}`, `{"op":"DROP TABLE x"}`, `{}`} {
		if rr := do(t, h, "POST", "/api/v1/sites/1/db/clean", bad, ck); rr.Code != 400 {
			t.Fatalf("%s must be 400: %d", bad, rr.Code)
		}
	}
	if len(prov.dbOps) != n {
		t.Fatal("invalid ops reached the provisioner")
	}
	if rr := do(t, h, "GET", "/api/v1/sites/2/db", "", ck); rr.Code != 400 {
		t.Fatalf("app site: %d", rr.Code)
	}
	tok := func() string {
		rr := do(t, h, "POST", "/api/v1/tokens", `{"name":"okur","scope":"read"}`, ck)
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out.Token
	}()
	if rr := bearer(h, "GET", "/api/v1/sites/1/db", "", tok); rr.Code != 200 {
		t.Fatalf("read token info: %d", rr.Code)
	}
	if rr := bearer(h, "POST", "/api/v1/sites/1/db/clean", `{"op":"spam"}`, tok); rr.Code != 403 {
		t.Fatalf("read token must not clean: %d", rr.Code)
	}
	prov.fail = true
	rr := do(t, h, "POST", "/api/v1/sites/1/db/clean", `{"op":"spam"}`, ck)
	if rr.Code != 500 || !strings.Contains(rr.Body.String(), "güvenlik yedeği alındı") {
		t.Fatalf("failure should keep steps: %d %s", rr.Code, rr.Body)
	}
}

func (f *fakeBackupProv) Clone(src, dst, backup string, staging bool) (sites.Result, error) {
	f.clones = append(f.clones, fmt.Sprintf("%s>%s|%s|%v", src, dst, backup, staging))
	if f.fail {
		return sites.Result{}, fmt.Errorf("disk dolu")
	}
	return sites.Result{Steps: []string{"kopyalandı"}, Credentials: map[string]string{"staging_password": "gizli"}}, nil
}

func TestCloneEndpoint(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &fakeBackupProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	do(t, h, "POST", "/api/v1/sites", `{"domain":"wp.example.com","kind":"wordpress","admin_email":"a@b.com"}`, ck)
	do(t, h, "POST", "/api/v1/sites", `{"domain":"app.example.com","kind":"nextjs","repo_url":"https://github.com/a/b"}`, ck)

	rr := do(t, h, "POST", "/api/v1/sites/1/clone", `{"domain":"Staging.Example.com","staging":true}`, ck)
	if rr.Code != 201 || prov.clones[0] != "wp.example.com>staging.example.com||true" || !strings.Contains(rr.Body.String(), "gizli") {
		t.Fatalf("clone: %d %s %v", rr.Code, rr.Body, prov.clones)
	}
	if rr := do(t, h, "GET", "/api/v1/sites", "", ck); !strings.Contains(rr.Body.String(), "staging.example.com") {
		t.Fatalf("clone must be registered as a site: %s", rr.Body)
	}
	if rr := do(t, h, "POST", "/api/v1/sites/1/clone", `{"domain":"staging.example.com"}`, ck); rr.Code != 409 || len(prov.clones) != 1 {
		t.Fatalf("duplicate domain: %d", rr.Code)
	}
	for _, bad := range []string{`{"domain":"../x"}`, `{"domain":"a.example.com","backup":"../../x"}`, `{}`} {
		if rr := do(t, h, "POST", "/api/v1/sites/1/clone", bad, ck); rr.Code != 400 {
			t.Fatalf("%s: %d", bad, rr.Code)
		}
	}
	if rr := do(t, h, "POST", "/api/v1/sites/2/clone", `{"domain":"x.example.com"}`, ck); rr.Code != 400 {
		t.Fatalf("app site: %d", rr.Code)
	}
	tok := func() string {
		rr := do(t, h, "POST", "/api/v1/tokens", `{"name":"okur","scope":"read"}`, ck)
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out.Token
	}()
	if rr := bearer(h, "POST", "/api/v1/sites/1/clone", `{"domain":"y.example.com"}`, tok); rr.Code != 403 {
		t.Fatalf("read token: %d", rr.Code)
	}
	n := len(prov.clones)
	prov.fail = true
	if rr := do(t, h, "POST", "/api/v1/sites/1/clone", `{"domain":"z.example.com"}`, ck); rr.Code != 500 || len(prov.clones) != n+1 {
		t.Fatalf("failure: %d", rr.Code)
	}
	if rr := do(t, h, "GET", "/api/v1/sites", "", ck); strings.Contains(rr.Body.String(), "z.example.com") {
		t.Fatal("failed clone must not be registered")
	}
}

func (f *fakeBackupProv) Push(src, dst, what string) (sites.Result, error) {
	f.pushes = append(f.pushes, src+">"+dst+"|"+what)
	if f.fail {
		return sites.Result{Steps: []string{"güvenlik yedeği alındı"}}, fmt.Errorf("site yüklenemedi, geri yüklendi")
	}
	return sites.Result{Steps: []string{"aktarıldı"}}, nil
}

func TestPushEndpoint(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &fakeBackupProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	do(t, h, "POST", "/api/v1/sites", `{"domain":"live.example.com","kind":"wordpress","admin_email":"a@b.com"}`, ck)
	do(t, h, "POST", "/api/v1/sites", `{"domain":"stg.live2.example.com","kind":"wordpress","admin_email":"a@b.com"}`, ck)
	do(t, h, "POST", "/api/v1/sites", `{"domain":"app.example.com","kind":"nextjs","repo_url":"https://github.com/a/b"}`, ck)
	push := func(body string) (int, string) {
		rr := do(t, h, "POST", "/api/v1/sites/2/push", body, ck)
		return rr.Code, rr.Body.String()
	}
	if c, b := push(`{"target_id":1,"what":"code"}`); c != 400 || len(prov.pushes) != 0 || !strings.Contains(b, "live.example.com") {
		t.Fatalf("without confirmation must be refused: %d %s", c, b)
	}
	if c, _ := push(`{"target_id":1,"what":"code","confirm_domain":"stg.live2.example.com"}`); c != 400 || len(prov.pushes) != 0 {
		t.Fatalf("confirming the SOURCE domain must not work: %d", c)
	}
	for _, bad := range []string{`{"target_id":1,"what":"uploads","confirm_domain":"live.example.com"}`, `{"target_id":3,"what":"all","confirm_domain":"app.example.com"}`,
		`{"target_id":2,"what":"all","confirm_domain":"stg.live2.example.com"}`, `{"target_id":99,"what":"all","confirm_domain":"x.com"}`} {
		if c, _ := push(bad); c != 400 || len(prov.pushes) != 0 {
			t.Fatalf("%s: %d", bad, c)
		}
	}
	if c, b := push(`{"target_id":1,"what":"all","confirm_domain":"Live.Example.com"}`); c != 200 || len(prov.pushes) != 1 || prov.pushes[0] != "stg.live2.example.com>live.example.com|all" {
		t.Fatalf("push: %d %s %v", c, b, prov.pushes)
	}
	tok := func() string {
		rr := do(t, h, "POST", "/api/v1/tokens", `{"name":"okur","scope":"read"}`, ck)
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out.Token
	}()
	if rr := bearer(h, "POST", "/api/v1/sites/2/push", `{"target_id":1,"what":"all","confirm_domain":"live.example.com"}`, tok); rr.Code != 403 || len(prov.pushes) != 1 {
		t.Fatalf("read token: %d", rr.Code)
	}
	prov.fail = true
	if c, b := push(`{"target_id":1,"what":"db","confirm_domain":"live.example.com"}`); c != 500 || !strings.Contains(b, "geri yüklendi") || !strings.Contains(b, "güvenlik yedeği alındı") {
		t.Fatalf("failure: %d %s", c, b)
	}
}
