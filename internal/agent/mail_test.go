package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"golang.org/x/crypto/bcrypt"
)

type mailHost struct {
	*fakeHost
	noCert  bool
	dovecot string
}

func (m *mailHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	switch name {
	case "cat":
		m.fakeHost.cmds = append(m.fakeHost.cmds, c)
		if v, ok := m.files[args[len(args)-1]]; ok {
			return v, nil
		}
		return "", errNo
	case "test":
		m.fakeHost.cmds = append(m.fakeHost.cmds, c)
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
