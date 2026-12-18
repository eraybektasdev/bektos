package agent

import (
	"regexp"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// fail2banRegexes turns a filter's failregex lines into Go regexps (fail2ban's <HOST> becomes an address group).
func fail2banRegexes(t *testing.T, filter string) []*regexp.Regexp {
	t.Helper()
	var regs []*regexp.Regexp
	inFail := false
	for _, ln := range strings.Split(filter, "\n") {
		ln = strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(ln, "failregex ="):
			inFail = true
			ln = strings.TrimSpace(strings.TrimPrefix(ln, "failregex ="))
		case strings.HasPrefix(ln, "ignoreregex"):
			inFail = false
		}
		if inFail && ln != "" {
			regs = append(regs, regexp.MustCompile(strings.ReplaceAll(ln, "<HOST>", `(?P<host>[0-9a-f:.]*[0-9a-f])`)))
		}
	}
	return regs
}

func TestWebmailLogsRealClientAndFail2banWatchesIt(t *testing.T) {
	l, h := newMail()
	h.phpVers = "8.3"
	if _, err := l.Mail(sites.MailOp{Op: "setup", Hostname: "mail.ornek.com"}); err != nil {
		t.Fatal(err)
	}
	res, err := l.Mail(sites.MailOp{Op: "webmail_enable"})
	if err != nil {
		t.Fatal(err)
	}
	conf := h.files[wmConf()]
	for _, w := range []string{"$config['log_driver'] = 'syslog';", "$config['syslog_id'] = 'roundcube';", "$config['log_logins'] = true;",
		"$config['sendmail_delay'] = 3;", "$config['max_recipients'] = 50;"} {
		if !strings.Contains(conf, w) {
			t.Errorf("Roundcube ayarı eksik: %s", w)
		}
	}
	// no proxy is trusted: a forged X-Forwarded-For must not become the logged address
	if strings.Contains(conf, "proxy_whitelist") {
		t.Fatal("proxy_whitelist ayarlanmamalı")
	}
	jail, filter := h.files[f2bWmJail], h.files[f2bWmFilter]
	for _, w := range []string{"[bektos-webmail-auth]", "filter = bektos-webmail-auth", "journalmatch = SYSLOG_IDENTIFIER=roundcube", "port = http,https", "maxretry = 8"} {
		if !strings.Contains(jail, w) {
			t.Errorf("jail %q içermeli: %s", w, jail)
		}
	}
	if !h.has("fail2ban-client reload") || !strings.Contains(strings.Join(res.Steps, "|"), "webmail giriş koruması açıldı") {
		t.Fatalf("jail yüklenmeli: %v", res.Steps)
	}
	regs := fail2banRegexes(t, filter)
	if len(regs) != 1 {
		t.Fatalf("tek failregex beklenir: %q", filter)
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
		"roundcube: Failed login for ali@ornek.com from 203.0.113.9 in session abc123 (error: 0)":                                                            "203.0.113.9",
		"roundcube[812]: Failed login for ali@ornek.com from 203.0.113.9 in session abc123 (error: 0)":                                                       "203.0.113.9",
		" mail roundcube: Failed login for ali@ornek.com from 203.0.113.9 in session abc123 (error: 0)":                                                      "203.0.113.9",
		"roundcube: Failed login for ali@ornek.com from 198.51.100.4 (X-Forwarded-For: 10.0.0.1) in session abc123 (error: 0)":                               "198.51.100.4",
		"roundcube: Failed login for ali@ornek.com from 198.51.100.4 (X-Real-IP: 10.0.0.2,X-Forwarded-For: 10.0.0.1, 10.0.0.3) in session abc123 (error: 0)": "198.51.100.4",
		"roundcube: Failed login for ali@ornek.com from 2001:db8::5 in session abc123 (error: 0)":                                                            "2001:db8::5",
		// a user name with spaces is fine, the address is still the real one
		"roundcube: Failed login for ali bey from 203.0.113.9 in session abc123 (error: 0)": "203.0.113.9",
		// the IMAP error line is not matched any more (not written with log_logins on; its tail was injectable)
		"roundcube: IMAP Error: Login failed for ali@ornek.com from 192.0.2.7. AUTHENTICATIONFAILED in /usr/share/php/rcube_imap.php on line 202": "",
		"roundcube: Successful login for ali@ornek.com (ID: 3) from 203.0.113.9 in session abc123":                                                "",
		"roundcube: Failed login for ali@ornek.com from 203.0.113.9 in session abc123":                                                            "",
		"dovecot: Failed login for ali@ornek.com from 203.0.113.9 in session abc123 (error: 0)":                                                   "",
		"a b c roundcube: Failed login for ali@ornek.com from 203.0.113.9 in session abc123 (error: 0)":                                           "",
		// injection through the (unauthenticated, unescaped) user name: the real address is the last "from"
		"roundcube: Failed login for x from 8.8.8.8 in session q from 5.5.5.5 in session abc (error: 0)":                                          "5.5.5.5",
		"roundcube: Failed login for x from 8.8.8.8 in session q (error: 0) from 5.5.5.5 in session abc (error: 0)":                               "5.5.5.5",
		"roundcube: Failed login for x roundcube: Failed login for y from 8.8.8.8 in session q (error: 0) from 5.5.5.5 in session abc (error: 0)": "5.5.5.5",
		"roundcube: Failed login for x from 8.8.8.8 in session q (error: 0)":                                                                      "8.8.8.8", // a genuine line of 8.8.8.8
		// injection through X-Forwarded-For (also attacker controlled): never matches, never names another address
		"roundcube: Failed login for u from 5.5.5.5 (X-Forwarded-For: x from 8.8.8.8 (X-Forwarded-For: y) in session abc (error: 0)": "",
		"roundcube: Failed login for u from 5.5.5.5 (X-Forwarded-For: z) from 8.8.8.8 (q) in session abc (error: 0)":                 "",
	} {
		if got := hit(line); got != ip {
			t.Errorf("%q: %q, beklenen %q", line, got, ip)
		}
	}
	// the client cannot put its own X-Forwarded-For / X-Real-IP into the log line
	if vh := wmVhost("mail.ornek.com"); !strings.Contains(vh, "request_header -X-Forwarded-For") || !strings.Contains(vh, "request_header -X-Real-IP") {
		t.Fatalf("vhost gelen X-Forwarded-For/X-Real-IP başlıklarını silmeli:\n%s", vh)
	}
	// the reload must not ban 127.0.0.1 (Roundcube's own address toward Dovecot): the jail never reads Dovecot lines
	if strings.Contains(jail, "dovecot") {
		t.Fatal("webmail jail'i Dovecot satırlarını okumamalı (hepsi 127.0.0.1 görünür)")
	}

	// off removes the jail again
	if _, err := l.Mail(sites.MailOp{Op: "webmail_disable"}); err != nil {
		t.Fatal(err)
	}
	removed := strings.Join(h.removed, " ")
	if !strings.Contains(removed, f2bWmJail) || !strings.Contains(removed, f2bWmFilter) {
		t.Fatalf("kapatınca jail silinmeli: %v", h.removed)
	}
}

func TestWebmailWithoutFail2banWarns(t *testing.T) {
	l, h := newMail()
	h.phpVers = "8.3"
	h.noF2b = true
	if _, err := l.Mail(sites.MailOp{Op: "setup", Hostname: "mail.ornek.com"}); err != nil {
		t.Fatal(err)
	}
	res, err := l.Mail(sites.MailOp{Op: "webmail_enable"})
	if err != nil || !strings.Contains(strings.Join(res.Steps, "|"), "webmail parola denemelerine karşı koruma açılamadı") || h.files[f2bWmJail] != "" {
		t.Fatalf("%v %v", err, res.Steps)
	}
}
