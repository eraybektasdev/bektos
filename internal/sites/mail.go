package sites

import (
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// MailOp: status | setup | domain_add | domain_del | box_add | box_del | box_pass | alias_add | alias_del
// plus the mail extensions (docs/eposta-yonetimi.md): usage | box_quota | box_reset | fwd_set | fwd_del | auto_set | auto_del
type MailOp struct {
	Op       string `json:"op"`
	Hostname string `json:"hostname,omitempty"` // setup: the server's mail name, e.g. mail.example.com
	Domain   string `json:"domain,omitempty"`
	Local    string `json:"local,omitempty"`    // mailbox / alias name before the @
	Password string `json:"password,omitempty"` // never returned, never logged
	Dest     string `json:"dest,omitempty"`     // alias target address

	QuotaMB  int      `json:"quota_mb,omitempty"`  // box_add, box_quota: mailbox size limit in MB (0 = unlimited)
	Dests    []string `json:"dests,omitempty"`     // fwd_set: forwarding targets
	KeepCopy bool     `json:"keep_copy,omitempty"` // fwd_set: keep a copy in the mailbox itself
	Subject  string   `json:"subject,omitempty"`   // auto_set
	Body     string   `json:"body,omitempty"`      // auto_set
	Until    string   `json:"until,omitempty"`     // auto_set: last day (YYYY-MM-DD, UTC), empty = until switched off
	Days     int      `json:"days,omitempty"`      // auto_set: reply to the same sender at most once in this many days
}

type MailForward struct {
	Dests    []string `json:"dests"`
	KeepCopy bool     `json:"keep_copy"`
}

type MailAuto struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
	Until   string `json:"until,omitempty"`
	Days    int    `json:"days"`
	Expired bool   `json:"expired,omitempty"` // Until has passed: the script is still there but never answers
}

type MailBox struct {
	Address   string       `json:"address"`
	QuotaMB   int          `json:"quota_mb"`             // 0 = unlimited
	UsedBytes *int64       `json:"used_bytes,omitempty"` // only in the usage answer
	Forward   *MailForward `json:"forward,omitempty"`
	Auto      *MailAuto    `json:"auto,omitempty"`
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
	Password  string       `json:"password,omitempty"` // box_reset only: the new password, shown once, never stored in plain text
	Quota     bool         `json:"quota"`              // Dovecot's quota plugin is configured (limits are enforced)
	Sieve     bool         `json:"sieve"`              // Pigeonhole is installed (auto replies work)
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
	// bcrypt 72 bayttan uzun parolada hata verir: sınır bayt cinsindendir.
	if len(p) < 10 || len(p) > 72 {
		return fmt.Errorf("parola 10-72 bayt olmalı (Türkçe karakterler 2 bayt sayılır)")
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

const (
	MaxMailQuotaMB  = 1048576 // 1 TB
	MaxMailForwards = 5
	MaxMailBody     = 2000
	MaxMailSubject  = 200
)

// ValidMailQuota: 0 = unlimited, otherwise 1..MaxMailQuotaMB megabytes.
func ValidMailQuota(mb int) error {
	if mb < 0 || mb > MaxMailQuotaMB {
		return fmt.Errorf("kota 0 (sınırsız) ile %d MB arasında olmalı", MaxMailQuotaMB)
	}
	return nil
}

// ValidMailForwards checks the targets of a forwarder; self is the mailbox's own address (a forwarder to itself is a loop
// unless it is expressed as "keep a copy"). Local addresses are checked for loops by the agent, which knows them.
func ValidMailForwards(dests []string, self string) ([]string, error) {
	if len(dests) == 0 {
		return nil, fmt.Errorf("en az bir hedef adres gerekli")
	}
	if len(dests) > MaxMailForwards {
		return nil, fmt.Errorf("en fazla %d hedef adres", MaxMailForwards)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(dests))
	for _, d := range dests {
		d = strings.TrimSpace(d)
		if err := ValidMailDest(d); err != nil {
			return nil, fmt.Errorf("%q: %w", d, err)
		}
		d = strings.ToLower(d)
		if d == strings.ToLower(self) {
			return nil, fmt.Errorf("kutu kendi adresine yönlendirilemez; kopyayı kutuda tutmak için \"kopyayı sakla\" seçeneğini kullanın")
		}
		if seen[d] {
			return nil, fmt.Errorf("%s birden fazla yazılmış", d)
		}
		seen[d] = true
		out = append(out, d)
	}
	return out, nil
}

// cleanMailText: UTF-8, no control characters except newline (and tab in the body); CRLF becomes LF.
func cleanMailText(s string, max int, multiline bool) (string, error) {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	s = strings.TrimSpace(s)
	if s == "" {
		return "", fmt.Errorf("boş olamaz")
	}
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > max {
		return "", fmt.Errorf("geçersiz karakter ya da en çok %d karakter", max)
	}
	for _, r := range s {
		if r == '\n' && multiline || r == '\t' && multiline {
			continue
		}
		if r < 32 || r == 127 {
			return "", fmt.Errorf("denetim karakteri içeremez")
		}
	}
	return s, nil
}

// ValidMailAuto validates an auto reply (subject, body, last day, repeat interval) and returns the cleaned values.
// now is injected so tests do not depend on the clock.
func ValidMailAuto(subject, body, until string, days int, now time.Time) (sub, bod, unt string, d int, err error) {
	if sub, err = cleanMailText(subject, MaxMailSubject, false); err != nil {
		return "", "", "", 0, fmt.Errorf("konu: %w", err)
	}
	if bod, err = cleanMailText(body, MaxMailBody, true); err != nil {
		return "", "", "", 0, fmt.Errorf("ileti: %w", err)
	}
	if until != "" {
		t, e := time.Parse("2006-01-02", until)
		if e != nil {
			return "", "", "", 0, fmt.Errorf("bitiş tarihi YYYY-AA-GG biçiminde olmalı")
		}
		if t.Before(now.UTC().Truncate(24 * time.Hour)) {
			return "", "", "", 0, fmt.Errorf("bitiş tarihi geçmişte")
		}
	}
	if days == 0 {
		days = 1
	}
	if days < 1 || days > 30 {
		return "", "", "", 0, fmt.Errorf("tekrar aralığı 1-30 gün olmalı")
	}
	return sub, bod, until, days, nil
}
