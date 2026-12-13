package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

// Eski şemadan (owner_id ve bayi tabloları yok) yükseltme: veri korunur, geçiş tekrar çalışabilir.
func TestResellerSchemaUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE users(id INTEGER PRIMARY KEY, username TEXT UNIQUE NOT NULL, password_hash TEXT NOT NULL, role TEXT NOT NULL DEFAULT 'admin');
INSERT INTO users(username,password_hash,role) VALUES('eski','h','client')`)
	if err != nil {
		t.Fatal(err)
	}
	old.Close()
	for i := 0; i < 2; i++ {
		st, err := Open(path)
		if err != nil {
			t.Fatalf("açılış %d: %v", i, err)
		}
		u, err := st.UserByName("eski")
		if err != nil || u.Role != "client" || st.UserOwner(u.ID) != 0 {
			t.Fatalf("%+v %v", u, err)
		}
		if l, err := st.ListResellers(); err != nil || len(l) != 0 {
			t.Fatalf("%v %v", l, err)
		}
		st.Close()
	}
}

func TestResellerLifecycleAndCascade(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	r, err := st.CreateReseller("bayi", "h", "b@example.com", ResellerLimits{MaxSites: 2, MaxClients: 1, DiskMB: 10, TrafficGB: 5}, Brand{Name: "Acme", LogoURL: "https://x.example.com/l.png"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateReseller("bayi2", "h", "B@EXAMPLE.com", ResellerLimits{}, Brand{}); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("e-posta çakışması: %v", err)
	}
	if _, err := st.UserByName("bayi2"); err == nil {
		t.Fatal("başarısız bayi oluşturma yarım hesap bırakmamalı")
	}
	rs, err := st.ResellerByID(r.ID)
	if err != nil || rs.MaxSites != 2 || rs.PanelName != "Acme" || rs.Email != "b@example.com" {
		t.Fatalf("%+v %v", rs, err)
	}
	if _, err := st.ResellerByID(9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
	// bayi olmayan kullanıcı ResellerByID'de görünmez
	adm, _ := st.CreateUser("yonetici", "h", "admin")
	if _, err := st.ResellerByID(adm.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("yönetici bayi sayılmamalı: %v", err)
	}
	c, err := st.CreateClientFor(r.ID, "musteri", "h", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateClientFor(r.ID, "musteri2", "h", ""); !errors.Is(err, ErrQuota) {
		t.Fatalf("müşteri kotası: %v", err)
	}
	if _, err := st.CreateClientFor(9999, "x1234", "h", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("olmayan bayi: %v", err)
	}
	if st.BrandFor(c.ID) == nil || st.BrandFor(c.ID).Name != "Acme" || st.BrandFor(r.ID) == nil || st.BrandFor(adm.ID) != nil {
		t.Fatal("marka yalnızca bayi ve müşterisine görünmeli")
	}
	s1, _ := st.CreateSite("a.example.com", "static", "active", 0, "", "")
	if err := st.AssignSiteToReseller(s1.ID, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.SetClientSitesOf(r.ID, c.ID, []int64{s1.ID}); err != nil {
		t.Fatal(err)
	}
	rs, _ = st.ResellerByID(r.ID)
	if rs.Clients != 1 || rs.Sites != 1 {
		t.Fatalf("sayaçlar: %+v", rs)
	}
	// site silinince sahiplik ve atama gider
	if err := st.DeleteSite(s1.ID); err != nil {
		t.Fatal(err)
	}
	if st.SiteReseller(s1.ID) != 0 {
		t.Fatal("sahiplik kalmamalı")
	}
	if got, _ := st.UserSites(c.ID); len(got) != 0 {
		t.Fatal("atama kalmamalı")
	}
	if err := st.SetResellerLimits(r.ID, ResellerLimits{MaxSites: 9}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetResellerLimits(9999, ResellerLimits{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
	// müşteri bayiden ayrılınca marka görünmez
	if err := st.ClearUserOwner(c.ID); err != nil {
		t.Fatal(err)
	}
	if st.BrandFor(c.ID) != nil {
		t.Fatal("ayrılan müşteri marka görmemeli")
	}
	// hesap silinince bayi satırı da gider
	if err := st.DeleteUser(r.ID); err != nil {
		t.Fatal(err)
	}
	if l, _ := st.ListResellers(); len(l) != 0 {
		t.Fatalf("%v", l)
	}
}

// CreateResellerSite: site kaydı ve sahiplik birlikte yazılır; bayi yoksa ya da alan adı varsa hiçbiri yazılmaz.
func TestCreateResellerSiteAtomic(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	r, err := st.CreateReseller("bayi", "h", "", ResellerLimits{}, Brand{})
	if err != nil {
		t.Fatal(err)
	}
	s, err := st.CreateResellerSite(r.ID, "a.example.com", "static", "active", 0, "", "")
	if err != nil || st.SiteReseller(s.ID) != r.ID {
		t.Fatalf("site bayiye bağlanmadı: %v", err)
	}
	if _, err := st.CreateResellerSite(r.ID, "a.example.com", "static", "active", 0, "", ""); err == nil {
		t.Fatal("yinelenen alan adı kabul edildi")
	}
	if _, err := st.CreateResellerSite(r.ID+999, "b.example.com", "static", "active", 0, "", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("olmayan bayi: %v", err)
	}
	if l, _ := st.ListSites(); len(l) != 1 {
		t.Fatalf("başarısız işlem satır bıraktı: %d site", len(l))
	}
}
