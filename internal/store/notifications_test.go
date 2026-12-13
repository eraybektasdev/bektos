package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestNotificationsReadStatePerUser(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := st.CreateUser("ayse", "h", "admin")
	b, _ := st.CreateUser("veli", "h", "viewer")
	var ids []int64
	for i := 0; i < 3; i++ {
		id, err := st.AddNotification(Notification{Kind: "k", Level: "warn", Title: "t"}, "")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if st.UnreadNotifications(a.ID) != 3 || st.UnreadNotifications(b.ID) != 3 {
		t.Fatal("başta hepsi okunmamış")
	}
	if err := st.MarkNotificationsRead(a.ID, ids[:1]); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkNotificationsRead(a.ID, ids[:1]); err != nil { // tekrar zararsız
		t.Fatal(err)
	}
	if st.UnreadNotifications(a.ID) != 2 || st.UnreadNotifications(b.ID) != 3 {
		t.Fatal("okundu durumu kullanıcıya özel olmalı")
	}
	// var olmayan kimlik yok sayılır
	if err := st.MarkNotificationsRead(a.ID, []int64{9999}); err != nil || st.UnreadNotifications(a.ID) != 2 {
		t.Fatal("olmayan kimlik etkisiz olmalı")
	}
	if err := st.MarkNotificationsRead(b.ID, nil); err != nil || st.UnreadNotifications(b.ID) != 0 {
		t.Fatal("hepsini okundu yap")
	}
	l, total, _ := st.ListNotifications(a.ID, 10, 0, false)
	if total != 3 || len(l) != 3 || !l[2].Read || l[0].Read {
		t.Fatalf("okundu bayrağı: %+v", l)
	}
	// kullanıcı silinince okundu kayıtları gider
	if err := st.DeleteUser(b.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := st.ClearNotifications(); err != nil || n != 3 {
		t.Fatalf("temizle: %d %v", n, err)
	}
}

func TestNotificationsPruneAndDedupe(t *testing.T) {
	st, _ := Open(filepath.Join(t.TempDir(), "t.db"))
	for i := 0; i < notifKeepRows+20; i++ {
		_, _ = st.AddNotification(Notification{Kind: "k", Level: "info", Title: "t"}, "")
	}
	if _, total, _ := st.ListNotifications(0, 1, 0, false); total != notifKeepRows {
		t.Fatalf("satır sınırı: %d", total)
	}
	_, _ = st.AddNotification(Notification{Kind: "k", Level: "info", Title: "d"}, "anahtar")
	if !st.RecentNotification("anahtar", time.Now().Add(-time.Hour)) || st.RecentNotification("baska", time.Now().Add(-time.Hour)) || st.RecentNotification("", time.Now().Add(-time.Hour)) {
		t.Fatal("dedupe araması")
	}
	if st.RecentNotification("anahtar", time.Now().Add(time.Hour)) {
		t.Fatal("pencere dışı")
	}
}
