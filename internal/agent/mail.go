package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/bektos/bektos/internal/sites"
)

const (
	mailStateDir = "/var/lib/bektos/mail"       // root-only subdirectory; /var/lib/bektos itself belongs to the panel user
	mailState    = mailStateDir + "/state.json" // the source of truth, including password hashes
	mailTLSDir   = "/etc/bektos/mailtls"
	vmailRoot    = "/var/vmail"
	pfVDomains   = "/etc/postfix/bektos_vdomains"
	pfVMailbox   = "/etc/postfix/bektos_vmailbox"
	pfVAlias     = "/etc/postfix/bektos_valias"
	pfSenderMap  = "/etc/postfix/bektos_sendermap" // MAIL FROM address -> SASL login names allowed to use it
	dcUsers      = "/etc/dovecot/bektos-users"
	dcConf       = "/etc/dovecot/dovecot.conf"
	dkimDir      = "/etc/opendkim"
	dkimSelector = "bektos"
	mailCertCron = "/etc/cron.d/bektos-mailcert"
)

var mailPorts = []int{25, 587, 993}

// certWait is how long to wait between looks for the freshly requested certificate (15 looks).
var certWait = 2 * time.Second

type mBox struct {
	Local, Hash string
	QuotaMB     int      `json:",omitempty"` // 0 = unlimited
	Fwd         []string `json:",omitempty"` // forwarding targets (mailx.go)
	KeepCopy    bool     `json:",omitempty"` // forwarded mail is also kept in the mailbox
	Auto        *mAuto   `json:",omitempty"` // auto reply (Sieve vacation)
}
type mAlias struct{ Local, Dest string }
type mDom struct {
	Name    string
	Boxes   []mBox
	Aliases []mAlias
}
type mState struct {
	Hostname string
	TLS      string
	Sieve    bool `json:",omitempty"` // dovecot-sieve installed and the plugin enabled in dovecot.conf
	Domains  []mDom
}

func (s *mState) dom(name string) *mDom {
	for i := range s.Domains {
		if s.Domains[i].Name == name {
			return &s.Domains[i]
		}
	}
	return nil
}

func (l *Linux) mailLoad(ctx context.Context) mState {
	var st mState
	if out, e := l.H.Run(ctx, "", "cat", "--", mailState); e == nil {
		_ = json.Unmarshal([]byte(out), &st)
	}
	return st
}

func (l *Linux) mailSave(ctx context.Context, st mState) error {
	if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0700", "-o", "root", "-g", "root", mailStateDir); e != nil {
		return e
	}
	b, _ := json.Marshal(st)
	return l.H.WriteFile(mailState, b, 0o600)
}

func (l *Linux) mailInstalled(ctx context.Context) bool {
	for _, p := range []string{"/usr/sbin/postfix", "/usr/sbin/dovecot", "/usr/sbin/opendkim"} {
		if _, e := l.H.Run(ctx, "", "test", "-x", p); e != nil {
			return false
		}
	}
	return true
}

