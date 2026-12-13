package agent

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// wrapperEnv: the generated wrapper script, really executed with /bin/sh, in front of a fake "real sendmail" that
// records its arguments and standard input and exits with FAKE_RC.
type wrapperEnv struct {
	t                 *testing.T
	dir, script, real string
	state, limitFile  string
	user              string
	env               []string // extra environment, appended last (wins over TMPDIR=...)
}

func newWrapperEnv(t *testing.T, limit, window int) *wrapperEnv {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("root sınırsızdır; test root dışında koşar")
	}
	for _, tool := range []string{"sh", "awk", "mktemp", "date", "id", "wc", "tr", "head"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " yok")
		}
	}
	u, err := user.Current()
	if err != nil || !regexp.MustCompile(`^[A-Za-z0-9_.-]+$`).MatchString(u.Username) {
		t.Skip("kullanıcı adı betiğin kabul ettiği karakterlerde değil")
	}
	dir := t.TempDir()
	e := &wrapperEnv{t: t, dir: dir, user: u.Username,
		state: filepath.Join(dir, "state"), limitFile: filepath.Join(dir, "limit"),
		real: filepath.Join(dir, "real-sendmail"), script: filepath.Join(dir, "wrapper")}
	if err := os.Mkdir(e.state, 0o1733); err != nil {
		t.Fatal(err)
	}
	fake := "#!/bin/sh\necho \"$@\" >>" + dir + "/args\ncat >>" + dir + "/stdin\necho --- >>" + dir + "/stdin\nexit ${FAKE_RC:-0}\n"
	if err := os.WriteFile(e.real, []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.script, []byte(sendmailWrapperScript(e.state, e.real, e.limitFile, limit, window)), 0o755); err != nil {
		t.Fatal(err)
	}
	return e
}

// send runs the wrapper like PHP's mail() does ("-t -i" and the message on stdin).
func (e *wrapperEnv) send(msg string, rc string, args ...string) (int, string) {
	e.t.Helper()
	if len(args) == 0 {
		args = []string{"-t", "-i"}
	}
	cmd := exec.Command("/bin/sh", append([]string{e.script}, args...)...)
	cmd.Stdin = strings.NewReader(msg)
	cmd.Env = append(os.Environ(), "FAKE_RC="+rc, "TMPDIR="+e.dir)
	cmd.Env = append(cmd.Env, e.env...)
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			e.t.Fatal(err)
		}
		code = ee.ExitCode()
	}
	return code, string(out)
}

func (e *wrapperEnv) delivered() int {
	b, _ := os.ReadFile(filepath.Join(e.dir, "args"))
	return strings.Count(string(b), "\n")
}

func msgTo(rcpts string) string {
	return "From: site@ornek.com\r\nTo: " + rcpts + "\r\nSubject: x\r\n\r\ngovde b@c.d e@f.g\r\n"
}

func TestSendmailWrapperLimitsRecipientsPerUser(t *testing.T) {
	e := newWrapperEnv(t, 5, 3600)
	// 2 + 2 recipients fit, the next 2 would make 6 > 5: refused with EX_TEMPFAIL and never handed to sendmail
	for i := 0; i < 2; i++ {
		if code, out := e.send(msgTo("a@x.com, b@x.com"), "0"); code != 0 {
			t.Fatalf("ileti %d: kod %d %s", i, code, out)
		}
	}
	code, out := e.send(msgTo("a@x.com, b@x.com"), "0")
	if code != 75 || !strings.Contains(out, "sınırı aşıldı") {
		t.Fatalf("sınır aşıldı: kod %d %q", code, out)
	}
	if e.delivered() != 2 {
		t.Fatalf("reddedilen ileti sendmail'e verilmemeli: %d gönderim", e.delivered())
	}
	// the body mentions addresses too, they must not be counted: one more single recipient still fits (4 + 1 = 5)
	if code, out := e.send(msgTo("tek@x.com"), "0"); code != 0 {
		t.Fatalf("gövdedeki adresler sayılmamalı: kod %d %s", code, out)
	}
	if e.delivered() != 3 {
		t.Fatalf("beklenen 3 gönderim: %d", e.delivered())
	}
	// the message reaches sendmail unchanged, with the original arguments
	in, _ := os.ReadFile(filepath.Join(e.dir, "stdin"))
	if !strings.Contains(string(in), "Subject: x") || !strings.Contains(string(in), "govde b@c.d") {
		t.Fatalf("ileti sendmail'e aynen iletilmeli: %q", in)
	}
	if a, _ := os.ReadFile(filepath.Join(e.dir, "args")); !strings.HasPrefix(string(a), "-t -i\n") {
		t.Fatalf("argümanlar aynen geçmeli: %q", a)
	}
}

