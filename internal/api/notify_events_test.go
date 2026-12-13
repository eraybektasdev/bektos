package api

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/scan"
	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// fakeSMTP: kimlik doğrulamalı/kimliksiz, ileti toplayan minimal SMTP sunucusu (TLS yok).
type fakeSMTP struct {
	ln       net.Listener
	mu       sync.Mutex
	msgs     []string
	rcpts    [][]string
	rejectTo string // bu alıcıyı 550 ile reddeder
	user     string
	pass     string
}

func newFakeSMTP(t *testing.T) *fakeSMTP {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSMTP{ln: ln}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeSMTP) conf() (user, pass, reject string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.user, f.pass, f.rejectTo
}

func (f *fakeSMTP) set(user, pass, reject string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.user, f.pass, f.rejectTo = user, pass, reject
}

func (f *fakeSMTP) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *fakeSMTP) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	w := func(s string) { fmt.Fprintf(c, "%s\r\n", s) }
	w("220 fake ESMTP")
	user, pass, _ := f.conf()
	authed := user == ""
	var rc []string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			if user != "" {
				fmt.Fprintf(c, "250-fake\r\n250 AUTH PLAIN\r\n")
			} else {
				w("250 fake")
			}
		case strings.HasPrefix(cmd, "AUTH PLAIN"):
			parts := strings.Fields(line)
			b, _ := base64.StdEncoding.DecodeString(parts[len(parts)-1])
			if string(b) == "\x00"+user+"\x00"+pass {
				authed = true
				w("235 ok")
			} else {
				w("535 bad credentials")
			}
		case strings.HasPrefix(cmd, "MAIL FROM"):
			if !authed {
				w("530 auth required")
				continue
			}
			rc = nil
			w("250 ok")
		case strings.HasPrefix(cmd, "RCPT TO"):
			a := strings.Trim(line[len("RCPT TO:"):], " <>\r\n")
			if _, _, rej := f.conf(); rej != "" && strings.EqualFold(a, rej) {
				w("550 no such user")
				continue
			}
			rc = append(rc, a)
			w("250 ok")
		case cmd == "DATA":
			w("354 go")
			var sb strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				sb.WriteString(l)
			}
			f.mu.Lock()
			f.msgs = append(f.msgs, sb.String())
			f.rcpts = append(f.rcpts, rc)
			f.mu.Unlock()
			w("250 queued")
		case cmd == "QUIT":
			w("221 bye")
			return
		default:
			w("250 ok")
		}
	}
}

func (f *fakeSMTP) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.msgs) }
func (f *fakeSMTP) last() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.msgs) == 0 {
		return ""
	}
	return f.msgs[len(f.msgs)-1]
}

func waitFor(cond func() bool) bool {
	for i := 0; i < 150; i++ {
		if cond() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return cond()
}

type nfx struct {
	t    *testing.T
	st   *store.Store
	srv  *Server
	h    http.Handler
	ck   []*http.Cookie
	hook *httptest.Server
	hits atomic.Int32
	body atomic.Value
}

func newNfx(t *testing.T, prov sites.Provisioner) *nfx {
	f := &nfx{t: t}
	f.hook = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.body.Store(string(b))
		f.hits.Add(1)
	}))
	t.Cleanup(f.hook.Close)
	f.st, _ = store.Open(filepath.Join(t.TempDir(), "t.db"))
	if prov == nil {
		prov = sites.DryRun{}
	}
	f.srv = New(f.st, prov)
	f.srv.notifyAllowLocal = true
	f.h = f.srv.Handler()
	f.ck = do(t, f.h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	return f
}

func (f *nfx) webhook() {
	if rr := do(f.t, f.h, "PUT", "/api/v1/notify", `{"url":"`+f.hook.URL+`/tok"}`, f.ck); rr.Code != 200 {
		f.t.Fatalf("webhook: %d %s", rr.Code, rr.Body)
	}
	f.hits.Store(0)
}

