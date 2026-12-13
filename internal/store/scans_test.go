package store

import (
	"path/filepath"
	"testing"
)

func TestListScans(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if l, err := st.ListScans(); err != nil || l == nil || len(l) != 0 {
		t.Fatalf("boş liste (nil değil): %v %v", l, err)
	}
	a, _ := st.CreateSite("a.com", "wordpress", "active", 0, "", "")
	b, _ := st.CreateSite("b.com", "wordpress", "active", 0, "", "")
	_ = st.SaveScan(a.ID, `{"score":90}`)
	_ = st.SaveScan(b.ID, `{"score":10}`)
	_ = st.SaveScan(a.ID, `{"score":95}`) // üzerine yazar: site başına tek satır
	l, err := st.ListScans()
	if err != nil || len(l) != 2 || l[0].SiteID != a.ID || l[0].Report != `{"score":95}` || l[0].At.IsZero() {
		t.Fatalf("liste: %+v %v", l, err)
	}
	if err := st.DeleteSite(b.ID); err != nil {
		t.Fatal(err)
	}
	if l, _ = st.ListScans(); len(l) != 1 {
		t.Fatalf("site silinince rapor da gitmeli (cascade): %+v", l)
	}
}