func TestSendmailWrapperCountsFoldedHeadersAndArgs(t *testing.T) {
	e := newWrapperEnv(t, 4, 3600)
	// To + Cc (folded onto a continuation line) + Bcc = 4 recipients: fits exactly; one more does not
	folded := "To: a@x.com\r\nCc: b@x.com,\r\n c@x.com\r\nBcc: d@x.com\r\nSubject: s\r\n\r\nx\r\n"
	if code, out := e.send(folded, "0"); code != 0 {
		t.Fatalf("4 alıcı sığmalı: kod %d %s", code, out)
	}
	if code, _ := e.send(msgTo("z@x.com"), "0"); code != 75 {
		t.Fatalf("katlanmış başlık alıcıları da sayılmalı (kod %d)", code)
	}
	// recipients on the command line (no -t); the -f value is not a recipient
	e2 := newWrapperEnv(t, 2, 3600)
	if code, _ := e2.send("Subject: s\r\n\r\nx\r\n", "0", "-i", "-f", "gonderen@x.com", "a@x.com", "b@x.com"); code != 0 {
		t.Fatalf("komut satırı alıcıları: kod %d", code)
	}
	if code, _ := e2.send("Subject: s\r\n\r\nx\r\n", "0", "-i", "c@x.com"); code != 75 {
		t.Fatalf("komut satırı alıcıları sayılmalı (kod %d)", code)
	}
}

// The site controls the wrapper's environment (putenv is not in the pool's disable_functions): a TMPDIR that cannot be
// used must not turn the limit off.
func TestSendmailWrapperIgnoresSiteTMPDIR(t *testing.T) {
	e := newWrapperEnv(t, 2, 3600)
	e.env = []string{"TMPDIR=/olmayan/dizin"}
	if code, out := e.send(msgTo("a@x.com, b@x.com"), "0"); code != 0 {
		t.Fatalf("sınır içindeki ileti geçmeli (TMPDIR yok sayılır): kod %d %s", code, out)
	}
	code, out := e.send(msgTo("c@x.com, d@x.com, e@x.com"), "0")
	if code != 75 || !strings.Contains(out, "sınırı aşıldı") {
		t.Fatalf("TMPDIR=/olmayan ile sınır atlatılmamalı: kod %d %q", code, out)
	}
	if e.delivered() != 1 {
		t.Fatalf("aşan ileti sendmail'e verilmemeli: %d gönderim", e.delivered())
	}
}