func (f *nfx) email(sm *fakeSMTP) {
	body := fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"security":"none","from":"panel@example.com","to":["ops@example.com"]}`, sm.port())
	if rr := do(f.t, f.h, "PUT", "/api/v1/notify/email", body, f.ck); rr.Code != 200 {
		f.t.Fatalf("e-posta: %d %s", rr.Code, rr.Body)
	}
}

type listResp struct {
	Items  []store.Notification `json:"items"`
	Total  int                  `json:"total"`
	Unread int                  `json:"unread"`
}

func (f *nfx) list(ck []*http.Cookie, q string) listResp {
	rr := do(f.t, f.h, "GET", "/api/v1/notifications"+q, "", ck)
	if rr.Code != 200 {
		f.t.Fatalf("liste: %d %s", rr.Code, rr.Body)
	}
	var l listResp
	_ = json.Unmarshal(rr.Body.Bytes(), &l)
	return l
}

func (f *nfx) setPrefs(body string) {
	if rr := do(f.t, f.h, "PUT", "/api/v1/notify/prefs", body, f.ck); rr.Code != 200 {
		f.t.Fatalf("prefs: %d %s", rr.Code, rr.Body)
	}
}

func TestEmailValidation(t *testing.T) {
	ok := emailCfg{Host: "smtp.example.com", Port: 587, Security: "starttls", Username: "u", Password: "p", From: "a@example.com", To: []string{"b@example.com"}}
	if _, err := validateEmail(ok, false); err != nil {
		t.Fatal(err)
	}
	bad := map[string]func(c *emailCfg){
		"gönderen satır sonu":   func(c *emailCfg) { c.From = "a@example.com\r\nBcc: x@y.com" },
		"alıcı satır sonu":      func(c *emailCfg) { c.To = []string{"b@example.com\nBcc: x@y.com"} },
		"alıcı adlı biçim":      func(c *emailCfg) { c.To = []string{"Ad <b@example.com>"} },
		"alıcı yok":             func(c *emailCfg) { c.To = nil },
		"çok alıcı":             func(c *emailCfg) { c.To = []string{"1@a.co", "2@a.co", "3@a.co", "4@a.co", "5@a.co", "6@a.co"} },
		"sunucu adı boşluklu":   func(c *emailCfg) { c.Host = "smtp example.com" },
		"kapı 0":                func(c *emailCfg) { c.Port = 0 },
		"güvenlik bilinmeyen":   func(c *emailCfg) { c.Security = "ssl3" },
		"şifresiz kimlik":       func(c *emailCfg) { c.Security = "none" },
		"yalnız kullanıcı adı":  func(c *emailCfg) { c.Password = "" },
		"parolada satır sonu":   func(c *emailCfg) { c.Password = "a\r\nb" },
		"gönderen adresi bozuk": func(c *emailCfg) { c.From = "yok" },
	}
	for name, mut := range bad {
		c := ok
		mut(&c)
		if _, err := validateEmail(c, false); err == nil {
			t.Errorf("reddedilmeli: %s", name)
		}
	}
	if c, err := validateEmail(emailCfg{Local: true, From: "a@example.com", To: []string{"B@example.com", "b@example.com"}}, false); err != nil || len(c.To) != 1 || c.Host != "" {
		t.Fatalf("yerel kip: %+v %v", c, err)
	}
}

func TestEmailChannelAndMatrix(t *testing.T) {
	f := newNfx(t, nil)
	sm := newFakeSMTP(t)
	sm.set("mailer", "s3cret-pass", "")

	// kimlik hatası kaydetmeyi engeller; parola yanıtta/ayarda geri dönmez
	bad := fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"security":"none","username":"mailer","password":"yanlis","from":"panel@example.com","to":["ops@example.com"]}`, sm.port())
	if rr := do(t, f.h, "PUT", "/api/v1/notify/email", bad, f.ck); rr.Code != 400 || strings.Contains(rr.Body.String(), "yanlis") {
		t.Fatalf("yanlış parola reddedilmeli: %d %s", rr.Code, rr.Body)
	}
	if _, ok := f.srv.loadEmail(); ok {
		t.Fatal("başarısız test sonrası kaydedilmemeli")
	}
	sm.set("mailer", "s3cret-pass", "ops@example.com")
	good := fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"security":"none","username":"mailer","password":"s3cret-pass","from":"panel@example.com","to":["ops@example.com"]}`, sm.port())
	if rr := do(t, f.h, "PUT", "/api/v1/notify/email", good, f.ck); rr.Code != 400 || !strings.Contains(rr.Body.String(), "reddedildi") {
		t.Fatalf("alıcı reddedilince kaydedilmemeli: %d %s", rr.Code, rr.Body)
	}
	sm.set("mailer", "s3cret-pass", "")
	rr := do(t, f.h, "PUT", "/api/v1/notify/email", good, f.ck)
	if rr.Code != 200 || strings.Contains(rr.Body.String(), "s3cret-pass") || !strings.Contains(rr.Body.String(), `"has_password":true`) {
		t.Fatalf("kayıt: %d %s", rr.Code, rr.Body)
	}
	if sm.count() != 1 || !strings.Contains(sm.last(), "Subject: ") {
		t.Fatalf("test iletisi gitmeli: %d", sm.count())
	}
	// parola boş bırakılınca (aynı sunucu/kullanıcı) korunur
	keep := fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"security":"none","username":"mailer","from":"panel@example.com","to":["ops@example.com","ops2@example.com"]}`, sm.port())
	if rr := do(t, f.h, "PUT", "/api/v1/notify/email", keep, f.ck); rr.Code != 200 {
		t.Fatalf("parola korunmalı: %d %s", rr.Code, rr.Body)
	}
	f.webhook()

	// varsayılan: her olay her kanalda
	before := sm.count()
	f.srv.emit(Event{Kind: "backup_failed", Level: "crit", Title: "Yedek başarısız: ğüşiöç.example.com", Body: "disk dolu", Site: "x.example.com"})
	if !waitFor(func() bool { return sm.count() > before && f.hits.Load() == 1 }) {
		t.Fatalf("her iki kanala da gitmeli: mail=%d hook=%d", sm.count(), f.hits.Load())
	}
	f.srv.notifyWG.Wait()
	msg := sm.last()
	if !strings.Contains(msg, "To: ops@example.com, ops2@example.com") || !strings.Contains(msg, "=?utf-8?q?") || !strings.Contains(msg, "Content-Transfer-Encoding: quoted-printable") {
		t.Fatalf("başlıklar/kodlama: %s", msg)
	}
	l := f.list(f.ck, "")
	if len(l.Items) != 1 || l.Items[0].Delivered != "webhook,email" || l.Items[0].Kind != "backup_failed" || l.Items[0].Level != "crit" {
		t.Fatalf("zil satırı ve gönderim durumu: %+v", l.Items)
	}

	// matris: backup_failed için webhook kapalı, site_down tamamen kapalı
	f.setPrefs(`{"events":{"backup_failed":{"panel":true,"webhook":false,"email":true},"site_down":{"panel":false,"webhook":false,"email":false}}}`)
	f.hits.Store(0)
	mb := sm.count()
	f.srv.emit(Event{Kind: "backup_failed", Level: "warn", Title: "ikinci"})
	f.srv.emit(Event{Kind: "site_down", Level: "crit", Title: "kapalı olan"})
	f.srv.notifyWG.Wait()
	if sm.count() != mb+1 || f.hits.Load() != 0 {
		t.Fatalf("yalnız e-posta gitmeli: mail=%d hook=%d", sm.count()-mb, f.hits.Load())
	}
	l = f.list(f.ck, "")
	titles := []string{}
	for _, it := range l.Items {
		titles = append(titles, it.Title)
	}
	if len(l.Items) != 2 || strings.Contains(strings.Join(titles, "|"), "kapalı olan") {
		t.Fatalf("site_down panelde görünmemeli: %v", titles)
	}
	if l.Items[0].Delivered != "email" {
		t.Fatalf("delivered=%q", l.Items[0].Delivered)
	}

	// kanal silinince yalnız webhook kalır; e-posta sessizce atlanır
	if rr := do(t, f.h, "DELETE", "/api/v1/notify/email", "", f.ck); rr.Code != 200 {
		t.Fatal(rr.Code)
	}
	f.setPrefs(`{"events":{"backup_failed":{"panel":true,"webhook":true,"email":true}}}`)
	mb = sm.count()
	f.srv.emit(Event{Kind: "backup_failed", Level: "warn", Title: "üçüncü"})
	f.srv.notifyWG.Wait()
	if sm.count() != mb || f.hits.Load() != 1 {
		t.Fatalf("kanal kaldırıldı: mail=%d hook=%d", sm.count()-mb, f.hits.Load())
	}

	// test uç noktası: e-posta kurulu değilken 400; kurulunca 200
	if rr := do(t, f.h, "POST", "/api/v1/notify/test", `{"channel":"email"}`, f.ck); rr.Code != 400 {
		t.Fatalf("e-posta yokken 400: %d", rr.Code)
	}
	f.email(newFakeSMTP(t))
	if rr := do(t, f.h, "POST", "/api/v1/notify/test", `{"channel":"email"}`, f.ck); rr.Code != 200 {
		t.Fatalf("test e-postası: %d %s", rr.Code, rr.Body)
	}
	if rr := do(t, f.h, "POST", "/api/v1/notify/test", `{"channel":"sms"}`, f.ck); rr.Code != 400 {
		t.Fatalf("bilinmeyen kanal: %d", rr.Code)
	}
	if rr := do(t, f.h, "POST", "/api/v1/notify/test", `{}`, f.ck); rr.Code != 200 {
		t.Fatalf("boş nesne webhook testi olmalı: %d", rr.Code)
	}
	// denetim kaydı: parola hiçbir kayıtta yok
	ents, _ := f.st.ListAudit(200)
	have := map[string]bool{}
	for _, e := range ents {
		have[e.Action] = true
		if strings.Contains(e.Detail, "s3cret-pass") {
			t.Fatalf("parola denetim kaydına sızdı: %+v", e)
		}
	}
	for _, a := range []string{"notify.email.set", "notify.email.clear", "notify.prefs", "notify.email.failed", "notify.test"} {
		if !have[a] {
			t.Errorf("denetim kaydı eksik: %s", a)
		}
	}
}

