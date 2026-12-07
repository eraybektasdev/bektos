package store

import (
	"path/filepath"
	"testing"
)

func TestCatalogInstallRecords(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := st.CatalogInstalls()
	if err != nil || len(m) != 0 {
		t.Fatalf("%v %v", m, err)
	}
	if err := st.SetCatalogInstall("a.example.com", "nextcloud", "35.0.3"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetCatalogInstall("b.example.com", "matomo", "6.0.0"); err != nil {
		t.Fatal(err)
	}
	m, _ = st.CatalogInstalls()
	if len(m) != 2 || m["a.example.com"].App != "nextcloud" || m["b.example.com"].Version != "6.0.0" || m["a.example.com"].At == 0 {
		t.Fatalf("%+v", m)
	}
	st.DeleteCatalogInstall("a.example.com")
	st.DeleteCatalogInstall("yok.example.com")
	if m, _ = st.CatalogInstalls(); len(m) != 1 || m["b.example.com"].App != "matomo" {
		t.Fatalf("%+v", m)
	}
	_ = st.SetSetting(catalogSettingKey, "{bozuk")
	if m, err = st.CatalogInstalls(); err != nil || len(m) != 0 {
		t.Fatalf("bozuk kayıt boş sayılmalı: %v %v", m, err)
	}
	if err := st.SetCatalogInstall("c.example.com", "laravel", "13.11.0"); err != nil {
		t.Fatal(err)
	}
}
