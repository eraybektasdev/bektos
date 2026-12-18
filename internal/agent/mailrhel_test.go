package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// rhelMail: kurulu paket yokmuş gibi davranan sahte sunucu; "dnf install" çalışınca paketler "kurulur".
type rhelMail struct {
	*mailHost
	installed bool
	dbMade    bool
}

func (r *rhelMail) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	cmd := name + " " + strings.Join(args, " ")
	if name == "dnf" && len(args) > 2 && args[2] == "install" {
		r.installed = true
	}
	if !r.installed && name == "test" && len(args) == 2 {
		if args[0] == "-x" && (strings.HasSuffix(args[1], "/postfix") || strings.HasSuffix(args[1], "/dovecot") || strings.HasSuffix(args[1], "/opendkim")) {
			r.mailHost.fakeHost.cmds = append(r.mailHost.fakeHost.cmds, cmd)
			return "", errNo
		}
		if args[0] == "-d" && args[1] == rcShare() {
			return "", errNo
		}
	}
	if name == "test" && len(args) == 2 && args[0] == "-s" && strings.HasSuffix(args[1], "sqlite.db") && !r.dbMade {
		return "", errNo
	}
	if name == "sh" && len(args) == 2 && strings.Contains(args[1], "sqlite3 ") {
		r.dbMade = true
		r.mailHost.fakeHost.cmds = append(r.mailHost.fakeHost.cmds, args[1])
		return "", nil
	}
	return r.mailHost.Run(ctx, stdin, name, args...)
}

func withRHEL(t *testing.T) {
	t.Helper()
	old := rhelFamily
	rhelFamily = true
	t.Cleanup(func() { rhelFamily = old })
}