func TestEmailBlocksInternalHost(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	srv := New(st, sites.DryRun{}) // notifyAllowLocal kapalı
	sm := newFakeSMTP(t)
	err := srv.sendMail(context.Background(), emailCfg{Host: "127.0.0.1", Port: sm.port(), Security: "none", From: "a@example.com", To: []string{"b@example.com"}}, "x", "y")
	if err == nil || sm.count() != 0 {
		t.Fatalf("iç ağ SMTP adresine gönderilmemeli: %v", err)
	}
}

func TestQuietHours(t *testing.T) {
	// aralık gece yarısını aşar
	q := quietCfg{Enabled: true, Start: "23:00", End: "07:00", TZ: "Europe/Istanbul"}
	at := func(h, m int) time.Time { return time.Date(2026, 1, 10, h, m, 0, 0, time.FixedZone("x", 3*3600)) } // İstanbul = UTC+3
	for _, c := range []struct {
		h, m int
		want bool
	}{{23, 0, true}, {3, 30, true}, {6, 59, true}, {7, 0, false}, {12, 0, false}, {22, 59, false}} {
		if got := q.inQuiet(at(c.h, c.m)); got != c.want {
			t.Errorf("%02d:%02d -> %v (beklenen %v)", c.h, c.m, got, c.want)
		}
	}
	q.Start, q.End = "09:00", "17:00"
	if !q.inQuiet(at(10, 0)) || q.inQuiet(at(18, 0)) {
		t.Error("gündüz aralığı")
	}
	q.Enabled = false
	if q.inQuiet(at(10, 0)) {
		t.Error("kapalıyken sessiz olmamalı")
	}

	f := newNfx(t, nil)
	f.webhook()
	now := time.Now().UTC()
	start, end := now.Add(-time.Hour).Format("15:04"), now.Add(time.Hour).Format("15:04")
	f.setPrefs(fmt.Sprintf(`{"quiet":{"enabled":true,"start":"%s","end":"%s","tz":"UTC","critical_bypass":true}}`, start, end))
	f.srv.emit(Event{Kind: "disk_full", Level: "warn", Title: "sessiz uyarı"})
	f.srv.notifyWG.Wait()
	if f.hits.Load() != 0 {
		t.Fatal("sessiz saatte webhook gitmemeli")
	}
	l := f.list(f.ck, "")
	if len(l.Items) != 1 || l.Items[0].Delivered != "quiet" {
		t.Fatalf("zilde görünmeli, durum quiet: %+v", l.Items)
	}
	f.srv.emit(Event{Kind: "disk_full", Level: "crit", Title: "kritik uyarı"})
	f.srv.notifyWG.Wait()
	if f.hits.Load() != 1 {
		t.Fatal("kritik olay sessiz saati aşmalı")
	}
	f.setPrefs(fmt.Sprintf(`{"quiet":{"enabled":true,"start":"%s","end":"%s","tz":"UTC","critical_bypass":false}}`, start, end))
	f.srv.emit(Event{Kind: "disk_full", Level: "crit", Title: "kritik ama sessiz"})
	f.srv.notifyWG.Wait()
	if f.hits.Load() != 1 {
		t.Fatal("bypass kapalıyken kritik de susmalı")
	}
	var st struct {
		QuietNow bool `json:"quiet_now"`
	}
	_ = json.Unmarshal(do(t, f.h, "GET", "/api/v1/notify", "", f.ck).Body.Bytes(), &st)
	if !st.QuietNow {
		t.Fatal("quiet_now true olmalı")
	}
}

