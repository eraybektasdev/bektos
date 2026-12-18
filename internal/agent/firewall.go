package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

var jailRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

const (
	fwDir         = "/etc/bektos"
	fwState       = fwDir + "/firewall.json"
	fwRules       = fwDir + "/firewall.nft"
	fwPendRules   = fwDir + "/firewall.pending.nft"
	fwPendState   = fwDir + "/firewall.pending.json"
	fwRevert      = fwDir + "/firewall-revert.sh"
	fwUnitPath    = "/etc/systemd/system/bektos-firewall.service"
	fwRevertUnit  = "bektos-fw-revert"
	fwConfirmSecs = 90
	logSnippet    = caddyDir + "/_bektos_log.caddy"
	f2bFilter     = "/etc/fail2ban/filter.d/bektos-wp-login.conf"
	f2bJailFile   = "/etc/fail2ban/jail.d/bektos-wp-login.conf"
	accessLogPath = "/var/log/caddy/bektos-access.log"
	logImport     = "import bektos_log"
)

type fwPending struct {
	Config   sites.FirewallConfig `json:"config"`
	Deadline int64                `json:"deadline"`
}

// renderRuleset builds the whole nftables file for the bektOS table. `allow` is the final list of TCP ports open in
// strict mode. The file replaces the table atomically, and only touches its own table (other firewalls stay as they are).
func renderRuleset(cfg sites.FirewallConfig, allow []int, sets egressSets) string {
	var v4, v6 []string
	for _, b := range cfg.Blocked {
		if strings.Contains(b, ":") {
			v6 = append(v6, b)
		} else {
			v4 = append(v4, b)
		}
	}
	set := func(name, typ string, els []string) string {
		s := "\tset " + name + " {\n\t\ttype " + typ + "\n\t\tflags interval\n"
		if len(els) > 0 {
			s += "\t\telements = { " + strings.Join(els, ", ") + " }\n"
		}
		return s + "\t}\n"
	}
	var b strings.Builder
	b.WriteString("# Yönetici: bektOS (elle düzenlemeyin)\nadd table inet bektos\ndelete table inet bektos\ntable inet bektos {\n")
	b.WriteString(set("blocked4", "ipv4_addr", v4))
	b.WriteString(set("blocked6", "ipv6_addr", v6))
	if egressOn(cfg) {
		b.WriteString(egressObjects(sets))
	}
	b.WriteString("\tchain input {\n\t\ttype filter hook input priority -10; policy accept;\n")
	b.WriteString("\t\tct state established,related accept\n\t\tiif lo accept\n")
	b.WriteString("\t\tip saddr @blocked4 drop\n\t\tip6 saddr @blocked6 drop\n")
	if cfg.DefaultDeny {
		var ps []string
		for _, p := range allow {
			ps = append(ps, strconv.Itoa(p))
		}
		b.WriteString("\t\tct state invalid drop\n")
		b.WriteString("\t\tmeta l4proto { icmp, ipv6-icmp } accept\n")
		b.WriteString("\t\ttcp dport { " + strings.Join(ps, ", ") + " } accept\n")
		b.WriteString("\t\tudp dport 443 accept\n") // HTTP/3
		b.WriteString("\t\tudp sport 53 accept\n")  // DNS answers to queries the server itself sent
		b.WriteString("\t\tdrop\n")
	}
	b.WriteString("\t}\n")
	if egressOn(cfg) {
		b.WriteString(egressOutput(cfg))
	}
	b.WriteString("}\n")
	return b.String()
}

// sshPorts reads the ports sshd listens on, so strict mode never cuts the admin's own SSH access.
func (l *Linux) sshPorts(ctx context.Context) []int {
	out, err := l.H.Run(ctx, "", "sshd", "-T")
	if err != nil {
		return nil
	}
	var ps []int
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[0] == "port" {
			if n, e := strconv.Atoi(f[1]); e == nil && n > 0 && n < 65536 {
				ps = append(ps, n)
			}
		}
	}
	return ps
}

