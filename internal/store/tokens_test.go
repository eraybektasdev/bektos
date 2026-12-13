package store

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// Eski (süre/IP sütunsuz) bir veritabanı açılınca token'lar kısıtsız ve süresiz kalır.
func TestTokenAccessMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`CREATE TABLE tokens(id INTEGER PRIMARY KEY, name TEXT NOT NULL, hash TEXT UNIQUE NOT NULL, scope TEXT NOT NULL,
		created_at INTEGER NOT NULL, last_used INTEGER NOT NULL DEFAULT 0);
		INSERT INTO tokens(name,hash,scope,created_at) VALUES('eski','h1','full',1)`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tk, err := st.TokenByHash("h1")
	if err != nil {
		t.Fatal(err)
	}
	if tk.Expires != nil || tk.Expired || len(tk.AllowedIPs) != 0 || tk.ExpiredAt(time.Now().Add(1000*time.Hour)) {
		t.Fatalf("eski token süresiz ve kısıtsız olmalı: %+v", tk)
	}
}

func TestUpdateToken(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tk, _ := st.CreateToken("a", "h", "custom")
	if err := st.UpdateToken(999, TokenUpdate{}); err != ErrNotFound {
		t.Fatalf("olmayan token ErrNotFound: %v", err)
	}
	exp := time.Now().Add(time.Hour).Unix()
	ips := []string{"10.0.0.0/8"}
	perms := map[string]string{"sites": "read"}
	if err := st.UpdateToken(tk.ID, TokenUpdate{ExpiresUnix: &exp, IPs: &ips, Perms: &perms}); err != nil {
		t.Fatal(err)
	}
	got, _ := st.TokenByID(tk.ID)
	if got.Expires == nil || got.Expires.Unix() != exp || len(got.AllowedIPs) != 1 || got.Perms["sites"] != "read" || got.Expired {
		t.Fatalf("güncelleme: %+v", got)
	}
	// nil alanlara dokunulmaz; 0 süreyi, boş liste IP kısıtını kaldırır
	zero, none := int64(0), []string{}
	if err := st.UpdateToken(tk.ID, TokenUpdate{IPs: &none}); err != nil {
		t.Fatal(err)
	}
	got, _ = st.TokenByID(tk.ID)
	if got.Expires == nil || len(got.AllowedIPs) != 0 {
		t.Fatalf("yalnızca IP kalkmalı: %+v", got)
	}
	if err := st.UpdateToken(tk.ID, TokenUpdate{ExpiresUnix: &zero}); err != nil {
		t.Fatal(err)
	}
	got, _ = st.TokenByID(tk.ID)
	if got.Expires != nil {
		t.Fatalf("süre kalkmalı: %+v", got)
	}
	// geçmiş süre = dolmuş; liste de bunu işaretler; TokenByHash kullanımı kaydetmez
	past := time.Now().Add(-time.Minute).Unix()
	_ = st.UpdateToken(tk.ID, TokenUpdate{ExpiresUnix: &past})
	l, _ := st.ListTokens()
	if len(l) != 1 || !l[0].Expired {
		t.Fatalf("liste dolmuşu işaretlemeli: %+v", l)
	}
	if _, err := st.TokenByHash("h"); err != nil {
		t.Fatal(err)
	}
	if g, _ := st.TokenByID(tk.ID); !g.LastUsed.IsZero() {
		t.Fatalf("TokenByHash kullanım yazmamalı: %v", g.LastUsed)
	}
	st.TouchToken(tk.ID)
	if g, _ := st.TokenByID(tk.ID); g.LastUsed.IsZero() {
		t.Fatal("TouchToken kullanım yazmalı")
	}
}