// Failures an attacker can cause (no temp file, counter that cannot be written) refuse the message; they never open the limit.
func TestSendmailWrapperFailsClosedOnTriggerableErrors(t *testing.T) {
	e := newWrapperEnv(t, 5, 3600)
	script := sendmailWrapperScript(e.state, e.real, e.limitFile, 5, 3600)
	if !strings.Contains(script, sendmailTmpDir+"/bektos-sendmail.") {
		t.Fatalf("geçici dosya sabit %s altında olmalı", sendmailTmpDir)
	}
	// temp directory unusable
	broken := strings.ReplaceAll(script, sendmailTmpDir+"/bektos-sendmail.", "/olmayan/dizin/bektos-sendmail.")
	if err := os.WriteFile(e.script, []byte(broken), 0o755); err != nil {
		t.Fatal(err)
	}
	code, out := e.send(msgTo("a@x.com"), "0")
	if code != 75 || e.delivered() != 0 {
		t.Fatalf("geçici dosya açılamazsa ileti reddedilmeli: kod %d %q, %d gönderim", code, out, e.delivered())
	}
	// counter slot is a directory: it cannot be written, so nothing goes out
	if err := os.WriteFile(e.script, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(e.state, e.user), 0o700); err != nil {
		t.Fatal(err)
	}
	code, out = e.send(msgTo("a@x.com"), "0")
	if code != 75 || e.delivered() != 0 {
		t.Fatalf("sayaç yazılamazsa ileti reddedilmeli: kod %d %q, %d gönderim", code, out, e.delivered())
	}
}

// Postfix's "sendmail -t" takes Resent-To/Cc/Bcc INSTEAD of To/Cc/Bcc when any exists, accepts blanks before the colon,
// and only an empty line ends the header (a whitespace-only line continues the previous header).
func TestSendmailWrapperCountsWhatPostfixDelivers(t *testing.T) {
	many := func(n int) string {
		var a []string
		for i := 0; i < n; i++ {
			a = append(a, "u"+strconv.Itoa(i)+"@x.com")
		}
		return strings.Join(a, ", ")
	}
	cases := map[string]string{
		"Resent-To":                                   "To: a@x.com\r\nResent-To: " + many(10) + "\r\nSubject: s\r\n\r\nx\r\n",
		"Resent-Bcc":                                  "To: a@x.com\nresent-bcc: " + many(10) + "\nSubject: s\n\nx\n",
		"Bcc ile iki nokta arası boşluk":              "To: a@x.com\nBcc : " + many(10) + "\nSubject: s\n\nx\n",
		"To ile iki nokta arası sekme":                "To\t: " + many(10) + "\nSubject: s\n\nx\n",
		"Cc büyük harf, boşluklu":                     "To: a@x.com\nCC  : " + many(10) + "\n\nx\n",
		"Apparently-To":                               "To: a@x.com\nApparently-To: " + many(10) + "\n\nx\n",
		"yalnız boşluk satırı başlığı bitirmez":       "To: a@x.com\n \nBcc: " + many(10) + "\nSubject: s\n\nx\n",
		"CRLF, yalnız boşluk satırı başlığı bitirmez": "To: a@x.com\r\nSubject: s\r\n \r\nBcc: " + many(10) + "\r\n\r\nx\r\n",
	}
	for name, msg := range cases {
		e := newWrapperEnv(t, 5, 3600)
		code, out := e.send(msg, "0")
		if code != 75 || e.delivered() != 0 {
			t.Errorf("%s: 10 alıcılı ileti sınırı (5) aşmalı ve reddedilmeli: kod %d %q, %d gönderim", name, code, out, e.delivered())
		}
	}
	// a body line that looks like a header after the real end of the header is not counted
	e := newWrapperEnv(t, 5, 3600)
	body := "To: a@x.com\nSubject: s\n\nBcc: " + many(10) + "\n"
	if code, out := e.send(body, "0"); code != 0 {
		t.Fatalf("gövde alıcı sayılmamalı: kod %d %s", code, out)
	}
}

// -bs (SMTP on stdin) would bypass the header count and -bp lists the queue of every tenant.
func TestSendmailWrapperRejectsModeOptions(t *testing.T) {
	for _, opt := range []string{"-bs", "-bp", "-bd", "-bi"} {
		e := newWrapperEnv(t, 5, 3600)
		code, out := e.send(msgTo("a@x.com"), "0", "-t", "-i", opt)
		if code != 64 || e.delivered() != 0 {
			t.Errorf("%s reddedilmeli: kod %d %q, %d gönderim", opt, code, out, e.delivered())
		}
	}
	e := newWrapperEnv(t, 5, 3600)
	if code, out := e.send(msgTo("a@x.com"), "0", "-t", "-i", "-bm", "-f", "g@x.com"); code != 0 {
		t.Fatalf("-bm geçmeli: kod %d %s", code, out)
	}
}

