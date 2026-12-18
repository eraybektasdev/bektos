package agent

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"golang.org/x/crypto/bcrypt"
)

type mailHost struct {
	*fakeHost
	noCert    bool
	noF2b     bool // fail2ban is not installed
	dovecot   string
	noWrapper bool           // the sendmail wrapper is not installed
	phpVers   string         // output of `ls /etc/php` (installed PHP versions)
	writes    map[string]int // WriteFile calls per path
}

func (m *mailHost) WriteFile(p string, d []byte, mode os.FileMode) error {
	if m.writes == nil {
		m.writes = map[string]int{}
	}
	m.writes[p]++
	return m.fakeHost.WriteFile(p, d, mode)
}

func (m *mailHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	switch name {
	case "cat":
		m.fakeHost.cmds = append(m.fakeHost.cmds, c)
		if v, ok := m.files[args[len(args)-1]]; ok {
			return strings.TrimSpace(v), nil // the real OSHost.Run trims its output: a file read back never ends in a newline
		}
		return "", errNo
	case "ls":
		m.fakeHost.cmds = append(m.fakeHost.cmds, c)
		return m.phpVers, nil
	case "test":
		m.fakeHost.cmds = append(m.fakeHost.cmds, c)
		if m.noF2b && args[1] == "/usr/bin/fail2ban-client" {
			return "", errNo
		}
		if m.noWrapper && args[1] == sendmailWrapper {
			return "", errNo
		}
		if args[0] == "-f" {
			if _, ok := m.files[args[1]]; !ok {
				return "", errNo
			}
		}
		return "", nil
	case "dovecot":
		return m.dovecot, nil
	case "find":
		m.fakeHost.cmds = append(m.fakeHost.cmds, c)
		if m.noCert {
			return "", nil
		}
		return "/var/lib/caddy/certificates/x/mail.ornek.com/mail.ornek.com.crt\n", nil
	case "opendkim-genkey": // really writes the TXT file
		m.fakeHost.cmds = append(m.fakeHost.cmds, c)
		dir := args[len(args)-1]
		m.files[dir+"/bektos.private"] = "KEY"
		m.files[dir+"/bektos.txt"] = "bektos._domainkey IN TXT ( \"v=DKIM1; k=rsa; \"\n\t  \"p=ABCDEF\" )  ; ----- DKIM key bektos for ornek.com\n"
		return "", nil
	}
	return m.fakeHost.Run(ctx, stdin, name, args...)
}

func newMail() (*Linux, *mailHost) {
	h := &mailHost{fakeHost: newFake(), dovecot: "2.3.21 (47349e2482)"}
	return &Linux{H: h}, h
}