// Mail manages mail domains, mailboxes and aliases (Postfix + Dovecot + OpenDKIM). Everything the admin can
// change lives in one root-only JSON; the daemons' map files are regenerated from it, never edited by hand.
func (l *Linux) Mail(op sites.MailOp) (res sites.MailResult, err error) {
	if op.Op == "usage" { // du can be slow: it must not hold the agent lock (mailx.go)
		return l.mailUsage()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	ctx := context.Background()
	add := func(m string) { res.Steps = append(res.Steps, m) }
	st := l.mailLoad(ctx)
	prev, _ := json.Marshal(st) // to put the old state back when the daemons refuse the new one
	var ext mailExtOut
	// Data (maildirs, DKIM keys) is removed only after the new state is saved and the daemons accepted it: a failed save
	// or render used to leave a mailbox in the state whose messages were already gone.
	var purge []string

	var domain string
	if op.Domain != "" {
		if domain, err = sites.ValidateDomain(op.Domain); err != nil {
			return res, err
		}
	}
	needReady := func() error {
		if st.Hostname == "" {
			return fmt.Errorf("önce e-posta kurulumunu yapın")
		}
		return nil
	}

	switch op.Op {
	case "status":
	case "box_quota", "box_reset", "fwd_set", "fwd_del", "auto_set", "auto_del":
		if err = needReady(); err != nil {
			return res, err
		}
		if err = l.mailExt(ctx, &st, op, domain, add, &ext); err != nil {
			return res, err
		}
	case "webmail_enable", "webmail_disable":
		if err = needReady(); err != nil {
			return res, err
		}
		if err = l.webmail(ctx, st, op.Op == "webmail_enable", add); err != nil {
			return res, err
		}
	case "setup":
		if err = l.mailSetup(ctx, &st, op.Hostname, add); err != nil {
			return res, err
		}
	case "domain_add":
		if err = needReady(); err != nil {
			return res, err
		}
		if st.dom(domain) != nil {
			return res, fmt.Errorf("bu alan adı zaten ekli")
		}
		if len(st.Domains) >= sites.MaxMailDomains {
			return res, fmt.Errorf("en fazla %d alan adı", sites.MaxMailDomains)
		}
		if e := l.dkimKey(ctx, domain); e != nil {
			return res, fmt.Errorf("DKIM anahtarı üretilemedi: %s", shortErr(e))
		}
		st.Domains = append(st.Domains, mDom{Name: domain})
		add("alan adı eklendi, DKIM anahtarı üretildi")
	case "domain_del":
		if st.dom(domain) == nil {
			return res, fmt.Errorf("alan adı bulunamadı")
		}
		var keep []mDom
		for _, d := range st.Domains {
			if d.Name != domain {
				keep = append(keep, d)
			}
		}
		st.Domains = keep
		purge = append(purge, vmailRoot+"/"+domain, dkimDir+"/keys/"+domain)
		add("alan adı ve tüm posta kutuları silindi")
	case "box_add", "box_pass":
		d := st.dom(domain)
		if d == nil {
			return res, fmt.Errorf("alan adı bulunamadı")
		}
		if err = sites.ValidMailLocal(op.Local); err != nil {
			return res, err
		}
		if err = sites.ValidMailPassword(op.Password); err != nil {
			return res, err
		}
		h, e := bcrypt.GenerateFromPassword([]byte(op.Password), 12)
		if e != nil {
			return res, e
		}
		idx := -1
		for i, b := range d.Boxes {
			if b.Local == op.Local {
				idx = i
			}
		}
		if op.Op == "box_add" {
			if idx >= 0 {
				return res, fmt.Errorf("bu posta kutusu zaten var")
			}
			for _, a := range d.Aliases {
				if a.Local == op.Local {
					return res, fmt.Errorf("bu adla bir takma ad var")
				}
			}
			n := 0
			for _, x := range st.Domains {
				n += len(x.Boxes)
			}
			if n >= sites.MaxMailBoxes {
				return res, fmt.Errorf("en fazla %d posta kutusu", sites.MaxMailBoxes)
			}
			if err = sites.ValidMailQuota(op.QuotaMB); err != nil {
				return res, err
			}
			d.Boxes = append(d.Boxes, mBox{Local: op.Local, Hash: string(h), QuotaMB: op.QuotaMB})
			add("posta kutusu oluşturuldu")
		} else {
			if idx < 0 {
				return res, fmt.Errorf("posta kutusu bulunamadı")
			}
			d.Boxes[idx].Hash = string(h)
			add("parola değiştirildi")
		}
	case "box_del":
		d := st.dom(domain)
		if d == nil || ValidLocalIdx(d, op.Local) < 0 {
			return res, fmt.Errorf("posta kutusu bulunamadı")
		}
		loopsBefore := st.loopAddrs()
		var keep []mBox
		for _, b := range d.Boxes {
			if b.Local != op.Local {
				keep = append(keep, b)
			}
		}
		d.Boxes = keep
		// the address now resolves through aliases / the catch-all: that must not close a circle with a forwarder
		if a := newLoop(loopsBefore, st); a != "" {
			return res, fmt.Errorf("bu kutuyu silmek bir yönlendirme döngüsü oluşturur (%s sonunda kendisine geri yönleniyor): önce o yönlendirmeyi değiştirin", a)
		}
		purge = append(purge, vmailRoot+"/"+domain+"/"+op.Local) // takes the auto reply script with it
		add("posta kutusu ve içindeki iletiler silindi")
	case "alias_add":
		d := st.dom(domain)
		if d == nil {
			return res, fmt.Errorf("alan adı bulunamadı")
		}
		if op.Local != "*" { // "*" = catch-all: mail to any address without a mailbox or alias
			err = sites.ValidMailLocal(op.Local)
		}
		if err != nil {
			return res, err
		}
		if err = sites.ValidMailDest(op.Dest); err != nil {
			return res, err
		}
		for _, b := range d.Boxes {
			if b.Local == op.Local {
				return res, fmt.Errorf("bu adla bir posta kutusu var")
			}
		}
		for _, a := range d.Aliases {
			if a.Local == op.Local {
				return res, fmt.Errorf("bu takma ad zaten var")
			}
		}
		if len(d.Aliases) >= 200 {
			return res, fmt.Errorf("en fazla 200 takma ad")
		}
		// a forwarder may already point at this address (or, for a catch-all, at an address without a mailbox):
		// the new alias must not close a circle through it (mailx.go)
		loopsBefore := st.loopAddrs()
		d.Aliases = append(d.Aliases, mAlias{op.Local, op.Dest})
		for _, a := range st.sortedLoopAddrs() {
			if !loopsBefore[a] {
				return res, fmt.Errorf("bu takma ad bir yönlendirme döngüsü oluşturur (%s sonunda kendisine geri yönleniyor)", a)
			}
		}
		add("takma ad eklendi")
	case "alias_del":
		d := st.dom(domain)
		if d == nil {
			return res, fmt.Errorf("alan adı bulunamadı")
		}
		loopsBefore := st.loopAddrs()
		var keep []mAlias
		for _, a := range d.Aliases {
			if a.Local != op.Local {
				keep = append(keep, a)
			}
		}
		if len(keep) == len(d.Aliases) {
			return res, fmt.Errorf("takma ad bulunamadı")
		}
		d.Aliases = keep
		// without this alias the address falls through to the catch-all, which may lead back into a forwarder
		if a := newLoop(loopsBefore, st); a != "" {
			return res, fmt.Errorf("bu takma adı silmek bir yönlendirme döngüsü oluşturur (%s sonunda kendisine geri yönleniyor): önce o yönlendirmeyi değiştirin", a)
		}
		add("takma ad silindi")
	default:
		return res, fmt.Errorf("bilinmeyen işlem")
	}

	if op.Op != "status" && op.Op != "setup" {
		if err = l.mailSave(ctx, st); err != nil {
			return res, err
		}
		if err = l.mailRender(ctx, st); err != nil {
			// every operation is undone completely: nothing has been deleted yet (purge runs below)
			var old mState
			if json.Unmarshal(prev, &old) == nil {
				// re-rendering the old state only rewrites the scripts it has; one written now for a mailbox
				// that had no auto reply would stay active, so it goes first
				for _, p := range newSieveScripts(old, st) {
					_ = l.H.Remove(p)
				}
				_ = l.mailSave(ctx, old)
				_ = l.mailRender(ctx, old)
			}
			return res, fmt.Errorf("posta ayarları yazılamadı: %s", shortErr(err))
		}
		for _, p := range ext.cleanup {
			_ = l.H.Remove(p)
		}
		if len(purge) > 0 { // the state no longer refers to it: now the data can go
			if _, e := l.H.Run(ctx, "", "rm", append([]string{"-rf", "--"}, purge...)...); e != nil {
				add("UYARI: posta verisi tamamen silinemedi (" + shortErr(e) + "); " + strings.Join(purge, ", ") + " elle silinmeli")
			}
		}
		if ext.kick != "" { // only now is the new hash live; an earlier kick let a client log in again with the old password
			_, _ = l.H.Run(ctx, "", "doveadm", "kick", ext.kick) // best effort (nothing to kick is fine)
		}
	}
	out := l.mailResult(ctx, st, res.Steps)
	out.Password = ext.password
	ext.fillUsage(&out)
	return out, nil
}

// newLoop returns the first forwarding address whose mail circles in st but did not before (before = st.loopAddrs()
// taken ahead of the change), "" when the change closed no circle.
func newLoop(before map[string]bool, st mState) string {
	for _, a := range st.sortedLoopAddrs() {
		if !before[a] {
			return a
		}
	}
	return ""
}

func ValidLocalIdx(d *mDom, local string) int {
	for i, b := range d.Boxes {
		if b.Local == local {
			return i
		}
	}
	return -1
}

func (l *Linux) mailResult(ctx context.Context, st mState, steps []string) sites.MailResult {
	res := sites.MailResult{Installed: l.mailInstalled(ctx), Ready: st.Hostname != "", Hostname: st.Hostname, TLS: st.TLS, Ports: mailPorts, Steps: steps, Domains: []sites.MailDomain{},
		Quota: st.Hostname != "" && l.dovecotHasQuota(ctx), Sieve: st.Sieve}
	res.Webmail = l.webmailOn(ctx, st.Hostname)
	for _, d := range st.Domains {
		md := sites.MailDomain{Name: d.Name, Boxes: []sites.MailBox{}, Aliases: []sites.MailAlias{}}
		for _, b := range d.Boxes {
			md.Boxes = append(md.Boxes, mailBoxInfo(b, d.Name))
		}
		for _, a := range d.Aliases {
			md.Aliases = append(md.Aliases, sites.MailAlias{Address: a.Local + "@" + d.Name, Dest: a.Dest})
		}
		md.Records = l.mailRecords(ctx, st.Hostname, d.Name)
		res.Domains = append(res.Domains, md)
	}
	return res
}

var dkimPartRe = regexp.MustCompile(`"([^"]*)"`)

func (l *Linux) mailRecords(ctx context.Context, host, domain string) []sites.MailRecord {
	prio := 10
	recs := []sites.MailRecord{
		{Type: "MX", Name: domain, Content: host, Priority: &prio, Note: "gelen postanın bu sunucuya gelmesi için"},
		{Type: "TXT", Name: domain, Content: "v=spf1 mx -all", Note: "SPF: yalnızca bu sunucu bu alan adı adına posta gönderebilir"},
		{Type: "TXT", Name: "_dmarc." + domain, Content: "v=DMARC1; p=none; rua=mailto:postmaster@" + domain, Note: "DMARC: önce izleme modu (p=none); her şey yolundaysa p=quarantine yapın"},
	}
	if out, e := l.H.Run(ctx, "", "cat", "--", dkimDir+"/keys/"+domain+"/"+dkimSelector+".txt"); e == nil {
		var v strings.Builder
		for _, m := range dkimPartRe.FindAllStringSubmatch(out, -1) {
			v.WriteString(m[1])
		}
		if v.Len() > 0 {
			recs = append(recs, sites.MailRecord{Type: "TXT", Name: dkimSelector + "._domainkey." + domain, Content: v.String(), Note: "DKIM: giden postaya imza atar"})
		}
	}
	if host == domain || strings.HasSuffix(host, "."+domain) {
		recs = append(recs, sites.MailRecord{Type: "A", Name: host, Content: "", Note: "posta sunucusunun adı bu sunucunun IP adresine işaret etmeli"})
	}
	return recs
}

func (l *Linux) dkimKey(ctx context.Context, domain string) error {
	dir := dkimDir + "/keys/" + domain
	if _, e := l.H.Run(ctx, "", "test", "-f", dir+"/"+dkimSelector+".private"); e == nil {
		return nil
	}
	if rhelFamily { // RHEL paketi keys/ dizinini root:root 0750 oluşturur; opendkim içine giremez
		if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0750", "-o", "opendkim", "-g", "opendkim", dkimDir+"/keys"); e != nil {
			return e
		}
	}
	if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0750", "-o", "opendkim", "-g", "opendkim", dir); e != nil {
		return e
	}
	if _, e := l.H.Run(ctx, "", "opendkim-genkey", "-b", "2048", "-d", domain, "-s", dkimSelector, "-D", dir); e != nil {
		return e
	}
	if _, e := l.H.Run(ctx, "", "chown", "-R", "opendkim:opendkim", dir); e != nil {
		return e
	}
	_, e := l.H.Run(ctx, "", "chmod", "0600", dir+"/"+dkimSelector+".private")
	dkimLabel(dkimDir)
	return e
}

