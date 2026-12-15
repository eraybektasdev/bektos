package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

type fwHost struct {
	*fakeHost
	f2b     string            // `fail2ban-client status` output
	jailSt  map[string]string // per-jail status
	vhosts  map[string]string // caddyDir listing
	noNft   bool
	nftFail string // substring of an nft call that fails
	ssh     string
	loaded  bool   // nft table exists
	findOut string // `find /srv/sites ... %f %U` output
	grepOut string // `grep -rEoH reverse_proxy ...` output
}

func (f *fwHost) Remove(p string) error {
	delete(f.fakeHost.files, p)
	return f.fakeHost.Remove(p)
}

func (f *fwHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	f.fakeHost.cmds = append(f.fakeHost.cmds, c)
	f.fakeHost.stdins = append(f.fakeHost.stdins, stdin)
	if f.fakeHost.failOn != "" && strings.Contains(c, f.fakeHost.failOn) {
		return "", errString("boom")
	}
	switch {
	case name == "sh" && args[0] == fwRevert: // what the revert script really does
		delete(f.fakeHost.files, fwPendRules)
		delete(f.fakeHost.files, fwPendState)
		return "", nil
	case name == "cat":
		p := args[len(args)-1]
		if v, ok := f.fakeHost.files[p]; ok {
			return v, nil
		}
		return "", errNo
	case name == "test" && args[0] == "-x":
		if (args[1] == "/usr/sbin/nft" && f.noNft) || args[1] == "/usr/sbin/nft" && false {
			return "", errNo
		}
		return "", nil
	case name == "test" && args[0] == "-f":
		if _, ok := f.fakeHost.files[args[1]]; ok {
			return "", nil
		}
		return "", errNo
	case name == "sshd":
		return f.ssh, nil
	case name == "find":
		return f.findOut, nil
	case name == "grep" && strings.Contains(c, "reverse_proxy"):
		return f.grepOut, nil
	case name == "nft":
		if f.nftFail != "" && strings.Contains(c, f.nftFail) {
			return "", errString("nft: hata")
		}
		if args[0] == "list" {
			if f.loaded {
				return "table inet bektos", nil
			}
			return "", errNo
		}
		if args[0] == "-f" {
			f.loaded = true
		}
		if args[0] == "delete" {
			f.loaded = false
		}
		return "", nil
	case name == "fail2ban-client" && len(args) == 1 && args[0] == "status":
		return f.f2b, nil
	case name == "fail2ban-client" && len(args) == 2 && args[0] == "status":
		return f.jailSt[args[1]], nil
	case name == "ls" && strings.Contains(c, caddyDir):
		var n []string
		for k := range f.vhosts {
			n = append(n, k)
		}
		return strings.Join(n, "\n"), nil
	case name == "mv": // confirm: pending rules become the live rules
		if v, ok := f.fakeHost.files[args[1]]; ok {
			f.fakeHost.files[args[2]] = v
			delete(f.fakeHost.files, args[1])
		}
		return "", nil
	}
	return "", nil
}

func newFW() (*Linux, *fwHost) {
	h := &fwHost{fakeHost: newFake(), vhosts: map[string]string{}, jailSt: map[string]string{}, ssh: "port 2222\nport 22\nlistenaddress 0.0.0.0\n"}
	return &Linux{H: h}, h
}

func strict(ports ...int) *sites.FirewallConfig {
	return &sites.FirewallConfig{DefaultDeny: true, Ports: ports}
}

