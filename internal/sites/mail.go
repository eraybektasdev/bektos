package sites

import (
	"fmt"
	"net/mail"
	"regexp"
	"strings"
)

// MailOp: status | setup | domain_add | domain_del | box_add | box_del | box_pass | alias_add | alias_del
type MailOp struct {
	Op       string `json:"op"`
	Hostname string `json:"hostname,omitempty"` // setup: the server's mail name, e.g. mail.example.com
	Domain   string `json:"domain,omitempty"`
	Local    string `json:"local,omitempty"`    // mailbox / alias name before the @
	Password string `json:"password,omitempty"` // never returned, never logged
	Dest     string `json:"dest,omitempty"`     // alias target address
}

type MailBox struct {
	Address string `json:"address"`
}

type MailAlias struct {
	Address string `json:"address"`
	Dest    string `json:"dest"`
}

// MailRecord is a DNS record the domain needs for mail to work.
type MailRecord struct {
	Type     string `json:"type"`
	Name     string `json:"name"`
	Content  string `json:"content"`
	Priority *int   `json:"priority,omitempty"`
	Note     string `json:"note"`
}

type MailDomain struct {
	Name    string       `json:"name"`
	Boxes   []MailBox    `json:"boxes"`
	Aliases []MailAlias  `json:"aliases"`
	Records []MailRecord `json:"records"`
}

type MailResult struct {
	Installed bool         `json:"installed"` // postfix, dovecot and opendkim are present
	Ready     bool         `json:"ready"`     // setup was completed
	Hostname  string       `json:"hostname"`
	TLS       string       `json:"tls"` // "caddy" (real certificate) | "selfsigned"
	Domains   []MailDomain `json:"domains"`
	Webmail   bool         `json:"webmail"` // Roundcube is served on the mail host name
	Ports     []int        `json:"ports"`   // to open in strict firewall mode
	Steps     []string     `json:"steps,omitempty"`
}

const (
	MaxMailDomains = 50
	MaxMailBoxes   = 500
)

var localRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

func ValidMailLocal(s string) error {
	if !localRe.MatchString(s) || strings.Contains(s, "..") || strings.HasSuffix(s, ".") {
		return fmt.Errorf("ad yalnızca küçük harf, rakam, nokta, tire ve alt çizgi içermeli (en çok 64)")
	}
	return nil
}

func ValidMailPassword(p string) error {
	if len(p) < 10 || len(p) > 200 {
		return fmt.Errorf("parola 10-200 karakter olmalı")
	}
	if strings.ContainsAny(p, "\r\n\x00") {
		return fmt.Errorf("parolada satır sonu olamaz")
	}
	return nil
}

// ValidMailDest accepts a plain address (no display name, no comments).
func ValidMailDest(s string) error {
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || a.Name != "" || len(s) > 254 || strings.ContainsAny(s, " ,;<>\"\\'|") {
		return fmt.Errorf("geçersiz e-posta adresi")
	}
	return nil
}