func uniqInts(in ...[]int) []int {
	seen := map[int]bool{}
	out := []int{}
	for _, l := range in {
		for _, p := range l {
			if p > 0 && !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	sort.Ints(out)
	return out
}

func (l *Linux) always(ctx context.Context, panelPort int) []int {
	return uniqInts(l.sshPorts(ctx), []int{22, 80, 443}, []int{panelPort})
}

func (l *Linux) fwLoad(ctx context.Context) sites.FirewallConfig {
	cfg := sites.FirewallConfig{Ports: []int{}, Blocked: []string{}}
	if out, err := l.H.Run(ctx, "", "cat", "--", fwState); err == nil {
		_ = json.Unmarshal([]byte(out), &cfg)
	}
	if cfg.Ports == nil {
		cfg.Ports = []int{}
	}
	if cfg.Blocked == nil {
		cfg.Blocked = []string{}
	}
	return cfg
}

func (l *Linux) fwPending(ctx context.Context) (fwPending, bool) {
	var p fwPending
	out, err := l.H.Run(ctx, "", "cat", "--", fwPendState)
	if err != nil || json.Unmarshal([]byte(out), &p) != nil {
		return p, false
	}
	return p, true
}

func samePorts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Firewall manages the nftables table, the blocklist, fail2ban bans and WordPress login protection.
//
// Safety: turning strict mode on (or changing its open ports) is applied "on probation". If the admin's connection
// survives, they confirm; otherwise a systemd timer restores the previous state by itself after 90 s.
func (l *Linux) Firewall(op sites.FirewallOp) (res sites.FirewallResult, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ctx := context.Background()
	add := func(m string) { res.Steps = append(res.Steps, m) }

	// a pending change whose timer is gone (reboot) or expired: put the old state back before anything else
	if p, ok := l.fwPending(ctx); ok && time.Now().Unix() > p.Deadline+5 {
		_, _ = l.H.Run(ctx, "", "sh", fwRevert)
		_, _ = l.H.Run(ctx, "", "systemctl", "stop", fwRevertUnit+".timer")
	}

	switch op.Op {
	case "status":
	case "apply":
		if err = l.fwApply(ctx, op, add); err != nil {
			return res, err
		}
	case "confirm":
		if err = l.fwConfirm(ctx, add); err != nil {
			return res, err
		}
	case "cancel":
		if _, ok := l.fwPending(ctx); !ok {
			return res, fmt.Errorf("onay bekleyen değişiklik yok")
		}
		_, _ = l.H.Run(ctx, "", "systemctl", "stop", fwRevertUnit+".timer")
		if _, e := l.H.Run(ctx, "", "sh", fwRevert); e != nil {
			return res, fmt.Errorf("eski duruma dönülemedi: %w", e)
		}
		add("değişiklik geri alındı")
	case "jail":
		if err = l.f2bBan(ctx, op); err != nil {
			return res, err
		}
		add("tamam")
	case "wplogin":
		if err = l.wpLogin(ctx, op.Enabled, add); err != nil {
			return res, err
		}
	default:
		return res, fmt.Errorf("bilinmeyen işlem")
	}

	cfg := l.fwLoad(ctx)
	res.Config = cfg
	res.AlwaysOpen = l.always(ctx, op.PanelPort)
	_, e := l.H.Run(ctx, "", "nft", "list", "table", "inet", "bektos")
	res.Active = e == nil
	if p, ok := l.fwPending(ctx); ok {
		res.Pending = true
		res.PendingSecs = int(p.Deadline - time.Now().Unix())
		if res.PendingSecs < 0 {
			res.PendingSecs = 0
		}
		res.Config = p.Config // what the admin just asked for; the confirmed state is restored on timeout
	}
	_, e = l.H.Run(ctx, "", "test", "-x", "/usr/sbin/nft")
	res.NftOK = e == nil
	_, e = l.H.Run(ctx, "", "test", "-x", "/usr/bin/fail2ban-client")
	res.F2BOK = e == nil
	res.Jails = []sites.F2BJail{}
	if res.F2BOK {
		res.Jails = l.f2bJails(ctx)
	}
	_, e = l.H.Run(ctx, "", "test", "-f", f2bJailFile)
	res.WPLogin = e == nil
	if egressOn(cfg) && res.Active {
		res.EgressCounts = l.egressCounts(ctx)
	}
	return res, nil
}

func (l *Linux) fwApply(ctx context.Context, op sites.FirewallOp, add func(string)) error {
	if op.Config == nil {
		return fmt.Errorf("ayar eksik")
	}
	if _, e := l.H.Run(ctx, "", "test", "-x", "/usr/sbin/nft"); e != nil {
		return fmt.Errorf("nftables kurulu değil (apt install nftables)")
	}
	if _, ok := l.fwPending(ctx); ok {
		return fmt.Errorf("onay bekleyen bir değişiklik var: önce onaylayın ya da geri alın")
	}
	cfg, err := sites.NormalizeFirewall(*op.Config)
	if err != nil {
		return err
	}
	if op.ClientIP != "" {
		for _, b := range cfg.Blocked {
			if sites.BlockCovers(b, op.ClientIP) {
				return fmt.Errorf("şu an bağlandığınız adres (%s) engelleme listesinde: kendinizi kilitlerdiniz", op.ClientIP)
			}
		}
	}
	old := l.fwLoad(ctx)
	allow := uniqInts(l.always(ctx, op.PanelPort), cfg.Ports)

	if !cfg.DefaultDeny && len(cfg.Blocked) == 0 && !egressOn(cfg) { // nothing left to enforce: remove the table
		if _, e := l.H.Run(ctx, "", "nft", "list", "table", "inet", "bektos"); e == nil {
			if _, e := l.H.Run(ctx, "", "nft", "delete", "table", "inet", "bektos"); e != nil {
				return fmt.Errorf("kurallar kaldırılamadı: %s", shortErr(e))
			}
		}
		_, _ = l.H.Run(ctx, "", "systemctl", "disable", "--now", "bektos-firewall.service")
		_ = l.H.Remove(fwRules)
		if err := l.fwSave(ctx, cfg); err != nil {
			return err
		}
		add("güvenlik duvarı kapatıldı")
		return nil
	}

	var sets egressSets
	if egressOn(cfg) {
		sets = l.egressContents(ctx)
	}
	rules := renderRuleset(cfg, allow, sets)
	needsConfirm := cfg.DefaultDeny && (!old.DefaultDeny || !samePorts(old.Ports, cfg.Ports))
	file := fwRules
	if needsConfirm {
		file = fwPendRules
	}
	if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0700", "-o", "root", "-g", "root", fwDir); e != nil {
		return e
	}
	if e := l.H.WriteFile(file, []byte(rules), 0o600); e != nil {
		return e
	}
	if _, e := l.H.Run(ctx, "", "nft", "-c", "-f", file); e != nil { // syntax check first; nothing is loaded yet
		_ = l.H.Remove(file)
		return fmt.Errorf("kurallar geçersiz, hiçbir şey değiştirilmedi: %s", shortErr(e))
	}
	if _, e := l.H.Run(ctx, "", "nft", "-f", file); e != nil {
		_ = l.H.Remove(file)
		return fmt.Errorf("kurallar yüklenemedi: %s", shortErr(e))
	}
	add("kurallar yüklendi")
	if !needsConfirm {
		if err := l.fwSave(ctx, cfg); err != nil {
			return err
		}
		return l.fwPersist(ctx, add)
	}

	script := "#!/bin/sh\nrm -f " + fwPendRules + " " + fwPendState + "\nif [ -f " + fwRules + " ]; then /usr/sbin/nft -f " + fwRules +
		"; else /usr/sbin/nft delete table inet bektos 2>/dev/null; fi\nexit 0\n"
	if e := l.H.WriteFile(fwRevert, []byte(script), 0o700); e != nil {
		return e
	}
	pb, _ := json.Marshal(fwPending{Config: cfg, Deadline: time.Now().Unix() + fwConfirmSecs})
	if e := l.H.WriteFile(fwPendState, pb, 0o600); e != nil {
		return e
	}
	if _, e := l.H.Run(ctx, "", "systemd-run", "--unit="+fwRevertUnit, "--on-active="+strconv.Itoa(fwConfirmSecs)+"s", "--timer-property=AccuracySec=1s", "/bin/sh", fwRevert); e != nil {
		_, _ = l.H.Run(ctx, "", "sh", fwRevert) // no safety net, no change
		return fmt.Errorf("geri alma zamanlayıcısı kurulamadı, değişiklik yapılmadı: %s", shortErr(e))
	}
	add(fmt.Sprintf("%d saniye içinde onaylamazsanız eski ayarlara dönülür", fwConfirmSecs))
	return nil
}

func (l *Linux) fwSave(ctx context.Context, cfg sites.FirewallConfig) error {
	b, _ := json.Marshal(cfg)
	return l.H.WriteFile(fwState, b, 0o600)
}

// fwPersist makes the confirmed rules survive a reboot.
func (l *Linux) fwPersist(ctx context.Context, add func(string)) error {
	unit := "[Unit]\nDescription=bektOS firewall\nAfter=network-pre.target\nBefore=network.target\n\n[Service]\nType=oneshot\nRemainAfterExit=yes\n" +
		"ExecStart=/usr/sbin/nft -f " + fwRules + "\nExecStop=-/usr/sbin/nft delete table inet bektos\n\n[Install]\nWantedBy=multi-user.target\n"
	if e := l.H.WriteFile(fwUnitPath, []byte(unit), 0o644); e != nil {
		return e
	}
	_, _ = l.H.Run(ctx, "", "systemctl", "daemon-reload")
	if _, e := l.H.Run(ctx, "", "systemctl", "enable", "bektos-firewall.service"); e != nil {
		return fmt.Errorf("yeniden başlatmada kalıcılık sağlanamadı: %s", shortErr(e))
	}
	add("yeniden başlatmadan sonra da geçerli")
	return nil
}

func (l *Linux) fwConfirm(ctx context.Context, add func(string)) error {
	p, ok := l.fwPending(ctx)
	if !ok {
		return fmt.Errorf("onay bekleyen değişiklik yok (süre dolmuş olabilir; eski ayarlara dönüldü)")
	}
	_, _ = l.H.Run(ctx, "", "systemctl", "stop", fwRevertUnit+".timer")
	if _, e := l.H.Run(ctx, "", "mv", "--", fwPendRules, fwRules); e != nil {
		return e
	}
	if err := l.fwSave(ctx, p.Config); err != nil {
		return err
	}
	_ = l.H.Remove(fwPendState)
	add("onaylandı")
	return l.fwPersist(ctx, add)
}

// ---- fail2ban ----

func (l *Linux) f2bJails(ctx context.Context) []sites.F2BJail {
	jails := []sites.F2BJail{}
	out, err := l.H.Run(ctx, "", "fail2ban-client", "status")
	if err != nil {
		return jails
	}
	for _, line := range strings.Split(out, "\n") {
		if _, rest, ok := strings.Cut(line, "Jail list:"); ok {
			for _, n := range strings.Split(rest, ",") {
				n = strings.TrimSpace(n)
				if !jailRe.MatchString(n) {
					continue
				}
				j := sites.F2BJail{Name: n, Banned: []string{}}
				if st, e := l.H.Run(ctx, "", "fail2ban-client", "status", n); e == nil {
					for _, ln := range strings.Split(st, "\n") {
						if _, r, ok := strings.Cut(ln, "Banned IP list:"); ok {
							for _, ip := range strings.Fields(r) {
								if net.ParseIP(ip) != nil {
									j.Banned = append(j.Banned, ip)
								}
							}
						}
						if _, r, ok := strings.Cut(ln, "Total banned:"); ok {
							j.Total, _ = strconv.Atoi(strings.TrimSpace(r))
						}
					}
				}
				jails = append(jails, j)
			}
		}
	}
	return jails
}

func (l *Linux) f2bBan(ctx context.Context, op sites.FirewallOp) error {
	ip := net.ParseIP(strings.TrimSpace(op.IP))
	if ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
		return fmt.Errorf("geçersiz IP adresi")
	}
	if op.Action != "ban" && op.Action != "unban" {
		return fmt.Errorf("geçersiz işlem")
	}
	if op.Action == "ban" && op.ClientIP != "" && ip.Equal(net.ParseIP(op.ClientIP)) {
		return fmt.Errorf("kendi adresinizi engelleyemezsiniz")
	}
	found := false
	for _, j := range l.f2bJails(ctx) { // only jails fail2ban itself reports; the name never comes from the caller unchecked
		found = found || j.Name == op.Jail
	}
	if !found {
		return fmt.Errorf("fail2ban'da böyle bir koruma (jail) yok")
	}
	verb := map[string]string{"ban": "banip", "unban": "unbanip"}[op.Action]
	if _, e := l.H.Run(ctx, "", "fail2ban-client", "set", op.Jail, verb, ip.String()); e != nil {
		return fmt.Errorf("fail2ban işlemi başarısız: %s", shortErr(e))
	}
	return nil
}