func TestPrefsValidation(t *testing.T) {
	f := newNfx(t, nil)
	for name, body := range map[string]string{
		"bilinmeyen olay":   `{"events":{"yok":{"panel":true,"webhook":true,"email":true}}}`,
		"bozuk saat":        `{"quiet":{"enabled":true,"start":"25:00","end":"07:00","tz":"UTC"}}`,
		"saat biçimi":       `{"quiet":{"enabled":true,"start":"9:00","end":"07:00","tz":"UTC"}}`,
		"aynı saat":         `{"quiet":{"enabled":true,"start":"08:00","end":"08:00","tz":"UTC"}}`,
		"bilinmeyen dilim":  `{"quiet":{"enabled":true,"start":"23:00","end":"07:00","tz":"Mars/Olympus"}}`,
		"dosya yolu dilimi": `{"quiet":{"enabled":true,"start":"23:00","end":"07:00","tz":"../../etc/passwd"}}`,
		"bilinmeyen alan":   `{"foo":1}`,
	} {
		if rr := do(t, f.h, "PUT", "/api/v1/notify/prefs", body, f.ck); rr.Code != 400 {
			t.Errorf("%s: %d (400 beklenir)", name, rr.Code)
		}
	}
	f.setPrefs(`{"quiet":{"enabled":true,"start":"23:00","end":"07:00","tz":"Europe/Istanbul","critical_bypass":false}}`)
	p := f.srv.loadPrefs()
	if !p.Quiet.Enabled || p.Quiet.TZ != "Europe/Istanbul" || p.Quiet.CriticalBypass {
		t.Fatalf("%+v", p.Quiet)
	}
	if len(p.Events) != len(notifyEventKeys) || !p.Events["ssl_expiry"].Email {
		t.Fatalf("eksik olaylar varsayılanla tamamlanmalı: %+v", p.Events)
	}
}

