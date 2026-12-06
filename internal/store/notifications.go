package store

import (
	"strings"
	"time"
)

// Panel içi bildirim kutusu (üst çubuktaki zil). Olaylar olay anında yazılır; okundu durumu kullanıcı başınadır
// (bir yöneticinin "okundu" demesi diğerinin okunmamışlarını silmez).
const (
	notifKeepRows = 500
	notifKeepDays = 90
)

// Notification bildirim kutusundaki bir satırdır.
type Notification struct {
	ID        int64     `json:"id"`
	At        time.Time `json:"at"`
	Kind      string    `json:"kind"`  // backup_failed | site_down | security_scan | ssl_expiry | disk_full | memory_high | login_failed | ...
	Level     string    `json:"level"` // info | warn | crit
	Title     string    `json:"title"`
	Body      string    `json:"body,omitempty"`
	Site      string    `json:"site,omitempty"`      // ilgili alan adı (varsa)
	Delivered string    `json:"delivered,omitempty"` // "webhook,email" | "quiet" | "" (yalnızca panel)
	Read      bool      `json:"read"`
}

func (s *Store) migrateNotifications() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS notifications(
  id INTEGER PRIMARY KEY, at INTEGER NOT NULL, kind TEXT NOT NULL, level TEXT NOT NULL,
  title TEXT NOT NULL, body TEXT NOT NULL DEFAULT '', site TEXT NOT NULL DEFAULT '',
  dedupe TEXT NOT NULL DEFAULT '', delivered TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS notifications_at ON notifications(at);
CREATE INDEX IF NOT EXISTS notifications_dedupe ON notifications(dedupe, at);
CREATE TABLE IF NOT EXISTS notification_reads(
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  notif_id INTEGER NOT NULL REFERENCES notifications(id) ON DELETE CASCADE,
  PRIMARY KEY(user_id, notif_id))`)
	return err
}

// AddNotification bir bildirimi kutuya yazar ve eski satırları budar. Kimliği döndürür.
func (s *Store) AddNotification(n Notification, dedupe string) (int64, error) {
	now := time.Now()
	r, err := s.db.Exec(`INSERT INTO notifications(at,kind,level,title,body,site,dedupe,delivered) VALUES(?,?,?,?,?,?,?,?)`,
		now.Unix(), n.Kind, n.Level, n.Title, n.Body, n.Site, dedupe, n.Delivered)
	if err != nil {
		return 0, err
	}
	id, _ := r.LastInsertId()
	_, _ = s.db.Exec(`DELETE FROM notifications WHERE at<?`, now.Unix()-int64(notifKeepDays)*86400)
	_, _ = s.db.Exec(`DELETE FROM notifications WHERE id<=(SELECT MAX(id) FROM notifications)-?`, notifKeepRows)
	return id, nil
}

// SetNotificationDelivered gönderim sonucunu satıra yazar.
func (s *Store) SetNotificationDelivered(id int64, delivered string) {
	_, _ = s.db.Exec(`UPDATE notifications SET delivered=? WHERE id=?`, delivered, id)
}

// RecentNotification: aynı dedupe anahtarıyla since'ten sonra yazılmış kayıt var mı.
func (s *Store) RecentNotification(dedupe string, since time.Time) bool {
	if dedupe == "" {
		return false
	}
	var n int
	_ = s.db.QueryRow(`SELECT count(*) FROM notifications WHERE dedupe=? AND at>=?`, dedupe, since.Unix()).Scan(&n)
	return n > 0
}

// ListNotifications kullanıcının gözüyle en yeni bildirimleri (okundu bilgisiyle) döndürür; ikinci değer toplam sayıdır.
func (s *Store) ListNotifications(userID int64, limit, offset int, unreadOnly bool) ([]Notification, int, error) {
	where := ""
	if unreadOnly {
		where = ` WHERE NOT EXISTS (SELECT 1 FROM notification_reads r WHERE r.notif_id=n.id AND r.user_id=?)`
	}
	var total int
	args := []any{}
	if unreadOnly {
		args = append(args, userID)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM notifications n`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT n.id,n.at,n.kind,n.level,n.title,n.body,n.site,n.delivered,
	  EXISTS (SELECT 1 FROM notification_reads r WHERE r.notif_id=n.id AND r.user_id=?) FROM notifications n` + where + ` ORDER BY n.id DESC LIMIT ? OFFSET ?`
	qa := append([]any{userID}, args...)
	qa = append(qa, limit, offset)
	rows, err := s.db.Query(q, qa...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Notification{}
	for rows.Next() {
		var n Notification
		var ts int64
		if err := rows.Scan(&n.ID, &ts, &n.Kind, &n.Level, &n.Title, &n.Body, &n.Site, &n.Delivered, &n.Read); err != nil {
			return nil, 0, err
		}
		n.At = time.Unix(ts, 0)
		out = append(out, n)
	}
	return out, total, rows.Err()
}

// UnreadNotifications kullanıcının okumadığı bildirim sayısı.
func (s *Store) UnreadNotifications(userID int64) int {
	var n int
	_ = s.db.QueryRow(`SELECT count(*) FROM notifications n WHERE NOT EXISTS (SELECT 1 FROM notification_reads r WHERE r.notif_id=n.id AND r.user_id=?)`, userID).Scan(&n)
	return n
}

// MarkNotificationsRead verilen kimlikleri (ya da ids boşsa hepsini) kullanıcı için okundu yapar.
func (s *Store) MarkNotificationsRead(userID int64, ids []int64) error {
	if len(ids) == 0 {
		_, err := s.db.Exec(`INSERT OR IGNORE INTO notification_reads(user_id,notif_id) SELECT ?,id FROM notifications`, userID)
		return err
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := []any{userID}
	for _, id := range ids {
		args = append(args, id)
	}
	_, err := s.db.Exec(`INSERT OR IGNORE INTO notification_reads(user_id,notif_id) SELECT ?,id FROM notifications WHERE id IN (`+ph+`)`, args...)
	return err
}

// ClearNotifications bildirim geçmişini siler (okundu kayıtları zincirleme gider).
func (s *Store) ClearNotifications() (int64, error) {
	r, err := s.db.Exec(`DELETE FROM notifications`)
	if err != nil {
		return 0, err
	}
	n, _ := r.RowsAffected()
	return n, nil
}