// ---- WordPress login protection: Caddy access log + fail2ban jail ----

func logSnippetConf() string {
	return "(bektos_log) {\n\tlog {\n\t\toutput file " + accessLogPath + " {\n\t\t\troll_size 20MiB\n\t\t\troll_keep 3\n\t\t}\n\t\tformat json\n\t}\n}\n"
}

// withAccessLog adds the log import to a generated vhost when login protection is on.
func withAccessLog(conf, domain string) string {
	if strings.Contains(conf, logImport) {
		return conf
	}
	head := "\n" + domain + " {\n"
	i := strings.Index(conf, head)
	if i < 0 && strings.HasPrefix(conf, domain+" {\n") {
		return domain + " {\n\t" + logImport + "\n" + conf[len(domain)+3:]
	}
	if i < 0 {
		return conf
	}
	i += len(head)
	return conf[:i] + "\t" + logImport + "\n" + conf[i:]
}

func (l *Linux) logEnabled(ctx context.Context) bool {
	_, e := l.H.Run(ctx, "", "test", "-f", logSnippet)
	return e == nil
}

const wpFilter = `[Definition]
failregex = ^\{.*"remote_ip":"<HOST>".*"method":"POST".*"uri":"/wp-login\.php[^"]*".*"status":200[,}]
datepattern = "ts":{EPOCH}
ignoreregex =
`

