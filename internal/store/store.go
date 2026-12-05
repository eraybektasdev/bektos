// Package store persists panel state in SQLite.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/bektos/bektos/internal/system"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

type Store struct{ db *sql.DB }

type User struct {
	ID           int64   `json:"id"`
	Username     string  `json:"username"`
	PasswordHash string  `json:"-"`
	Role         string  `json:"role"`
	TOTPEnabled  bool    `json:"totp_enabled"`
	Sites        []int64 `json:"sites,omitempty"` // client users: the site ids they manage
	PackageID    int64   `json:"package_id,omitempty"`
	Impersonated bool    `json:"impersonating,omitempty"` // an admin is signed in as this user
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
	At     time.Time `json:"at"`
}

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	return s, s.migrate()
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS users(
  id INTEGER PRIMARY KEY, username TEXT UNIQUE NOT NULL,
  password_hash TEXT NOT NULL, role TEXT NOT NULL DEFAULT 'admin');
CREATE TABLE IF NOT EXISTS site_users(
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
  PRIMARY KEY(user_id, site_id));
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
	if _, err := s.db.Exec("ALTER TABLE tokens ADD COLUMN perms TEXT NOT NULL DEFAULT ''"); err != nil && !strings.Contains(err.Error(), "duplicate column") {
		return err
	}
	for _, col := range []string{"port INTEGER NOT NULL DEFAULT 0", "repo_url TEXT NOT NULL DEFAULT ''", "branch TEXT NOT NULL DEFAULT ''"} {
		if _, err := s.db.Exec("ALTER TABLE sites ADD COLUMN " + col); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			return err
		}
	}
	return nil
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

func (s *Store) UserByName(name string) (*User, error) {
	u := &User{}
	err := s.db.QueryRow(`SELECT id,username,password_hash,role,totp_enabled FROM users WHERE username=?`, name).
		Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.TOTPEnabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

func (s *Store) CreateSession(tokenHash string, userID int64, ttl time.Duration) error {
	_, err := s.db.Exec(`INSERT INTO sessions VALUES(?,?,?)`, tokenHash, userID, time.Now().Add(ttl).Unix())
	return err
}

func (s *Store) UserBySession(tokenHash string) (*User, error) {
	u := &User{}
	err := s.db.QueryRow(`SELECT u.id,u.username,u.password_hash,u.role,u.totp_enabled FROM sessions s
JOIN users u ON u.id=s.user_id WHERE s.token_hash=? AND s.expires_at>?`, tokenHash, time.Now().Unix()).
		Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.TOTPEnabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

// ---- users with roles ----

func (s *Store) ListUsers() ([]User, error) {
	rows, err := s.db.Query(`SELECT id,username,role,totp_enabled FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.Role, &u.TOTPEnabled); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) UserByID(id int64) (*User, error) {
	u := &User{}
	err := s.db.QueryRow(`SELECT id,username,password_hash,role,totp_enabled FROM users WHERE id=?`, id).
		Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.TOTPEnabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

func (s *Store) CountRole(role string) (n int, err error) {
	err = s.db.QueryRow(`SELECT COUNT(*) FROM users WHERE role=?`, role).Scan(&n)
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
	return
}

func (s *Store) SetTOTPPending(userID int64, secret string) error {
	_, err := s.db.Exec(`UPDATE users SET totp_secret=?, totp_enabled=0, totp_last=0, recovery='' WHERE id=? AND totp_enabled=0`, secret, userID)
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

func (s *Store) DeleteSite(id int64) error {
	_, err := s.db.Exec(`DELETE FROM sites WHERE id=?`, id)
	return err
}

// ---- audit ----

func (s *Store) Audit(actor, action, detail string) {
	_, _ = s.db.Exec(`INSERT INTO audit(actor,action,detail,at) VALUES(?,?,?,?)`, actor, action, detail, time.Now().Unix())
}

func (s *Store) ListAudit(limit int) ([]AuditEntry, error) {
	rows, err := s.db.Query(`SELECT id,actor,action,detail,at FROM audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var ts int64
		if err := rows.Scan(&e.ID, &e.Actor, &e.Action, &e.Detail, &ts); err != nil {
			return nil, err
		}
		e.At = time.Unix(ts, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---- settings / scans ----

func (s *Store) GetSetting(key string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return v, err
}

func (s *Store) SetSetting(key, value string) error {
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

// ---- API tokens ----

type Token struct {
	ID       int64             `json:"id"`
	Name     string            `json:"name"`
	Scope    string            `json:"scope"`           // read | full | custom
	Perms    map[string]string `json:"perms,omitempty"` // custom: resource -> none | read | write
	Created  time.Time         `json:"created_at"`
	LastUsed time.Time         `json:"last_used,omitempty"`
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

func parsePerms(raw string) map[string]string {
	if raw == "" {
		return nil
	}
	var m map[string]string
	_ = json.Unmarshal([]byte(raw), &m)
	return m
}

func (s *Store) ListTokens() ([]Token, error) {
	rows, err := s.db.Query(`SELECT id,name,scope,created_at,last_used,perms FROM tokens ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		var t Token
		var c, l int64
		var raw string
		if err := rows.Scan(&t.ID, &t.Name, &t.Scope, &c, &l, &raw); err != nil {
			return nil, err
		}
		t.Perms = parsePerms(raw)
		t.Created = time.Unix(c, 0)
		if l > 0 {
			t.LastUsed = time.Unix(l, 0)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) DeleteToken(id int64) error {
	_, err := s.db.Exec(`DELETE FROM tokens WHERE id=?`, id)
	return err
}

// TokenByHash returns the token and records its use.
func (s *Store) TokenByHash(hash string) (*Token, error) {
	var t Token
	var c int64
	var raw string
	err := s.db.QueryRow(`SELECT id,name,scope,created_at,perms FROM tokens WHERE hash=?`, hash).Scan(&t.ID, &t.Name, &t.Scope, &c, &raw)
	t.Perms = parsePerms(raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.Created = time.Unix(c, 0)
	_, _ = s.db.Exec(`UPDATE tokens SET last_used=? WHERE id=?`, time.Now().Unix(), t.ID)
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
