package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// Package is a hosting plan: what a client user may have and the limits applied to each of their sites.
// Zero means "no limit" for max_sites and "leave the site's limit alone" for the others.
type Package struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	MaxSites      int    `json:"max_sites"`
	PHPWorkers    int    `json:"php_workers"`
	DBConnections int    `json:"db_connections"`
	MemoryMB      int    `json:"memory_mb"`
	CPUPercent    int    `json:"cpu_percent"`
}

func (s *Store) ListPackages() ([]Package, error) {
	rows, err := s.db.Query(`SELECT id,name,max_sites,php_workers,db_connections,memory_mb,cpu_percent FROM packages ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Package{}
	for rows.Next() {
		var p Package
		if err := rows.Scan(&p.ID, &p.Name, &p.MaxSites, &p.PHPWorkers, &p.DBConnections, &p.MemoryMB, &p.CPUPercent); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) PackageByID(id int64) (*Package, error) {
	var p Package
	err := s.db.QueryRow(`SELECT id,name,max_sites,php_workers,db_connections,memory_mb,cpu_percent FROM packages WHERE id=?`, id).
		Scan(&p.ID, &p.Name, &p.MaxSites, &p.PHPWorkers, &p.DBConnections, &p.MemoryMB, &p.CPUPercent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &p, err
}

func (s *Store) CreatePackage(p Package) (*Package, error) {
	r, err := s.db.Exec(`INSERT INTO packages(name,max_sites,php_workers,db_connections,memory_mb,cpu_percent) VALUES(?,?,?,?,?,?)`,
		p.Name, p.MaxSites, p.PHPWorkers, p.DBConnections, p.MemoryMB, p.CPUPercent)
	if err != nil {
		return nil, err
	}
	p.ID, _ = r.LastInsertId()
	return &p, nil
}

// DeletePackage refuses while users still have the package.
func (s *Store) DeletePackage(id int64) error {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM users WHERE package_id=?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%d kullanıcı bu paketi kullanıyor", n)
	}
	r, err := s.db.Exec(`DELETE FROM packages WHERE id=?`, id)
	if err != nil {
		return err
	}
	if c, _ := r.RowsAffected(); c == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetUserPackage(userID, pkgID int64) error {
	_, err := s.db.Exec(`UPDATE users SET package_id=? WHERE id=?`, pkgID, userID)
	return err
}

func (s *Store) UserPackageID(userID int64) (id int64) {
	_ = s.db.QueryRow(`SELECT package_id FROM users WHERE id=?`, userID).Scan(&id)
	return
}

// UserPackages maps user id to package id for every user that has one.
func (s *Store) UserPackages() (map[int64]int64, error) {
	rows, err := s.db.Query(`SELECT id,package_id FROM users WHERE package_id<>0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[int64]int64{}
	for rows.Next() {
		var u, p int64
		if err := rows.Scan(&u, &p); err != nil {
			return nil, err
		}
		m[u] = p
	}
	return m, rows.Err()
}