// mailSenderMap builds the submission "who may send as which address" map: a mailbox owns its own address, and an
// alias (or the domain catch-all, "@domain") is owned by the mailboxes it points at. Anything not listed here is
// refused on port 587, so one customer's mailbox cannot send DKIM-signed mail as another domain (or another mailbox).
func mailSenderMap(doms []mDom) string {
	boxes := map[string]bool{}
	for _, d := range doms {
		for _, b := range d.Boxes {
			boxes[strings.ToLower(b.Local+"@"+d.Name)] = true
		}
	}
	owners := map[string][]string{}
	add := func(key, login string) {
		for _, o := range owners[key] {
			if o == login {
				return
			}
		}
		owners[key] = append(owners[key], login)
	}
	for _, d := range doms {
		for _, b := range d.Boxes {
			a := strings.ToLower(b.Local + "@" + d.Name)
			add(a, a)
		}
		for _, al := range d.Aliases {
			key := strings.ToLower(al.Local + "@" + d.Name)
			if al.Local == "*" {
				key = "@" + strings.ToLower(d.Name)
			}
			if dest := strings.ToLower(strings.TrimSpace(al.Dest)); boxes[dest] { // an alias to an outside address has no owner here
				add(key, dest)
			}
		}
	}
	keys := make([]string, 0, len(owners))
	for k := range owners {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for _, k := range keys {
		sort.Strings(owners[k])
		fmt.Fprintf(&sb, "%s %s\n", k, strings.Join(owners[k], ", "))
	}
	return sb.String()
}

// mailPolicy applies the abuse limits. Idempotent, so it also upgrades installs set up before it existed:
//   - submission: the logged-in mailbox must own the MAIL FROM address (pfSenderMap);
//   - main.cf: per-client message/recipient rate limits, and "mynetworks" is no longer exempt from them, so PHP code
//     that talks to 127.0.0.1:25 (which is DKIM-signed for every hosted domain) cannot send unlimited mail.
func (l *Linux) mailPolicy(ctx context.Context) error {
	if _, e := l.H.Run(ctx, "", "postconf", mailPolicyMain...); e != nil {
		return e
	}
	if _, e := l.H.Run(ctx, "", "postconf", mailPolicySubmission()...); e != nil {
		return e
	}
	// local sending (PHP mail() / sendmail) bypasses smtpd, so the limits above never see it: per-user wrapper.
	// Best effort here (the setup reports a failure as a warning); an older install gets it on its next change.
	_ = l.mailLocalLimit(ctx)
	return nil
}

var mailPolicyMain = []string{"-e",
	"smtpd_client_message_rate_limit=100", "smtpd_client_recipient_rate_limit=300", "smtpd_client_event_limit_exceptions="}

func mailPolicySubmission() []string {
	return []string{"-P",
		"submission/inet/smtpd_sender_login_maps=" + pfMapType() + ":" + pfSenderMap,
		"submission/inet/smtpd_sender_restrictions=reject_sender_login_mismatch,permit_sasl_authenticated"}
}

// mailRender regenerates every map file from the state and reloads the daemons.
func (l *Linux) mailRender(ctx context.Context, st mState) error {
	var vd, vm, va, users, kt, sg strings.Builder
	doms := append([]mDom(nil), st.Domains...)
	sort.Slice(doms, func(i, j int) bool { return doms[i].Name < doms[j].Name })
	for _, d := range doms {
		fmt.Fprintf(&vd, "%s OK\n", d.Name)
		for _, b := range d.Boxes {
			fmt.Fprintf(&vm, "%s@%s %s/%s/\n", b.Local, d.Name, d.Name, b.Local)
			// passwd-file fields: user:password:uid:gid:gecos:home:shell:extra; the extra field carries the quota rule
			fmt.Fprintf(&users, "%s@%s:{BLF-CRYPT}%s%s\n", b.Local, d.Name, b.Hash, userdbExtra(b))
		}
		catchAll := false
		for _, a := range d.Aliases {
			if a.Local == "*" {
				catchAll = true
			}
		}
		if catchAll { // a domain-wide alias would otherwise swallow real mailboxes: pin each to itself first
			for _, bx := range d.Boxes {
				if len(bx.Fwd) == 0 {
					fmt.Fprintf(&va, "%[1]s@%[2]s %[1]s@%[2]s\n", bx.Local, d.Name)
				}
			}
		}
		for _, bx := range d.Boxes { // forwarders: the mailbox's own address first when a copy stays
			if len(bx.Fwd) > 0 {
				targets := bx.Fwd
				if bx.KeepCopy {
					targets = append([]string{bx.Local + "@" + d.Name}, bx.Fwd...)
				}
				fmt.Fprintf(&va, "%s@%s %s\n", bx.Local, d.Name, strings.Join(targets, ", "))
			}
		}
		for _, a := range d.Aliases {
			if a.Local == "*" {
				fmt.Fprintf(&va, "@%s %s\n", d.Name, a.Dest)
				continue
			}
			fmt.Fprintf(&va, "%s@%s %s\n", a.Local, d.Name, a.Dest)
		}
		fmt.Fprintf(&kt, "%[2]s._domainkey.%[1]s %[1]s:%[2]s:%[3]s/keys/%[1]s/%[2]s.private\n", d.Name, dkimSelector, dkimDir)
		fmt.Fprintf(&sg, "*@%s %s._domainkey.%s\n", d.Name, dkimSelector, d.Name)
	}
	files := []struct {
		path, data string
		mode       uint32
	}{
		{pfVDomains, vd.String(), 0o644}, {pfVMailbox, vm.String(), 0o644}, {pfVAlias, va.String(), 0o644},
		{pfSenderMap, mailSenderMap(doms), 0o644},
		{dcUsers, users.String(), 0o640}, {dkimDir + "/KeyTable", kt.String(), 0o644}, {dkimDir + "/SigningTable", sg.String(), 0o644},
	}
	// dovecot.conf is generated from the state too (quota plugin, per-user quota rule, Sieve); an older install gets
	// upgraded the first time anything changes. The previous file is put back if the new one does not validate.
	wantConf := dovecotConf(st.Hostname, st.Sieve)
	oldConf, confErr := l.H.Run(ctx, "", "cat", "--", dcConf)
	// Run trims what cat prints, the generated text ends with a newline: compare trimmed or dovecot restarts on every change.
	confChanged := st.Hostname != "" && (confErr != nil || !sameDropIn(oldConf, wantConf))
	if confChanged {
		files = append(files, struct {
			path, data string
			mode       uint32
		}{dcConf, wantConf, 0o644})
	}
	for _, f := range files {
		if e := l.H.WriteFile(f.path, []byte(f.data), osMode(f.mode)); e != nil {
			return e
		}
	}
	restoreConf := func() {
		if confChanged && confErr == nil {
			_ = l.H.WriteFile(dcConf, []byte(oldConf), 0o644)
		}
	}
	if _, e := l.H.Run(ctx, "", "chown", "root:dovecot", dcUsers); e != nil { // the auth process runs as dovecot
		return e
	}
	for _, p := range []string{pfVDomains, pfVMailbox, pfVAlias, pfSenderMap} {
		if _, e := l.H.Run(ctx, "", "postmap", pfMapType()+":"+p); e != nil {
			return e
		}
	}
	if e := l.mailPolicy(ctx); e != nil {
		restoreConf()
		return fmt.Errorf("postfix sınırları uygulanamadı: %w", e)
	}
	for _, d := range doms {
		_, _ = l.H.Run(ctx, "", "install", "-d", "-m", "0700", "-o", "vmail", "-g", "vmail", vmailRoot+"/"+d.Name)
		if st.Sieve {
			for _, b := range d.Boxes {
				if b.Auto == nil {
					continue
				}
				if e := l.sieveWrite(ctx, vmailRoot+"/"+d.Name+"/"+b.Local, sieveScript(&d, b.Local, b.Auto)); e != nil {
					restoreConf()
					return fmt.Errorf("otomatik yanıt yazılamadı (%s@%s): %w", b.Local, d.Name, e)
				}
			}
		}
	}
	// a reload with a broken config "succeeds" while the daemon keeps the old one, so check first
	if _, e := l.H.Run(ctx, "", "doveconf", "-n"); e != nil {
		restoreConf()
		return fmt.Errorf("dovecot ayarı geçersiz: %w", e)
	}
	if _, e := l.H.Run(ctx, "", "postfix", "check"); e != nil {
		restoreConf()
		return fmt.Errorf("postfix ayarı geçersiz: %w", e)
	}
	for _, u := range []string{"postfix", "dovecot", "opendkim"} {
		verb := "reload-or-restart"
		if u == "dovecot" && confChanged {
			verb = "restart" // new plugins and a new userdb are not picked up by a reload
		}
		if _, e := l.H.Run(ctx, "", "systemctl", verb, u); e != nil {
			return fmt.Errorf("%s yeniden yüklenemedi: %w", u, e)
		}
	}
	return nil
}

func dovecotConf(host string, sieve bool) string {
	lmtpPlugins, sievePlugin := "quota", ""
	if sieve {
		lmtpPlugins = "quota sieve"
		sievePlugin = "  sieve = file:~/sieve;active=~/" + sieveHomeScript + "\n"
	}
	return `# bektOS tarafından üretilir; elle değiştirmeyin.
protocols = imap lmtp
listen = *
mail_location = maildir:/var/vmail/%d/%n
mail_plugins = $mail_plugins quota
mail_uid = vmail
mail_gid = vmail
first_valid_uid = 5000
disable_plaintext_auth = yes
auth_mechanisms = plain login
ssl = required
ssl_cert = <` + mailTLSDir + `/fullchain.pem
ssl_key = <` + mailTLSDir + `/privkey.pem
ssl_min_protocol = TLSv1.2
log_path = syslog
passdb {
  driver = passwd-file
  args = ` + dcUsers + `
}
userdb {
  driver = passwd-file
  args = username_format=%u ` + dcUsers + `
  default_fields = uid=vmail gid=vmail home=/var/vmail/%d/%n
}
service auth {
  unix_listener /var/spool/postfix/private/auth {
    mode = 0660
    user = postfix
    group = postfix
  }
}
service lmtp {
  unix_listener /var/spool/postfix/private/dovecot-lmtp {
    mode = 0600
    user = postfix
    group = postfix
  }
}
protocol imap {
  mail_plugins = $mail_plugins imap_quota
}
protocol lmtp {
  mail_plugins = $mail_plugins ` + lmtpPlugins + `
  postmaster_address = postmaster@` + host + `
}
plugin {
  quota = maildir:User quota
  quota_rule2 = Trash:storage=+10%%
` + sievePlugin + `}
namespace inbox {
  inbox = yes
  mailbox Drafts {
    auto = subscribe
    special_use = \Drafts
  }
  mailbox Sent {
    auto = subscribe
    special_use = \Sent
  }
  mailbox Trash {
    auto = subscribe
    special_use = \Trash
  }
  mailbox Junk {
    auto = subscribe
    special_use = \Junk
  }
}
`
}

// userdbExtra: passwd-file fields 3-8 (uid:gid:gecos:home:shell:extra). They are always written: a line with only
// user:password is a passdb-only entry and Dovecot rejects it as a userdb ("missing userdb info"), which broke IMAP
// login for unlimited mailboxes. uid/gid/home come from default_fields; extra carries the quota rule when one is set.
func userdbExtra(b mBox) string {
	if b.QuotaMB <= 0 {
		return "::::::"
	}
	return "::::::userdb_quota_rule=*:storage=" + strconv.Itoa(b.QuotaMB) + "M"
}

func opendkimConf() string {
	return `# bektOS tarafından üretilir.
Syslog yes
UMask 007
Mode sv
Socket inet:8891@127.0.0.1
PidFile /run/opendkim/opendkim.pid
UserID opendkim
Canonicalization relaxed/simple
KeyTable refile:` + dkimDir + `/KeyTable
SigningTable refile:` + dkimDir + `/SigningTable
InternalHosts refile:` + dkimDir + `/TrustedHosts
ExternalIgnoreList refile:` + dkimDir + `/TrustedHosts
`
}

var dovecotVerRe = regexp.MustCompile(`^2\.3\.`)

func (l *Linux) mailSetup(ctx context.Context, st *mState, hostname string, add func(string)) error {
	host, err := sites.ValidateDomain(hostname)
	if err != nil {
		return fmt.Errorf("posta sunucusu adı geçersiz: %w", err)
	}
	if !strings.Contains(host, ".") {
		return fmt.Errorf("posta sunucusu adı bir alan adı olmalı (mail.ornek.com)")
	}
	run := func(stdin, n string, a ...string) error { _, e := l.H.Run(ctx, stdin, n, a...); return e }

	if !l.mailInstalled(ctx) {
		if rhelFamily {
			if err := l.pkgInstall(ctx, mailPackagesRHEL...); err != nil {
				return fmt.Errorf("paketler kurulamadı: %s", shortErr(err))
			}
			add("postfix, dovecot ve opendkim kuruldu")
		} else {
			if err := run("postfix postfix/main_mailer_type select Internet Site\npostfix postfix/mailname string "+host+"\n", "debconf-set-selections"); err != nil {
				return err
			}
			if err := run("", "env", "DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_SUSPEND=1", "apt-get", "-o", "DPkg::Lock::Timeout=120", "install", "-y", "postfix", "dovecot-imapd", "dovecot-lmtpd", "opendkim", "opendkim-tools", "openssl"); err != nil {
				return fmt.Errorf("paketler kurulamadı: %s", shortErr(err))
			}
			add("postfix, dovecot ve opendkim kuruldu")
		}
	}
	if v, e := l.H.Run(ctx, "", "dovecot", "--version"); e != nil || !dovecotVerRe.MatchString(strings.TrimSpace(v)) {
		return fmt.Errorf("yalnızca Dovecot 2.3 desteklenir (Ubuntu 24.04, Debian 12, AlmaLinux/Rocky 10); bulunan: %q", strings.TrimSpace(v))
	}
	if _, e := l.H.Run(ctx, "", "id", "vmail"); e != nil {
		if err := run("", "groupadd", "-g", "5000", "vmail"); err != nil {
			return err
		}
		if err := run("", "useradd", "-r", "-u", "5000", "-g", "vmail", "-d", vmailRoot, "-s", "/usr/sbin/nologin", "vmail"); err != nil {
			return err
		}
	}
	if err := run("", "install", "-d", "-m", "0700", "-o", "vmail", "-g", "vmail", vmailRoot); err != nil {
		return err
	}
	l.mailSELinuxPrep(ctx)

	// the mail host name gets a Caddy site so a real certificate is issued for it
	caddyPath := caddyDir + "/" + host + ".caddy"
	if _, e := l.H.Run(ctx, "", "test", "-f", caddyPath); e != nil {
		if err := l.H.WriteFile(caddyPath, []byte(host+" {\n\trespond \"bektOS mail\" 200\n}\n"), 0o644); err != nil {
			return err
		}
		if e := run("", "caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"); e != nil {
			_ = l.H.Remove(caddyPath)
			return fmt.Errorf("Caddy yapılandırması geçersiz: %s", shortErr(e))
		}
		if e := run("", "systemctl", "reload", "caddy"); e != nil {
			_ = l.H.Remove(caddyPath)
			return fmt.Errorf("Caddy yeniden yüklenemedi: %s", shortErr(e))
		}
	}
	if err := l.mailTLS(ctx, st, host, add); err != nil {
		return err
	}

	if err := l.H.WriteFile(dcConf, []byte(dovecotConf(host, st.Sieve)), 0o644); err != nil {
		return err
	}
	if err := run("", "install", "-d", "-m", "0755", "-o", "root", "-g", "root", dkimDir); err != nil {
		return err
	}
	if err := l.H.WriteFile("/etc/opendkim.conf", []byte(opendkimConf()), 0o644); err != nil {
		return err
	}
	if err := l.H.WriteFile(dkimDir+"/TrustedHosts", []byte("127.0.0.1\nlocalhost\n"), 0o644); err != nil {
		return err
	}
	pc := []string{"-e",
		"myhostname=" + host, "mydestination=localhost", "mynetworks=127.0.0.0/8 [::1]/128", // default "subnet" would let the whole LAN relay

		"virtual_mailbox_domains=" + pfMapType() + ":" + pfVDomains, "virtual_mailbox_maps=" + pfMapType() + ":" + pfVMailbox, "virtual_alias_maps=" + pfMapType() + ":" + pfVAlias,
		"virtual_transport=lmtp:unix:private/dovecot-lmtp",
		"smtpd_sasl_type=dovecot", "smtpd_sasl_path=private/auth",
		"smtpd_tls_cert_file=" + mailTLSDir + "/fullchain.pem", "smtpd_tls_key_file=" + mailTLSDir + "/privkey.pem",
		"smtpd_tls_security_level=may", "smtp_tls_security_level=may",
		"smtpd_relay_restrictions=permit_mynetworks,permit_sasl_authenticated,reject_unauth_destination",
		"milter_default_action=accept", "smtpd_milters=inet:127.0.0.1:8891", "non_smtpd_milters=inet:127.0.0.1:8891",
		"disable_vrfy_command=yes", "message_size_limit=26214400"}
	if rhelFamily {
		pc = append(pc, "inet_interfaces=all", "inet_protocols=all") // RHEL varsayılanı yalnızca localhost'tur; Debian'da "all"
	}
	if err := run("", "postconf", pc...); err != nil {
		return err
	}
	if err := run("", "postconf", "-M", "submission/inet=submission inet n - y - - smtpd"); err != nil {
		return err
	}
	sub := []string{"-P"}
	for _, kv := range []string{"syslog_name=postfix/submission", "smtpd_tls_security_level=encrypt", "smtpd_tls_auth_only=yes", "smtpd_sasl_auth_enable=yes",
		"smtpd_relay_restrictions=permit_sasl_authenticated,reject", "milter_macro_daemon_name=ORIGINATING"} {
		sub = append(sub, "submission/inet/"+kv)
	}
	if err := run("", "postconf", sub...); err != nil {
		return err
	}
	st.Hostname = host
	if err := l.mailSave(ctx, *st); err != nil {
		return err
	}
	for _, d := range st.Domains {
		if e := l.dkimKey(ctx, d.Name); e != nil {
			return e
		}
	}
	if err := l.mailRender(ctx, *st); err != nil {
		return fmt.Errorf("posta servisleri başlatılamadı: %s", shortErr(err))
	}
	for _, u := range []string{"postfix", "dovecot", "opendkim"} {
		_ = run("", "systemctl", "enable", u)
		if e := run("", "systemctl", "restart", u); e != nil { // new sockets and listeners need a restart, not a reload
			return fmt.Errorf("%s başlatılamadı: %s", u, shortErr(e))
		}
	}
	l.mailBruteforce(ctx, add)
	for _, w := range l.mailLocalLimit(ctx) {
		add(w)
	}
	add("e-posta sunucusu ayarlandı (" + host + ")")
	return nil
}

const (
	f2bMailFilter = "/etc/fail2ban/filter.d/bektos-mail-auth.conf"
	f2bMailJail   = "/etc/fail2ban/jail.d/bektos-mail-auth.conf"
)

// mailFilter matches failed logins: Dovecot IMAP (993/143) and Postfix submission (587) SASL, which Dovecot answers.
const mailFilter = `[Definition]
failregex = imap-login: (?:Info: )?(?:Disconnected|Aborted login)(?: by client)? \(auth failed[^)]*\):.*\brip=<HOST>,
            warning: \S+\[<HOST>\]: SASL (?:LOGIN|PLAIN) authentication failed
ignoreregex =
`

func mailJail(logfile bool) string {
	return f2bJail("bektos-mail-auth", "dovecot + SYSLOG_IDENTIFIER=postfix/submission/smtpd", logfile, 6, "submission,imap,imaps")
}

// f2bJail builds a fail2ban jail drop-in. journalIdents is the journalmatch value (journal backend); logfile switches to
// reading /var/log/mail.log (rsyslog) instead.
func f2bJail(name, journalIdents string, logfile bool, maxretry int, ports string) string {
	src := "backend = systemd\njournalmatch = SYSLOG_IDENTIFIER=" + journalIdents + "\n"
	if logfile {
		src = "backend = auto\nlogpath = " + mailLogFile() + "\n"
	}
	return "[" + name + "]\nenabled = true\nfilter = " + name + "\n" + src +
		"maxretry = " + strconv.Itoa(maxretry) + "\nfindtime = 10m\nbantime = 1h\nport = " + ports + "\nbanaction = nftables[type=multiport]\n"
}

// mailBruteforce puts IMAP and submission password guessing under fail2ban. It never fails the setup (the mail
// server works without it) but says so when the protection could not be switched on.
func (l *Linux) mailBruteforce(ctx context.Context, add func(string)) {
	if _, e := l.H.Run(ctx, "", "test", "-x", "/usr/bin/fail2ban-client"); e != nil {
		add("UYARI: fail2ban kurulu değil; e-posta parola denemelerine karşı koruma açılamadı (apt install fail2ban)")
		return
	}
	_, logErr := l.H.Run(ctx, "", "test", "-f", mailLogFile()) // no rsyslog on a minimal image: read the journal instead
	if l.H.WriteFile(f2bMailFilter, []byte(mailFilter), 0o644) != nil || l.H.WriteFile(f2bMailJail, []byte(mailJail(logErr == nil)), 0o644) != nil {
		add("UYARI: e-posta için fail2ban koruması yazılamadı")
		return
	}
	if _, e := l.H.Run(ctx, "", "fail2ban-client", "reload"); e != nil {
		_ = l.H.Remove(f2bMailJail)
		add("UYARI: e-posta için fail2ban koruması yüklenemedi: " + shortErr(e))
		return
	}
	add("e-posta giriş koruması açıldı: 10 dakikada 6 başarısız giriş → 1 saat engel")
}

// mailTLS copies Caddy's certificate for the mail host (daily refresh by cron) or, failing that, makes a
// self-signed one so the daemons can start; clients will then warn.
func (l *Linux) mailTLS(ctx context.Context, st *mState, host string, add func(string)) error {
	run := func(n string, a ...string) error { _, e := l.H.Run(ctx, "", n, a...); return e }
	if err := run("install", "-d", "-m", "0700", "-o", "root", "-g", "root", mailTLSDir); err != nil {
		return err
	}
	var crt string
look:
	for i := 0; i < 15 && crt == ""; i++ {
		out, e := l.H.Run(ctx, "", "find", "/var/lib/caddy", "-path", "*/"+host+"/"+host+".crt")
		if e == nil && strings.TrimSpace(out) != "" {
			crt = strings.TrimSpace(strings.Split(out, "\n")[0])
			break
		}
		if i == 14 { // the last look is not followed by a wait
			break
		}
		select { // the wait ends with the caller's context (it runs under the agent lock)
		case <-ctx.Done():
			break look
		case <-time.After(certWait):
		}
	}
	if crt != "" && strings.HasSuffix(crt, ".crt") && !strings.ContainsAny(crt, " '\"\n") {
		key := strings.TrimSuffix(crt, ".crt") + ".key"
		cp := "install -m 0600 " + crt + " " + mailTLSDir + "/fullchain.pem && install -m 0600 " + key + " " + mailTLSDir + "/privkey.pem && systemctl reload postfix dovecot"
		if err := run("sh", "-c", strings.Split(cp, " && systemctl")[0]); err != nil {
			return err
		}
		if err := l.H.WriteFile(mailCertCron, []byte("17 4 * * * root "+cp+" >/dev/null 2>&1\n"), 0o644); err != nil {
			return err
		}
		st.TLS = "caddy"
		add("Caddy'nin sertifikası kullanılıyor (her gün yenilenir)")
		return nil
	}
	_ = l.H.Remove(mailCertCron)
	if err := run("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "3650", "-subj", "/CN="+host,
		"-keyout", mailTLSDir+"/privkey.pem", "-out", mailTLSDir+"/fullchain.pem"); err != nil {
		return err
	}
	_ = run("chmod", "0600", mailTLSDir+"/privkey.pem")
	st.TLS = "selfsigned"
	add("Caddy sertifikası alınamadı (alan adı henüz bu sunucuya yönlenmemiş olabilir); geçici kendinden imzalı sertifika kullanıldı. DNS'i ayarlayıp kurulumu yeniden çalıştırın.")
	return nil
}
