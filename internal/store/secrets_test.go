package store

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretsEncryptedAtRest(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// anahtarsız: düz metin
	if err := st.SetSetting("cf_token", "plain-token"); err != nil {
		t.Fatal(err)
	}
	var raw string
	st.db.QueryRow(`SELECT value FROM settings WHERE key='cf_token'`).Scan(&raw)
	if raw != "plain-token" {
		t.Fatalf("anahtarsız düz bekleniyordu: %q", raw)
	}
	// anahtar yüklenince eski değer göç eder
	k, err := LoadSecretKey(filepath.Join(t.TempDir(), "secrets.key"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSecretKey(k); err != nil {
		t.Fatal(err)
	}
	n, err := st.MigrateSecrets()
	if err != nil || n != 1 {
		t.Fatalf("göç: n=%d err=%v", n, err)
	}
	st.db.QueryRow(`SELECT value FROM settings WHERE key='cf_token'`).Scan(&raw)
	if !strings.HasPrefix(raw, "enc1:") || strings.Contains(raw, "plain-token") {
		t.Fatalf("diskte şifreli olmalı: %q", raw)
	}
	if v, err := st.GetSetting("cf_token"); err != nil || v != "plain-token" {
		t.Fatalf("okuma: %q %v", v, err)
	}
	// yeni yazım, hook_ öneki ve sır olmayan anahtar
	st.SetSetting("hook_7", "s3cret")
	st.SetSetting("server_ip", "1.2.3.4")
	st.db.QueryRow(`SELECT value FROM settings WHERE key='hook_7'`).Scan(&raw)
	if !strings.HasPrefix(raw, "enc1:") {
		t.Fatal("hook_ sırrı şifrelenmedi")
	}
	st.db.QueryRow(`SELECT value FROM settings WHERE key='server_ip'`).Scan(&raw)
	if raw != "1.2.3.4" {
		t.Fatalf("sır olmayan ayar değişmemeli: %q", raw)
	}
	if n, _ := st.MigrateSecrets(); n != 0 {
		t.Fatalf("ikinci göç 0 olmalı: %d", n)
	}
	// yanlış anahtar çözemez
	k2 := make([]byte, 32)
	st.SetSecretKey(k2)
	if _, err := st.GetSetting("cf_token"); err == nil {
		t.Fatal("yanlış anahtarla okuma başarılı olmamalı")
	}
}

func TestLoadSecretKeyCreatesOnce(t *testing.T) {
	p := filepath.Join(t.TempDir(), "secrets.key")
	a, err := LoadSecretKey(p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadSecretKey(p)
	if err != nil || string(a) != string(b) || len(a) != 32 {
		t.Fatal("anahtar kalıcı olmalı")
	}
}
