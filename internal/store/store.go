// Package store persists panel state in SQLite.
package store

import (
	"context"
	"crypto/cipher"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/bektos/bektos/internal/system"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

// Store: db is the single read/write connection (SQLite allows one writer); rdb is a separate read-only handle for the
// heavy audit searches, so a slow search cannot hold the connection that session and token checks need.
type Store struct {
	db     *sql.DB
	rdb    *sql.DB
	auditN atomic.Int64 // inserts since the last audit pruning
	gcm    cipher.AEAD  // nil: sırlar düz metin (bkz. secrets.go)
}

type User struct {
	ID           int64   `json:"id"`
	Username     string  `json:"username"`
	PasswordHash string  `json:"-"`
	Role         string  `json:"role"`
	TOTPEnabled  bool    `json:"totp_enabled"`
	Sites        []int64 `json:"sites,omitempty"` // client users: the site ids they manage
	PackageID    int64   `json:"package_id,omitempty"`
	Impersonated bool    `json:"impersonating,omitempty"` // an admin is signed in as this user
	Email        string  `json:"email,omitempty"`
	// Disabled: hesap askıda; giriş yapamaz, oturumları kapatılmıştır. Veri ve site atamaları korunur.
	Disabled       bool       `json:"disabled,omitempty"`
	DisabledReason string     `json:"disabled_reason,omitempty"`
	DisabledAt     *time.Time `json:"disabled_at,omitempty"`
	LastLogin      *time.Time `json:"last_login,omitempty"`
	Sessions       int        `json:"sessions,omitempty"` // açık (süresi dolmamış) oturum sayısı; yalnızca kullanıcı listesinde
}

type Site struct {
	ID        int64     `json:"id"`
	Domain    string    `json:"domain"`
	Kind      string    `json:"kind"` // wordpress | nextjs | node | static
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	Port      int       `json:"port,omitempty"`
	RepoURL   string    `json:"repo_url,omitempty"`
	Branch    string    `json:"branch,omitempty"`
}

type AuditEntry struct {
	ID     int64     `json:"id"`
	Actor  string    `json:"actor"`
	Action string    `json:"action"`
	Detail string    `json:"detail"`
	IP     string    `json:"ip,omitempty"`
	At     time.Time `json:"at"`
}

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		return s, err
	}
	// the file exists and is in WAL mode by now; query_only makes this handle unable to write
	rdb, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=query_only(1)")
	if err != nil {
		return s, err
	}
	rdb.SetMaxOpenConns(2)
	s.rdb = rdb
	s.PruneAudit(time.Now())
	return s, nil
}

func (s *Store) Close() error {
	if s.rdb != nil {
		_ = s.rdb.Close()
	}
	return s.db.Close()
}

func (s *Store) migrate() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS users(
  id INTEGER PRIMARY KEY, username TEXT UNIQUE NOT NULL,
  password_hash TEXT NOT NULL, role TEXT NOT NULL DEFAULT 'admin');
CREATE TABLE IF NOT EXISTS site_users(
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
  PRIMARY KEY(user_id, site_id));
CREATE TABLE IF NOT EXISTS token_sites(
  token_id INTEGER NOT NULL REFERENCES tokens(id) ON DELETE CASCADE,
  site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
  PRIMARY KEY(token_id, site_id));
