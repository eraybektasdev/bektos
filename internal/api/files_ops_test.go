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

type filesOpsProv struct {
	sites.DryRun
	ops []sites.FileOp
}

func (p *filesOpsProv) Files(_ string, op sites.FileOp) (sites.FileResult, error) {
	p.ops = append(p.ops, op)
	switch op.Op {
	case "trash":
		return sites.FileResult{Note: "1700000000-abcdef01"}, nil
	case "trash_list":
		return sites.FileResult{Trash: []sites.TrashEntry{{ID: "1700000000-abcdef01", Path: "/a.txt", Type: "file", Size: 5, At: 1700000000}}}, nil
	case "trash_restore":
		return sites.FileResult{Note: "/a.txt"}, nil
	case "zip", "unzip":
		return sites.FileResult{Count: 3}, nil
	}
	return sites.FileResult{}, nil
}

func TestFileManagerExtras(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &filesOpsProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	wp, _ := st.CreateSite("wp.example.com", "wordpress", "active", 0, "", "")
	app, _ := st.CreateSite("app.example.com", "nextjs", "active", 3001, "https://github.com/a/b", "main")
	mail, _ := st.CreateSite("x.example.com", "other", "active", 0, "", "")
	b := fmt.Sprintf("/api/v1/sites/%d/files", wp.ID)
	last := func() sites.FileOp { return prov.ops[len(prov.ops)-1] }

	// chmod: the mode is checked before it reaches the agent
	if rr := do(t, h, "POST", b+"/chmod", `{"path":"/a.txt","mode":"640"}`, ck); rr.Code != 200 || last().Op != "chmod" || last().Mode != "640" {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	n := len(prov.ops)
	for _, bad := range []string{`{"path":"/a","mode":"777"}`, `{"path":"/a","mode":"4755"}`, `{"path":"/a","mode":"xyz"}`, `{"path":"/a","mode":"644","recursive":true,"dir_mode":"777"}`, `{"path":"/a","mode":"644","recursive":true}`, `{"path":"/a","mode":"644","evil":1}`} {
		if rr := do(t, h, "POST", b+"/chmod", bad, ck); rr.Code != 400 {
			t.Errorf("%s: %d", bad, rr.Code)
		}
	}
	if len(prov.ops) != n {
		t.Fatal("geçersiz istek ajana ulaştı")
	}
	if rr := do(t, h, "POST", b+"/chmod", `{"path":"/d","mode":"644","dir_mode":"755","recursive":true}`, ck); rr.Code != 200 || !last().Recursive || last().DirMode != "755" {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}

	// zip / unzip
	if rr := do(t, h, "POST", b+"/zip", `{"paths":["/a","/b"],"to":"/x.zip"}`, ck); rr.Code != 200 || len(last().Paths) != 2 || !strings.Contains(rr.Body.String(), `"count":3`) {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	n = len(prov.ops)
	for _, bad := range []string{`{"paths":[],"to":"/x.zip"}`, `{"paths":["/a"],"to":"/x.tar"}`, `{"paths":["/a"]}`} {
		if rr := do(t, h, "POST", b+"/zip", bad, ck); rr.Code != 400 {
			t.Errorf("%s: %d", bad, rr.Code)
		}
	}
	many, _ := json.Marshal(map[string]any{"paths": make([]string, sites.MaxZipPaths+1), "to": "/x.zip"})
	if rr := do(t, h, "POST", b+"/zip", string(many), ck); rr.Code != 400 {
		t.Errorf("çok öğe: %d", rr.Code)
	}
	if len(prov.ops) != n {
		t.Fatal("geçersiz zip isteği ajana ulaştı")
	}
	if rr := do(t, h, "POST", b+"/unzip", `{"path":"/x.zip","to":"/out"}`, ck); rr.Code != 200 || last().Op != "unzip" || last().Overwrite {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	// overwriting needs the domain typed
	n = len(prov.ops)
	if rr := do(t, h, "POST", b+"/unzip", `{"path":"/x.zip","overwrite":true}`, ck); rr.Code != 400 || !strings.Contains(rr.Body.String(), "confirm_domain") || len(prov.ops) != n {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "POST", b+"/unzip", `{"path":"/x.zip","overwrite":true,"confirm_domain":"baska.com"}`, ck); rr.Code != 400 || len(prov.ops) != n {
		t.Fatalf("%d", rr.Code)
	}
	if rr := do(t, h, "POST", b+"/unzip", `{"path":"/x.zip","overwrite":true,"confirm_domain":"wp.example.com"}`, ck); rr.Code != 200 || !last().Overwrite {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}

	// trash: list, restore, purge one, empty
	if rr := do(t, h, "GET", b+"/trash", "", ck); rr.Code != 200 || !strings.Contains(rr.Body.String(), "1700000000-abcdef01") || !strings.Contains(rr.Body.String(), `"keep_days":30`) {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "POST", b+"/trash/restore", `{"id":"1700000000-abcdef01"}`, ck); rr.Code != 200 || last().Op != "trash_restore" || !strings.Contains(rr.Body.String(), "/a.txt") {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	n = len(prov.ops)
	for _, bad := range []string{`{"id":"../../x"}`, `{"id":""}`, `{"id":"1700000000-ABCDEF01"}`} {
		if rr := do(t, h, "POST", b+"/trash/restore", bad, ck); rr.Code != 400 {
			t.Errorf("%s: %d", bad, rr.Code)
		}
	}
	if rr := do(t, h, "DELETE", b+"/trash?id=1700000000-abcdef01", "", ck); rr.Code != 400 || !strings.Contains(rr.Body.String(), "confirm_domain") {
		t.Fatalf("kalıcı silme onaysız: %d", rr.Code)
	}
	if rr := do(t, h, "DELETE", b+"/trash?confirm_domain=wp.example.com", "", ck); rr.Code != 200 || last().Op != "trash_empty" {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "DELETE", b+"/trash?id=1700000000-abcdef01&confirm_domain=wp.example.com", "", ck); rr.Code != 200 || last().Op != "trash_purge" || last().ID != "1700000000-abcdef01" {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "DELETE", b+"/trash?id=../x&confirm_domain=wp.example.com", "", ck); rr.Code != 400 {
		t.Fatalf("%d", rr.Code)
	}
	if len(prov.ops) != n+2 {
		t.Fatalf("beklenen 2 işlem, ajana %d gitti", len(prov.ops)-n)
	}

	// Node/Next sites have all of it; other kinds none
	if rr := do(t, h, "GET", fmt.Sprintf("/api/v1/sites/%d/files/trash", app.ID), "", ck); rr.Code != 200 {
		t.Fatalf("app: %d", rr.Code)
	}
	if rr := do(t, h, "POST", fmt.Sprintf("/api/v1/sites/%d/files/zip", mail.ID), `{"paths":["/a"],"to":"/x.zip"}`, ck); rr.Code != 400 {
		t.Fatalf("bilinmeyen tür: %d", rr.Code)
	}

	// audit: moves to the trash and permanent removals are told apart, nothing sensitive in them
	rows, _ := st.ListAudit(50)
	seen := map[string]bool{}
	for _, e := range rows {
		seen[e.Action] = true
	}
	for _, a := range []string{"files.chmod", "files.zip", "files.unzip", "files.trash.restore", "files.trash.empty", "files.trash.purge"} {
		if !seen[a] {
			t.Errorf("denetim kaydı yok: %s", a)
		}
	}

	// tokens: reading the trash is fine, everything else follows the file permission
	tk := do(t, h, "POST", "/api/v1/tokens", `{"name":"okur","scope":"read"}`, ck).Body.String()
	i := strings.Index(tk, `"token":"`)
	read := tk[i+9 : i+9+strings.Index(tk[i+9:], `"`)]
	n = len(prov.ops)
	if rr := bearer(h, "GET", b+"/trash", "", read); rr.Code != 200 {
		t.Fatalf("salt okunur token çöp kutusunu görebilmeli: %d", rr.Code)
	}
	for _, c := range [][3]string{{"POST", "/chmod", `{"path":"/a","mode":"644"}`}, {"POST", "/zip", `{"paths":["/a"],"to":"/x.zip"}`}, {"POST", "/unzip", `{"path":"/x.zip"}`}, {"POST", "/trash/restore", `{"id":"1700000000-abcdef01"}`}, {"DELETE", "/trash?confirm_domain=wp.example.com", ``}} {
		if rr := bearer(h, c[0], b+c[1], c[2], read); rr.Code != 403 {
			t.Errorf("%s%s: salt okunur token yazabildi: %d", c[0], c[1], rr.Code)
		}
	}
	if len(prov.ops) != n+1 {
		t.Fatal("salt okunur token ajana yazma işlemi gönderdi")
	}
	// a custom token without the files permission sees none of it
	cu := do(t, h, "POST", "/api/v1/tokens", `{"name":"ozel","scope":"custom","perms":{"sites":"read"}}`, ck).Body.String()
	i = strings.Index(cu, `"token":"`)
	custom := cu[i+9 : i+9+strings.Index(cu[i+9:], `"`)]
	if rr := bearer(h, "GET", b+"/trash", "", custom); rr.Code != 403 {
		t.Fatalf("dosya izni olmayan özel token: %d", rr.Code)
	}
}
