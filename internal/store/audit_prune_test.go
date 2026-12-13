package store

import (
	"path/filepath"
	"testing"
	"time"
)

// The audit table used to grow without bound and every search scanned it on the only connection.
func TestAuditIsPruned(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Duration(auditKeepDays+5) * 24 * time.Hour).Unix()
	if _, err := s.db.Exec(`INSERT INTO audit(actor,action,detail,ip,at) VALUES('a','eski','x','',?)`, old); err != nil {
		t.Fatal(err)
	}
	s.Audit("a", "yeni", "y")
	s.PruneAudit(time.Now())
	l, total, err := s.QueryAudit(AuditFilter{})
	if err != nil || total != 1 || l[0].Action != "yeni" {
		t.Fatalf("saklama süresi dolan kayıt silinmeli: %v %d %+v", err, total, l)
	}
	// periodic pruning runs from the insert path too
	if _, err := s.db.Exec(`INSERT INTO audit(actor,action,detail,ip,at) VALUES('a','eski2','x','',?)`, old); err != nil {
		t.Fatal(err)
	}
	s.auditN.Store(auditPruneEvery - 1)
	s.Audit("a", "tetik", "z")
	if _, total, _ = s.QueryAudit(AuditFilter{}); total != 2 {
		t.Fatalf("ekleme yolundaki periyodik budama çalışmadı: %d", total)
	}
}

func TestAuditIndexes(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"audit_ip", "audit_action", "audit_actor", "audit_at"} {
		var n int
		if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='index' AND name=?`, name).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s indeksi yok", name)
		}
	}
}

// A slow audit search must not hold the connection every session/token check needs: with the only read/write
// connection busy, the audit queries still answer (they use their own read-only handle).
func TestAuditSearchDoesNotNeedMainConnection(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	s.Audit("admin", "site.create", "a.example.com")
	tx, err := s.db.Begin() // takes the one and only main connection
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	done := make(chan error, 1)
	go func() {
		l, total, err := s.QueryAudit(AuditFilter{Q: "example"})
		if err == nil && (total != 1 || len(l) != 1) {
			err = errNotFoundRows
		}
		if err == nil {
			_, _, _, err = s.AuditFacets()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("denetim araması ana bağlantıyı bekledi")
	}
}

var errNotFoundRows = errorString("beklenen satır dönmedi")

type errorString string

func (e errorString) Error() string { return string(e) }