const wpJail = `[bektos-wp-login]
enabled = true
filter = bektos-wp-login
logpath = /var/log/caddy/bektos-access.log
backend = auto
maxretry = 8
findtime = 10m
bantime = 1h
port = http,https
banaction = nftables[type=multiport]
`

func (l *Linux) wpLogin(ctx context.Context, enable bool, add func(string)) error {
	if _, e := l.H.Run(ctx, "", "test", "-x", "/usr/bin/fail2ban-client"); e != nil {
		return fmt.Errorf("fail2ban kurulu değil (apt install fail2ban)")
	}
	if !enable {
		_ = l.H.Remove(f2bJailFile)
		_, _ = l.H.Run(ctx, "", "fail2ban-client", "reload")
		add("WordPress giriş koruması kapatıldı (erişim günlüğü açık kalır)")
		return nil
	}
	list, err := l.H.Run(ctx, "", "ls", "-1", caddyDir)
	if err != nil {
		return err
	}
	orig := map[string]string{}
	var changed []string
	for _, f := range strings.Fields(list) {
		if !strings.HasSuffix(f, ".caddy") || strings.HasPrefix(f, "_") {
			continue
		}
		domain := strings.TrimSuffix(f, ".caddy")
		if _, e := sites.ValidateDomain(domain); e != nil {
			continue
		}
		conf, e := l.H.Run(ctx, "", "cat", "--", caddyDir+"/"+f)
		if e != nil || !strings.Contains(conf, "php_fastcgi") {
			continue
		}
		if n := withAccessLog(conf, domain); n != conf {
			orig[f] = conf
			changed = append(changed, f)
			if e := l.H.WriteFile(caddyDir+"/"+f, []byte(n), 0o644); e != nil {
				l.restoreVhosts(orig)
				return e
			}
		}
	}
	// validate runs as root and would create the log root-owned; Caddy (user caddy) must own it
	for _, a := range [][]string{{"install", "-d", "-o", "caddy", "-g", "caddy", "-m", "0755", "/var/log/caddy"}, {"touch", accessLogPath}, {"chown", "caddy:caddy", accessLogPath}, {"chmod", "0640", accessLogPath}} {
		if _, e := l.H.Run(ctx, "", a[0], a[1:]...); e != nil {
			l.restoreVhosts(orig)
			return fmt.Errorf("erişim günlüğü hazırlanamadı: %s", shortErr(e))
		}
	}
	relabelTree("/var/log/caddy") // SELinux: Caddy (httpd_t) günlüğü yazabilsin (httpd_log_t; kural install.sh'ta)
	snippetNew := !l.logEnabled(ctx)
	if snippetNew {
		if e := l.H.WriteFile(logSnippet, []byte(logSnippetConf()), 0o644); e != nil {
			l.restoreVhosts(orig)
			return e
		}
	}
	rollback := func() {
		l.restoreVhosts(orig)
		if snippetNew {
			_ = l.H.Remove(logSnippet)
		}
	}
	if _, e := l.H.Run(ctx, "", "caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"); e != nil {
		rollback()
		return fmt.Errorf("Caddy yapılandırması geçersiz olurdu, hiçbir şey değiştirilmedi: %s", shortErr(e))
	}
	if _, e := l.H.Run(ctx, "", "systemctl", "reload", "caddy"); e != nil {
		rollback()
		_, _ = l.H.Run(ctx, "", "systemctl", "reload", "caddy")
		return fmt.Errorf("Caddy yeniden yüklenemedi, eski hâle dönüldü: %s", shortErr(e))
	}
	add(fmt.Sprintf("%d sitede erişim günlüğü açıldı", len(changed)))
	if e := l.H.WriteFile(f2bFilter, []byte(wpFilter), 0o644); e != nil {
		return e
	}
	if e := l.H.WriteFile(f2bJailFile, []byte(wpJail), 0o644); e != nil {
		return e
	}
	if _, e := l.H.Run(ctx, "", "fail2ban-client", "reload"); e != nil {
		_ = l.H.Remove(f2bJailFile)
		return fmt.Errorf("fail2ban ayarı yüklenemedi, geri alındı: %s", shortErr(e))
	}
	add("giriş koruması açıldı: 10 dakikada 8 başarısız giriş → 1 saat engel")
	return nil
}

func (l *Linux) restoreVhosts(orig map[string]string) {
	for f, c := range orig {
		_ = l.H.WriteFile(caddyDir+"/"+f, []byte(c), 0o644)
	}
}

// maybeLog adds the access-log import to a freshly generated vhost when login protection is switched on.
func (l *Linux) maybeLog(ctx context.Context, conf, domain string) string {
	if l.logEnabled(ctx) {
		return withAccessLog(conf, domain)
	}
	return conf
}