func TestRenderRuleset(t *testing.T) {
	r := renderRuleset(sites.FirewallConfig{DefaultDeny: true, Blocked: []string{"203.0.113.7", "198.51.100.0/24", "2001:db8::/32"}}, []int{22, 80, 443, 8443}, egressSets{})
	for _, want := range []string{"add table inet bektos\ndelete table inet bektos", "elements = { 203.0.113.7, 198.51.100.0/24 }", "elements = { 2001:db8::/32 }",
		"ip saddr @blocked4 drop", "ct state established,related accept", "iif lo accept", "tcp dport { 22, 80, 443, 8443 } accept", "udp dport 443 accept", "\t\tdrop\n"} {
		if !strings.Contains(r, want) {
			t.Errorf("eksik %q:\n%s", want, r)
		}
	}
	if strings.Index(r, "established,related") > strings.Index(r, "dport {") {
		t.Fatal("kurulu bağlantılar port kurallarından önce kabul edilmeli")
	}
	// blocklist only: policy stays accept, no port rules, no final drop
	r = renderRuleset(sites.FirewallConfig{Blocked: []string{"203.0.113.7"}}, []int{22}, egressSets{})
	if strings.Contains(r, "dport") || strings.Contains(r, "\t\tdrop\n") || !strings.Contains(r, "policy accept") {
		t.Fatalf("yalnızca engelleme listesi modu:\n%s", r)
	}
}

