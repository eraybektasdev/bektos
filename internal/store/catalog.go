package store

import (
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// Katalogdan kurulan sitelerin kaydı (bkz. docs/uygulama-katalogu.md): hangi alan adı hangi uygulamadan, hangi
// sürümle ve ne zaman kuruldu. Tek bir ayar satırında JSON olarak durur (tablo değişikliği gerekmez); parola ya da
// başka gizli bilgi içermez. Site silinince DeleteCatalogInstall ile temizlenir; kalan satırlar listede
// site bulunmadığı için görünmez.

const catalogSettingKey = "catalog_installs"

// CatalogInstall: bir kurulum kaydı.
type CatalogInstall struct {
	App     string `json:"app"`
	Version string `json:"version"`
	At      int64  `json:"at"`
}

var catalogMu sync.Mutex

// CatalogInstalls: alan adı -> kayıt.
func (s *Store) CatalogInstalls() (map[string]CatalogInstall, error) {
	catalogMu.Lock()
	defer catalogMu.Unlock()
	return s.catalogInstallsLocked()
}

func (s *Store) catalogInstallsLocked() (map[string]CatalogInstall, error) {
	m := map[string]CatalogInstall{}
	v, err := s.GetSetting(catalogSettingKey)
	if errors.Is(err, ErrNotFound) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal([]byte(v), &m) != nil || m == nil {
		return map[string]CatalogInstall{}, nil // bozuk kayıt kurulumları engellemez; yalnızca etiketler kaybolur
	}
	return m, nil
}

// SetCatalogInstall bir alan adının kurulum kaydını yazar.
func (s *Store) SetCatalogInstall(domain, app, version string) error {
	catalogMu.Lock()
	defer catalogMu.Unlock()
	m, err := s.catalogInstallsLocked()
	if err != nil {
		return err
	}
	m[domain] = CatalogInstall{App: app, Version: version, At: time.Now().Unix()}
	b, _ := json.Marshal(m)
	return s.SetSetting(catalogSettingKey, string(b))
}

// DeleteCatalogInstall kaydı siler (kayıt yoksa sessizce geçer).
func (s *Store) DeleteCatalogInstall(domain string) {
	catalogMu.Lock()
	defer catalogMu.Unlock()
	m, err := s.catalogInstallsLocked()
	if err != nil || len(m) == 0 {
		return
	}
	if _, ok := m[domain]; !ok {
		return
	}
	delete(m, domain)
	b, _ := json.Marshal(m)
	_ = s.SetSetting(catalogSettingKey, string(b))
}
