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
