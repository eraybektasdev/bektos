package store

import (
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Bayi (reseller) rolü (bkz. docs/bayiler.md): bayi kendi müşterilerini (users.owner_id) ve sitelerini (reseller_sites)
// yönetir; kotası ve beyaz etiket alanları `resellers` tablosundadır. Sahiplik tek yönlüdür: bir site tek bayiye, bir
// müşteri tek bayiye aittir; yönetici sahipliği olan her şeyi görür. Sahipliği olmayan site/müşteri yöneticiye aittir.

// ErrQuota bayi kotasının aşıldığını bildirir (mesaj kullanıcıya gösterilebilir).
var ErrQuota = errors.New("bayi kotası aşılıyor")

// ResellerLimits: 0 = sınırsız. DiskMB site dizinleri + yerel yedeklerin toplamı, TrafficGB takvim ayı başına giden bayt.
type ResellerLimits struct {
	MaxSites   int   `json:"max_sites"`
	MaxClients int   `json:"max_clients"`
	DiskMB     int64 `json:"disk_mb"`
	TrafficGB  int64 `json:"traffic_gb"`
}

// Brand: beyaz etiket alanları (düz metin ve https adresi; doğrulama API katmanında).
type Brand struct {
	Name    string `json:"name,omitempty"` // boş: varsayılan "bektOS"
	LogoURL string `json:"logo_url,omitempty"`
}

// Reseller bir bayi hesabının yönetim görünümü (kota alanları düz olarak serileşir).
type Reseller struct {
	ID       int64  `json:"id"` // kullanıcı kimliği
	Username string `json:"username"`
	Email    string `json:"email,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
	ResellerLimits
	PanelName string    `json:"panel_name"`
	LogoURL   string    `json:"logo_url"`
	CreatedAt time.Time `json:"created_at"`
	Clients   int       `json:"clients"` // müşteri sayısı
	Sites     int       `json:"sites"`   // site sayısı
}

// ErrForeignSite: atanmak istenen site bayiye ait değil (ya da yok).
var ErrForeignSite = errors.New("site bu bayiye ait değil")

func (s *Store) migrateResellers() error {
	if _, err := s.db.Exec("ALTER TABLE users ADD COLUMN owner_id INTEGER NOT NULL DEFAULT 0"); err != nil && !strings.Contains(err.Error(), "duplicate column") {
		return err
	}
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS resellers(
  user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  max_sites INTEGER NOT NULL DEFAULT 0, max_clients INTEGER NOT NULL DEFAULT 0,
  disk_mb INTEGER NOT NULL DEFAULT 0, traffic_gb INTEGER NOT NULL DEFAULT 0,
  panel_name TEXT NOT NULL DEFAULT '', logo_url TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS reseller_sites(
  site_id INTEGER PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
  reseller_id INTEGER NOT NULL REFERENCES resellers(user_id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS reseller_sites_r ON reseller_sites(reseller_id);
CREATE INDEX IF NOT EXISTS users_owner ON users(owner_id)`)
	return err
}