func TestNormalizeBlock(t *testing.T) {
	for _, bad := range []string{"", "abc", "127.0.0.1", "0.0.0.0", "::1", "10.0.0.0/4", "2001:db8::/8", "1.2.3.4/33", "1.2.3.4; drop", "1.2.3.4\n5.6.7.8"} {
		if _, err := sites.NormalizeBlock(bad); err == nil {
			t.Errorf("kabul edildi: %q", bad)
		}
	}
	if n, err := sites.NormalizeBlock("203.0.113.9/24"); err != nil || n != "203.0.113.0/24" {
		t.Fatalf("%q %v", n, err)
	}
	if !sites.BlockCovers("203.0.113.0/24", "203.0.113.200") || sites.BlockCovers("203.0.113.0/24", "203.0.114.1") || !sites.BlockCovers("2001:db8::1", "2001:db8::1") {
		t.Fatal("BlockCovers")
	}
	c, err := sites.NormalizeFirewall(sites.FirewallConfig{Ports: []int{8080, 25, 8080}, Blocked: []string{"203.0.113.7", "203.0.113.7"}})
	if err != nil || len(c.Ports) != 2 || c.Ports[0] != 25 || len(c.Blocked) != 1 {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := sites.NormalizeFirewall(sites.FirewallConfig{Ports: []int{0}}); err == nil {
		t.Fatal("port 0")
	}
	if _, err := sites.NormalizeFirewall(sites.FirewallConfig{Ports: []int{70000}}); err == nil {
		t.Fatal("port 70000")
	}
}

func TestStrictModeNeedsConfirmAndKeepsAdminReachable(t *testing.T) {
	l, h := newFW()
	res, err := l.Firewall(sites.FirewallOp{Op: "apply", Config: strict(3306), PanelPort: 8443, ClientIP: "198.51.100.5"})
	if err != nil || !res.Pending || res.PendingSecs < 80 {
		t.Fatalf("%v %+v", err, res)
	}
	pend := h.files[fwPendRules]
	if !strings.Contains(pend, "tcp dport { 22, 80, 443, 2222, 3306, 8443 } accept") {
		t.Fatalf("ssh (2222 dahil), web, panel ve ek port açık olmalı:\n%s", pend)
	}
	if _, ok := h.files[fwRules]; ok {
		t.Fatal("onaydan önce kalıcı kural dosyası yazılmamalı (yeniden başlatmada kilitlenme riski)")
	}
	if idx(h.fakeHost, "nft -c -f "+fwPendRules) < 0 || idx(h.fakeHost, "systemd-run --unit="+fwRevertUnit+" --on-active=90s") < 0 {
		t.Fatalf("önce sözdizimi denemesi, sonra geri alma zamanlayıcısı: %v", h.cmds)
	}
	if idx(h.fakeHost, "systemd-run") < idx(h.fakeHost, "nft -f "+fwPendRules) {
		t.Fatal("zamanlayıcı yükleme sonrası kurulmuş olmalı ama aynı çağrıda")
	}
	if !strings.Contains(h.files[fwRevert], "nft delete table inet bektos") || h.modes[fwRevert] != 0o700 {
		t.Fatalf("geri alma betiği: %q", h.files[fwRevert])
	}
	// a second apply is refused while one waits
	if _, err := l.Firewall(sites.FirewallOp{Op: "apply", Config: strict()}); err == nil {
		t.Fatal("bekleyen değişiklik varken yeni uygulama reddedilmeli")
	}
	// confirm
	res, err = l.Firewall(sites.FirewallOp{Op: "confirm"})
	if err != nil || res.Pending || !res.Config.DefaultDeny {
		t.Fatalf("%v %+v", err, res)
	}
	if h.files[fwRules] != pend || h.files[fwPendRules] != "" {
		t.Fatal("onaylanınca kurallar kalıcı dosyaya taşınmalı")
	}
	if !strings.Contains(h.files[fwUnitPath], "ExecStart=/usr/sbin/nft -f "+fwRules) || idx(h.fakeHost, "systemctl enable bektos-firewall.service") < 0 {
		t.Fatal("yeniden başlatmada kalıcılık")
	}
	if idx(h.fakeHost, "systemctl stop "+fwRevertUnit+".timer") < 0 {
		t.Fatal("onayda zamanlayıcı durdurulmalı")
	}
	if _, err := l.Firewall(sites.FirewallOp{Op: "confirm"}); err == nil {
		t.Fatal("ikinci onay")
	}
}

func TestCancelRunsRevert(t *testing.T) {
	l, h := newFW()
	l.Firewall(sites.FirewallOp{Op: "apply", Config: strict()})
	res, err := l.Firewall(sites.FirewallOp{Op: "cancel"})
	if err != nil || res.Pending {
		t.Fatalf("%v %+v", err, res)
	}
	if idx(h.fakeHost, "sh "+fwRevert) < 0 || idx(h.fakeHost, "systemctl stop "+fwRevertUnit+".timer") < 0 {
		t.Fatalf("iptal geri alma betiğini çalıştırmalı: %v", h.cmds)
	}
}

func TestExpiredPendingIsRevertedOnNextCall(t *testing.T) {
	l, h := newFW()
	l.Firewall(sites.FirewallOp{Op: "apply", Config: strict()})
	h.files[fwPendState] = `{"config":{"default_deny":true,"ports":[],"blocked":[]},"deadline":` + "1" + `}` // long expired (e.g. reboot lost the timer)
	res, _ := l.Firewall(sites.FirewallOp{Op: "status"})
	if idx(h.fakeHost, "sh "+fwRevert) < 0 {
		t.Fatal("süresi dolmuş bekleyen değişiklik geri alınmalı")
	}
	_ = res
	_ = time.Now
}

func TestBlocklistAppliesImmediatelyAndRefusesSelfLock(t *testing.T) {
	l, h := newFW()
	res, err := l.Firewall(sites.FirewallOp{Op: "apply", Config: &sites.FirewallConfig{Blocked: []string{"203.0.113.0/24"}}, ClientIP: "198.51.100.5"})
	if err != nil || res.Pending || !res.Active {
		t.Fatalf("yalnızca engelleme onay istememeli: %v %+v", err, res)
	}
	if !strings.Contains(h.files[fwRules], "203.0.113.0/24") || h.files[fwPendRules] != "" {
		t.Fatal("kurallar doğrudan kalıcı dosyaya yazılmalı")
	}
	if _, err := l.Firewall(sites.FirewallOp{Op: "apply", Config: &sites.FirewallConfig{Blocked: []string{"203.0.113.0/24"}}, ClientIP: "203.0.113.50"}); err == nil || !strings.Contains(err.Error(), "kilitlerdiniz") {
		t.Fatalf("kendi adresini engelleme reddedilmeli: %v", err)
	}
	// emptying everything removes the table
	res, err = l.Firewall(sites.FirewallOp{Op: "apply", Config: &sites.FirewallConfig{}})
	if err != nil || res.Active || idx(h.fakeHost, "nft delete table inet bektos") < 0 || idx(h.fakeHost, "systemctl disable --now bektos-firewall.service") < 0 {
		t.Fatalf("%v %+v", err, res)
	}
}

func TestInvalidRulesLeaveNothingBehind(t *testing.T) {
	l, h := newFW()
	h.nftFail = "-c -f"
	if _, err := l.Firewall(sites.FirewallOp{Op: "apply", Config: strict()}); err == nil {
		t.Fatal("hata beklenirdi")
	}
	if h.loaded || h.files[fwPendRules] != "" || h.files[fwPendState] != "" || idx(h.fakeHost, "systemd-run") >= 0 {
		t.Fatal("geçersiz kurallar yüklenmemeli, zamanlayıcı kurulmamalı")
	}
	h.nftFail = ""
	h.noNft = true
	if _, err := l.Firewall(sites.FirewallOp{Op: "apply", Config: strict()}); err == nil || !strings.Contains(err.Error(), "nftables kurulu değil") {
		t.Fatalf("%v", err)
	}
	if _, err := l.Firewall(sites.FirewallOp{Op: "apply", Config: &sites.FirewallConfig{Ports: []int{99999}}}); err == nil {
		t.Fatal("geçersiz port")
	}
}

func TestFail2banStatusAndBan(t *testing.T) {
	l, h := newFW()
	h.f2b = "Status\n|- Number of jail:\t2\n`- Jail list:\tsshd, bektos-wp-login\n"
	h.jailSt["sshd"] = "Status for the jail: sshd\n|- Filter\n`- Actions\n   |- Currently banned:\t1\n   |- Total banned:\t5\n   `- Banned IP list:\t203.0.113.9 not-an-ip\n"
	h.jailSt["bektos-wp-login"] = "Banned IP list:\t\nTotal banned:\t0\n"
	res, err := l.Firewall(sites.FirewallOp{Op: "status"})
	if err != nil || !res.F2BOK || len(res.Jails) != 2 || res.Jails[0].Total != 5 || len(res.Jails[0].Banned) != 1 || res.Jails[0].Banned[0] != "203.0.113.9" {
		t.Fatalf("%v %+v", err, res.Jails)
	}
	if _, err := l.Firewall(sites.FirewallOp{Op: "jail", Jail: "sshd", Action: "unban", IP: "203.0.113.9"}); err != nil || idx(h.fakeHost, "fail2ban-client set sshd unbanip 203.0.113.9") < 0 {
		t.Fatalf("%v %v", err, h.cmds)
	}
	for _, bad := range []sites.FirewallOp{
		{Op: "jail", Jail: "evil; rm -rf /", Action: "ban", IP: "203.0.113.9"},
		{Op: "jail", Jail: "nope", Action: "ban", IP: "203.0.113.9"},
		{Op: "jail", Jail: "sshd", Action: "ban", IP: "not-an-ip"},
		{Op: "jail", Jail: "sshd", Action: "ban", IP: "127.0.0.1"},
		{Op: "jail", Jail: "sshd", Action: "ban", IP: "198.51.100.5", ClientIP: "198.51.100.5"},
		{Op: "jail", Jail: "sshd", Action: "flush", IP: "203.0.113.9"},
	} {
		if _, err := l.Firewall(bad); err == nil {
			t.Errorf("kabul edildi: %+v", bad)
		}
	}
}

func TestWithAccessLogPatchesOnlyTheSiteBlock(t *testing.T) {
	conf := caddyConf("ornek.com", "/srv/sites/ornek.com/public", "/run/php/x.sock")
	got := withAccessLog(conf, "ornek.com")
	if !strings.Contains(got, "\nornek.com {\n\timport bektos_log\n\troot *") || strings.Count(got, logImport) != 1 {
		t.Fatalf("%s", got)
	}
	if strings.Contains(strings.SplitN(got, "\n\n", 2)[0], "bektos_log") {
		t.Fatal("www yönlendirme bloğuna eklenmemeli")
	}
	if withAccessLog(got, "ornek.com") != got {
		t.Fatal("ikinci kez eklememeli")
	}
	st := withAccessLog(stagingCaddyConf("st.ornek.com", "/p", "/s", "$2a$hash"), "st.ornek.com")
	if !strings.Contains(st, "st.ornek.com {\n\timport bektos_log\n") {
		t.Fatalf("staging: %s", st)
	}
	if withAccessLog("garip", "ornek.com") != "garip" {
		t.Fatal("tanımadığı içeriğe dokunmamalı")
	}
}

func TestWPLoginEnableAndRollback(t *testing.T) {
	l, h := newFW()
	h.f2b = "Jail list:\t"
	wp := caddyConf("a.com", "/p", "/s")
	h.vhosts = map[string]string{"a.com.caddy": "", "app.com.caddy": "", "_panel.caddy": ""}
	h.files[caddyDir+"/a.com.caddy"] = wp
	h.files[caddyDir+"/app.com.caddy"] = "app.com {\n\treverse_proxy 127.0.0.1:20000\n}\n"
	h.files[caddyDir+"/_panel.caddy"] = "panel.x {\n\tphp_fastcgi nope\n}\n"
	res, err := l.Firewall(sites.FirewallOp{Op: "wplogin", Enabled: true})
	if err != nil || !res.WPLogin {
		t.Fatalf("%v %+v", err, res)
	}
	if !strings.Contains(h.files[caddyDir+"/a.com.caddy"], logImport) || strings.Contains(h.files[caddyDir+"/app.com.caddy"], logImport) || strings.Contains(h.files[caddyDir+"/_panel.caddy"], logImport) {
		t.Fatal("yalnızca WordPress siteleri yamalanmalı")
	}
	if !strings.Contains(h.files[logSnippet], "output file "+accessLogPath) || !strings.Contains(h.files[f2bJailFile], "maxretry = 8") || !strings.Contains(h.files[f2bFilter], "wp-login") {
		t.Fatal("günlük parçacığı / jail / filtre yazılmalı")
	}
	if idx(h.fakeHost, "caddy validate") > idx(h.fakeHost, "systemctl reload caddy") {
		t.Fatal("önce doğrula, sonra yeniden yükle")
	}
	// validation failure rolls everything back
	l2, h2 := newFW()
	h2.vhosts = map[string]string{"a.com.caddy": ""}
	h2.files[caddyDir+"/a.com.caddy"] = wp
	h2.fakeHost.failOn = "caddy validate"
	if _, err := l2.Firewall(sites.FirewallOp{Op: "wplogin", Enabled: true}); err == nil {
		t.Fatal("hata beklenirdi")
	}
	if h2.files[caddyDir+"/a.com.caddy"] != wp || h2.files[logSnippet] != "" || h2.files[f2bJailFile] != "" {
		t.Fatal("başarısızlıkta her şey geri alınmalı")
	}
	// off
	if res, err := l.Firewall(sites.FirewallOp{Op: "wplogin", Enabled: false}); err != nil || res.WPLogin {
		t.Fatalf("%v %+v", err, res)
	}
}

func TestMaybeLogForNewVhosts(t *testing.T) {
	l, h := newFW()
	c := caddyConf("yeni.com", "/p", "/s")
	if l.maybeLog(context.Background(), c, "yeni.com") != c {
		t.Fatal("koruma kapalıyken dokunma")
	}
	h.files[logSnippet] = "x"
	if !strings.Contains(l.maybeLog(context.Background(), c, "yeni.com"), logImport) {
		t.Fatal("koruma açıkken yeni site günlüğü içermeli")
	}
}

func TestEgressMeasurementNeverDrops(t *testing.T) {
	r := renderRuleset(sites.FirewallConfig{EgressLog: true}, []int{22}, egressSets{UIDs: []int{1001, 1007}})
	for _, want := range []string{"set site_uids {\n\t\ttype uid\n\t\telements = { 1001, 1007 }", "counter egr_private {", "chain output {", "policy accept",
		"meta skuid @site_uids jump egress_measure", "bektos-egress lo: ", "bektos-egress private: ", "bektos-egress smtp: ", "oif lo tcp dport { 3306, 6379 }"} {
		if !strings.Contains(r, want) {
			t.Errorf("eksik %q:\n%s", want, r)
		}
	}
	if strings.Count(r, "flags skuid") != 4 {
		t.Errorf("her günlük kuralı gönderen uid'i de yazmalı (flags skuid):\n%s", r)
	}
	// the measurement must never carry a verdict other than accept
	meas := r[strings.Index(r, "chain egress_measure"):]
	for _, bad := range []string{"drop", "reject", "queue", "dnat", "snat", "redirect"} {
		if strings.Contains(meas, bad) {
			t.Errorf("ölçüm kipinde %q olmamalı:\n%s", bad, meas)
		}
	}
	if strings.Index(r, "set site_uids") > strings.Index(r, "chain egress_measure") || strings.Index(r, "chain egress_measure") > strings.Index(r, "chain output") {
		t.Fatal("küme ve sayaçlar zincirlerden, alt zincir da çağıranından önce tanımlanmalı")
	}
	// off by default: the ruleset is exactly what it was before the feature
	if off := renderRuleset(sites.FirewallConfig{Blocked: []string{"203.0.113.7"}}, []int{22}, egressSets{UIDs: []int{1001}}); strings.Contains(off, "egress") || strings.Contains(off, "site_uids") || strings.Contains(off, "chain output") {
		t.Fatalf("kapalıyken çıkış kuralı olmamalı:\n%s", off)
	}
	// empty uid set renders without an elements line (nft rejects `elements = {  }`)
	if e := renderRuleset(sites.FirewallConfig{EgressLog: true}, nil, egressSets{}); strings.Contains(e, "elements = {  }") || !strings.Contains(e, "set site_uids") {
		t.Fatalf("boş küme:\n%s", e)
	}
}

func TestEgressApplyKeepsTableAndSyncsUIDs(t *testing.T) {
	l, h := newFW()
	h.fakeHost.files[fwState] = `{"egress_log":true,"ports":[],"blocked":[]}`
	h.loaded = true
	l.EgressSync()
	var script string
	for i, c := range h.fakeHost.cmds {
		if strings.HasPrefix(c, "nft -f -") {
			script = h.fakeHost.stdins[i]
		}
	}
	if !strings.HasPrefix(script, "flush set inet bektos site_uids\n") {
		t.Fatalf("küme önce boşaltılmalı: %q", script)
	}
	// off: nothing is touched
	l2, h2 := newFW()
	h2.loaded = true
	l2.EgressSync()
	for _, c := range h2.fakeHost.cmds {
		if strings.HasPrefix(c, "nft -f -") {
			t.Fatalf("ölçüm kapalıyken nft çağrılmamalı: %s", c)
		}
	}
	// applying only the measurement flag loads a table (it is not "nothing to enforce")
	l3, h3 := newFW()
	res, err := l3.Firewall(sites.FirewallOp{Op: "apply", Config: &sites.FirewallConfig{EgressLog: true}, PanelPort: 8443})
	if err != nil || !h3.loaded {
		t.Fatalf("tablo yüklenmeli: %v %+v", err, res)
	}
	if res.Pending {
		t.Fatal("ölçüm kipi onay beklememeli (hiçbir şeyi düşürmez)")
	}
}

func TestEgressBlockMetaRules(t *testing.T) {
	// block only: reject rules for site users, no measurement chain, nothing else touched
	r := renderRuleset(sites.FirewallConfig{EgressBlockMeta: true}, []int{22}, egressSets{UIDs: []int{1001}})
	for _, want := range []string{"set site_uids", "elements = { 1001 }", "chain output {", "policy accept",
		"meta skuid @site_uids ip daddr 169.254.0.0/16 counter name egr_meta_blocked reject", "ip6 daddr fd00:ec2::254"} {
		if !strings.Contains(r, want) {
			t.Errorf("eksik %q:\n%s", want, r)
		}
	}
	if strings.Contains(r, "egress_measure") || strings.Contains(r, "bektos-egress") {
		t.Fatalf("yalnızca engel açıkken ölçüm zinciri olmamalı:\n%s", r)
	}
	out := r[strings.Index(r, "chain output"):]
	if strings.Contains(out, "drop") || strings.Count(out, "reject") != 2 {
		t.Fatalf("yalnızca iki reject kuralı beklenir:\n%s", out)
	}
	// every blocking rule is limited to site users: root, Caddy and the panel must never match
	for _, ln := range strings.Split(out, "\n") {
		if strings.Contains(ln, "reject") && !strings.Contains(ln, "meta skuid @site_uids") {
			t.Fatalf("reject kuralı site kullanıcılarıyla sınırlı değil: %s", ln)
		}
	}
	// both on: the block comes BEFORE the measurement jump, and the sub-chain is defined before the output chain
	b := renderRuleset(sites.FirewallConfig{EgressLog: true, EgressBlockMeta: true}, nil, egressSets{})
	if !(strings.Index(b, "reject") < strings.Index(b, "jump egress_measure") && strings.Index(b, "chain egress_measure") < strings.Index(b, "chain output")) {
		t.Fatalf("sıra yanlış:\n%s", b)
	}
	// off: nothing
	if o := renderRuleset(sites.FirewallConfig{Blocked: []string{"203.0.113.7"}}, nil, egressSets{}); strings.Contains(o, "reject") || strings.Contains(o, "site_uids") {
		t.Fatalf("kapalıyken kural olmamalı:\n%s", o)
	}
	// the flag alone keeps the table loaded and needs no confirmation (admin access is unaffected)
	l, h := newFW()
	res, err := l.Firewall(sites.FirewallOp{Op: "apply", Config: &sites.FirewallConfig{EgressBlockMeta: true}, PanelPort: 8443})
	if err != nil || !h.loaded || res.Pending {
		t.Fatalf("tablo yüklenmeli, onay istememeli: %v %+v", err, res)
	}
	// and the uid set is kept fresh for it
	l2, h2 := newFW()
	h2.fakeHost.files[fwState] = `{"egress_block_meta":true,"ports":[],"blocked":[]}`
	h2.loaded = true
	l2.EgressSync()
	found := false
	for _, c := range h2.fakeHost.cmds {
		found = found || strings.HasPrefix(c, "nft -f -")
	}
	if !found {
		t.Fatal("yalnızca engel açıkken de uid kümesi yenilenmeli")
	}
}

func TestEgressBlockLocalRules(t *testing.T) {
	cfg := sites.FirewallConfig{EgressBlockLocal: true, EgressLoPorts: []int{9200}}
	r := renderRuleset(cfg, []int{22}, egressSets{UIDs: []int{1001, 1002}, Own: []uidPort{{1001, 20000}, {1002, 20001}}})
	for _, want := range []string{"set site_own_ports {\n\t\ttype uid . inet_service\n\t\telements = { 1001 . 20000, 1002 . 20001 }",
		"chain egress_block_local {", "ct state established,related return", "tcp dport { 53, 80, 443, 3306, 6379, 9200 } return", "udp dport 53 return",
		"meta skuid . tcp dport @site_own_ports return", "bektos-egress lo-block: ", "meta skuid @site_uids oif lo jump egress_block_local"} {
		if !strings.Contains(r, want) {
			t.Errorf("eksik %q:\n%s", want, r)
		}
	}
	blk := r[strings.Index(r, "chain egress_block_local"):strings.Index(r, "chain output")]
	// the panel port and the app port range must NOT be in the allow list (that is the point of the filter)
	for _, bad := range []string{"8443", "20000", "2019", "5432", "25,"} {
		if strings.Contains(strings.Split(blk, "own_ports")[0], bad) {
			t.Errorf("izin listesinde %q olmamalı:\n%s", bad, blk)
		}
	}
	// only the very last rule has no match conditions: everything not returned above is rejected
	if !strings.HasSuffix(strings.TrimSpace(blk), "reject\n\t}") && !strings.Contains(blk, "\t\treject\n\t}") {
		t.Fatalf("son kural reject olmalı:\n%s", blk)
	}
	// the jump is restricted to site users on the loopback; blocked chain is defined before output, sets before both
	if !(strings.Index(r, "set site_own_ports") < strings.Index(r, "chain egress_block_local") && strings.Index(r, "chain egress_block_local") < strings.Index(r, "chain output")) {
		t.Fatalf("tanım sırası:\n%s", r)
	}
	// with the measurement on, the measurement still sees what the block lets through (jump comes after)
	both := renderRuleset(sites.FirewallConfig{EgressLog: true, EgressBlockLocal: true}, nil, egressSets{})
	if strings.Index(both, "jump egress_block_local") > strings.Index(both, "jump egress_measure") {
		t.Fatalf("engel ölçümden önce gelmeli:\n%s", both)
	}
	// off: nothing; ports are validated
	if o := renderRuleset(sites.FirewallConfig{EgressBlockMeta: true}, nil, egressSets{}); strings.Contains(o, "egress_block_local") {
		t.Fatalf("kapalıyken yerel engel olmamalı:\n%s", o)
	}
	if _, err := sites.NormalizeFirewall(sites.FirewallConfig{EgressLoPorts: []int{0}}); err == nil {
		t.Fatal("geçersiz yerel port kabul edildi")
	}
	if c, err := sites.NormalizeFirewall(sites.FirewallConfig{EgressBlockLocal: true, EgressLoPorts: []int{9200, 9200, 81}}); err != nil || len(c.EgressLoPorts) != 2 || c.EgressLoPorts[0] != 81 || !c.EgressBlockLocal {
		t.Fatalf("%v %+v", err, c)
	}
}

func TestEgressContentsFindsOwnPorts(t *testing.T) {
	l, h := newFW()
	h.findOut = "a.com 1001\nb.com 1002\nroot.com 0\nsys.com 120\nc.com 1001\njunk\n"
	h.grepOut = caddyDir + "/a.com.caddy:reverse_proxy 127.0.0.1:20000\n" +
		caddyDir + "/b.com.caddy:reverse_proxy 127.0.0.1:20001\n" +
		caddyDir + "/b.com.caddy:reverse_proxy 127.0.0.1:20001\n" + // duplicate line
		caddyDir + "/gone.com.caddy:reverse_proxy 127.0.0.1:20002\n" + // vhost without a site folder: no uid, skipped
		caddyDir + "/root.com.caddy:reverse_proxy 127.0.0.1:20003\n" + // root-owned folder is not a site user
		caddyDir + "/c.com.caddy:reverse_proxy   127.0.0.1:20004\n"
	e := l.egressContents(context.Background())
	if len(e.UIDs) != 2 || e.UIDs[0] != 1001 || e.UIDs[1] != 1002 {
		t.Fatalf("uid'ler (kök ve sistem hesapları dışarıda): %+v", e.UIDs)
	}
	want := []uidPort{{1001, 20000}, {1001, 20004}, {1002, 20001}}
	if len(e.Own) != len(want) {
		t.Fatalf("kendi portlar: %+v", e.Own)
	}
	for i := range want {
		if e.Own[i] != want[i] {
			t.Fatalf("kendi portlar: %+v", e.Own)
		}
	}
	// the sync script carries both sets in ONE nft transaction
	h.loaded = true
	h.fakeHost.files[fwState] = `{"egress_block_local":true,"ports":[],"blocked":[]}`
	l.EgressSync()
	var script string
	for i, c := range h.fakeHost.cmds {
		if strings.HasPrefix(c, "nft -f -") {
			script = h.fakeHost.stdins[i]
		}
	}
	for _, w := range []string{"flush set inet bektos site_uids\nflush set inet bektos site_own_ports\n", "site_uids { 1001, 1002 }", "site_own_ports { 1001 . 20000, 1001 . 20004, 1002 . 20001 }"} {
		if !strings.Contains(script, w) {
			t.Errorf("eksik %q: %q", w, script)
		}
	}
}