CREATE TABLE IF NOT EXISTS sessions(
  token_hash TEXT PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  expires_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS sites(
  id INTEGER PRIMARY KEY, domain TEXT UNIQUE NOT NULL, kind TEXT NOT NULL,
  status TEXT NOT NULL, created_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS tokens(
  id INTEGER PRIMARY KEY, name TEXT NOT NULL, hash TEXT UNIQUE NOT NULL, scope TEXT NOT NULL,
  created_at INTEGER NOT NULL, last_used INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS settings(key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS scans(site_id INTEGER PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE, report TEXT NOT NULL, at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS audit(
  id INTEGER PRIMARY KEY, actor TEXT NOT NULL, action TEXT NOT NULL,
  detail TEXT NOT NULL, at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS metrics(
  ts INTEGER PRIMARY KEY, cpu REAL NOT NULL, load1 REAL NOT NULL, mem_used INTEGER NOT NULL, mem_total INTEGER NOT NULL,
  disk_used INTEGER NOT NULL, disk_total INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS packages(
  id INTEGER PRIMARY KEY, name TEXT UNIQUE NOT NULL, max_sites INTEGER NOT NULL DEFAULT 0,
  php_workers INTEGER NOT NULL DEFAULT 0, db_connections INTEGER NOT NULL DEFAULT 0,
  memory_mb INTEGER NOT NULL DEFAULT 0, cpu_percent INTEGER NOT NULL DEFAULT 0);`)
	if err != nil {
		return err
	}
	for _, col := range []string{"totp_secret TEXT NOT NULL DEFAULT ''", "totp_enabled INTEGER NOT NULL DEFAULT 0",
		"totp_last INTEGER NOT NULL DEFAULT 0", "recovery TEXT NOT NULL DEFAULT ''"} {
		if _, err := s.db.Exec("ALTER TABLE users ADD COLUMN " + col); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			return err
		}
	}
	if _, err := s.db.Exec("ALTER TABLE users ADD COLUMN package_id INTEGER NOT NULL DEFAULT 0"); err != nil && !strings.Contains(err.Error(), "duplicate column") {
		return err
	}
	if _, err := s.db.Exec("ALTER TABLE audit ADD COLUMN ip TEXT NOT NULL DEFAULT ''"); err != nil && !strings.Contains(err.Error(), "duplicate column") {
		return err
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS audit_at ON audit(at); CREATE INDEX IF NOT EXISTS audit_actor ON audit(actor);
CREATE INDEX IF NOT EXISTS audit_ip ON audit(ip); CREATE INDEX IF NOT EXISTS audit_action ON audit(action)`); err != nil {
		return err
	}
	if _, err := s.db.Exec("ALTER TABLE tokens ADD COLUMN perms TEXT NOT NULL DEFAULT ''"); err != nil && !strings.Contains(err.Error(), "duplicate column") {
		return err
	}
	// site_scoped: token tek siteye (veya listeye) kısıtlı; boş liste kısıtsız demek değildir.
	if _, err := s.db.Exec("ALTER TABLE tokens ADD COLUMN site_scoped INTEGER NOT NULL DEFAULT 0"); err != nil && !strings.Contains(err.Error(), "duplicate column") {
		return err
	}
	// Token erişim sınırları: son kullanma (unix sn, 0 = süresiz) ve IP kısıtı (normalize CIDR listesi, JSON; boş = kısıtsız).
	for _, col := range []string{"expires_at INTEGER NOT NULL DEFAULT 0", "allowed_ips TEXT NOT NULL DEFAULT ''"} {
		if _, err := s.db.Exec("ALTER TABLE tokens ADD COLUMN " + col); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			return err
		}
	}
	// Kullanıcı yönetimi: e-posta, askıya alma, son giriş; oturum ve giriş geçmişi ayrıntıları.
	for _, col := range []string{"email TEXT NOT NULL DEFAULT ''", "disabled INTEGER NOT NULL DEFAULT 0", "disabled_reason TEXT NOT NULL DEFAULT ''",
		"disabled_at INTEGER NOT NULL DEFAULT 0", "last_login INTEGER NOT NULL DEFAULT 0"} {
		if _, err := s.db.Exec("ALTER TABLE users ADD COLUMN " + col); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			return err
		}
	}
	for _, col := range []string{"created_at INTEGER NOT NULL DEFAULT 0", "ip TEXT NOT NULL DEFAULT ''", "ua TEXT NOT NULL DEFAULT ''"} {
		if _, err := s.db.Exec("ALTER TABLE sessions ADD COLUMN " + col); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			return err
		}
	}
	if _, err := s.db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS users_email ON users(lower(email)) WHERE email<>'';
CREATE INDEX IF NOT EXISTS sessions_user ON sessions(user_id);
CREATE TABLE IF NOT EXISTS logins(
  id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL DEFAULT 0, username TEXT NOT NULL, at INTEGER NOT NULL,
  ip TEXT NOT NULL DEFAULT '', ok INTEGER NOT NULL, reason TEXT NOT NULL DEFAULT '', ua TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS logins_user ON logins(user_id, id);
CREATE INDEX IF NOT EXISTS logins_at ON logins(at)`); err != nil {
		return err
	}
	for _, col := range []string{"port INTEGER NOT NULL DEFAULT 0", "repo_url TEXT NOT NULL DEFAULT ''", "branch TEXT NOT NULL DEFAULT ''"} {
		if _, err := s.db.Exec("ALTER TABLE sites ADD COLUMN " + col); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			return err
		}
	}
	if err := s.migrateBackupSchedules(); err != nil {
		return err
	}
	if err := s.migrateWPPolicies(); err != nil {
		return err
	}
	if err := s.migrateUptime(); err != nil {
		return err
	}
	if err := s.migrateTraffic(); err != nil {
		return err
	}
	if err := s.migrateResellers(); err != nil {
		return err
	}
	return s.migrateNotifications()
}

// NextPort returns the lowest free loopback port in [min,max].
func (s *Store) NextPort(min, max int) (int, error) {
	var cur int
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(port),0) FROM sites`).Scan(&cur); err != nil {
		return 0, err
	}
	if cur < min {
		return min, nil
	}
	if cur+1 <= max {
		return cur + 1, nil
	}
	// wrap: find a gap
	rows, err := s.db.Query(`SELECT port FROM sites WHERE port>0`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	used := map[int]bool{}
	for rows.Next() {
		var p int
		_ = rows.Scan(&p)
		used[p] = true
	}
	for p := min; p <= max; p++ {
		if !used[p] {
			return p, nil
		}
	}
	return 0, errors.New("boş port kalmadı")
}

// ---- users / sessions ----

func (s *Store) UserCount() (n int, err error) {
	err = s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return
}

func (s *Store) CreateUser(username, hash, role string) (*User, error) {
	r, err := s.db.Exec(`INSERT INTO users(username,password_hash,role) VALUES(?,?,?)`, username, hash, role)
	if err != nil {
		return nil, err
	}
	id, _ := r.LastInsertId()
	return &User{ID: id, Username: username, Role: role}, nil
}

// userCols / scanUser: kullanıcı satırının tek okunuş biçimi (tüm sorgular aynı sütunları ister).
const userCols = `id,username,password_hash,role,totp_enabled,email,disabled,disabled_reason,disabled_at,last_login`

func scanUser(sc interface{ Scan(...any) error }, u *User) error {
	var dis, dat, ll int64
	if err := sc.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.TOTPEnabled, &u.Email, &dis, &u.DisabledReason, &dat, &ll); err != nil {
		return err
	}
	u.Disabled = dis != 0
	if u.Disabled && dat > 0 {
		t := time.Unix(dat, 0)
		u.DisabledAt = &t
	}
	if ll > 0 {
		t := time.Unix(ll, 0)
		u.LastLogin = &t
	}
	return nil
}

func (s *Store) UserByName(name string) (*User, error) {
	u := &User{}
	err := scanUser(s.db.QueryRow(`SELECT `+userCols+` FROM users WHERE username=?`, name), u)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

func (s *Store) CreateSession(tokenHash string, userID int64, ttl time.Duration) error {
	return s.CreateSessionMeta(tokenHash, userID, ttl, "", "")
}

// CreateSessionMeta: oturumu açıldığı adres ve tarayıcı bilgisiyle kaydeder (aktif oturum listesi için).
// Süresi dolmuş oturumlar burada temizlenir.
func (s *Store) CreateSessionMeta(tokenHash string, userID int64, ttl time.Duration, ip, ua string) error {
	now := time.Now().Unix()
	_, _ = s.db.Exec(`DELETE FROM sessions WHERE expires_at<=?`, now)
	_, err := s.db.Exec(`INSERT INTO sessions(token_hash,user_id,expires_at,created_at,ip,ua) VALUES(?,?,?,?,?,?)`,
		tokenHash, userID, now+int64(ttl.Seconds()), now, ip, ua)
	return err
}

// UserBySession: geçerli oturumun sahibi. Askıdaki hesabın oturumu geçersizdir.
func (s *Store) UserBySession(tokenHash string) (*User, error) {
	u := &User{}
	err := scanUser(s.db.QueryRow(`SELECT u.id,u.username,u.password_hash,u.role,u.totp_enabled,u.email,u.disabled,u.disabled_reason,u.disabled_at,u.last_login FROM sessions s
JOIN users u ON u.id=s.user_id WHERE s.token_hash=? AND s.expires_at>? AND u.disabled=0`, tokenHash, time.Now().Unix()), u)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

// ---- users with roles ----

func (s *Store) ListUsers() ([]User, error) {
	rows, err := s.db.Query(`SELECT ` + userCols + ` FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		var u User
		if err := scanUser(rows, &u); err != nil {
			return nil, err
		}
		u.PasswordHash = "" // listelerde hiçbir zaman taşınmaz
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	cnt, _ := s.SessionCounts()
	for i := range out {
		out[i].Sessions = cnt[out[i].ID]
	}
	return out, nil
}

func (s *Store) UserByID(id int64) (*User, error) {
	u := &User{}
	err := scanUser(s.db.QueryRow(`SELECT `+userCols+` FROM users WHERE id=?`, id), u)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

func (s *Store) CountRole(role string) (n int, err error) {
	err = s.db.QueryRow(`SELECT COUNT(*) FROM users WHERE role=?`, role).Scan(&n)
	return
}

// CountActiveRoleExcept: askıda olmayan, verilen roldeki kullanıcı sayısı (exceptID hariç).
// "Son yöneticiyi düşürme" korumasının temeli: askıdaki yönetici giriş yapamadığı için sayılmaz.
func (s *Store) CountActiveRoleExcept(role string, exceptID int64) (n int, err error) {
	err = s.db.QueryRow(`SELECT COUNT(*) FROM users WHERE role=? AND disabled=0 AND id<>?`, role, exceptID).Scan(&n)
	return
}

// DeleteUser removes the user; sessions and site assignments go with it (ON DELETE CASCADE).
func (s *Store) DeleteUser(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM sessions WHERE user_id=?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM users WHERE id=?`, id)
	return err
}

func (s *Store) SetUserRole(id int64, role string) error {
	_, err := s.db.Exec(`UPDATE users SET role=? WHERE id=?`, role, id)
	return err
}

// SetUserSites replaces the sites a client user may manage.
func (s *Store) SetUserSites(userID int64, siteIDs []int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM site_users WHERE user_id=?`, userID); err != nil {
		return err
	}
	for _, id := range siteIDs {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO site_users(user_id,site_id) SELECT ?,id FROM sites WHERE id=?`, userID, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) UserSites(userID int64) ([]int64, error) {
	rows, err := s.db.Query(`SELECT site_id FROM site_users WHERE user_id=? ORDER BY site_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) DeleteSession(tokenHash string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token_hash=?`, tokenHash)
	return err
}

// ---- 2FA / password ----

// TOTPState returns the secret (pending or active), whether it is enabled and the last used step.
func (s *Store) TOTPState(userID int64) (secret string, enabled bool, last int64, err error) {
	err = s.db.QueryRow(`SELECT totp_secret,totp_enabled,totp_last FROM users WHERE id=?`, userID).Scan(&secret, &enabled, &last)
	if err == nil {
		secret, err = s.open(secret)
	}
	return
}

func (s *Store) SetTOTPPending(userID int64, secret string) error {
	enc, err := s.seal(secret)
	if err != nil {
		return err
	}
	secret = enc
	_, err = s.db.Exec(`UPDATE users SET totp_secret=?, totp_enabled=0, totp_last=0, recovery='' WHERE id=? AND totp_enabled=0`, secret, userID)
	return err
}

// EnableTOTP activates the pending secret and stores hashes of the recovery codes.
func (s *Store) EnableTOTP(userID, step int64, recoveryHashes []string) error {
	_, err := s.db.Exec(`UPDATE users SET totp_enabled=1, totp_last=?, recovery=? WHERE id=? AND totp_secret<>''`,
		step, strings.Join(recoveryHashes, ","), userID)
	return err
}

func (s *Store) DisableTOTP(userID int64) error {
	_, err := s.db.Exec(`UPDATE users SET totp_secret='', totp_enabled=0, totp_last=0, recovery='' WHERE id=?`, userID)
	return err
}

// AdvanceTOTP records a used step; it fails if a newer or equal step was already used (replay).
func (s *Store) AdvanceTOTP(userID, step int64) bool {
	r, err := s.db.Exec(`UPDATE users SET totp_last=? WHERE id=? AND totp_last<?`, step, userID, step)
	n, _ := r.RowsAffected()
	return err == nil && n == 1
}

// UseRecovery consumes a recovery code (by hash); true if it was valid.
func (s *Store) UseRecovery(userID int64, hash string) bool {
	var list string
	if s.db.QueryRow(`SELECT recovery FROM users WHERE id=?`, userID).Scan(&list) != nil || list == "" {
		return false
	}
	var rest []string
	found := false
	for _, h := range strings.Split(list, ",") {
		if h == hash && !found {
			found = true
			continue
		}
		rest = append(rest, h)
	}
	if !found {
		return false
	}
	r, err := s.db.Exec(`UPDATE users SET recovery=? WHERE id=? AND recovery=?`, strings.Join(rest, ","), userID, list)
	n, _ := r.RowsAffected()
	return err == nil && n == 1
}

func (s *Store) SetPassword(userID int64, hash string) error {
	_, err := s.db.Exec(`UPDATE users SET password_hash=? WHERE id=?`, hash, userID)
	return err
}

func (s *Store) DeleteUserSessions(userID int64) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE user_id=?`, userID)
	return err
}

// ---- sites ----

func (s *Store) CreateSite(domain, kind, status string, port int, repo, branch string) (*Site, error) {
	now := time.Now()
	r, err := s.db.Exec(`INSERT INTO sites(domain,kind,status,created_at,port,repo_url,branch) VALUES(?,?,?,?,?,?,?)`, domain, kind, status, now.Unix(), port, repo, branch)
	if err != nil {
		return nil, err
	}
	id, _ := r.LastInsertId()
	// sites.id has no AUTOINCREMENT: the highest id is handed out again after a delete. A webhook secret left over from
	// an earlier site with this id (sites deleted before DeleteSite cleaned it up) must not authorize the new one.
	_ = s.deleteHookSecret(id)
	return &Site{ID: id, Domain: domain, Kind: kind, Status: status, CreatedAt: now, Port: port, RepoURL: repo, Branch: branch}, nil
}

func (s *Store) ListSites() ([]Site, error) {
	rows, err := s.db.Query(`SELECT id,domain,kind,status,created_at,port,repo_url,branch FROM sites ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Site{}
	for rows.Next() {
		var x Site
		var ts int64
		if err := rows.Scan(&x.ID, &x.Domain, &x.Kind, &x.Status, &ts, &x.Port, &x.RepoURL, &x.Branch); err != nil {
			return nil, err
		}
		x.CreatedAt = time.Unix(ts, 0)
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) SiteByID(id int64) (*Site, error) {
	var x Site
	var ts int64
	err := s.db.QueryRow(`SELECT id,domain,kind,status,created_at,port,repo_url,branch FROM sites WHERE id=?`, id).
		Scan(&x.ID, &x.Domain, &x.Kind, &x.Status, &ts, &x.Port, &x.RepoURL, &x.Branch)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	x.CreatedAt = time.Unix(ts, 0)
	return &x, err
}

func (s *Store) SetSiteStatus(id int64, status string) error {
	_, err := s.db.Exec(`UPDATE sites SET status=? WHERE id=?`, status, id)
	return err
}

// DeleteSite removes the site row and the per-site webhook secret ("hook_<id>", see api/hook.go): the id can be reused by
// the next site, which must not inherit a secret somebody else still knows.
func (s *Store) DeleteSite(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM sites WHERE id=?`, id); err != nil {
		return err
	}
	return s.deleteHookSecret(id)
}

func (s *Store) deleteHookSecret(id int64) error {
	_, err := s.db.Exec(`DELETE FROM settings WHERE key=?`, "hook_"+strconv.FormatInt(id, 10))
	return err
}

// ---- audit ----

func (s *Store) Audit(actor, action, detail string) { s.AuditIP(actor, action, detail, "") }

// AuditIP: işlemi isteği yapan istemci adresiyle (boş olabilir: zamanlayıcı/izleme gibi arka plan işleri) kaydeder.
func (s *Store) AuditIP(actor, action, detail, ip string) {
	_, _ = s.db.Exec(`INSERT INTO audit(actor,action,detail,ip,at) VALUES(?,?,?,?,?)`, actor, action, detail, ip, time.Now().Unix())
	if s.auditN.Add(1)%auditPruneEvery == 0 {
		s.PruneAudit(time.Now())
	}
}

const (
	auditKeepDays   = 365     // bundan eski denetim kayıtları silinir
	auditKeepRows   = 1000000 // en çok bu kadar kayıt tutulur (disk ve arama süresi sınırsız büyümesin)
	auditPruneEvery = 1000    // her bu kadar kayıttan sonra (ve açılışta) budanır
	auditQueryLimit = 20 * time.Second
)

// PruneAudit: saklama süresini/satır sınırını aşan denetim kayıtlarını siler.
func (s *Store) PruneAudit(now time.Time) {
	_, _ = s.db.Exec(`DELETE FROM audit WHERE at<?`, now.Unix()-int64(auditKeepDays)*86400)
	_, _ = s.db.Exec(`DELETE FROM audit WHERE id<=(SELECT MAX(id) FROM audit)-?`, auditKeepRows)
}

// readDB: denetim aramaları için salt okunur bağlantı (yoksa ana bağlantı).
func (s *Store) readDB() *sql.DB {
	if s.rdb != nil {
		return s.rdb
	}
	return s.db
}

func (s *Store) ListAudit(limit int) ([]AuditEntry, error) { return s.ListAuditLike("", limit) }

// ListAuditLike: detail/action alanında (büyük/küçük harf duyarsız) alt dizgi geçen en yeni kayıtlar.
func (s *Store) ListAuditLike(sub string, limit int) ([]AuditEntry, error) {
	l, _, err := s.QueryAudit(AuditFilter{Sub: sub, Limit: limit})
	return l, err
}

// AuditFilter: denetim kaydı sorgusu. Boş alan süzgeç uygulamaz.
type AuditFilter struct {
	Q      string // detail/action/actor/ip içinde alt dizgi (büyük/küçük harf duyarsız)
	Sub    string // yalnızca detail/action içinde alt dizgi (alan adı ön süzgeci)
	Actor  string // tam eşleşme (büyük/küçük harf duyarsız)
	Action string // tam eşleşme; sonu "*" ise önek ("site.*")
	Status string // "ok" | "failed" (işlem adı ".failed" ile bitenler)
	IP     string // tam eşleşme
	From   int64  // unix sn (dahil); 0 = sınırsız
	To     int64  // unix sn (dahil); 0 = sınırsız
	Asc    bool   // eskiden yeniye
	Limit  int    // 0 = sınırsız
	Offset int
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(s))
}

func (f AuditFilter) where() (string, []any) {
	var cond []string
	var args []any
	if f.Q != "" {
		cond = append(cond, `lower(detail||' '||action||' '||actor||' '||ip) LIKE ? ESCAPE '\'`)
		args = append(args, "%"+likeEscape(f.Q)+"%")
	}
	if f.Sub != "" {
		cond = append(cond, `lower(detail||' '||action) LIKE ? ESCAPE '\'`)
		args = append(args, "%"+likeEscape(f.Sub)+"%")
	}
	if f.Actor != "" {
		cond = append(cond, `lower(actor)=?`)
		args = append(args, strings.ToLower(f.Actor))
	}
	if f.Action != "" {
		if strings.HasSuffix(f.Action, "*") {
			cond = append(cond, `lower(action) LIKE ? ESCAPE '\'`)
			args = append(args, likeEscape(strings.TrimSuffix(f.Action, "*"))+"%")
		} else {
			cond = append(cond, `lower(action)=?`)
			args = append(args, strings.ToLower(f.Action))
		}
	}
	switch f.Status {
	case "failed":
		cond = append(cond, `action LIKE '%.failed'`)
	case "ok":
		cond = append(cond, `action NOT LIKE '%.failed'`)
	}
	if f.IP != "" {
		cond = append(cond, `ip=?`)
		args = append(args, f.IP)
	}
	if f.From > 0 {
		cond = append(cond, `at>=?`)
		args = append(args, f.From)
	}
	if f.To > 0 {
		cond = append(cond, `at<=?`)
		args = append(args, f.To)
	}
	if len(cond) == 0 {
		return "", args
	}
	return "WHERE " + strings.Join(cond, " AND ") + " ", args
}

// QueryAudit: süzgece uyan kayıtlar (sayfalı) ve süzgece uyan toplam kayıt sayısı.
func (s *Store) QueryAudit(f AuditFilter) ([]AuditEntry, int, error) {
	w, args := f.where()
	// a free-text search scans the whole table: it has its own read-only connection and a time limit
	ctx, cancel := context.WithTimeout(context.Background(), auditQueryLimit)
	defer cancel()
	var total int
	if err := s.readDB().QueryRowContext(ctx, `SELECT count(*) FROM audit `+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	order := "DESC"
	if f.Asc {
		order = "ASC"
	}
	q := `SELECT id,actor,action,detail,ip,at FROM audit ` + w + `ORDER BY id ` + order
	qa := append([]any{}, args...)
	if f.Limit > 0 {
		q += ` LIMIT ? OFFSET ?`
		qa = append(qa, f.Limit, f.Offset)
	}
	rows, err := s.readDB().QueryContext(ctx, q, qa...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var ts int64
		if err := rows.Scan(&e.ID, &e.Actor, &e.Action, &e.Detail, &e.IP, &ts); err != nil {
			return nil, 0, err
		}
		e.At = time.Unix(ts, 0)
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// AuditFacets: süzgeç seçenekleri için ayrık kullanıcı, işlem ve IP listeleri (en çok 200'er).
func (s *Store) AuditFacets() (actors, actions, ips []string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), auditQueryLimit)
	defer cancel()
	col := func(c string) ([]string, error) {
		rows, e := s.readDB().QueryContext(ctx, `SELECT DISTINCT `+c+` FROM audit WHERE `+c+` <> '' ORDER BY `+c+` LIMIT 200`)
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		out := []string{}
		for rows.Next() {
			var v string
			if e := rows.Scan(&v); e != nil {
				return nil, e
			}
			out = append(out, v)
		}
		return out, rows.Err()
	}
	if actors, err = col("actor"); err != nil {
		return
	}
	if actions, err = col("action"); err != nil {
		return
	}
	ips, err = col("ip")
	return
}

// ---- settings / scans ----

func (s *Store) GetSetting(key string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return v, err
	}
	if secretSetting(key) {
		return s.open(v)
	}
	return v, nil
}

func (s *Store) SetSetting(key, value string) error {
	if secretSetting(key) {
		var err error
		if value, err = s.seal(value); err != nil {
			return err
		}
	}
	_, err := s.db.Exec(`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

func (s *Store) DeleteSetting(key string) error {
	_, err := s.db.Exec(`DELETE FROM settings WHERE key=?`, key)
	return err
}

func (s *Store) SaveScan(siteID int64, reportJSON string) error {
	_, err := s.db.Exec(`INSERT INTO scans(site_id,report,at) VALUES(?,?,?) ON CONFLICT(site_id) DO UPDATE SET report=excluded.report, at=excluded.at`,
		siteID, reportJSON, time.Now().Unix())
	return err
}

func (s *Store) LastScan(siteID int64) (string, error) {
	var r string
	err := s.db.QueryRow(`SELECT report FROM scans WHERE site_id=?`, siteID).Scan(&r)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return r, err
}

// ScanRow: bir sitenin kayıtlı son tarama raporu (ham JSON) ve kayıt zamanı.
type ScanRow struct {
	SiteID int64
	Report string
	At     time.Time
}

// ListScans: kayıtlı son tarama raporları (site başına en fazla bir satır).
func (s *Store) ListScans() ([]ScanRow, error) {
	rows, err := s.db.Query(`SELECT site_id,report,at FROM scans ORDER BY site_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ScanRow{}
	for rows.Next() {
		var x ScanRow
		var ts int64
		if err := rows.Scan(&x.SiteID, &x.Report, &ts); err != nil {
			return nil, err
		}
		x.At = time.Unix(ts, 0)
		out = append(out, x)
	}
	return out, rows.Err()
}

// ---- API tokens ----

type Token struct {
	ID       int64             `json:"id"`
	Name     string            `json:"name"`
	Scope    string            `json:"scope"`           // read | full | custom
	Perms    map[string]string `json:"perms,omitempty"` // custom: resource -> none | read | write
	Created  time.Time         `json:"created_at"`
	LastUsed time.Time         `json:"last_used,omitempty"`
	// SiteScoped: yalnızca Sites listesindeki sitelere erişir (liste boşalsa bile kısıtlı kalır).
	SiteScoped bool    `json:"site_scoped,omitempty"`
	Sites      []int64 `json:"sites,omitempty"`
	// Expires: son kullanma anı (nil = süresiz). AllowedIPs: yalnızca bu IP/CIDR'lerden kullanılabilir (boş = kısıtsız).
	Expires    *time.Time `json:"expires_at,omitempty"`
	AllowedIPs []string   `json:"allowed_ips,omitempty"`
	Expired    bool       `json:"expired,omitempty"` // yalnızca liste yanıtında hesaplanır
}

// Expiry: token'ın son kullanma anı geçti mi.
func (t *Token) ExpiredAt(now time.Time) bool { return t.Expires != nil && !now.Before(*t.Expires) }

// TokenUpdate: PATCH ile değişecek alanlar (nil = dokunma). ExpiresUnix 0 = süre sınırını kaldır; IPs boş = IP kısıtını kaldır.
type TokenUpdate struct {
	ExpiresUnix *int64
	IPs         *[]string
	Perms       *map[string]string
}

// UpdateToken token'ın son kullanma tarihini, IP kısıtını ve (özel token için) izin matrisini tek işlemde günceller.
func (s *Store) UpdateToken(id int64, u TokenUpdate) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM tokens WHERE id=?`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	if u.ExpiresUnix != nil {
		if _, err := tx.Exec(`UPDATE tokens SET expires_at=? WHERE id=?`, *u.ExpiresUnix, id); err != nil {
			return err
		}
	}
	if u.IPs != nil {
		raw := ""
		if len(*u.IPs) > 0 {
			b, _ := json.Marshal(*u.IPs)
			raw = string(b)
		}
		if _, err := tx.Exec(`UPDATE tokens SET allowed_ips=? WHERE id=?`, raw, id); err != nil {
			return err
		}
	}
	if u.Perms != nil {
		b, _ := json.Marshal(*u.Perms)
		if _, err := tx.Exec(`UPDATE tokens SET perms=? WHERE id=?`, string(b), id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// TouchToken son kullanım zamanını yazar (yalnızca tüm denetimleri geçen istekler için çağrılır).
func (s *Store) TouchToken(id int64) {
	_, _ = s.db.Exec(`UPDATE tokens SET last_used=? WHERE id=?`, time.Now().Unix(), id)
}

func parseIPList(raw string) []string {
	if raw == "" {
		return nil
	}
	var l []string
	_ = json.Unmarshal([]byte(raw), &l)
	return l
}

func (t *Token) setAccess(expires int64, rawIPs string) {
	if expires > 0 {
		e := time.Unix(expires, 0)
		t.Expires = &e
	}
	t.AllowedIPs = parseIPList(rawIPs)
}

func (s *Store) CreateToken(name, hash, scope string) (*Token, error) {
	now := time.Now()
	r, err := s.db.Exec(`INSERT INTO tokens(name,hash,scope,created_at) VALUES(?,?,?,?)`, name, hash, scope, now.Unix())
	if err != nil {
		return nil, err
	}
	id, _ := r.LastInsertId()
	return &Token{ID: id, Name: name, Scope: scope, Created: now}, nil
}

// SetTokenPerms stores the per-resource permissions of a custom token.
func (s *Store) SetTokenPerms(id int64, perms map[string]string) error {
	b, _ := json.Marshal(perms)
	_, err := s.db.Exec(`UPDATE tokens SET perms=? WHERE id=?`, string(b), id)
	return err
}

// SetTokenSites token'ı verilen sitelere kısıtlar (var olmayan id sessizce atlanır; API katmanı önce doğrular).
func (s *Store) SetTokenSites(id int64, siteIDs []int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM token_sites WHERE token_id=?`, id); err != nil {
		return err
	}
	for _, sid := range siteIDs {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO token_sites(token_id,site_id) SELECT ?,id FROM sites WHERE id=?`, id, sid); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE tokens SET site_scoped=1 WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// TokenSites token'ın izinli site id'lerini döndürür.
func (s *Store) TokenSites(id int64) ([]int64, error) {
	rows, err := s.db.Query(`SELECT site_id FROM token_sites WHERE token_id=? ORDER BY site_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var x int64
		if err := rows.Scan(&x); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func parsePerms(raw string) map[string]string {
	if raw == "" {
		return nil
	}
	var m map[string]string
	_ = json.Unmarshal([]byte(raw), &m)
	return m
}

func (s *Store) ListTokens() ([]Token, error) {
	rows, err := s.db.Query(`SELECT id,name,scope,created_at,last_used,perms,site_scoped,expires_at,allowed_ips FROM tokens ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		var t Token
		var c, l, exp int64
		var raw, ips string
		if err := rows.Scan(&t.ID, &t.Name, &t.Scope, &c, &l, &raw, &t.SiteScoped, &exp, &ips); err != nil {
			return nil, err
		}
		t.Perms = parsePerms(raw)
		t.setAccess(exp, ips)
		t.Expired = t.ExpiredAt(time.Now())
		t.Created = time.Unix(c, 0)
		if l > 0 {
			t.LastUsed = time.Unix(l, 0)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		if out[i].SiteScoped {
			out[i].Sites, _ = s.TokenSites(out[i].ID)
		}
	}
	return out, nil
}

func (s *Store) DeleteToken(id int64) error {
	_, err := s.db.Exec(`DELETE FROM tokens WHERE id=?`, id)
	return err
}

// TokenByHash returns the token. It does not record use: the API layer calls TouchToken only after the
// expiry, IP and scope checks passed, so rejected requests do not look like activity.
func (s *Store) TokenByHash(hash string) (*Token, error) {
	return s.tokenWhere(`hash=?`, hash)
}

// TokenByID token'ı kimliğiyle döndürür (yoksa ErrNotFound).
func (s *Store) TokenByID(id int64) (*Token, error) {
	return s.tokenWhere(`id=?`, id)
}

func (s *Store) tokenWhere(cond string, arg any) (*Token, error) {
	var t Token
	var c, l, exp int64
	var raw, ips string
	err := s.db.QueryRow(`SELECT id,name,scope,created_at,last_used,perms,site_scoped,expires_at,allowed_ips FROM tokens WHERE `+cond, arg).
		Scan(&t.ID, &t.Name, &t.Scope, &c, &l, &raw, &t.SiteScoped, &exp, &ips)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.Perms = parsePerms(raw)
	t.Created = time.Unix(c, 0)
	if l > 0 {
		t.LastUsed = time.Unix(l, 0)
	}
	t.setAccess(exp, ips)
	t.Expired = t.ExpiredAt(time.Now())
	if t.SiteScoped {
		if t.Sites, err = s.TokenSites(t.ID); err != nil {
			return nil, err
		}
	}
	return &t, nil
}

// AddMetric stores one host sample and drops everything older than keep.
func (s *Store) AddMetric(m system.Sample, keep time.Duration) error {
	if _, err := s.db.Exec(`INSERT OR REPLACE INTO metrics(ts,cpu,load1,mem_used,mem_total,disk_used,disk_total) VALUES(?,?,?,?,?,?,?)`,
		m.TS, m.CPU, m.Load1, m.MemUsed, m.MemTotal, m.DiskUsed, m.DiskTotal); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM metrics WHERE ts < ?`, m.TS-int64(keep.Seconds()))
	return err
}

// Metrics returns samples at or after since, oldest first.
func (s *Store) Metrics(since int64) ([]system.Sample, error) {
	rows, err := s.db.Query(`SELECT ts,cpu,load1,mem_used,mem_total,disk_used,disk_total FROM metrics WHERE ts >= ? ORDER BY ts`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []system.Sample{}
	for rows.Next() {
		var m system.Sample
		if err := rows.Scan(&m.TS, &m.CPU, &m.Load1, &m.MemUsed, &m.MemTotal, &m.DiskUsed, &m.DiskTotal); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