func TestSendmailWrapperKeepsExitCodeAndExpiresWindow(t *testing.T) {
	e := newWrapperEnv(t, 3, 3600)
	if code, _ := e.send(msgTo("a@x.com"), "7"); code != 7 {
		t.Fatalf("sendmail'in çıkış kodu aynen dönmeli: %d", code)
	}
	// entries older than the window no longer count
	f := filepath.Join(e.state, e.user)
	old := strconv.FormatInt(time.Now().Add(-2*time.Hour).Unix(), 10)
	if err := os.WriteFile(f, []byte(old+" 100\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := e.send(msgTo("a@x.com, b@x.com"), "0"); code != 0 {
		t.Fatalf("pencere dışı kayıt sayılmamalı: kod %d %s", code, out)
	}
	// a fresh entry does
	now := strconv.FormatInt(time.Now().Unix(), 10)
	if err := os.WriteFile(f, []byte(now+" 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _ := e.send(msgTo("a@x.com"), "0"); code != 75 {
		t.Fatalf("pencere içindeki kayıt sayılmalı (kod %d)", code)
	}
}

func TestSendmailWrapperLimitFileAndTamperedCounter(t *testing.T) {
	e := newWrapperEnv(t, 1, 3600)
	if err := os.WriteFile(e.limitFile, []byte("10\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if code, out := e.send(msgTo("a@x.com, b@x.com"), "0"); code != 0 {
			t.Fatalf("yönetici sınırı 10: ileti %d reddedildi (%d) %s", i, code, out)
		}
	}
	if code, _ := e.send(msgTo("a@x.com"), "0"); code != 75 {
		t.Fatalf("10 alıcıdan sonra reddedilmeli (kod %d)", code)
	}
	if err := os.WriteFile(e.limitFile, []byte("0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _ := e.send(msgTo("a@x.com"), "0"); code != 0 {
		t.Fatalf("0 = sınırsız (kod %d)", code)
	}

	// another tenant pre-planted the counter as a symlink: the limit is skipped, the mail still goes out, and the
	// link's target is never written
	e2 := newWrapperEnv(t, 1, 3600)
	target := filepath.Join(e2.dir, "victim")
	if err := os.WriteFile(target, []byte("hedef\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(e2.state, e2.user)); err != nil {
		t.Fatal(err)
	}
	if code, out := e2.send(msgTo("a@x.com, b@x.com"), "0"); code != 0 {
		t.Fatalf("bağlı sayaçta ileti engellenmemeli: kod %d %s", code, out)
	}
	if b, _ := os.ReadFile(target); string(b) != "hedef\n" {
		t.Fatalf("bağın hedefi yazılmamalı: %q", b)
	}
}

func TestSendmailWrapperRunsAsRootUnlimitedByDesign(t *testing.T) {
	s := sendmailWrapperScript(sendmailState, sendmailRealBin, sendmailLimitCfg, sendmailPerHour, sendmailWindow)
	if !strings.Contains(s, `if [ "$(id -u)" = 0 ]; then exec "$REAL" "$@"; fi`) || !strings.Contains(s, "STATE='"+sendmailState+"'") {
		t.Fatalf("betik beklenen biçimde değil:\n%s", s)
	}
}

func TestMailSetupInstallsLocalLimitOnEveryPHPVersion(t *testing.T) {
	l, h := newMail()
	h.phpVers = "8.2\n8.3\n"
	if _, err := l.Mail(sites.MailOp{Op: "setup", Hostname: "mail.ornek.com"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.files[sendmailWrapper], "bektos-sendmail") || h.modes[sendmailWrapper] != 0o755 {
		t.Fatalf("sarmalayıcı 0755 yazılmalı: %v", h.modes[sendmailWrapper])
	}
	if !h.has("install -d -m 1733 -o root -g root " + sendmailState) {
		t.Fatalf("sayaç dizini 1733 olmalı: %v", h.cmds)
	}
	for _, v := range []string{"8.2", "8.3"} {
		for _, sapi := range []string{"cli", "fpm"} {
			p := "/etc/php/" + v + "/" + sapi + "/conf.d/" + phpSendmailIni
			if got := h.files[p]; !strings.Contains(got, `sendmail_path = "`+sendmailWrapper+` -t -i"`) {
				t.Errorf("%s: %q", p, got)
			}
		}
		if !h.has("systemctl reload php" + v + "-fpm") {
			t.Errorf("php%s-fpm yeniden yüklenmeli", v)
		}
	}
	// a later change must not rewrite the unchanged files nor reload PHP-FPM again: the real Run trims what cat prints,
	// a plain == would think every file outdated
	before := len(h.cmds)
	wrote := h.writes[sendmailWrapper]
	phpWrote := h.writes["/etc/php/8.3/fpm/conf.d/"+phpSendmailIni]
	if _, err := l.Mail(sites.MailOp{Op: "domain_add", Domain: "ornek.com"}); err != nil {
		t.Fatal(err)
	}
	if h.writes[sendmailWrapper] != wrote || h.writes["/etc/php/8.3/fpm/conf.d/"+phpSendmailIni] != phpWrote {
		t.Fatalf("değişmeyen dosyalar yeniden yazıldı: %d/%d", h.writes[sendmailWrapper], h.writes["/etc/php/8.3/fpm/conf.d/"+phpSendmailIni])
	}
	for _, c := range h.cmds[before:] {
		if strings.Contains(c, "-fpm") && strings.Contains(c, "reload") {
			t.Fatalf("PHP-FPM gereksiz yeniden yüklendi: %s", c)
		}
		if strings.Contains(c, "systemctl restart dovecot") {
			t.Fatalf("dovecot, yapılandırma değişmeden yeniden başlatıldı: %s", c)
		}
	}
}

func TestMailLocalLimitHookForLaterPHPVersions(t *testing.T) {
	l, h := newMail()
	// mail not set up: nothing is written for a new PHP version
	h.noWrapper = true
	if w := l.mailLocalHook(context.Background(), "8.4"); w != "" || h.files["/etc/php/8.4/fpm/conf.d/"+phpSendmailIni] != "" {
		t.Fatalf("e-posta kurulu değilken dokunulmamalı: %q", w)
	}
	h.noWrapper = false
	if w := l.mailLocalHook(context.Background(), "8.4"); w != "" || !strings.Contains(h.files["/etc/php/8.4/fpm/conf.d/"+phpSendmailIni], sendmailWrapper) {
		t.Fatalf("e-posta kuruluyken yeni sürüme uygulanmalı: %q", w)
	}
	if w := l.mailLocalHook(context.Background(), "../etc"); w != "" {
		t.Fatalf("geçersiz sürüm yok sayılmalı: %q", w)
	}
}

func TestMailLocalLimitFailureIsAWarningNotASetupFailure(t *testing.T) {
	l, h := newMail()
	h.failOn = "install -d -m 1733"
	res, err := l.Mail(sites.MailOp{Op: "setup", Hostname: "mail.ornek.com"})
	if err != nil {
		t.Fatalf("yerel sınır kurulamazsa kurulum yine de bitmeli: %v", err)
	}
	if !strings.Contains(strings.Join(res.Steps, "|"), "yerel gönderim sayaç dizini açılamadı") {
		t.Fatalf("uyarı verilmeli: %v", res.Steps)
	}
}
