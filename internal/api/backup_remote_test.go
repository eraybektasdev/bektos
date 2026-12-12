package api

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// remoteProv: remote backup is configured; the upload can be held back, and what "set" received is recorded.
type remoteProv struct {
	fakeBackupProv
	uploading chan struct{} // closed when an upload starts
	release   chan struct{} // the upload returns when this is closed
	set       []sites.RemoteConfig
}

func (p *remoteProv) Remote(op sites.RemoteOp) (sites.RemoteResult, error) {
	switch op.Op {
	case "status":
		return sites.RemoteResult{Status: &sites.RemoteStatus{Configured: true, Bucket: "kova"}}, nil
	case "upload":
		close(p.uploading)
		<-p.release
	case "set":
		p.set = append(p.set, *op.Config)
		return sites.RemoteResult{Status: &sites.RemoteStatus{Configured: true, Encrypted: true}}, nil
	}
	return sites.RemoteResult{}, nil
}

// The off-server upload of a manual backup can take hours; it must not keep createMu, which every other site operation
// (other sites' backups, restores, clones, updates) queues on.
func TestManualBackupUploadDoesNotHoldCreateMu(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &remoteProv{uploading: make(chan struct{}), release: make(chan struct{})}
	srv := New(st, prov)
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if rr := do(t, h, "POST", "/api/v1/sites", `{"domain":"yedek.example.com","kind":"nextjs","repo_url":"https://github.com/a/b"}`, ck); rr.Code != 201 {
		t.Fatalf("create: %d %s", rr.Code, rr.Body)
	}
	done := make(chan int, 1)
	go func() { done <- do(t, h, "POST", "/api/v1/sites/1/backups", `{}`, ck).Code }()
	select {
	case <-prov.uploading:
	case <-time.After(5 * time.Second):
		t.Fatal("the upload never started")
	}
	if !srv.createMu.TryLock() {
		close(prov.release)
		t.Fatal("createMu is held while the remote upload runs: one stuck depot would block every other operation")
	}
	srv.createMu.Unlock()
	close(prov.release)
	select {
	case code := <-done:
		if code != http.StatusOK {
			t.Fatalf("backup: %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("backup request did not finish")
	}
}

func TestRemoteSetPassesClearPassphrase(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &remoteProv{uploading: make(chan struct{}), release: make(chan struct{})}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	body := `{"region":"auto","bucket":"kova","access_key":"AKEXAMPLE1","keep":14,"clear_passphrase":true}`
	if rr := do(t, h, "PUT", "/api/v1/remote", body, ck); rr.Code != 200 {
		t.Fatalf("set: %d %s", rr.Code, rr.Body)
	}
	if len(prov.set) != 1 || !prov.set[0].ClearPassphrase || prov.set[0].Passphrase != "" {
		t.Fatalf("clear_passphrase must reach the agent: %+v", prov.set)
	}
	do(t, h, "PUT", "/api/v1/remote", `{"region":"auto","bucket":"kova","access_key":"AKEXAMPLE1","keep":14}`, ck)
	if len(prov.set) != 2 || prov.set[1].ClearPassphrase {
		t.Fatalf("a plain save must not clear the passphrase: %+v", prov.set)
	}
}
