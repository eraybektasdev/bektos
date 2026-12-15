package sites

import (
	"fmt"
	"regexp"
	"strings"
)

// SFTPOp: status | enable | disable | set_key | clear_key | reset_password | chroot_on | chroot_off
type SFTPOp struct {
	Op  string `json:"op"`
	Key string `json:"key,omitempty"` // set_key: one OpenSSH public key line
}

type SFTPResult struct {
	SSHInstalled bool     `json:"ssh_installed"`
	Enabled      bool     `json:"enabled"`
	User         string   `json:"user,omitempty"`
	Port         int      `json:"port"`
	HasKey       bool     `json:"has_key"`
	Chroot       bool     `json:"chroot"`             // session confined to /srv/sites, starting in the site folder
	Password     string   `json:"password,omitempty"` // only in the answer to enable / reset_password; never stored in the panel
	Steps        []string `json:"steps,omitempty"`
}

var keyAlgos = map[string]bool{"ssh-ed25519": true, "ssh-rsa": true, "ecdsa-sha2-nistp256": true, "ecdsa-sha2-nistp384": true, "ecdsa-sha2-nistp521": true}
var b64Re = regexp.MustCompile(`^[A-Za-z0-9+/]+=*$`)
var commentRe = regexp.MustCompile(`[^A-Za-z0-9@._ -]`)

// NormalizePublicKey accepts exactly "<algorithm> <base64> [comment]". Anything else (options such as command=,
// several lines, unknown algorithms) is refused, so a key can only ever authenticate, never restrict or run code.
func NormalizePublicKey(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 3000 || strings.ContainsAny(s, "\r\n\x00") {
		return "", fmt.Errorf("geçersiz anahtar: tek satır olmalı")
	}
	f := strings.Fields(s)
	if len(f) < 2 || !keyAlgos[f[0]] || !b64Re.MatchString(f[1]) || len(f[1]) < 40 {
		return "", fmt.Errorf("geçersiz anahtar: 'ssh-ed25519 AAAA… yorum' biçiminde olmalı (ortak/public anahtar, .pub dosyası)")
	}
	out := f[0] + " " + f[1]
	if len(f) > 2 {
		out += " " + strings.TrimSpace(commentRe.ReplaceAllString(strings.Join(f[2:], " "), ""))
	}
	return out, nil
}
