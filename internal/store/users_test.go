package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// Eski (e-posta, askı ve oturum ayrıntısı olmayan) şemadan yükseltme: veri korunur, geçişler tekrar çalışabilir.
func TestUserSchemaUpgradeKeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE users(id INTEGER PRIMARY KEY, username TEXT UNIQUE NOT NULL, password_hash TEXT NOT NULL, role TEXT NOT NULL DEFAULT 'admin');
CREATE TABLE sessions(token_hash TEXT PRIMARY KEY, user_id INTEGER NOT NULL, expires_at INTEGER NOT NULL);
INSERT INTO users(username,password_hash,role) VALUES('eski','h','admin');
INSERT INTO sessions VALUES('abcdef0123456789abcdef',1,` + strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10) + `)`)
	if err != nil {
		t.Fatal(err)
	}
	old.Close()
	for i := 0; i < 2; i++ { // ikinci açılış: ALTER/CREATE tekrarında hata vermemeli
		st, err := Open(path)
		if err != nil {
			t.Fatalf("açılış %d: %v", i, err)
		}
		u, err := st.UserByName("eski")
		if err != nil || u.Role != "admin" || u.Disabled || u.Email != "" || u.LastLogin != nil {
			t.Fatalf("%+v %v", u, err)
		}
		if got, err := st.UserBySession("abcdef0123456789abcdef"); err != nil || got.ID != u.ID {
			t.Fatalf("eski oturum sürmeli: %v", err)
		}
		l, _ := st.ListSessions(u.ID, "abcdef0123456789abcdef")
		if len(l) != 1 || l[0].ID != "abcdef0123456789" || !l[0].Current {
			t.Fatalf("%+v", l)
		}
		st.Close()
	}
}

func TestDisableEmailAndAdminCount(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := st.CreateUser("a", "h", "admin")
	b, _ := st.CreateUser("b", "h", "admin")
	c, _ := st.CreateUser("c", "h", "viewer")
	if n, _ := st.CountActiveRoleExcept("admin", a.ID); n != 1 {
		t.Fatalf("a hariç aktif yönetici: %d", n)
	}
	_ = st.CreateSession("h1", b.ID, time.Hour)
	if err := st.SetUserDisabled(b.ID, true, "neden"); err != nil {
		t.Fatal(err)
	}
	if n, _ := st.CountActiveRoleExcept("admin", a.ID); n != 0 {
		t.Fatalf("askıdaki yönetici sayılmamalı: %d", n)
	}
	if _, err := st.UserBySession("h1"); !errors.Is(err, ErrNotFound) {
		t.Fatal("askıda oturum silinmeli")
	}
	if u, _ := st.UserByID(b.ID); !u.Disabled || u.DisabledReason != "neden" || u.DisabledAt == nil {
		t.Fatalf("%+v", u)
	}
	_ = st.SetUserDisabled(b.ID, false, "")
	if u, _ := st.UserByID(b.ID); u.Disabled || u.DisabledReason != "" || u.DisabledAt != nil {
		t.Fatalf("%+v", u)
	}
	// e-posta: benzersiz (harf duyarsız), boş olanlar çakışmaz
	if err := st.SetUserEmail(a.ID, "X@Example.com"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetUserEmail(b.ID, "x@example.COM"); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("yinelenen e-posta: %v", err)
	}
	if err := st.SetUserEmail(b.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := st.SetUserEmail(c.ID, ""); err != nil {
		t.Fatalf("iki boş e-posta çakışmamalı: %v", err)
	}
	if id, err := st.UserIDByEmail("x@EXAMPLE.com"); err != nil || id != a.ID {
		t.Fatalf("%d %v", id, err)
	}
}

func TestSessionsAndLoginHistory(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	u, _ := st.CreateUser("a", "h", "admin")
	_ = st.CreateSessionMeta("aaaaaaaaaaaaaaaa11", u.ID, time.Hour, "10.0.0.1", "Mozilla")
	_ = st.CreateSessionMeta("bbbbbbbbbbbbbbbb22", u.ID, time.Hour, "10.0.0.2", "curl")
	_ = st.CreateSessionMeta("cccccccccccccccc33", u.ID, -time.Minute, "", "") // süresi dolmuş: listelenmez
	l, _ := st.ListSessions(u.ID, "")
	if len(l) != 2 {
		t.Fatalf("%+v", l)
	}
	if err := st.DeleteSessionByID(u.ID, "aaaaaaaaaaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteSessionByID(u.ID, "aaaaaaaaaaaaaaaa"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
	other, _ := st.CreateUser("b", "h", "viewer")
	if err := st.DeleteSessionByID(other.ID, "bbbbbbbbbbbbbbbb"); !errors.Is(err, ErrNotFound) {
		t.Fatal("başkasının oturumu silinemez")
	}
	if n, _ := st.DeleteUserSessionsExcept(u.ID, "bbbbbbbbbbbbbbbb22"); n != 0 {
		t.Fatalf("korunan oturum silindi: %d", n)
	}

	st.RecordLogin(u.ID, "a", "10.0.0.1", "ua", "", true)
	st.RecordLogin(u.ID, "a", "10.0.0.9", "ua", "bad_password", false)
	st.RecordLogin(0, "yok", "10.0.0.9", "ua", "unknown_user", false)
	got, _ := st.UserByID(u.ID)
	if got.LastLogin == nil || time.Since(*got.LastLogin) > time.Minute {
		t.Fatalf("son giriş: %+v", got.LastLogin)
	}
	all, total, _ := st.QueryLogins(LoginFilter{})
	if total != 3 || all[0].Username != "yok" {
		t.Fatalf("%d %+v", total, all)
	}
	// başka bir hesabın aynı kimliği ya da adı geçmişi devralamaz
	if _, n, _ := st.QueryLogins(LoginFilter{UserID: u.ID, Username: "baska"}); n != 0 {
		t.Fatalf("kimlik+ad eşleşmeli: %d", n)
	}
	if _, n, _ := st.QueryLogins(LoginFilter{UserID: u.ID, Username: "A", Status: "failed"}); n != 1 {
		t.Fatalf("%d", n)
	}
	// eski kayıtlar bir sonraki girişte temizlenir
	_, _ = st.db.Exec(`INSERT INTO logins(user_id,username,at,ok) VALUES(?,?,?,1)`, u.ID, "a", time.Now().Add(-(loginKeepDays+1)*24*time.Hour).Unix())
	st.RecordLogin(u.ID, "a", "10.0.0.1", "ua", "", true)
	if _, n, _ := st.QueryLogins(LoginFilter{}); n != 4 {
		t.Fatalf("eski kayıt silinmeli (4 beklenir): %d", n)
	}
}