func TestMailSetupAndBoxes(t *testing.T) {
	l, h := newMail()
	if _, err := l.Mail(sites.MailOp{Op: "domain_add", Domain: "ornek.com"}); err == nil {
		t.Fatal("kurulumdan önce alan adı eklenememeli")
	}
	if _, err := l.Mail(sites.MailOp{Op: "setup", Hostname: "localhost"}); err == nil {
		t.Fatal("noktasız ad reddedilmeli")
	}
	res, err := l.Mail(sites.MailOp{Op: "setup", Hostname: "mail.ornek.com"})
	if err != nil || !res.Ready || res.TLS != "caddy" {
		t.Fatalf("%v %+v", err, res)
	}
	for _, c := range h.cmds { // /var/lib/bektos belongs to the panel user: never chown/chmod it
		if strings.HasSuffix(c, " /var/lib/bektos") {
			t.Fatalf("panelin kendi dizinine dokunuldu: %s", c)
		}
	}
	if !strings.Contains(h.files["/etc/dovecot/dovecot.conf"], "disable_plaintext_auth = yes") || !strings.Contains(h.files["/etc/cron.d/bektos-mailcert"], "install -m 0600") {
		t.Fatal("dovecot/cron dosyaları yazılmadı")
	}
	if !h.has("postconf -e myhostname=mail.ornek.com") || !h.has("submission/inet/smtpd_sasl_auth_enable=yes") {
		t.Fatalf("postfix ayarları: %v", h.cmds)
	}
	if res, err = l.Mail(sites.MailOp{Op: "domain_add", Domain: "ornek.com"}); err != nil || len(res.Domains) != 1 {
		t.Fatalf("%v %+v", err, res)
	}
	var kinds []string
	for _, r := range res.Domains[0].Records {
		kinds = append(kinds, r.Type+" "+r.Name)
		if r.Name == "bektos._domainkey.ornek.com" && r.Content != "v=DKIM1; k=rsa; p=ABCDEF" {
			t.Fatalf("DKIM değeri: %q", r.Content)
		}
	}
	if len(kinds) != 5 {
		t.Fatalf("MX, SPF, DMARC, DKIM, A beklenir: %v", kinds)
	}
	if _, err := l.Mail(sites.MailOp{Op: "box_add", Domain: "ornek.com", Local: "ali", Password: "kisa"}); err == nil {
		t.Fatal("kısa parola reddedilmeli")
	}
	for _, bad := range []string{"../x", "A", "a b", "a..b", ""} {
		if _, err := l.Mail(sites.MailOp{Op: "box_add", Domain: "ornek.com", Local: bad, Password: "uzun-bir-parola-123"}); err == nil {
			t.Errorf("%q kabul edildi", bad)
		}
	}
	res, err = l.Mail(sites.MailOp{Op: "box_add", Domain: "ornek.com", Local: "ali", Password: "uzun-bir-parola-123"})
	if err != nil || len(res.Domains[0].Boxes) != 1 {
		t.Fatalf("%v %+v", err, res)
	}
	users := h.files["/etc/dovecot/bektos-users"]
	line := strings.TrimSpace(users)
	hash, rest, _ := strings.Cut(strings.TrimPrefix(line, "ali@ornek.com:{BLF-CRYPT}"), ":")
	if rest != ":::::" {
		t.Fatalf("kotasız kutu da userdb alanlarını taşımalı (yoksa Dovecot \"missing userdb info\" ile girişi reddeder): %q", line)
	}
	if hash == line || bcrypt.CompareHashAndPassword([]byte(hash), []byte("uzun-bir-parola-123")) != nil {
		t.Fatalf("parola bcrypt olarak yazılmalı: %q", line)
	}
	if h.modes["/etc/dovecot/bektos-users"] != 0o640 || !h.has("chown root:dovecot /etc/dovecot/bektos-users") || h.modes[mailState] != 0o600 {
		t.Fatal("izinler")
	}
	if strings.Contains(strings.Join(h.cmds, "\n"), "uzun-bir-parola-123") {
		t.Fatal("parola komut satırına sızmamalı")
	}
	if !strings.Contains(h.files["/etc/postfix/bektos_vmailbox"], "ali@ornek.com ornek.com/ali/") || !strings.Contains(h.files["/etc/postfix/bektos_vdomains"], "ornek.com OK") {
		t.Fatal("postfix haritaları")
	}
	if !strings.Contains(h.files["/etc/opendkim/SigningTable"], "*@ornek.com bektos._domainkey.ornek.com") {
		t.Fatal("opendkim tablosu")
	}
	// alias: not on top of a mailbox, destination must be a plain address
	if _, err := l.Mail(sites.MailOp{Op: "alias_add", Domain: "ornek.com", Local: "ali", Dest: "x@y.com"}); err == nil {
		t.Fatal("posta kutusunun üstüne takma ad")
	}
	for _, bad := range []string{"x@y.com, z@w.com", "Ali <x@y.com>", "x", "x@y.com\nBcc: a@b.c"} {
		if _, err := l.Mail(sites.MailOp{Op: "alias_add", Domain: "ornek.com", Local: "info", Dest: bad}); err == nil {
			t.Errorf("hedef %q kabul edildi", bad)
		}
	}
	if res, err = l.Mail(sites.MailOp{Op: "alias_add", Domain: "ornek.com", Local: "info", Dest: "ali@ornek.com"}); err != nil || len(res.Domains[0].Aliases) != 1 {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(h.files["/etc/postfix/bektos_valias"], "info@ornek.com ali@ornek.com") {
		t.Fatal("alias haritası")
	}
	// catch-all: written as @domain, and existing mailboxes are pinned to themselves so they keep their mail
	if _, err = l.Mail(sites.MailOp{Op: "alias_add", Domain: "ornek.com", Local: "*", Dest: "ali@ornek.com"}); err != nil {
		t.Fatal(err)
	}
	va := h.files["/etc/postfix/bektos_valias"]
	if !strings.Contains(va, "ali@ornek.com ali@ornek.com\n") || !strings.Contains(va, "@ornek.com ali@ornek.com\n") {
		t.Fatalf("catch-all haritası:\n%s", va)
	}
	if strings.Index(va, "ali@ornek.com ali@ornek.com") > strings.Index(va, "\n@ornek.com") {
		t.Fatal("kutu satırı catch-all'dan önce olmalı")
	}
	if _, err = l.Mail(sites.MailOp{Op: "alias_del", Domain: "ornek.com", Local: "*"}); err != nil || strings.Contains(h.files["/etc/postfix/bektos_valias"], "@ornek.com ali@ornek.com\n@") {
		t.Fatal(err)
	}
	// password change, delete (state is re-read from disk each time)
	if _, err := l.Mail(sites.MailOp{Op: "box_pass", Domain: "ornek.com", Local: "ali", Password: "baska-bir-parola-456"}); err != nil {
		t.Fatal(err)
	}
	if h.files["/etc/dovecot/bektos-users"] == users {
		t.Fatal("parola değişmedi")
	}
	if res, err = l.Mail(sites.MailOp{Op: "box_del", Domain: "ornek.com", Local: "ali"}); err != nil || len(res.Domains[0].Boxes) != 0 || !h.has("rm -rf -- /var/vmail/ornek.com/ali") {
		t.Fatalf("%v", err)
	}
	if res, err = l.Mail(sites.MailOp{Op: "domain_del", Domain: "ornek.com"}); err != nil || len(res.Domains) != 0 || !h.has("rm -rf -- /var/vmail/ornek.com /etc/opendkim/keys/ornek.com") {
		t.Fatalf("%v", err)
	}
}

func TestMailSetupFallsBackToSelfSigned(t *testing.T) {
	certWait = 0
	l, h := newMail()
	h.noCert = true
	res, err := l.Mail(sites.MailOp{Op: "setup", Hostname: "mail.ornek.com"})
	if err != nil || res.TLS != "selfsigned" || !h.has("openssl req -x509") {
		t.Fatalf("%v %+v", err, res)
	}
}

func TestMailRefusesDovecot24(t *testing.T) {
	l, h := newMail()
	h.dovecot = "2.4.1"
	if _, err := l.Mail(sites.MailOp{Op: "setup", Hostname: "mail.ornek.com"}); err == nil || !strings.Contains(err.Error(), "2.3") {
		t.Fatalf("%v", err)
	}
}

func TestMailSenderMap(t *testing.T) {
	m := mailSenderMap([]mDom{
		{Name: "a.com", Boxes: []mBox{{Local: "info"}, {Local: "ali"}}, Aliases: []mAlias{{"sales", "ali@a.com"}, {"ext", "x@dis.com"}, {"*", "info@a.com"}}},
		{Name: "b.com", Boxes: []mBox{{Local: "ceo"}}, Aliases: []mAlias{{"ali", "info@a.com"}}},
	})
	want := "@a.com info@a.com\nali@a.com ali@a.com\nali@b.com info@a.com\nceo@b.com ceo@b.com\ninfo@a.com info@a.com\nsales@a.com ali@a.com\n"
	if m != want {
		t.Fatalf("gönderici haritası:\n%s\nbeklenen:\n%s", m, want)
	}
	if strings.Contains(m, "ext@a.com") {
		t.Fatal("dış adrese giden takma adın sahibi olmamalı")
	}
	// a mailbox of one domain must never own an address of another domain it has no alias for
	if strings.Contains(m, "ceo@b.com ali@a.com") || strings.Contains(m, "ceo@b.com info@a.com") {
		t.Fatal("kutu başka alan adının adresine sahip olamaz")
	}
}

func TestMailSubmissionRestrictsSenderAndRateLimits(t *testing.T) {
	l, h := newMail()
	if _, err := l.Mail(sites.MailOp{Op: "setup", Hostname: "mail.ornek.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Mail(sites.MailOp{Op: "domain_add", Domain: "ornek.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Mail(sites.MailOp{Op: "box_add", Domain: "ornek.com", Local: "ali", Password: "uzun-bir-parola-123"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.files[pfSenderMap], "ali@ornek.com ali@ornek.com\n") || !h.has("postmap "+pfMapType()+":"+pfSenderMap) {
		t.Fatalf("gönderici haritası yazılıp derlenmeli: %q", h.files[pfSenderMap])
	}
	for _, w := range []string{
		"submission/inet/smtpd_sender_login_maps=" + pfMapType() + ":" + pfSenderMap,
		"submission/inet/smtpd_sender_restrictions=reject_sender_login_mismatch,permit_sasl_authenticated",
		"smtpd_client_message_rate_limit=100", "smtpd_client_recipient_rate_limit=300",
		"smtpd_client_event_limit_exceptions=", // mynetworks (local PHP) must not be exempt
	} {
		if !h.has(w) {
			t.Errorf("postconf %q eksik: %v", w, h.cmds)
		}
	}
	// the map must exist before postfix is told to use it
	mapAt, useAt := -1, -1
	for i, c := range h.cmds {
		if strings.HasPrefix(c, "postmap "+pfMapType()+":"+pfSenderMap) && mapAt < 0 {
			mapAt = i
		}
		if strings.Contains(c, "smtpd_sender_login_maps") && useAt < 0 {
			useAt = i
		}
	}
	if mapAt < 0 || useAt < mapAt {
		t.Fatalf("harita kullanılmadan önce derlenmeli (postmap %d, postconf %d)", mapAt, useAt)
	}
	// a failing policy step must surface, not be swallowed (an unrestricted submission port is the unsafe state)
	h.failOn = "postconf -P"
	if _, err := l.Mail(sites.MailOp{Op: "box_add", Domain: "ornek.com", Local: "veli", Password: "uzun-bir-parola-123"}); err == nil {
		t.Fatal("sınırlar uygulanamazsa hata dönmeli")
	}
}

func TestMailBruteforceJail(t *testing.T) {
	l, h := newMail()
	res, err := l.Mail(sites.MailOp{Op: "setup", Hostname: "mail.ornek.com"})
	if err != nil {
		t.Fatal(err)
	}
	jail, filter := h.files[f2bMailJail], h.files[f2bMailFilter]
	if !strings.Contains(jail, "[bektos-mail-auth]") || !strings.Contains(jail, "backend = systemd") || !strings.Contains(jail, "postfix/submission/smtpd") || !h.has("fail2ban-client reload") {
		t.Fatalf("jail: %q %v", jail, res.Steps)
	}
	// with rsyslog's mail.log present the jail reads the file instead of the journal
	h.files[mailLogFile()] = "x"
	if j := mailJail(true); !strings.Contains(j, "logpath = "+mailLogFile()) || strings.Contains(j, "journalmatch") {
		t.Fatalf("dosya jail'i: %q", j)
	}
	// the filter regexes must catch real Dovecot / Postfix failure lines (fail2ban's <HOST> as an IP group)
	var regs []*regexp.Regexp
	for _, ln := range strings.Split(filter, "\n") {
		ln = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ln), "failregex ="))
		if strings.Contains(ln, "<HOST>") {
			regs = append(regs, regexp.MustCompile(strings.ReplaceAll(ln, "<HOST>", `(?P<host>[0-9a-f.:]+)`)))
		}
	}
	if len(regs) != 2 {
		t.Fatalf("iki failregex beklenir: %q", filter)
	}
	hit := func(line string) string {
		for _, r := range regs {
			if m := r.FindStringSubmatch(line); m != nil {
				return m[1]
			}
		}
		return ""
	}
	for line, ip := range map[string]string{
		"Dec 10 12:00:00 mail dovecot: imap-login: Info: Disconnected (auth failed, 1 attempts in 2 secs): user=<info@a.com>, method=PLAIN, rip=203.0.113.9, lip=10.0.0.1, TLS, session=<x>": "203.0.113.9",
		"dovecot: imap-login: Aborted login (auth failed, 1 attempts in 4 secs): user=<a@b.c>, method=PLAIN, rip=198.51.100.7, lip=10.0.0.1":                                                 "198.51.100.7",
		"postfix/submission/smtpd[12]: warning: unknown[192.0.2.5]: SASL LOGIN authentication failed: UGFzc3dvcmQ6":                                                                          "192.0.2.5",
		"postfix/submission/smtpd[12]: warning: host.example[2001:db8::1]: SASL PLAIN authentication failed: ":                                                                               "2001:db8::1",
		"dovecot: imap-login: Login: user=<a@b.c>, method=PLAIN, rip=203.0.113.9":                                                                                                            "",
	} {
		if got := hit(line); got != ip {
			t.Errorf("%q: %q, beklenen %q", line, got, ip)
		}
	}
	// without fail2ban the setup still succeeds but says the protection is off
	l2, h2 := newMail()
	h2.noF2b = true
	res2, err := l2.Mail(sites.MailOp{Op: "setup", Hostname: "mail.ornek.com"})
	if err != nil || !strings.Contains(strings.Join(res2.Steps, "|"), "fail2ban kurulu değil") || h2.files[f2bMailJail] != "" {
		t.Fatalf("%v %v", err, res2.Steps)
	}
}
