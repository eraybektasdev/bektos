package store

import (
	"path/filepath"
	"strconv"
	"testing"
)

// sites.id has no AUTOINCREMENT, so the highest id is handed out again after a delete. The webhook secret of the deleted
// site ("hook_<id>") must not survive and authorize deploys on the next site that gets the same id.
func TestDeleteSiteDropsHookSecretAndReusedIDStartsClean(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.CreateSite("a.example.com", "node", "active", 3001, "", "")
	if err != nil {
		t.Fatal(err)
	}
	key := "hook_" + strconv.FormatInt(a.ID, 10)
	_ = st.SetSetting(key, "secret-of-a")
	_ = st.SetSetting("hook_9999", "other-site")
	if err := st.DeleteSite(a.ID); err != nil {
		t.Fatal(err)
	}
	if v, _ := st.GetSetting(key); v != "" {
		t.Fatalf("silinen sitenin webhook sırrı kaldı: %q", v)
	}
	if v, _ := st.GetSetting("hook_9999"); v != "other-site" {
		t.Fatalf("başka sitenin sırrına dokunulmamalı: %q", v)
	}
	// a secret left behind by an older panel version (deleted without cleanup) is dropped when the id is reused
	b, err := st.CreateSite("b.example.com", "node", "active", 3002, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if b.ID != a.ID {
		t.Skipf("kimlik yeniden kullanılmadı (%d, %d)", a.ID, b.ID)
	}
	_ = st.DeleteSite(b.ID)
	_ = st.SetSetting(key, "stale")
	c, err := st.CreateSite("c.example.com", "node", "active", 3003, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := st.GetSetting("hook_" + strconv.FormatInt(c.ID, 10)); v != "" {
		t.Fatalf("yeniden kullanılan kimlik eski sırrı devraldı: %q", v)
	}
}
