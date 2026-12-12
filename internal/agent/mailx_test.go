package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/bektos/bektos/internal/sites"
)

// mailxHost adds what the mail extensions call: du, dpkg and sievec.
type mailxHost struct {
	*mailHost
	du        string
	duHook    func(ctx context.Context) error // runs inside du (lock and time limit checks)
	sieveGone bool                            // dovecot-sieve is not installed yet
	sievecBad bool
}

func (m *mailxHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	switch name {
	case "du":
		m.fakeHost.cmds = append(m.fakeHost.cmds, name+" "+strings.Join(args, " "))
		if m.duHook != nil {
			if err := m.duHook(ctx); err != nil {
				return "", err
			}
		}
		return m.du, nil
	case "dpkg":
		m.fakeHost.cmds = append(m.fakeHost.cmds, name+" "+strings.Join(args, " "))
		if m.sieveGone {
			return "", errNo
		}
		return "", nil
	case "sievec":
		m.fakeHost.cmds = append(m.fakeHost.cmds, name+" "+strings.Join(args, " "))
		if m.sievecBad {
			return "", errNo
		}
		return "", nil
	}
	return m.mailHost.Run(ctx, stdin, name, args...)
}

func newMailX(t *testing.T) (*Linux, *mailxHost) {
	t.Helper()
	certWait = 0
	base := &mailHost{fakeHost: newFake(), dovecot: "2.3.21 (47349e2482)"}
	h := &mailxHost{mailHost: base}
	l := &Linux{H: h}
	if _, err := l.Mail(sites.MailOp{Op: "setup", Hostname: "mail.ornek.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Mail(sites.MailOp{Op: "domain_add", Domain: "ornek.com"}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"ali", "veli"} {
		if _, err := l.Mail(sites.MailOp{Op: "box_add", Domain: "ornek.com", Local: n, Password: "uzun-bir-parola-123"}); err != nil {
			t.Fatal(err)
		}
	}
	return l, h
}

func findBox(res sites.MailResult, addr string) *sites.MailBox {
	for _, d := range res.Domains {
		for i := range d.Boxes {
			if d.Boxes[i].Address == addr {
				return &d.Boxes[i]
			}
		}
	}
	return nil
}

func TestMailQuota(t *testing.T) {
	l, h := newMailX(t)
	conf := h.files["/etc/dovecot/dovecot.conf"]
	for _, want := range []string{"quota = maildir:User quota", "driver = passwd-file", "imap_quota", "mail_plugins = $mail_plugins quota"} {
		if !strings.Contains(conf, want) {
			t.Fatalf("dovecot.conf'ta %q yok:\n%s", want, conf)
		}
	}
	if strings.Contains(conf, "sieve") {
		t.Fatal("sieve henüz kurulmadıysa dovecot.conf'ta olmamalı (eksik eklenti LMTP'yi bozar)")
	}
	if _, err := l.Mail(sites.MailOp{Op: "box_add", Domain: "ornek.com", Local: "kotali", Password: "uzun-bir-parola-123", QuotaMB: -5}); err == nil {
		t.Fatal("negatif kota reddedilmeli")
	}
	if _, err := l.Mail(sites.MailOp{Op: "box_add", Domain: "ornek.com", Local: "kotali", Password: "uzun-bir-parola-123", QuotaMB: 500}); err != nil {
		t.Fatal(err)
	}
	users := h.files["/etc/dovecot/bektos-users"]
	if !strings.Contains(users, "::::::userdb_quota_rule=*:storage=500M\n") || strings.Count(users, "userdb_quota_rule") != 1 {
		t.Fatalf("yalnız kotalı kutu kota kuralı taşımalı:\n%s", users)
	}
	res, err := l.Mail(sites.MailOp{Op: "box_quota", Domain: "ornek.com", Local: "ali", QuotaMB: 2048})
	if err != nil || findBox(res, "ali@ornek.com").QuotaMB != 2048 || !strings.Contains(h.files["/etc/dovecot/bektos-users"], "storage=2048M") {
		t.Fatalf("%v", err)
	}
	if _, err = l.Mail(sites.MailOp{Op: "box_quota", Domain: "ornek.com", Local: "ali", QuotaMB: sites.MaxMailQuotaMB + 1}); err == nil {
		t.Fatal("üst sınır aşıldı")
	}
	if _, err = l.Mail(sites.MailOp{Op: "box_quota", Domain: "ornek.com", Local: "yok", QuotaMB: 10}); err == nil {
		t.Fatal("olmayan kutu")
	}
	if res, err = l.Mail(sites.MailOp{Op: "box_quota", Domain: "ornek.com", Local: "ali", QuotaMB: 0}); err != nil || findBox(res, "ali@ornek.com").QuotaMB != 0 || strings.Contains(h.files["/etc/dovecot/bektos-users"], "storage=2048M") {
		t.Fatalf("kota kaldırılamadı: %v", err)
	}
	if !res.Quota {
		t.Fatal("dovecot.conf kotayı içeriyorsa durum Quota=true olmalı")
	}
}

func TestMailUpgradesOldDovecotConf(t *testing.T) {
	l, h := newMailX(t)
	h.files["/etc/dovecot/dovecot.conf"] = "# eski sürüm\nprotocols = imap lmtp\nuserdb {\n driver = static\n}\n"
	res, err := l.Mail(sites.MailOp{Op: "status"})
	if err != nil || res.Quota {
		t.Fatalf("eski ayarda kota uygulanmıyor görünmeli: %v %+v", err, res.Quota)
	}
	h.cmds = nil
	if _, err := l.Mail(sites.MailOp{Op: "box_quota", Domain: "ornek.com", Local: "ali", QuotaMB: 100}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.files["/etc/dovecot/dovecot.conf"], "quota = maildir:User quota") || !h.has("systemctl restart dovecot") {
		t.Fatalf("eski ayar yükseltilip dovecot yeniden başlatılmalı: %v", h.cmds)
	}
}

func TestMailUsage(t *testing.T) {
	l, h := newMailX(t)
	h.du = "4096\t/var/vmail/ornek.com/ali/cur\n1500\t/var/vmail/ornek.com/ali\n80\t/var/vmail/ornek.com/veli\n999\t/var/vmail/ornek.com/yabanci\n1700\t/var/vmail/ornek.com\n"
	before := h.files[mailState]
	h.cmds = nil
	res, err := l.Mail(sites.MailOp{Op: "usage"})
	if err != nil {
		t.Fatal(err)
	}
	if a := findBox(res, "ali@ornek.com"); a.UsedBytes == nil || *a.UsedBytes != 1500 {
		t.Fatalf("ali: %+v", a)
	}
	if v := findBox(res, "veli@ornek.com"); v.UsedBytes == nil || *v.UsedBytes != 80 {
		t.Fatalf("veli: %+v", v)
	}
	if !h.has("du -sb --max-depth=1 -- /var/vmail/ornek.com") {
		t.Fatalf("du: %v", h.cmds)
	}
	if h.files[mailState] != before || h.has("postmap") || h.has("systemctl") {
		t.Fatal("kullanım ölçümü durumu değiştirmemeli, servisleri yeniden yüklememeli")
	}
	if st, _ := l.Mail(sites.MailOp{Op: "status"}); findBox(st, "ali@ornek.com").UsedBytes != nil {
		t.Fatal("durum yanıtında ölçüm olmamalı (du pahalı)")
	}
}

func TestMailForwarders(t *testing.T) {
	l, h := newMailX(t)
	valias := func() string { return h.files["/etc/postfix/bektos_valias"] }
	res, err := l.Mail(sites.MailOp{Op: "fwd_set", Domain: "ornek.com", Local: "ali", Dests: []string{"Dis@Example.org", "veli@ornek.com"}, KeepCopy: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(valias(), "ali@ornek.com ali@ornek.com, dis@example.org, veli@ornek.com\n") {
		t.Fatalf("kopya tutan yönlendirme kutunun kendisini de içermeli:\n%s", valias())
	}
	if f := findBox(res, "ali@ornek.com").Forward; f == nil || !f.KeepCopy || len(f.Dests) != 2 {
		t.Fatalf("%+v", f)
	}
	if _, err = l.Mail(sites.MailOp{Op: "fwd_set", Domain: "ornek.com", Local: "ali", Dests: []string{"dis@example.org"}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(valias(), "ali@ornek.com dis@example.org\n") || strings.Contains(valias(), "ali@ornek.com ali@ornek.com") {
		t.Fatalf("kopyasız yönlendirme yalnız hedefleri içermeli:\n%s", valias())
	}
	bad := map[string][]string{
		"kendi adresi": {"ali@ornek.com"},
		"boş":          nil,
		"çok hedef":    {"a@x.com", "b@x.com", "c@x.com", "d@x.com", "e@x.com", "f@x.com"},
		"yinelenen":    {"a@x.com", "A@x.com"},
		"görünen ad":   {"Ali <a@x.com>"},
		"virgüllü":     {"a@x.com,b@x.com"},
		"satır sonu":   {"a@x.com\nBcc: z@x.com"},
		"boru":         {"|/bin/sh@x.com"},
		"adres değil":  {"x"},
	}
	for name, d := range bad {
		if _, err := l.Mail(sites.MailOp{Op: "fwd_set", Domain: "ornek.com", Local: "ali", Dests: d}); err == nil {
			t.Errorf("%s kabul edildi", name)
		}
	}
	// loops: veli → ali while ali → veli
	if _, err = l.Mail(sites.MailOp{Op: "fwd_set", Domain: "ornek.com", Local: "ali", Dests: []string{"veli@ornek.com"}}); err != nil {
		t.Fatal(err)
	}
	if _, err = l.Mail(sites.MailOp{Op: "fwd_set", Domain: "ornek.com", Local: "veli", Dests: []string{"ali@ornek.com"}}); err == nil || !strings.Contains(err.Error(), "döngü") {
		t.Fatalf("döngü yakalanmalı: %v", err)
	}
	// loop through an alias and a catch-all
	if _, err = l.Mail(sites.MailOp{Op: "alias_add", Domain: "ornek.com", Local: "info", Dest: "ali@ornek.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err = l.Mail(sites.MailOp{Op: "fwd_set", Domain: "ornek.com", Local: "veli", Dests: []string{"info@ornek.com"}}); err == nil {
		t.Fatal("takma ad üzerinden döngü yakalanmalı")
	}
	if _, err = l.Mail(sites.MailOp{Op: "alias_add", Domain: "ornek.com", Local: "*", Dest: "ali@ornek.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err = l.Mail(sites.MailOp{Op: "fwd_set", Domain: "ornek.com", Local: "veli", Dests: []string{"bilinmeyen@ornek.com"}}); err == nil {
		t.Fatal("catch-all üzerinden döngü yakalanmalı")
	}
	if !strings.Contains(valias(), "veli@ornek.com veli@ornek.com\n") || strings.Contains(valias(), "\nali@ornek.com ali@ornek.com\n") {
		t.Fatalf("catch-all kutuyu sabitlerken yönlendirmeli kutuyu atlamalı:\n%s", valias())
	}
	if _, err = l.Mail(sites.MailOp{Op: "fwd_del", Domain: "ornek.com", Local: "ali"}); err != nil {
		t.Fatal(err)
	}
	if _, err = l.Mail(sites.MailOp{Op: "fwd_del", Domain: "ornek.com", Local: "ali"}); err == nil {
		t.Fatal("olmayan yönlendirme silinememeli")
	}
	if !strings.Contains(valias(), "ali@ornek.com ali@ornek.com\n") {
		t.Fatalf("yönlendirme kalkınca catch-all sabitlemesi geri gelmeli:\n%s", valias())
	}
}

func TestMailAutoReply(t *testing.T) {
	l, h := newMailX(t)
	h.sieveGone = true
	until := time.Now().UTC().AddDate(0, 0, 10).Format("2006-01-02")
	for name, op := range map[string]sites.MailOp{
		"konu yok":      {Subject: "", Body: "x"},
		"ileti yok":     {Subject: "x", Body: " "},
		"denetim kar.":  {Subject: "a\x00b", Body: "x"},
		"konuda satır":  {Subject: "a\nb", Body: "x"},
		"geçmiş tarih":  {Subject: "x", Body: "x", Until: "2001-01-01"},
		"bozuk tarih":   {Subject: "x", Body: "x", Until: "yarın"},
		"gün aralığı":   {Subject: "x", Body: "x", Days: 99},
		"uzun ileti":    {Subject: "x", Body: strings.Repeat("a", sites.MaxMailBody+1)},
		"geçersiz utf8": {Subject: "x", Body: "a\xffb"},
	} {
		op.Op, op.Domain, op.Local = "auto_set", "ornek.com", "ali"
		if _, err := l.Mail(op); err == nil {
			t.Errorf("%s kabul edildi", name)
		}
	}
	if h.has("apt-get -o DPkg::Lock::Timeout=120 install -y dovecot-sieve") {
		t.Fatal("geçersiz istekler paket kurdurmamalı")
	}
	h.cmds = nil
	res, err := l.Mail(sites.MailOp{Op: "auto_set", Domain: "ornek.com", Local: "ali", Subject: "Tatilde \"ben\"", Body: "Merhaba\r\nDönüş: \\ yakında", Until: until, Days: 3})
	if err != nil {
		t.Fatal(err)
	}
	if !h.has("apt-get -o DPkg::Lock::Timeout=120 install -y dovecot-sieve") || !h.has("sievec "+mailStateDir+"/check.sieve") || !res.Sieve {
		t.Fatalf("sieve kurulmalı ve betik sievec ile denetlenmeli: %v", h.cmds)
	}
	script := h.files["/var/vmail/ornek.com/ali/.dovecot.sieve"]
	for _, want := range []string{`require ["vacation", "date", "relational"];`, `currentdate :zone "+0000" :value "le" "date" "` + until + `"`, `:days 3`, `:subject "Tatilde \"ben\""`, `:addresses ["ali@ornek.com"]`, "Merhaba\nDönüş: \\\\ yakında"} {
		if !strings.Contains(script, want) {
			t.Fatalf("betikte %q yok:\n%s", want, script)
		}
	}
	if h.modes["/var/vmail/ornek.com/ali/.dovecot.sieve"] != 0o600 || !h.has("chown vmail:vmail /var/vmail/ornek.com/ali/.dovecot.sieve") {
		t.Fatal("betik vmail'e ait ve 0600 olmalı")
	}
	if !strings.Contains(h.files["/etc/dovecot/dovecot.conf"], "mail_plugins = $mail_plugins quota sieve") || !strings.Contains(h.files["/etc/dovecot/dovecot.conf"], "active=~/.dovecot.sieve") {
		t.Fatalf("dovecot.conf'ta sieve eklentisi yok:\n%s", h.files["/etc/dovecot/dovecot.conf"])
	}
	if a := findBox(res, "ali@ornek.com").Auto; a == nil || a.Days != 3 || a.Until != until || a.Expired {
		t.Fatalf("%+v", a)
	}
	// aliases that point at the mailbox count as addressed to it; no date → no date extension
	if _, err = l.Mail(sites.MailOp{Op: "alias_add", Domain: "ornek.com", Local: "info", Dest: "ali@ornek.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err = l.Mail(sites.MailOp{Op: "auto_set", Domain: "ornek.com", Local: "ali", Subject: "Yanıt", Body: "Teşekkürler"}); err != nil {
		t.Fatal(err)
	}
	script = h.files["/var/vmail/ornek.com/ali/.dovecot.sieve"]
	if strings.Contains(script, "currentdate") || !strings.Contains(script, `"ali@ornek.com", "info@ornek.com"`) || !strings.Contains(script, ":days 1") {
		t.Fatalf("\n%s", script)
	}
	// a script sievec rejects never becomes state
	h.sievecBad = true
	before := h.files[mailState]
	if _, err = l.Mail(sites.MailOp{Op: "auto_set", Domain: "ornek.com", Local: "veli", Subject: "x", Body: "y"}); err == nil || h.files[mailState] != before {
		t.Fatalf("sievec reddettiyse durum değişmemeli: %v", err)
	}
	h.sievecBad = false
	// off again: script removed only after the new configuration is live
	h.removed = nil
	if res, err = l.Mail(sites.MailOp{Op: "auto_del", Domain: "ornek.com", Local: "ali"}); err != nil || findBox(res, "ali@ornek.com").Auto != nil {
		t.Fatal(err)
	}
	if len(h.removed) == 0 || h.removed[len(h.removed)-1] != "/var/vmail/ornek.com/ali/.dovecot.sieve" {
		t.Fatalf("betik silinmeli: %v", h.removed)
	}
	if _, err = l.Mail(sites.MailOp{Op: "auto_del", Domain: "ornek.com", Local: "ali"}); err == nil {
		t.Fatal("olmayan yanıt kapatılamaz")
	}
}

func TestMailAutoReplyWarnsWhenForwardKeepsNoCopy(t *testing.T) {
	l, _ := newMailX(t)
	if _, err := l.Mail(sites.MailOp{Op: "auto_set", Domain: "ornek.com", Local: "ali", Subject: "s", Body: "b"}); err != nil {
		t.Fatal(err)
	}
	res, err := l.Mail(sites.MailOp{Op: "fwd_set", Domain: "ornek.com", Local: "ali", Dests: []string{"x@example.org"}})
	if err != nil || !strings.Contains(strings.Join(res.Steps, "|"), "otomatik yanıt çalışmaz") {
		t.Fatalf("%v %v", err, res.Steps)
	}
}

func TestMailResetPassword(t *testing.T) {
	l, h := newMailX(t)
	old := h.files["/etc/dovecot/bektos-users"]
	h.cmds = nil
	res, err := l.Mail(sites.MailOp{Op: "box_reset", Domain: "ornek.com", Local: "ali"})
	if err != nil || len(res.Password) != 20 {
		t.Fatalf("%v %q", err, res.Password)
	}
	if st, _ := l.Mail(sites.MailOp{Op: "status"}); st.Password != "" {
		t.Fatal("parola yalnızca sıfırlama yanıtında olmalı")
	}
	users := h.files["/etc/dovecot/bektos-users"]
	var hash string
	for _, ln := range strings.Split(users, "\n") {
		if strings.HasPrefix(ln, "ali@ornek.com:{BLF-CRYPT}") {
			hash, _, _ = strings.Cut(strings.TrimPrefix(ln, "ali@ornek.com:{BLF-CRYPT}"), ":")
		}
	}
	if users == old || bcrypt.CompareHashAndPassword([]byte(hash), []byte(res.Password)) != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte("uzun-bir-parola-123")) == nil {
		t.Fatal("yeni parola bcrypt ile yazılmalı, eskisi geçersiz olmalı")
	}
	if !h.has("doveadm kick ali@ornek.com") {
		t.Fatalf("açık oturumlar kapatılmalı: %v", h.cmds)
	}
	all := strings.Join(h.cmds, "\n") + strings.Join(h.stdins, "\n") + h.files[mailState]
	if strings.Contains(all, res.Password) {
		t.Fatal("düz parola komuta ya da durum dosyasına sızmış")
	}
	a, _ := l.Mail(sites.MailOp{Op: "box_reset", Domain: "ornek.com", Local: "ali"})
	if a.Password == res.Password {
		t.Fatal("her sıfırlama farklı parola üretmeli")
	}
	if _, err = l.Mail(sites.MailOp{Op: "box_reset", Domain: "ornek.com", Local: "yok"}); err == nil {
		t.Fatal("olmayan kutu")
	}
}

func TestMailRollsBackWhenDaemonRejects(t *testing.T) {
	l, h := newMailX(t)
	conf, state, users := h.files["/etc/dovecot/dovecot.conf"], h.files[mailState], h.files["/etc/dovecot/bektos-users"]
	h.failOn = "doveconf"
	_, err := l.Mail(sites.MailOp{Op: "box_quota", Domain: "ornek.com", Local: "ali", QuotaMB: 77})
	if err == nil {
		t.Fatal("dovecot reddettiğinde hata dönmeli")
	}
	h.failOn = ""
	var st mState
	_ = json.Unmarshal([]byte(h.files[mailState]), &st)
	if st.dom("ornek.com").box("ali").QuotaMB != 0 || h.files[mailState] != state {
		t.Fatalf("durum eski haline dönmeli: %s", h.files[mailState])
	}
	if h.files["/etc/dovecot/bektos-users"] != users || strings.Contains(h.files["/etc/dovecot/bektos-users"], "77M") {
		t.Fatal("kullanıcı dosyası eski haline dönmeli")
	}
	if h.files["/etc/dovecot/dovecot.conf"] != conf {
		t.Fatal("dovecot.conf eski haline dönmeli")
	}
	// the same for a forwarder: the postfix map goes back too
	h.failOn = "postfix check"
	if _, err = l.Mail(sites.MailOp{Op: "fwd_set", Domain: "ornek.com", Local: "ali", Dests: []string{"x@example.org"}}); err == nil {
		t.Fatal("postfix reddettiğinde hata dönmeli")
	}
	h.failOn = ""
	if strings.Contains(h.files["/etc/postfix/bektos_valias"], "x@example.org") {
		t.Fatalf("postfix haritası eski haline dönmeli:\n%s", h.files["/etc/postfix/bektos_valias"])
	}
}

func TestMailUsageRunsOutsideAgentLockWithTimeLimit(t *testing.T) {
	l, h := newMailX(t)
	h.du = "1500\t/var/vmail/ornek.com/ali\n"
	locked, deadline := true, false
	h.duHook = func(ctx context.Context) error {
		if l.mu.TryLock() { // another agent operation could run while du walks the mailboxes
			l.mu.Unlock()
			locked = false
		}
		_, deadline = ctx.Deadline()
		return nil
	}
	res, err := l.Mail(sites.MailOp{Op: "usage"})
	if err != nil || findBox(res, "ali@ornek.com").UsedBytes == nil {
		t.Fatal(err)
	}
	if locked || !deadline {
		t.Fatalf("du ajan kilidi dışında ve zaman sınırıyla çalışmalı: kilitli=%v sınır=%v", locked, deadline)
	}

	old := mailUsageTimeout
	mailUsageTimeout = 20 * time.Millisecond
	defer func() { mailUsageTimeout = old }()
	h.duHook = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	if _, err = l.Mail(sites.MailOp{Op: "usage"}); err == nil || !strings.Contains(err.Error(), "zaman sınırını aştı") {
		t.Fatalf("zaman aşımı hata dönmeli: %v", err)
	}
	h.duHook = nil

	mailUsageMu.Lock() // a measurement is already running
	_, err = l.Mail(sites.MailOp{Op: "usage"})
	mailUsageMu.Unlock()
	if err == nil || !strings.Contains(err.Error(), "zaten ölçülüyor") {
		t.Fatalf("aynı anda ikinci ölçüm reddedilmeli: %v", err)
	}
	if _, err = l.Mail(sites.MailOp{Op: "usage"}); err != nil {
		t.Fatal(err)
	}
}

func TestMailResetKicksOnlyAfterNewHashIsLive(t *testing.T) {
	l, h := newMailX(t)
	h.cmds = nil
	if _, err := l.Mail(sites.MailOp{Op: "box_reset", Domain: "ornek.com", Local: "ali"}); err != nil {
		t.Fatal(err)
	}
	kick, reload := -1, -1
	for i, c := range h.cmds {
		if strings.HasPrefix(c, "doveadm kick ali@ornek.com") {
			kick = i
		}
		if strings.HasPrefix(c, "systemctl") && strings.HasSuffix(c, " dovecot") {
			reload = i
		}
	}
	if kick < 0 || reload < 0 || kick < reload {
		t.Fatalf("oturumlar yeni parola yüklendikten sonra kapatılmalı (kick=%d reload=%d): %v", kick, reload, h.cmds)
	}
	// a rejected configuration is rolled back and nobody is kicked for nothing
	state := h.files[mailState]
	h.cmds, h.failOn = nil, "doveconf"
	if _, err := l.Mail(sites.MailOp{Op: "box_reset", Domain: "ornek.com", Local: "ali"}); err == nil {
		t.Fatal("dovecot reddettiğinde hata dönmeli")
	}
	h.failOn = ""
	if h.has("doveadm kick") || h.files[mailState] != state {
		t.Fatalf("başarısız sıfırlama oturum kapatmamalı, durumu değiştirmemeli: %v", h.cmds)
	}
}

func TestMailAutoReplyRollbackRemovesNewScript(t *testing.T) {
	l, h := newMailX(t)
	veli := "/var/vmail/ornek.com/veli/.dovecot.sieve"
	ali := "/var/vmail/ornek.com/ali/.dovecot.sieve"
	if _, err := l.Mail(sites.MailOp{Op: "auto_set", Domain: "ornek.com", Local: "veli", Subject: "eski", Body: "eski"}); err != nil {
		t.Fatal(err) // Sieve is enabled from here on, so a leftover script would really run
	}
	oldVeli := h.files[veli]
	for _, fail := range []string{"doveconf", "postfix check", "systemctl reload-or-restart dovecot"} {
		h.removed, h.failOn = nil, fail
		if _, err := l.Mail(sites.MailOp{Op: "auto_set", Domain: "ornek.com", Local: "ali", Subject: "yeni", Body: "yeni"}); err == nil {
			t.Fatalf("%s: hata dönmeli", fail)
		}
		h.failOn = ""
		if !strings.Contains(strings.Join(h.removed, " "), ali) {
			t.Fatalf("%s: daha önce yanıtı olmayan kutuya yazılan betik geri almada silinmeli: %v", fail, h.removed)
		}
		var st mState
		_ = json.Unmarshal([]byte(h.files[mailState]), &st)
		if st.dom("ornek.com").box("ali").Auto != nil {
			t.Fatalf("%s: durumda yanıt kalmamalı", fail)
		}
	}
	// a mailbox that already had a reply keeps its old script: rendering the old state rewrites it
	h.removed, h.failOn = nil, "doveconf"
	if _, err := l.Mail(sites.MailOp{Op: "auto_set", Domain: "ornek.com", Local: "veli", Subject: "yeni", Body: "yeni"}); err == nil {
		t.Fatal("hata dönmeli")
	}
	h.failOn = ""
	if strings.Contains(strings.Join(h.removed, " "), veli) || h.files[veli] != oldVeli {
		t.Fatalf("eski yanıtın betiği geri gelmeli, silinmemeli: %v\n%s", h.removed, h.files[veli])
	}
}

func TestMailAliasCannotCloseForwardLoop(t *testing.T) {
	l, h := newMailX(t)
	// veli forwards to info@ while info does not exist yet: accepted
	if _, err := l.Mail(sites.MailOp{Op: "fwd_set", Domain: "ornek.com", Local: "veli", Dests: []string{"info@ornek.com"}}); err != nil {
		t.Fatal(err)
	}
	state := h.files[mailState]
	if _, err := l.Mail(sites.MailOp{Op: "alias_add", Domain: "ornek.com", Local: "info", Dest: "veli@ornek.com"}); err == nil || !strings.Contains(err.Error(), "döngü") {
		t.Fatalf("info → veli → info döngüsü yakalanmalı: %v", err)
	}
	if h.files[mailState] != state || strings.Contains(h.files["/etc/postfix/bektos_valias"], "info@ornek.com veli@ornek.com") {
		t.Fatal("reddedilen takma ad kaydedilmemeli")
	}
	// a catch-all to the forwarder closes the circle through the unknown info@ as well
	if _, err := l.Mail(sites.MailOp{Op: "alias_add", Domain: "ornek.com", Local: "*", Dest: "veli@ornek.com"}); err == nil || !strings.Contains(err.Error(), "döngü") {
		t.Fatalf("catch-all üzerinden döngü yakalanmalı: %v", err)
	}
	// no circle: an alias to a plain mailbox and a catch-all to a mailbox without a forwarder are fine
	if _, err := l.Mail(sites.MailOp{Op: "alias_add", Domain: "ornek.com", Local: "satis", Dest: "veli@ornek.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Mail(sites.MailOp{Op: "alias_add", Domain: "ornek.com", Local: "*", Dest: "ali@ornek.com"}); err != nil {
		t.Fatal(err)
	}
	// a catch-all to an unknown name of its own domain maps that name to itself (Postfix stops there): not a loop
	if _, err := l.Mail(sites.MailOp{Op: "alias_del", Domain: "ornek.com", Local: "*"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Mail(sites.MailOp{Op: "fwd_del", Domain: "ornek.com", Local: "veli"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Mail(sites.MailOp{Op: "alias_add", Domain: "ornek.com", Local: "*", Dest: "yok@ornek.com"}); err != nil {
		t.Fatal(err)
	}
}

// Deleting a mailbox sends its address through the aliases / catch-all: that can close a circle with a forwarder that
// was fine before (box_del and alias_del had no loop check, alias_add had).
func TestMailBoxDelCannotCloseForwardLoop(t *testing.T) {
	l, h := newMailX(t)
	if _, err := l.Mail(sites.MailOp{Op: "fwd_set", Domain: "ornek.com", Local: "ali", Dests: []string{"veli@ornek.com"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Mail(sites.MailOp{Op: "alias_add", Domain: "ornek.com", Local: "*", Dest: "ali@ornek.com"}); err != nil {
		t.Fatal(err)
	}
	state := h.files[mailState]
	h.fakeHost.cmds = nil
	// veli is deleted: veli@ → catch-all → ali@ → veli@
	if _, err := l.Mail(sites.MailOp{Op: "box_del", Domain: "ornek.com", Local: "veli"}); err == nil || !strings.Contains(err.Error(), "döngü") {
		t.Fatalf("kutu silme döngüyü kapatıyor, reddedilmeli: %v", err)
	}
	if h.files[mailState] != state || h.has("rm -rf") {
		t.Fatalf("reddedilen silme durumu ya da veriyi değiştirmemeli: %v", h.cmds)
	}
	// without the forwarder the same deletion is fine
	if _, err := l.Mail(sites.MailOp{Op: "fwd_del", Domain: "ornek.com", Local: "ali"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Mail(sites.MailOp{Op: "box_del", Domain: "ornek.com", Local: "veli"}); err != nil {
		t.Fatal(err)
	}
}

func TestMailAliasDelCannotCloseForwardLoop(t *testing.T) {
	l, h := newMailX(t)
	for _, op := range []sites.MailOp{
		{Op: "fwd_set", Domain: "ornek.com", Local: "ali", Dests: []string{"info@ornek.com"}},
		{Op: "alias_add", Domain: "ornek.com", Local: "info", Dest: "veli@ornek.com"},
		{Op: "alias_add", Domain: "ornek.com", Local: "*", Dest: "ali@ornek.com"},
	} {
		if _, err := l.Mail(op); err != nil {
			t.Fatalf("%+v: %v", op, err)
		}
	}
	state := h.files[mailState]
	// info@ no longer maps to veli: it falls to the catch-all → ali@ → info@
	if _, err := l.Mail(sites.MailOp{Op: "alias_del", Domain: "ornek.com", Local: "info"}); err == nil || !strings.Contains(err.Error(), "döngü") {
		t.Fatalf("takma ad silme döngüyü kapatıyor, reddedilmeli: %v", err)
	}
	if h.files[mailState] != state {
		t.Fatal("reddedilen silme kaydedilmemeli")
	}
}

// The data (maildir, DKIM keys) is deleted only after the state is saved and the daemons accepted it.
func TestMailDeleteKeepsDataWhenSaveOrRenderFails(t *testing.T) {
	for _, op := range []sites.MailOp{{Op: "box_del", Domain: "ornek.com", Local: "veli"}, {Op: "domain_del", Domain: "ornek.com"}} {
		for _, fail := range []string{"install -d -m 0700 -o root -g root " + mailStateDir, "postfix check"} {
			l, h := newMailX(t)
			state := h.files[mailState]
			h.fakeHost.cmds = nil
			h.failOn = fail
			if _, err := l.Mail(op); err == nil {
				t.Fatalf("%s/%s: hata bekleniyordu", op.Op, fail)
			}
			h.failOn = ""
			if h.has("rm -rf") {
				t.Fatalf("%s/%s: durum yazılamadıysa posta verisi SİLİNMEMELİ: %v", op.Op, fail, h.cmds)
			}
			if strings.Contains(fail, "postfix") && h.files[mailState] != state {
				t.Fatalf("%s: render reddedilince eski durum geri konmalı:\n%s", op.Op, h.files[mailState])
			}
		}
	}
}

func TestMailDeleteRemovesDataAfterSave(t *testing.T) {
	l, h := newMailX(t)
	h.fakeHost.cmds = nil
	if _, err := l.Mail(sites.MailOp{Op: "box_del", Domain: "ornek.com", Local: "veli"}); err != nil {
		t.Fatal(err)
	}
	rm := idx(h.fakeHost, "rm -rf -- /var/vmail/ornek.com/veli")
	reload := lastIdx(h.fakeHost, "systemctl")
	if rm < 0 || reload < 0 || rm < reload {
		t.Fatalf("silme, durum yazılıp servisler yeniden yüklendikten SONRA olmalı: rm=%d reload=%d %v", rm, reload, h.cmds)
	}
}