// CreateReseller bayi hesabını ve kota/marka satırını tek işlemde açar (yarım hesap kalmaz).
func (s *Store) CreateReseller(username, hash, email string, lim ResellerLimits, b Brand) (*User, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	r, err := tx.Exec(`INSERT INTO users(username,password_hash,role) VALUES(?,?,'reseller')`, username, hash)
	if err != nil {
		return nil, err
	}
	id, _ := r.LastInsertId()
	if email != "" {
		if _, err := tx.Exec(`UPDATE users SET email=? WHERE id=?`, email, id); err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return nil, ErrEmailTaken
			}
			return nil, err
		}
	}
	if _, err := tx.Exec(`INSERT INTO resellers(user_id,max_sites,max_clients,disk_mb,traffic_gb,panel_name,logo_url,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		id, lim.MaxSites, lim.MaxClients, lim.DiskMB, lim.TrafficGB, b.Name, b.LogoURL, time.Now().Unix()); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &User{ID: id, Username: username, Role: "reseller", Email: email}, nil
}

const resellerSel = `SELECT u.id,u.username,u.email,u.disabled,r.max_sites,r.max_clients,r.disk_mb,r.traffic_gb,r.panel_name,r.logo_url,r.created_at,
 (SELECT COUNT(*) FROM users c WHERE c.owner_id=u.id AND c.role='client'),
 (SELECT COUNT(*) FROM reseller_sites x WHERE x.reseller_id=u.id)
 FROM resellers r JOIN users u ON u.id=r.user_id AND u.role='reseller'`

func scanReseller(sc interface{ Scan(...any) error }, x *Reseller) error {
	var dis, at int64
	if err := sc.Scan(&x.ID, &x.Username, &x.Email, &dis, &x.MaxSites, &x.MaxClients, &x.DiskMB, &x.TrafficGB,
		&x.PanelName, &x.LogoURL, &at, &x.Clients, &x.Sites); err != nil {
		return err
	}
	x.Disabled = dis != 0
	if at > 0 {
		x.CreatedAt = time.Unix(at, 0)
	}
	return nil
}

// ResellerByID: kullanıcı bayi değilse ErrNotFound.
func (s *Store) ResellerByID(id int64) (*Reseller, error) {
	var x Reseller
	err := scanReseller(s.db.QueryRow(resellerSel+` WHERE u.id=?`, id), &x)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &x, err
}

func (s *Store) ListResellers() ([]Reseller, error) {
	rows, err := s.db.Query(resellerSel + ` ORDER BY lower(u.username)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Reseller{}
	for rows.Next() {
		var x Reseller
		if err := scanReseller(rows, &x); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// SetResellerLimits ve SetResellerBrand ayrı yazılır: bayi yalnızca markasını değiştirebilir, kotayı yalnızca yönetici.
func (s *Store) SetResellerLimits(id int64, l ResellerLimits) error {
	r, err := s.db.Exec(`UPDATE resellers SET max_sites=?,max_clients=?,disk_mb=?,traffic_gb=? WHERE user_id=?`, l.MaxSites, l.MaxClients, l.DiskMB, l.TrafficGB, id)
	return affected(r, err)
}

func (s *Store) SetResellerBrand(id int64, b Brand) error {
	r, err := s.db.Exec(`UPDATE resellers SET panel_name=?,logo_url=? WHERE user_id=?`, b.Name, b.LogoURL, id)
	return affected(r, err)
}

func affected(r sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// BrandFor: bayinin kendisi ya da müşterisi için gösterilecek marka (yoksa nil).
func (s *Store) BrandFor(userID int64) *Brand {
	var b Brand
	err := s.db.QueryRow(`SELECT r.panel_name,r.logo_url FROM resellers r
JOIN users u ON u.id=? WHERE r.user_id=u.id OR (u.role='client' AND u.owner_id=r.user_id)`, userID).Scan(&b.Name, &b.LogoURL)
	if err != nil || (b.Name == "" && b.LogoURL == "") {
		return nil
	}
	return &b
}

// ---- sahiplik ----

// UserOwner: müşterinin bayisi (0 = yönetici).
func (s *Store) UserOwner(userID int64) (id int64) {
	_ = s.db.QueryRow(`SELECT owner_id FROM users WHERE id=?`, userID).Scan(&id)
	return
}

// ClearUserOwner: hesabı bayiden ayırır (müşteri rolünden çıkarılınca).
func (s *Store) ClearUserOwner(userID int64) error {
	_, err := s.db.Exec(`UPDATE users SET owner_id=0 WHERE id=?`, userID)
	return err
}

// CreateClientFor bayiye bağlı müşteri hesabı açar. Müşteri kotası aynı işlemde denetlenir (ErrQuota).
func (s *Store) CreateClientFor(rid int64, username, hash, email string) (*User, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	var maxC, have int
	if err := tx.QueryRow(`SELECT max_clients FROM resellers WHERE user_id=?`, rid).Scan(&maxC); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if err := tx.QueryRow(`SELECT COUNT(*) FROM users WHERE owner_id=? AND role='client'`, rid).Scan(&have); err != nil {
		return nil, err
	}
	if maxC > 0 && have >= maxC {
		return nil, ErrQuota
	}
	r, err := tx.Exec(`INSERT INTO users(username,password_hash,role,owner_id) VALUES(?,?,'client',?)`, username, hash, rid)
	if err != nil {
		return nil, err
	}
	id, _ := r.LastInsertId()
	if email != "" {
		if _, err := tx.Exec(`UPDATE users SET email=? WHERE id=?`, email, id); err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return nil, ErrEmailTaken
			}
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &User{ID: id, Username: username, Role: "client", Email: email}, nil
}

// ResellerClients bayinin müşterileri (parola özeti taşımaz); Sites alanı atanmış site kimlikleridir.
func (s *Store) ResellerClients(rid int64) ([]User, error) {
	rows, err := s.db.Query(`SELECT `+userCols+` FROM users WHERE owner_id=? AND role='client' ORDER BY lower(username)`, rid)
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
		u.PasswordHash = ""
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		out[i].Sites, _ = s.UserSites(out[i].ID)
	}
	return out, nil
}

// IsResellerClient: müşteri bu bayiye ait mi.
func (s *Store) IsResellerClient(rid, userID int64) bool {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM users WHERE id=? AND owner_id=? AND role='client'`, userID, rid).Scan(&n)
	return n == 1
}

// ResellerSiteIDs bayinin sitelerinin kimlikleri (artan).
func (s *Store) ResellerSiteIDs(rid int64) ([]int64, error) {
	rows, err := s.db.Query(`SELECT site_id FROM reseller_sites WHERE reseller_id=? ORDER BY site_id`, rid)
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

// SiteReseller: sitenin bayisi (0 = yönetici).
func (s *Store) SiteReseller(siteID int64) (id int64) {
	_ = s.db.QueryRow(`SELECT reseller_id FROM reseller_sites WHERE site_id=?`, siteID).Scan(&id)
	return
}

// AssignSiteToReseller siteyi bayiye bağlar (site başka bayide değilse).
func (s *Store) AssignSiteToReseller(siteID, rid int64) error {
	_, err := s.db.Exec(`INSERT INTO reseller_sites(site_id,reseller_id) VALUES(?,?)`, siteID, rid)
	return err
}

// CreateResellerSite site kaydını ve bayi sahipliğini TEK işlemde yazar: bayi yoksa (ör. kurulum sürerken silindiyse)
// ErrNotFound döner ve hiçbir satır kalmaz (yarım durum: yöneticiye ait sayılan sahipsiz site olmaz).
func (s *Store) CreateResellerSite(rid int64, domain, kind, status string, port int, repo, branch string) (*Site, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM resellers WHERE user_id=?`, rid).Scan(&n); err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, ErrNotFound
	}
	now := time.Now()
	r, err := tx.Exec(`INSERT INTO sites(domain,kind,status,created_at,port,repo_url,branch) VALUES(?,?,?,?,?,?,?)`, domain, kind, status, now.Unix(), port, repo, branch)
	if err != nil {
		return nil, err
	}
	id, _ := r.LastInsertId()
	if _, err := tx.Exec(`INSERT INTO reseller_sites(site_id,reseller_id) VALUES(?,?)`, id, rid); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM settings WHERE key=?`, "hook_"+strconv.FormatInt(id, 10)); err != nil { // stale webhook secret of a reused id
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Site{ID: id, Domain: domain, Kind: kind, Status: status, CreatedAt: now, Port: port, RepoURL: repo, Branch: branch}, nil
}

// SetClientSitesOf bayinin müşterisine site atar: yalnızca bayinin kendi siteleri kabul edilir, aksi halde hiçbiri
// uygulanmaz ve (ErrNotFound) döner. Atama tek işlemde değişir.
func (s *Store) SetClientSitesOf(rid, clientID int64, siteIDs []int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM users WHERE id=? AND owner_id=? AND role='client'`, clientID, rid).Scan(&n); err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	if _, err := tx.Exec(`DELETE FROM site_users WHERE user_id=?`, clientID); err != nil {
		return err
	}
	for _, id := range siteIDs {
		r, err := tx.Exec(`INSERT OR IGNORE INTO site_users(user_id,site_id) SELECT ?,site_id FROM reseller_sites WHERE site_id=? AND reseller_id=?`, clientID, id, rid)
		if err != nil {
			return err
		}
		if c, _ := r.RowsAffected(); c == 0 {
			var dup int
			_ = tx.QueryRow(`SELECT COUNT(*) FROM site_users WHERE user_id=? AND site_id=?`, clientID, id).Scan(&dup)
			if dup == 0 {
				return ErrForeignSite // başkasının ya da olmayan site
			}
		}
	}
	return tx.Commit()
}

// ForeignSitesFor: verilen sitelerden bayiye ait OLMAYANLARI döndürür (yönetici ataması tutarlılık denetimi için).
func (s *Store) ForeignSitesFor(rid int64, siteIDs []int64) []int64 {
	var bad []int64
	for _, id := range siteIDs {
		if s.SiteReseller(id) != rid {
			bad = append(bad, id)
		}
	}
	return bad
}