func TestMailSetupRHELUsesDnfLmdbAndMaillog(t *testing.T) {
	withRHEL(t)
	oldSE := selinuxActive
	selinuxActive = func() bool { return true }
	t.Cleanup(func() { selinuxActive = oldSE })
	l, h := newMail()
	r := &rhelMail{mailHost: h}
	l.H = r
	if _, err := l.Mail(sites.MailOp{Op: "setup", Hostname: "mail.ornek.com"}); err != nil {
		t.Fatal(err)
	}
	if !h.has("dnf -y -q install postfix dovecot opendkim opendkim-tools openssl") {
		t.Fatalf("paketler dnf ile kurulmalı: %v", h.cmds)
	}
	if h.has("apt-get") || h.has("debconf-set-selections") {
		t.Fatalf("RHEL'de apt/debconf çalışmamalı")
	}
	if _, err := l.Mail(sites.MailOp{Op: "domain_add", Domain: "ornek.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Mail(sites.MailOp{Op: "box_add", Domain: "ornek.com", Local: "ali", Password: "uzun-bir-parola-123"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{pfVDomains, pfVMailbox, pfVAlias, pfSenderMap} {
		if !h.has("postmap lmdb:" + p) {
			t.Errorf("RHEL'de harita lmdb olarak derlenmeli: %s", p)
		}
	}
	if h.has("postmap hash:") {
		t.Error("RHEL Postfix'inde hash: türü yok")
	}
	if !h.has("virtual_mailbox_maps=lmdb:" + pfVMailbox) {
		t.Errorf("postconf lmdb kullanmalı: %v", h.cmds)
	}
	if !h.has("inet_interfaces=all") {
		t.Error("RHEL varsayılanı yalnız localhost'u dinler; 25/587 dışarı açılmalı")
	}
	if !h.has("setsebool -P httpd_can_sendmail on") {
		t.Errorf("PHP mail() için httpd_can_sendmail açılmalı: %v", h.cmds)
	}
	if j := mailJail(true); !strings.Contains(j, "logpath = /var/log/maillog") {
		t.Errorf("RHEL posta günlüğü /var/log/maillog: %s", j)
	}
	if !h.has("install -d -m 0750 -o opendkim -g opendkim " + dkimDir + "/keys") {
		t.Errorf("RHEL'de keys/ dizini opendkim'e verilmeli (paket root:root yapar): %v", h.cmds)
	}
}

func TestMailSetupDebianKeepsHashMapsAndMailLog(t *testing.T) {
	old := rhelFamily
	rhelFamily = false
	defer func() { rhelFamily = old }()
	l, h := newMail()
	if _, err := l.Mail(sites.MailOp{Op: "setup", Hostname: "mail.ornek.com"}); err != nil {
		t.Fatal(err)
	}
	if pfMapType() != "hash" || mailLogFile() != "/var/log/mail.log" || h.has("dnf ") || h.has("inet_interfaces=all") {
		t.Fatalf("Debian yolu değişmemeli: %v", h.cmds)
	}
}

func TestWebmailRHELInstallsFromEPELAndCreatesSqlite(t *testing.T) {
	withRHEL(t)
	l, h := newMail()
	h.phpVers = "8.3"
	r := &rhelMail{mailHost: h, installed: true}
	l.H = r
	if _, err := l.Mail(sites.MailOp{Op: "setup", Hostname: "mail.ornek.com"}); err != nil {
		t.Fatal(err)
	}
	r.installed = false // Roundcube henüz kurulu değil
	if _, err := l.Mail(sites.MailOp{Op: "webmail_enable"}); err != nil {
		t.Fatal(err)
	}
	if !h.has("dnf -y -q install roundcubemail php-pdo") || h.has("debconf-set-selections") {
		t.Fatalf("Roundcube EPEL'den kurulmalı: %v", h.cmds)
	}
	main := h.files["/etc/roundcubemail/config.inc.php"]
	if !strings.Contains(main, "sqlite:////var/lib/roundcubemail/sqlite.db") || !strings.Contains(main, "des_key") {
		t.Fatalf("RHEL'de ana yapılandırmayı bektOS üretmeli (paket üretmez): %q", main)
	}
	if !strings.Contains(h.files["/etc/roundcubemail/bektos.inc.php"], "imap_host") || !strings.Contains(main, "bektos.inc.php") {
		t.Errorf("bektOS ayar dosyası ana yapılandırmaya eklenmeli: %q", main)
	}
	if !h.has("runuser -u apache -- sqlite3 /var/lib/roundcubemail/sqlite.db < /usr/share/roundcubemail/SQL/sqlite.initial.sql") {
		t.Errorf("şema sqlite3 ile yüklenmeli: %v", h.cmds)
	}
	if !h.has("chown root:apache /etc/roundcubemail/bektos.inc.php") {
		t.Errorf("ayar dosyası apache grubuna okunur olmalı")
	}
	var pool string
	for p, v := range h.files {
		if strings.HasSuffix(p, "/"+wmPool+".conf") {
			pool = v
		}
	}
	if !strings.Contains(pool, "user = apache") || strings.Contains(pool, "www-data") {
		t.Errorf("RHEL havuzu apache kullanıcısıyla çalışmalı: %q", pool)
	}
	if !strings.Contains(h.files[caddyDir+"/mail.ornek.com.caddy"], "root * /usr/share/roundcubemail") {
		t.Errorf("Caddy kökü RHEL yolunu göstermeli")
	}
}

func TestSieveRHELInstallsPigeonhole(t *testing.T) {
	withRHEL(t)
	l, h := newMail()
	r := &rhelMail{mailHost: h, installed: true}
	l.H = r
	if _, err := l.Mail(sites.MailOp{Op: "setup", Hostname: "mail.ornek.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Mail(sites.MailOp{Op: "domain_add", Domain: "ornek.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Mail(sites.MailOp{Op: "box_add", Domain: "ornek.com", Local: "ali", Password: "uzun-bir-parola-123"}); err != nil {
		t.Fatal(err)
	}
	if h.has("dpkg -s dovecot-sieve") {
		t.Fatal("RHEL'de dpkg çalışmamalı")
	}
	if e := l.sieveEnsure(context.Background(), &mState{}, func(string) {}); e != nil {
		t.Fatal(e)
	}
	if !h.has("rpm -q dovecot-pigeonhole") {
		t.Errorf("rpm ile sorgulanmalı: %v", h.cmds)
	}
}
