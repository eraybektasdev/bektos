package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Panel sırları (Cloudflare token'ı, asistan/Wordfence anahtarı, bildirim webhook'u, site dağıtım kancası sırrı, 2FA
// tohumları) SQLite'ta AES-256-GCM ile şifreli saklanır: "enc1:" + base64(nonce|şifreli metin). Anahtar ayrı bir dosyada
// (secrets.key, 0600) durur. Veritabanı tek başına sızarsa şifreli değerler korunur.
// paneld kullanıcısı hem veritabanını hem de anahtarı okuyabilir.
const encPrefix = "enc1:"

// secretSetting: şifreli saklanan ayar anahtarları.
func secretSetting(key string) bool {
	switch key {
	case "cf_token", "assistant_key", "notify_webhook", "wordfence_api_key":
		return true
	}
	return strings.HasPrefix(key, "hook_")
}

// LoadSecretKey anahtar dosyasını okur; yoksa 32 rastgele bayt üretip 0600 ile yazar.
func LoadSecretKey(path string) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil {
		k, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
		if derr != nil || len(k) != 32 {
			return nil, fmt.Errorf("%s bozuk (32 baytlık base64 anahtar bekleniyordu)", path)
		}
		return k, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(k)+"\n"), 0o600); err != nil {
		return nil, err
	}
	return k, nil
}

// SetSecretKey şifrelemeyi açar (32 bayt). Çağrılmazsa değerler düz metin kalır (testler, dry-run).
func (s *Store) SetSecretKey(k []byte) error {
	if len(k) != 32 {
		return errors.New("anahtar 32 bayt olmalı")
	}
	b, err := aes.NewCipher(k)
	if err != nil {
		return err
	}
	g, err := cipher.NewGCM(b)
	if err != nil {
		return err
	}
	s.gcm = g
	return nil
}

func (s *Store) seal(v string) (string, error) {
	if s.gcm == nil || v == "" || strings.HasPrefix(v, encPrefix) {
		return v, nil
	}
	n := make([]byte, s.gcm.NonceSize())
	if _, err := rand.Read(n); err != nil {
		return "", err
	}
	return encPrefix + base64.StdEncoding.EncodeToString(s.gcm.Seal(n, n, []byte(v), nil)), nil
}

// open düz (eski) değeri olduğu gibi döndürür; şifreli değeri çözer.
func (s *Store) open(v string) (string, error) {
	if !strings.HasPrefix(v, encPrefix) {
		return v, nil
	}
	if s.gcm == nil {
		return "", errors.New("şifreli sır var ama anahtar yüklenmedi")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(v, encPrefix))
	if err != nil || len(raw) < s.gcm.NonceSize() {
		return "", errors.New("şifreli sır bozuk")
	}
	p, err := s.gcm.Open(nil, raw[:s.gcm.NonceSize()], raw[s.gcm.NonceSize():], nil)
	if err != nil {
		return "", errors.New("şifreli sır çözülemedi (anahtar değişmiş olabilir)")
	}
	return string(p), nil
}

// MigrateSecrets eski düz metin sırları bir kez şifreler (idempotent).
func (s *Store) MigrateSecrets() (int, error) {
	if s.gcm == nil {
		return 0, nil
	}
	n := 0
	rows, err := s.db.Query(`SELECT key,value FROM settings`)
	if err != nil {
		return 0, err
	}
	type kv struct{ k, v string }
	var todo []kv
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			rows.Close()
			return 0, err
		}
		if secretSetting(k) && v != "" && !strings.HasPrefix(v, encPrefix) {
			todo = append(todo, kv{k, v})
		}
	}
	rows.Close()
	for _, e := range todo {
		sv, err := s.seal(e.v)
		if err != nil {
			return n, err
		}
		if _, err := s.db.Exec(`UPDATE settings SET value=? WHERE key=? AND value=?`, sv, e.k, e.v); err != nil {
			return n, err
		}
		n++
	}
	urows, err := s.db.Query(`SELECT id,totp_secret FROM users WHERE totp_secret<>'' AND totp_secret NOT LIKE 'enc1:%'`)
	if err != nil {
		return n, err
	}
	var users []struct {
		id int64
		v  string
	}
	for urows.Next() {
		var id int64
		var v string
		if err := urows.Scan(&id, &v); err != nil {
			urows.Close()
			return n, err
		}
		users = append(users, struct {
			id int64
			v  string
		}{id, v})
	}
	urows.Close()
	for _, u := range users {
		sv, err := s.seal(u.v)
		if err != nil {
			return n, err
		}
		if _, err := s.db.Exec(`UPDATE users SET totp_secret=? WHERE id=? AND totp_secret=?`, sv, u.id, u.v); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
