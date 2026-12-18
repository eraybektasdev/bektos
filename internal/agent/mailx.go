package agent

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/bektos/bektos/internal/sites"
)

// Mail extensions (docs/eposta-yonetimi.md): mailbox quota and usage, forwarders, auto replies, generated password reset.
// They live in the same root-only state as the rest of the mail setup; mailRender turns that state into Postfix maps,
// the Dovecot user file and the per-mailbox Sieve script. Mail() puts the previous state back when the daemons reject
// a change, so every operation here is all-or-nothing.

const (
	sieveHomeScript = ".dovecot.sieve" // active script in the mailbox's home (mail_location root)
	pwAlphabet      = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
)

type mAuto struct {
	Subject, Body, Until string
	Days                 int
}

// mailExtOut carries what an extension operation hands back to Mail() besides the state change.
type mailExtOut struct {
	password string
	usage    map[string]int64 // "local@domain" → bytes (usage op only)
	usageOn  bool
	cleanup  []string // files to remove once the new configuration is live
	kick     string   // mailbox whose open sessions end once the new configuration is live (password reset)
}

// mailUsageTimeout bounds one usage measurement (all domains together).
var mailUsageTimeout = 60 * time.Second

// mailUsageMu lets only one usage measurement run at a time; a second request is refused instead of piling up du runs.
var mailUsageMu sync.Mutex

