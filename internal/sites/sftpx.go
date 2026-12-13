package sites

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// Additional SFTP accounts of a site: each one is locked into one folder of the site (chroot), has its own password
// and/or public key, can be read-only and can carry a quota. The site's main SFTP login (sftp.go) is unchanged.

const (
	MaxSFTPAccounts = 10
	MaxSFTPQuotaMB  = 1 << 20 // 1 TB
)

var sftpNameRe = regexp.MustCompile(`^[a-z][a-z0-9]{1,11}$`)
var sftpDirSegRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ValidateSFTPAccountName checks the part after the site prefix; the login becomes "<site id>_<name>".
func ValidateSFTPAccountName(s string) (string, error) {
	if !sftpNameRe.MatchString(s) {
		return "", fmt.Errorf("hesap adı 2-12 karakter olmalı: küçük harf ve rakam, harfle başlar (örn. deploy, tasarimci)")
	}
	return s, nil
}

// ValidateSFTPDir checks the folder an account is locked into: relative to the site folder, canonical, no hidden
// segments (that keeps .env, .trash and .npm out of reach), no "..".
func ValidateSFTPDir(s string) (string, error) {
	if s == "" || len(s) > 200 || strings.ContainsAny(s, "\x00\r\n\\") || strings.HasPrefix(s, "/") || path.Clean(s) != s {
		return "", fmt.Errorf("klasör, site klasörüne göre göreli bir yol olmalı (örn. public ya da public/wp-content/uploads)")
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." || !sftpDirSegRe.MatchString(seg) {
			return "", fmt.Errorf("klasör yolunda geçersiz bölüm: %q (gizli klasörler ve özel karakterler kullanılamaz)", seg)
		}
	}
	return s, nil
}

func ValidateSFTPQuota(mb int) error {
	if mb < 0 || mb > MaxSFTPQuotaMB {
		return fmt.Errorf("kota 0 (sınırsız) ile %d MB arasında olmalı", MaxSFTPQuotaMB)
	}
	return nil
}

// ValidateSFTPAuth: password | key | both.
func ValidateSFTPAuth(a string) error {
	switch a {
	case "password", "key", "both":
		return nil
	}
	return fmt.Errorf("giriş yöntemi password, key ya da both olmalı")
}

// SFTPAccountInfo is one account as the panel shows it. Secrets never appear here.
type SFTPAccountInfo struct {
	Name        string `json:"name"`
	User        string `json:"user"` // the login to type into the SFTP client
	Dir         string `json:"dir"`  // relative to the site folder
	ReadOnly    bool   `json:"read_only"`
	QuotaMB     int    `json:"quota_mb"`   // 0 = unlimited
	UsedKB      int64  `json:"used_kb"`    // -1 = not measured (no quota set) or failed
	OverQuota   bool   `json:"over_quota"` // uploads are refused until space is freed (deleting still works)
	HasPassword bool   `json:"has_password"`
	HasKey      bool   `json:"has_key"`
	Mounted     bool   `json:"mounted"`
	Created     string `json:"created,omitempty"`
}

// SFTPAccountsResult answers every sftpx operation. Password is set only by add / password.
type SFTPAccountsResult struct {
	SSHInstalled bool              `json:"ssh_installed"`
	Port         int               `json:"port"`
	Accounts     []SFTPAccountInfo `json:"accounts"`
	Account      *SFTPAccountInfo  `json:"account,omitempty"`
	Password     string            `json:"password,omitempty"`
	Dirs         []string          `json:"dirs,omitempty"` // folders of the site to suggest
	Max          int               `json:"max"`
}

// SFTPQuotaEvent is what the periodic quota check reports when an account crosses its limit (either way).
type SFTPQuotaEvent struct {
	Domain  string `json:"domain"`
	Name    string `json:"name"`
	Over    bool   `json:"over"`
	UsedMB  int64  `json:"used_mb"`
	QuotaMB int    `json:"quota_mb"`
}
