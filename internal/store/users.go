package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ---- kullanıcı yönetimi: e-posta, askıya alma, oturumlar, giriş geçmişi ----

// ErrEmailTaken: e-posta başka bir hesapta kayıtlı.
var ErrEmailTaken = errors.New("e-posta başka bir hesapta kayıtlı")

// SetUserEmail e-postayı yazar (boş = temizle). Büyük/küçük harf duyarsız benzersizdir.
func (s *Store) SetUserEmail(id int64, email string) error {
	_, err := s.db.Exec(`UPDATE users SET email=? WHERE id=?`, email, id)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return ErrEmailTaken
	}
	return err
}

// UserIDByEmail: e-postası eşleşen kullanıcı (büyük/küçük harf duyarsız); yoksa ErrNotFound.
func (s *Store) UserIDByEmail(email string) (int64, error) {
	var id int64
	err := s.db.QueryRow(`SELECT id FROM users WHERE email<>'' AND lower(email)=lower(?)`, email).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// SetUserDisabled hesabı askıya alır ya da açar. Askıya alırken tüm oturumlar aynı işlemde silinir.
func (s *Store) SetUserDisabled(id int64, on bool, reason string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if on {
		if _, err := tx.Exec(`UPDATE users SET disabled=1, disabled_reason=?, disabled_at=? WHERE id=?`, reason, time.Now().Unix(), id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id=?`, id); err != nil {
			return err
		}
	} else if _, err := tx.Exec(`UPDATE users SET disabled=0, disabled_reason='', disabled_at=0 WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// Session: açık bir panel oturumu. ID, oturum çerezinin özetinin ilk 16 karakteridir (çerezin kendisi değildir).
type Session struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	IP        string    `json:"ip,omitempty"`
	UserAgent string    `json:"user_agent,omitempty"`
	Current   bool      `json:"current"` // isteği yapan bu oturum
}

// SessionID: çerez özetinden herkese gösterilebilen oturum kimliği.
func SessionID(tokenHash string) string {
	if len(tokenHash) > 16 {
		return tokenHash[:16]
	}
	return tokenHash
}

// ListSessions: kullanıcının süresi dolmamış oturumları, en yeni başta. currentHash verilirse eşleşen işaretlenir.
func (s *Store) ListSessions(userID int64, currentHash string) ([]Session, error) {
	rows, err := s.db.Query(`SELECT token_hash,created_at,expires_at,ip,ua FROM sessions WHERE user_id=? AND expires_at>? ORDER BY created_at DESC, expires_at DESC`,
		userID, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var h string
		var c, e int64
		var x Session
		if err := rows.Scan(&h, &c, &e, &x.IP, &x.UserAgent); err != nil {
			return nil, err
		}
		x.ID = SessionID(h)
		if c > 0 {
			x.CreatedAt = time.Unix(c, 0)
		}
		x.ExpiresAt = time.Unix(e, 0)
		x.Current = currentHash != "" && h == currentHash
		out = append(out, x)
	}
	return out, rows.Err()
}

// SessionCounts: kullanıcı kimliği -> açık oturum sayısı.
func (s *Store) SessionCounts() (map[int64]int, error) {
	rows, err := s.db.Query(`SELECT user_id,COUNT(*) FROM sessions WHERE expires_at>? GROUP BY user_id`, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// DeleteSessionByID kullanıcının tek oturumunu sonlandırır; oturum yoksa ErrNotFound.
func (s *Store) DeleteSessionByID(userID int64, sid string) error {
	r, err := s.db.Exec(`DELETE FROM sessions WHERE user_id=? AND substr(token_hash,1,16)=?`, userID, sid)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteUserSessionsExcept kullanıcının oturumlarını, keepHash dışında, siler ve silinen sayısını döndürür.
func (s *Store) DeleteUserSessionsExcept(userID int64, keepHash string) (int, error) {
	r, err := s.db.Exec(`DELETE FROM sessions WHERE user_id=? AND token_hash<>? AND expires_at>?`, userID, keepHash, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	n, _ := r.RowsAffected()
	return int(n), nil
}

// ---- giriş geçmişi ----

const (
	loginKeepDays = 180   // bundan eski giriş kayıtları silinir
	loginKeepRows = 50000 // en çok bu kadar kayıt tutulur
)

// Login: tek bir giriş denemesi.
type Login struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id,omitempty"`
	Username  string    `json:"username"`
	At        time.Time `json:"at"`
	IP        string    `json:"ip,omitempty"`
	OK        bool      `json:"ok"`
	Reason    string    `json:"reason,omitempty"` // başarısızlık nedeni: bad_password, unknown_user, bad_code, disabled
	UserAgent string    `json:"user_agent,omitempty"`
}

// RecordLogin bir giriş denemesini kaydeder; başarılıysa kullanıcının son giriş zamanı da güncellenir.
func (s *Store) RecordLogin(userID int64, username, ip, ua, reason string, ok bool) {
	now := time.Now().Unix()
	_, _ = s.db.Exec(`INSERT INTO logins(user_id,username,at,ip,ok,reason,ua) VALUES(?,?,?,?,?,?,?)`, userID, username, now, ip, ok, reason, ua)
	if ok && userID > 0 {
		_, _ = s.db.Exec(`UPDATE users SET last_login=? WHERE id=?`, now, userID)
	}
	_, _ = s.db.Exec(`DELETE FROM logins WHERE at<?`, now-int64(loginKeepDays)*86400)
	_, _ = s.db.Exec(`DELETE FROM logins WHERE id<=(SELECT MAX(id) FROM logins)-?`, loginKeepRows)
}

// LoginFilter: giriş geçmişi sorgusu. Boş alan süzgeç uygulamaz.
type LoginFilter struct {
	UserID   int64  // belirli kullanıcı (kullanıcı adı da eşleşmelidir: silinip yeniden kullanılan kimlikler karışmasın)
	Username string // UserID verildiğinde zorunlu eşleşme; tek başına verilirse kullanıcı adına göre arar
	Status   string // "ok" | "failed"
	IP       string
	Limit    int
	Offset   int
}

// QueryLogins süzgece uyan kayıtları (yeniden eskiye) ve toplam sayıyı döndürür.
func (s *Store) QueryLogins(f LoginFilter) ([]Login, int, error) {
	var cond []string
	var args []any
	if f.UserID > 0 {
		cond = append(cond, `user_id=? AND lower(username)=lower(?)`)
		args = append(args, f.UserID, f.Username)
	} else if f.Username != "" {
		cond = append(cond, `lower(username)=lower(?)`)
		args = append(args, f.Username)
	}
	switch f.Status {
	case "ok":
		cond = append(cond, `ok=1`)
	case "failed":
		cond = append(cond, `ok=0`)
	}
	if f.IP != "" {
		cond = append(cond, `ip=?`)
		args = append(args, f.IP)
	}
	w := ""
	if len(cond) > 0 {
		w = "WHERE " + strings.Join(cond, " AND ") + " "
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM logins `+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT id,user_id,username,at,ip,ok,reason,ua FROM logins ` + w + `ORDER BY id DESC`
	qa := append([]any{}, args...)
	if f.Limit > 0 {
		q += ` LIMIT ? OFFSET ?`
		qa = append(qa, f.Limit, f.Offset)
	}
	rows, err := s.db.Query(q, qa...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Login{}
	for rows.Next() {
		var l Login
		var at int64
		if err := rows.Scan(&l.ID, &l.UserID, &l.Username, &at, &l.IP, &l.OK, &l.Reason, &l.UserAgent); err != nil {
			return nil, 0, err
		}
		l.At = time.Unix(at, 0)
		out = append(out, l)
	}
	return out, total, rows.Err()
}