// mailUsage measures each mailbox with du. It runs outside the agent lock (backups, databases, cron and the rest are
// not held up while du walks large mailboxes) and with a time limit; the state is only read, never written.
func (l *Linux) mailUsage() (sites.MailResult, error) {
	ctx := context.Background()
	if !mailUsageMu.TryLock() {
		return sites.MailResult{}, fmt.Errorf("kullanım zaten ölçülüyor; biraz sonra yeniden deneyin")
	}
	defer mailUsageMu.Unlock()
	st := func() mState { // panic-safe: the agent lock is released even if the state read panics
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.mailLoad(ctx)
	}()
	if st.Hostname == "" {
		return sites.MailResult{}, fmt.Errorf("önce e-posta kurulumunu yapın")
	}
	out := mailExtOut{usageOn: true, usage: map[string]int64{}}
	dctx, cancel := context.WithTimeout(ctx, mailUsageTimeout)
	defer cancel()
	for _, d := range st.Domains {
		// one du per domain: every first-level directory is a mailbox
		txt, _ := l.H.Run(dctx, "", "du", "-b", "--max-depth=1", "--", vmailRoot+"/"+d.Name)
		if dctx.Err() != nil {
			return sites.MailResult{}, fmt.Errorf("kullanım ölçümü zaman sınırını aştı (%d sn; kutular çok büyük olabilir)", int(mailUsageTimeout/time.Second))
		}
		for _, ln := range strings.Split(txt, "\n") {
			n, path, ok := strings.Cut(strings.TrimSpace(ln), "\t")
			dir, local := path, ""
			if i := strings.LastIndex(path, "/"); i >= 0 {
				dir, local = path[:i], path[i+1:]
			}
			if v, e := strconv.ParseInt(n, 10, 64); ok && e == nil && dir == vmailRoot+"/"+d.Name && d.box(local) != nil {
				out.usage[local+"@"+d.Name] = v
			}
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	st = l.mailLoad(ctx) // a mailbox may have been added or removed while du ran
	res := l.mailResult(ctx, st, nil)
	out.fillUsage(&res)
	return res, nil
}

func (o *mailExtOut) fillUsage(res *sites.MailResult) {
	if !o.usageOn {
		return
	}
	for i := range res.Domains {
		for j := range res.Domains[i].Boxes {
			b := &res.Domains[i].Boxes[j]
			n := o.usage[b.Address]
			b.UsedBytes = &n
		}
	}
}

func mailBoxInfo(b mBox, domain string) sites.MailBox {
	mb := sites.MailBox{Address: b.Local + "@" + domain, QuotaMB: b.QuotaMB}
	if len(b.Fwd) > 0 {
		mb.Forward = &sites.MailForward{Dests: append([]string{}, b.Fwd...), KeepCopy: b.KeepCopy}
	}
	if b.Auto != nil {
		a := &sites.MailAuto{Subject: b.Auto.Subject, Body: b.Auto.Body, Until: b.Auto.Until, Days: b.Auto.Days}
		a.Expired = a.Until != "" && a.Until < time.Now().UTC().Format("2006-01-02")
		mb.Auto = a
	}
	return mb
}

func (d *mDom) box(local string) *mBox {
	for i := range d.Boxes {
		if d.Boxes[i].Local == local {
			return &d.Boxes[i]
		}
	}
	return nil
}

func (l *Linux) mailExt(ctx context.Context, st *mState, op sites.MailOp, domain string, add func(string), out *mailExtOut) error {
	d := st.dom(domain)
	if d == nil {
		return fmt.Errorf("alan adı bulunamadı")
	}
	if err := sites.ValidMailLocal(op.Local); err != nil {
		return err
	}
	b := d.box(op.Local)
	if b == nil {
		return fmt.Errorf("posta kutusu bulunamadı")
	}
	self := b.Local + "@" + d.Name
	switch op.Op {
	case "box_quota":
		if err := sites.ValidMailQuota(op.QuotaMB); err != nil {
			return err
		}
		b.QuotaMB = op.QuotaMB
		if op.QuotaMB == 0 {
			add("kota kaldırıldı (sınırsız)")
		} else {
			add("kota " + strconv.Itoa(op.QuotaMB) + " MB olarak ayarlandı")
		}
	case "box_reset":
		pw, err := genMailPassword()
		if err != nil {
			return err
		}
		h, err := bcrypt.GenerateFromPassword([]byte(pw), 12)
		if err != nil {
			return err
		}
		b.Hash = string(h)
		out.password = pw
		out.kick = self // Mail() ends open sessions after the new hash is written and Dovecot reloaded
		add("parola sıfırlandı; açık oturumlar kapatıldı. Yeni parola yalnızca bu yanıtta görünür")
	case "fwd_set":
		dests, err := sites.ValidMailForwards(op.Dests, self)
		if err != nil {
			return err
		}
		if st.fwdLoops(self, dests) {
			return fmt.Errorf("bu yönlendirme bir döngü oluşturur (hedeflerden biri sonunda bu kutuya geri yönleniyor)")
		}
		b.Fwd, b.KeepCopy = dests, op.KeepCopy
		add("yönlendirme kaydedildi (" + strconv.Itoa(len(dests)) + " hedef)")
		if !op.KeepCopy {
			add("kopya kutuda tutulmuyor: gelen posta yalnızca hedef adreslere gider")
			if b.Auto != nil {
				add("uyarı: kutuya posta ulaşmadığı için otomatik yanıt çalışmaz; \"kopyayı sakla\" seçin ya da yanıtı kapatın")
			}
		}
	case "fwd_del":
		if len(b.Fwd) == 0 {
			return fmt.Errorf("bu kutuda yönlendirme yok")
		}
		b.Fwd, b.KeepCopy = nil, false
		add("yönlendirme kaldırıldı")
	case "auto_set":
		sub, body, until, days, err := sites.ValidMailAuto(op.Subject, op.Body, op.Until, op.Days, time.Now())
		if err != nil {
			return err
		}
		na := &mAuto{Subject: sub, Body: body, Until: until, Days: days}
		if err := l.sieveEnsure(ctx, st, add); err != nil {
			return err
		}
		if err := l.sieveCheck(ctx, sieveScript(d, b.Local, na)); err != nil {
			return fmt.Errorf("otomatik yanıt betiği geçersiz: %s", shortErr(err))
		}
		b.Auto = na
		add("otomatik yanıt kaydedildi")
		if len(b.Fwd) > 0 && !b.KeepCopy {
			add("uyarı: bu kutu yönlendirme yapıyor ve kopya tutmuyor; posta kutuya ulaşmadığı için yanıt gitmez")
		}
	case "auto_del":
		if b.Auto == nil {
			return fmt.Errorf("bu kutuda otomatik yanıt yok")
		}
		b.Auto = nil
		out.cleanup = append(out.cleanup, vmailRoot+"/"+d.Name+"/"+b.Local+"/"+sieveHomeScript)
		add("otomatik yanıt kapatıldı")
	default:
		return fmt.Errorf("bilinmeyen işlem")
	}
	return nil
}

func genMailPassword() (string, error) {
	var sb strings.Builder
	max := big.NewInt(int64(len(pwAlphabet)))
	for i := 0; i < 20; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		sb.WriteByte(pwAlphabet[n.Int64()])
	}
	return sb.String(), nil
}

// next returns where mail for addr goes on this server (empty = external or a real mailbox without a forwarder).
func (s *mState) next(addr string) []string {
	local, dom, ok := strings.Cut(addr, "@")
	if !ok {
		return nil
	}
	d := s.dom(dom)
	if d == nil {
		return nil
	}
	if b := d.box(local); b != nil {
		return b.Fwd
	}
	for _, a := range d.Aliases {
		if a.Local == local {
			return []string{a.Dest}
		}
	}
	for _, a := range d.Aliases {
		if a.Local == "*" {
			return []string{a.Dest}
		}
	}
	return nil
}

// fwdLoops reports whether any of dests leads (through forwarders, aliases and catch-alls) back to self.
func (s *mState) fwdLoops(self string, dests []string) bool {
	seen := map[string]bool{}
	var walk func(a string, depth int) bool
	walk = func(a string, depth int) bool {
		a = strings.ToLower(a)
		if a == self {
			return true
		}
		if seen[a] || depth > 20 {
			return false
		}
		seen[a] = true
		for _, n := range s.next(a) {
			if walk(n, depth+1) {
				return true
			}
		}
		return false
	}
	for _, d := range dests {
		if walk(d, 0) {
			return true
		}
	}
	return false
}

// cycleFrom reports whether mail for addr runs into a circle (an address it already passed) on this server. An address
// that maps to itself ends the expansion, as in Postfix (a pinned mailbox, a catch-all to an unknown name).
func (s *mState) cycleFrom(addr string) bool {
	onPath, done := map[string]bool{}, map[string]bool{}
	var walk func(a string, depth int) bool
	walk = func(a string, depth int) bool {
		a = strings.ToLower(a)
		if onPath[a] {
			return true
		}
		if done[a] || depth > 20 {
			return false
		}
		onPath[a] = true
		for _, n := range s.next(a) {
			if strings.EqualFold(n, a) {
				continue
			}
			if walk(n, depth+1) {
				return true
			}
		}
		onPath[a] = false
		done[a] = true
		return false
	}
	return walk(addr, 0)
}

// loopAddrs lists the forwarding mailboxes and aliases (catch-alls as "*@domain") whose mail circles. alias_add compares
// it before and after: fwd_set checks loops through the mailbox itself, but an alias or catch-all added later can close a
// circle through a forwarder that was fine when it was saved.
func (s *mState) loopAddrs() map[string]bool {
	out := map[string]bool{}
	for _, d := range s.Domains {
		for _, b := range d.Boxes {
			if a := b.Local + "@" + d.Name; len(b.Fwd) > 0 && s.cycleFrom(a) {
				out[a] = true
			}
		}
		for _, al := range d.Aliases {
			if a := al.Local + "@" + d.Name; s.cycleFrom(a) {
				out[a] = true
			}
		}
	}
	return out
}

func (s *mState) sortedLoopAddrs() []string {
	m := s.loopAddrs()
	out := make([]string, 0, len(m))
	for a := range m {
		out = append(out, a)
	}
	sort.Strings(out)
	return out
}

// sieveEnsure installs Pigeonhole the first time an auto reply is asked for and flags it in the state; mailRender then
// adds the sieve plugin to dovecot.conf.
func (l *Linux) sieveEnsure(ctx context.Context, st *mState, add func(string)) error {
	if st.Sieve {
		return nil
	}
	if rhelFamily {
		if _, e := l.H.Run(ctx, "", "rpm", "-q", "dovecot-pigeonhole"); e != nil {
			if e := l.pkgInstall(ctx, "dovecot-pigeonhole"); e != nil {
				return fmt.Errorf("dovecot-pigeonhole kurulamadı: %s", shortErr(e))
			}
			add("dovecot-pigeonhole (sieve) kuruldu")
		}
		st.Sieve = true
		return nil
	}
	if _, e := l.H.Run(ctx, "", "dpkg", "-s", "dovecot-sieve"); e != nil {
		if _, e := l.H.Run(ctx, "", "env", "DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_SUSPEND=1", "apt-get", "-o", "DPkg::Lock::Timeout=120", "install", "-y", "dovecot-sieve"); e != nil {
			return fmt.Errorf("dovecot-sieve kurulamadı: %s", shortErr(e))
		}
		add("dovecot-sieve kuruldu")
	}
	st.Sieve = true
	return nil
}

// sieveCheck compiles the script with sievec before it is activated, so a bad script never reaches a mailbox.
func (l *Linux) sieveCheck(ctx context.Context, script string) error {
	if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0700", "-o", "root", "-g", "root", mailStateDir); e != nil {
		return e
	}
	tmp := mailStateDir + "/check.sieve"
	if e := l.H.WriteFile(tmp, []byte(script), 0o600); e != nil {
		return e
	}
	defer func() { _ = l.H.Remove(tmp); _ = l.H.Remove(tmp + "c") }()
	_, e := l.H.Run(ctx, "", "sievec", tmp, tmp+"c")
	return e
}

func sieveQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// sieveScript builds the vacation script from validated fields only. Mail sent to an alias that points at this mailbox
// counts as addressed to it (:addresses), otherwise Pigeonhole would stay silent for it.
func sieveScript(d *mDom, local string, a *mAuto) string {
	addrs := []string{local + "@" + d.Name}
	for _, al := range d.Aliases {
		if strings.EqualFold(al.Dest, local+"@"+d.Name) && al.Local != "*" {
			addrs = append(addrs, al.Local+"@"+d.Name)
		}
	}
	for i := range addrs {
		addrs[i] = sieveQuote(addrs[i])
	}
	vac := "vacation :days " + strconv.Itoa(a.Days) + " :subject " + sieveQuote(a.Subject) + " :addresses [" + strings.Join(addrs, ", ") + "] " + sieveQuote(a.Body) + ";\n"
	if a.Until == "" {
		return "# bektOS otomatik yanıt; elle değiştirmeyin.\nrequire [\"vacation\"];\n" + vac
	}
	// :zone "+0000": the last day is a UTC date (ValidMailAuto, Expired); without it Sieve uses the server's local time zone
	return "# bektOS otomatik yanıt; elle değiştirmeyin.\nrequire [\"vacation\", \"date\", \"relational\"];\n" +
		"if currentdate :zone \"+0000\" :value \"le\" \"date\" " + sieveQuote(a.Until) + " {\n  " + vac + "}\n"
}