func TestNotificationsInboxAndPermissions(t *testing.T) {
	f := newNfx(t, nil)
	mk := func(body string) {
		if rr := do(t, f.h, "POST", "/api/v1/users", body, f.ck); rr.Code != 201 {
			t.Fatalf("kullanıcı: %d %s", rr.Code, rr.Body)
		}
	}
	site, _ := f.st.CreateSite("a.example.com", "wordpress", "active", 0, "", "")
	mk(`{"username":"izleyici","password":"uzun-bir-parola-1","role":"viewer"}`)
	mk(fmt.Sprintf(`{"username":"musteri","password":"uzun-bir-parola-1","role":"client","sites":[%d]}`, site.ID))
	login := func(u string) []*http.Cookie {
		return do(t, f.h, "POST", "/api/v1/login", `{"username":"`+u+`","password":"uzun-bir-parola-1"}`, nil).Result().Cookies()
	}
	view, cli := login("izleyici"), login("musteri")

	for i := 1; i <= 4; i++ {
		f.srv.emit(Event{Kind: "disk_full", Level: "warn", Title: fmt.Sprintf("olay %d", i)})
	}
	if l := f.list(f.ck, ""); l.Total != 4 || l.Unread != 4 || l.Items[0].Title != "olay 4" {
		t.Fatalf("en yeni önce, hepsi okunmamış: %+v", l)
	}
	// okundu durumu kullanıcı başınadır
	ids := func(l listResp) []int64 {
		var o []int64
		for _, it := range l.Items {
			o = append(o, it.ID)
		}
		return o
	}
	first := ids(f.list(f.ck, ""))
	if rr := do(t, f.h, "POST", "/api/v1/notifications/read", fmt.Sprintf(`{"ids":[%d,%d]}`, first[0], first[1]), f.ck); rr.Code != 200 || !strings.Contains(rr.Body.String(), `"unread":2`) {
		t.Fatalf("iki tanesi okundu: %d %s", rr.Code, rr.Body)
	}
	if l := f.list(f.ck, "?unread=1"); len(l.Items) != 2 || l.Total != 2 || l.Unread != 2 {
		t.Fatalf("yalnız okunmamışlar: %+v", l)
	}
	if l := f.list(view, ""); l.Unread != 4 {
		t.Fatalf("izleyicinin okunmamışları etkilenmemeli: %+v", l)
	}
	if rr := do(t, f.h, "POST", "/api/v1/notifications/read", `{"all":true}`, view); rr.Code != 200 || !strings.Contains(rr.Body.String(), `"unread":0`) {
		t.Fatalf("izleyici kendi durumunu değiştirebilmeli: %d %s", rr.Code, rr.Body)
	}
	if l := f.list(f.ck, ""); l.Unread != 2 {
		t.Fatalf("yöneticinin durumu aynı kalmalı: %+v", l)
	}
	for name, body := range map[string]string{"boş": `{}`, "çok kimlik": `{"ids":[` + strings.TrimSuffix(strings.Repeat("1,", 201), ",") + `]}`, "bilinmeyen alan": `{"x":1}`} {
		if rr := do(t, f.h, "POST", "/api/v1/notifications/read", body, f.ck); rr.Code != 400 {
			t.Errorf("%s: %d", name, rr.Code)
		}
	}
	for _, q := range []string{"?limit=0", "?limit=201", "?limit=x", "?offset=-1"} {
		if rr := do(t, f.h, "GET", "/api/v1/notifications"+q, "", f.ck); rr.Code != 400 {
			t.Errorf("%s: %d", q, rr.Code)
		}
	}
	if l := f.list(f.ck, "?limit=2&offset=1"); len(l.Items) != 2 || l.Items[0].Title != "olay 3" || l.Total != 4 {
		t.Fatalf("sayfalama: %+v", l)
	}

	// müşteri görmez; izleyici silemez; token okuyabilir ama durum değiştiremez/silemez
	if rr := do(t, f.h, "GET", "/api/v1/notifications", "", cli); rr.Code != 403 {
		t.Fatalf("müşteri 403: %d", rr.Code)
	}
	for _, m := range [][2]string{{"PUT", "/api/v1/notify/prefs"}, {"PUT", "/api/v1/notify/email"}, {"DELETE", "/api/v1/notifications?confirm=1"}, {"POST", "/api/v1/notify/test"}} {
		if rr := do(t, f.h, m[0], m[1], `{}`, view); rr.Code != 403 {
			t.Errorf("izleyici %v: %d", m, rr.Code)
		}
	}
	mkTok := func(scope string) string {
		tk := do(t, f.h, "POST", "/api/v1/tokens", `{"name":"t`+scope+`","scope":"`+scope+`"}`, f.ck).Body.String()
		i := strings.Index(tk, `"token":"`)
		return tk[i+9 : i+9+strings.Index(tk[i+9:], `"`)]
	}
	bearer := func(tok, m, p, body string) int {
		req := httptest.NewRequest(m, p, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("X-Requested-With", "x")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		return w.Code
	}
	rt, ft := mkTok("read"), mkTok("full")
	if bearer(rt, "GET", "/api/v1/notifications", "") != 200 || bearer(ft, "GET", "/api/v1/notifications", "") != 200 {
		t.Fatal("token okuyabilmeli")
	}
	for _, tok := range []string{rt, ft} {
		for _, m := range [][2]string{{"POST", "/api/v1/notifications/read"}, {"DELETE", "/api/v1/notifications?confirm=1"}, {"PUT", "/api/v1/notify/prefs"}, {"PUT", "/api/v1/notify/email"}} {
			if c := bearer(tok, m[0], m[1], `{"all":true}`); c != 403 {
				t.Errorf("token %v: %d", m, c)
			}
		}
	}
	// özel token: server izni yoksa göremez
	ct := do(t, f.h, "POST", "/api/v1/tokens", `{"name":"c","scope":"custom","perms":{"sites":"read"}}`, f.ck).Body.String()
	i := strings.Index(ct, `"token":"`)
	if c := bearer(ct[i+9:i+9+strings.Index(ct[i+9:], `"`)], "GET", "/api/v1/notifications", ""); c != 403 {
		t.Fatalf("server izni olmayan token: %d", c)
	}

	// yıkıcı silme onay ister
	if rr := do(t, f.h, "DELETE", "/api/v1/notifications", "", f.ck); rr.Code != 400 {
		t.Fatalf("onaysız silme: %d", rr.Code)
	}
	if rr := do(t, f.h, "DELETE", "/api/v1/notifications?confirm=1", "", f.ck); rr.Code != 200 || !strings.Contains(rr.Body.String(), `"deleted":4`) {
		t.Fatalf("silme: %d %s", rr.Code, rr.Body)
	}
	if l := f.list(f.ck, ""); l.Total != 0 || l.Unread != 0 {
		t.Fatalf("temizlenmeli: %+v", l)
	}
	ents, _ := f.st.ListAudit(50)
	found := false
	for _, e := range ents {
		if e.Action == "notifications.clear" && strings.Contains(e.Detail, "4") {
			found = true
		}
	}
	if !found {
		t.Fatal("notifications.clear denetim kaydı yok")
	}
}

func TestWatchSiteDownAndRecovery(t *testing.T) {
	f := newNfx(t, nil)
	f.webhook()
	for _, d := range []string{"up.example.com", "down.example.com"} {
		f.st.CreateSite(d, "wordpress", "active", 0, "", "")
	}
	sus, _ := f.st.CreateSite("sus.example.com", "wordpress", "suspended", 0, "", "")
	_ = sus
	var downNow atomic.Bool
	downNow.Store(true)
	probed := sync.Map{}
	f.srv.watch.probe = func(ctx context.Context, d string) error {
		probed.Store(d, true)
		if d == "down.example.com" && downNow.Load() {
			return fmt.Errorf("HTTP 502 döndü")
		}
		return nil
	}
	now := time.Now()
	f.srv.watchSites(now)
	f.srv.notifyWG.Wait()
	if l := f.list(f.ck, ""); l.Total != 0 {
		t.Fatalf("tek başarısızlık bildirim üretmemeli: %+v", l.Items)
	}
	f.srv.watchSites(now.Add(time.Minute))
	f.srv.watchSites(now.Add(2 * time.Minute)) // yinelenmemeli
	f.srv.notifyWG.Wait()
	l := f.list(f.ck, "")
	if l.Total != 1 || l.Items[0].Kind != "site_down" || l.Items[0].Level != "crit" || l.Items[0].Site != "down.example.com" || !strings.Contains(l.Items[0].Body, "502") {
		t.Fatalf("tek 'site kapalı' bildirimi beklenir: %+v", l.Items)
	}
	if f.hits.Load() != 1 {
		t.Fatalf("webhook 1 kez: %d", f.hits.Load())
	}
	if _, ok := probed.Load("sus.example.com"); ok {
		t.Fatal("askıdaki site yoklanmamalı")
	}
	downNow.Store(false)
	f.srv.watchSites(now.Add(5 * time.Minute))
	f.srv.notifyWG.Wait()
	l = f.list(f.ck, "")
	if l.Total != 2 || l.Items[0].Level != "info" || !strings.Contains(l.Items[0].Title, "yeniden") || !strings.Contains(l.Items[0].Body, "4 dakika") {
		t.Fatalf("toparlanma bildirimi: %+v", l.Items)
	}
	f.srv.watchSites(now.Add(6 * time.Minute))
	if f.list(f.ck, "").Total != 2 {
		t.Fatal("toparlanma yinelenmemeli")
	}
}

func TestProbeLocalAgainstTLSLessServer(t *testing.T) {
	// probeLocal gerçek bir Caddy yerine 127.0.0.1:443/80 ister; burada yalnızca bağlantı hatasının hata döndüğünü doğrularız.
	if c, err := net.DialTimeout("tcp", "127.0.0.1:443", 200*time.Millisecond); err == nil {
		c.Close()
		t.Skip("443 dinleniyor; yerel sunucuya dokunmayalım")
	}
	if c, err := net.DialTimeout("tcp", "127.0.0.1:80", 200*time.Millisecond); err == nil {
		c.Close()
		t.Skip("80 dinleniyor")
	}
	if err := probeLocal(context.Background(), "yok.example.com"); err == nil {
		t.Fatal("dinleyen yokken hata beklenir")
	}
}

type nfxSSLProv struct {
	sites.DryRun
	certs []sites.CertInfo
}

func (p *nfxSSLProv) SSL() ([]sites.CertInfo, error) { return p.certs, nil }

func TestWatchSSLExpiry(t *testing.T) {
	prov := &nfxSSLProv{certs: []sites.CertInfo{
		{Domain: "ok.example.com", DaysLeft: 60, Status: "ok", NotAfter: "2027-01-01T00:00:00Z"},
		{Domain: "soon.example.com", DaysLeft: 12, Status: "expiring", NotAfter: "2027-01-01T00:00:00Z"},
		{Domain: "crit.example.com", DaysLeft: 3, Status: "expiring", NotAfter: "2027-01-01T00:00:00Z"},
		{Domain: "gone.example.com", DaysLeft: -2, Status: "expired", NotAfter: "2026-01-01T00:00:00Z"},
		{Domain: "wait.example.com", Status: "pending"},
		{Domain: "yerel.localhost", Issuer: "CN = Caddy Local Authority - ECC Intermediate", DaysLeft: 0, Status: "expiring", NotAfter: "2027-01-01T00:00:00Z"},
	}}
	f := newNfx(t, prov)
	now := time.Now()
	f.srv.watchSSL(now)
	f.srv.watchSSL(now.Add(time.Hour)) // 6 saatten kısa: yoklanmaz
	f.srv.notifyWG.Wait()
	l := f.list(f.ck, "")
	lv := map[string]string{}
	for _, it := range l.Items {
		if it.Kind != "ssl_expiry" {
			t.Fatalf("tür: %+v", it)
		}
		lv[it.Site] = it.Level
	}
	if len(lv) != 3 || lv["soon.example.com"] != "warn" || lv["crit.example.com"] != "crit" || lv["gone.example.com"] != "crit" {
		t.Fatalf("seviyeler: %v", lv)
	}
	// 6 saat sonra tekrar yoklanır ama 24 saatlik tekrar önleme yinelemeyi engeller
	f.srv.watchSSL(now.Add(7 * time.Hour))
	if f.list(f.ck, "").Total != 3 {
		t.Fatal("24 saat içinde yinelenmemeli")
	}
	// süre yaklaşınca seviye yükselir: yeni anahtar, yeni bildirim
	prov.certs[1].DaysLeft = 5
	f.srv.watchSSL(now.Add(14 * time.Hour))
	if l = f.list(f.ck, ""); l.Total != 4 || l.Items[0].Level != "crit" || l.Items[0].Site != "soon.example.com" {
		t.Fatalf("seviye yükselince bildirilmeli: %+v", l.Items[0])
	}
}

func TestLoginFailedNotifiesOnce(t *testing.T) {
	f := newNfx(t, nil)
	f.webhook()
	for i := 0; i < 7; i++ {
		req := httptest.NewRequest("POST", "/api/v1/login", strings.NewReader(`{"username":"admin","password":"yanlis-parola-x"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "203.0.113.9:5555"
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
	}
	f.srv.notifyWG.Wait()
	l := f.list(f.ck, "")
	if l.Total != 1 || l.Items[0].Kind != "login_failed" || !strings.Contains(l.Items[0].Title, "203.0.113.9") {
		t.Fatalf("5. başarısız denemede tek bildirim: %+v", l.Items)
	}
	if f.hits.Load() != 1 {
		t.Fatalf("webhook: %d", f.hits.Load())
	}
}

func TestScanAndMalwareNotifications(t *testing.T) {
	f := newNfx(t, nil)
	rep := scan.Report{Score: 62, Findings: []scan.Finding{{Severity: "critical"}, {Severity: "high"}, {Severity: "medium"}, {Severity: "low"}}}
	f.srv.notifyScan("a.example.com", rep)
	f.srv.notifyScan("a.example.com", rep) // aynı sonuç: 24 saat içinde yinelenmez
	f.srv.notifyScan("b.example.com", scan.Report{Findings: []scan.Finding{{Severity: "low"}, {Severity: "info"}}})
	f.srv.notifyMalware("a.example.com", sites.SecurityResult{Clam: "clean"})
	f.srv.notifyMalware("a.example.com", sites.SecurityResult{CoreModified: []string{"wp-includes/x.php"}, Clam: "skipped"})
	f.srv.notifyWG.Wait()
	l := f.list(f.ck, "")
	if l.Total != 2 {
		t.Fatalf("2 bildirim beklenir: %+v", l.Items)
	}
	if l.Items[0].Level != "warn" || l.Items[1].Level != "crit" || l.Items[1].Kind != "security_scan" || !strings.Contains(l.Items[1].Body, "2 kritik/yüksek, 1 orta") {
		t.Fatalf("%+v", l.Items)
	}
}

func TestMonitorAlertEventKinds(t *testing.T) {
	f := newNfx(t, nil)
	f.setPrefs(`{"events":{"memory_high":{"panel":false,"webhook":false,"email":false}}}`)
	f.srv.emit(Event{Kind: "disk_full", Level: "crit", Title: "Disk dolu", Body: "%96"})
	f.srv.emit(Event{Kind: "memory_high", Level: "warn", Title: "Bellek yüksek"})
	l := f.list(f.ck, "")
	if l.Total != 1 || l.Items[0].Kind != "disk_full" {
		t.Fatalf("%+v", l.Items)
	}
}

func TestEmitSanitizes(t *testing.T) {
	f := newNfx(t, nil)
	f.srv.emit(Event{Kind: "x", Level: "bogus", Title: "satır\r\nBcc: x " + strings.Repeat("a", 500)})
	f.srv.emit(Event{Kind: "x", Title: "   "}) // boş başlık yazılmaz
	l := f.list(f.ck, "")
	if l.Total != 1 || strings.ContainsAny(l.Items[0].Title, "\r\n") || len([]rune(l.Items[0].Title)) > 200 || l.Items[0].Level != "info" {
		t.Fatalf("%+v", l.Items)
	}
	// başlık e-posta konusuna satır sonu taşıyamaz
	m := string(buildMessage(emailCfg{From: "a@example.com", To: []string{"b@example.com"}}, "x\r\nBcc: y@z.com", "gövde"))
	if strings.Contains(strings.SplitN(m, "\r\n\r\n", 2)[0], "\r\nBcc:") {
		t.Fatalf("başlık enjeksiyonu: %s", m)
	}
}

func TestWatchIntervalEnv(t *testing.T) {
	if e, f := watchInterval(); e != time.Minute || f != 90*time.Second {
		t.Fatalf("varsayılan: %v %v", e, f)
	}
	t.Setenv("BEKTOS_WATCH_EVERY", "5s")
	if e, f := watchInterval(); e != 5*time.Second || f != 5*time.Second {
		t.Fatalf("5s: %v %v", e, f)
	}
	for _, bad := range []string{"1s", "2h", "abc", "-5s"} {
		t.Setenv("BEKTOS_WATCH_EVERY", bad)
		if e, _ := watchInterval(); e != time.Minute {
			t.Errorf("%s yok sayılmalı: %v", bad, e)
		}
	}
}

// Caddy (or the server's network) failing takes every probe down at once: 30 sites must give ONE crit event and one
// webhook post, not 30; the recovery is one event as well. A few sites stay separate events.
func TestWatchSiteFloodIsOneEvent(t *testing.T) {
	f := newNfx(t, nil)
	f.webhook()
	for i := 0; i < 30; i++ {
		f.st.CreateSite(fmt.Sprintf("s%02d.example.com", i), "wordpress", "active", 0, "", "")
	}
	var down atomic.Bool
	down.Store(true)
	f.srv.watch.probe = func(ctx context.Context, d string) error {
		if down.Load() {
			return fmt.Errorf("bağlantı reddedildi")
		}
		return nil
	}
	now := time.Now()
	f.srv.watchSites(now)
	f.srv.watchSites(now.Add(time.Minute))
	f.srv.notifyWG.Wait()
	l := f.list(f.ck, "")
	if l.Total != 1 || l.Items[0].Level != "crit" || !strings.Contains(l.Items[0].Title, "30 site") || !strings.Contains(l.Items[0].Body, "s00.example.com") {
		t.Fatalf("30 site için tek toplu olay beklenir: total=%d %+v", l.Total, l.Items)
	}
	if f.hits.Load() != 1 {
		t.Fatalf("webhook 1 kez gönderilmeli: %d", f.hits.Load())
	}
	down.Store(false)
	f.srv.watchSites(now.Add(2 * time.Minute))
	f.srv.notifyWG.Wait()
	if l = f.list(f.ck, ""); l.Total != 2 || l.Items[0].Level != "info" || !strings.Contains(l.Items[0].Title, "30 site") {
		t.Fatalf("toparlanma da tek olay olmalı: %d %+v", l.Total, l.Items)
	}
}

func TestCollapseSiteEventsKeepsSmallRounds(t *testing.T) {
	var ev []Event
	for i := 0; i < siteFloodMax; i++ {
		ev = append(ev, Event{Kind: "site_down", Level: "crit", Site: fmt.Sprintf("d%d.com", i), Title: "x"})
	}
	ev = append(ev, Event{Kind: "disk_full", Level: "warn", Title: "y"})
	if got := collapseSiteEvents(ev); len(got) != len(ev) {
		t.Fatalf("eşik altında olaylar ayrı kalmalı: %d", len(got))
	}
}