// newSieveScripts lists the auto reply scripts cur has and old does not (the mailbox had no auto reply): putting
// old back must remove them, since rendering old only rewrites the scripts old itself has.
func newSieveScripts(old, cur mState) []string {
	var out []string
	for _, d := range cur.Domains {
		od := old.dom(d.Name)
		for _, b := range d.Boxes {
			if b.Auto == nil {
				continue
			}
			if od != nil {
				if ob := od.box(b.Local); ob != nil && ob.Auto != nil {
					continue
				}
			}
			out = append(out, vmailRoot+"/"+d.Name+"/"+b.Local+"/"+sieveHomeScript)
		}
	}
	return out
}

func (l *Linux) dovecotHasQuota(ctx context.Context) bool {
	out, e := l.H.Run(ctx, "", "cat", "--", dcConf)
	return e == nil && strings.Contains(out, "quota = maildir")
}

func (l *Linux) sieveWrite(ctx context.Context, home, script string) error {
	if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0700", "-o", "vmail", "-g", "vmail", home); e != nil {
		return e
	}
	path := home + "/" + sieveHomeScript
	if e := l.H.WriteFile(path, []byte(script), 0o600); e != nil {
		return e
	}
	_, e := l.H.Run(ctx, "", "chown", "vmail:vmail", path)
	return e
}
