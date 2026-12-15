package agent

import (
	"context"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// Egress filter, step 1 = measurement mode (docs/egress-plan.md, section 5 step 1). While FirewallConfig.EgressLog is on, the bektOS
// nftables table gets an `output` chain that looks ONLY at packets sent by site users (uid set `site_uids`; a positive match) and, for
// the three groups a later filter would drop, counts and logs them. Nothing is dropped or rejected: the chain's
// policy is accept and no rule has a verdict other than accept. Log lines carry the prefix "bektos-egress" and go to
// the kernel log (journalctl -k | grep bektos-egress), with the sending uid (`flags skuid`: UID=...).
const egressChain = "\tchain egress_measure {\n" +
	"\t\tct state established,related accept\n" +
	"\t\toif lo tcp dport { 3306, 6379 } counter name egr_lo_db accept\n" +
	"\t\toif lo meta l4proto { tcp, udp } th dport 53 counter name egr_lo_dns accept\n" +
	"\t\toif lo counter name egr_lo_other limit rate 10/second burst 20 packets log prefix \"bektos-egress lo: \" flags skuid accept\n" +
	"\t\tip daddr { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16, 100.64.0.0/10 } counter name egr_private limit rate 10/second burst 20 packets log prefix \"bektos-egress private: \" flags skuid accept\n" +
	"\t\tip6 daddr { fc00::/7, fe80::/10 } counter name egr_private limit rate 10/second burst 20 packets log prefix \"bektos-egress private: \" flags skuid accept\n" +
	"\t\ttcp dport { 25, 465, 587 } counter name egr_smtp limit rate 10/second burst 20 packets log prefix \"bektos-egress smtp: \" flags skuid accept\n" +
	"\t}\n"

// egressMetaRules rejects (not silently drops: apps fail fast instead of hanging) site users' packets to the metadata
// addresses. It runs before the measurement jump, so blocked packets are not also counted as "private".
const egressMetaRules = "\t\tmeta skuid @site_uids ip daddr 169.254.0.0/16 counter name egr_meta_blocked reject\n" +
	"\t\tmeta skuid @site_uids ip6 daddr fd00:ec2::254 counter name egr_meta_blocked reject\n"

const egressMeasureJump = "\t\tmeta skuid @site_uids jump egress_measure\n"

// egressOn: any feature that needs the output chain and the uid set.
func egressOn(cfg sites.FirewallConfig) bool {
	return cfg.EgressLog || cfg.EgressBlockMeta || cfg.EgressBlockLocal
}

// egressOutput renders the measurement sub-chain (when on) and the output chain with the enabled rules.
func egressOutput(cfg sites.FirewallConfig) string {
	s := ""
	if cfg.EgressLog {
		s += egressChain
	}
	if cfg.EgressBlockLocal {
		s += egressBlockChain(cfg.EgressLoPorts)
	}
	s += "\tchain output {\n\t\ttype filter hook output priority -10; policy accept;\n"
	if cfg.EgressBlockMeta {
		s += egressMetaRules
	}
	if cfg.EgressBlockLocal {
		s += "\t\tmeta skuid @site_uids oif lo jump egress_block_local\n"
	}
	if cfg.EgressLog {
		s += egressMeasureJump
	}
	return s + "\t}\n"
}

var egressCounterNames = []string{"egr_lo_db", "egr_lo_dns", "egr_lo_other", "egr_private", "egr_smtp", "egr_meta_blocked", "egr_lo_blocked"}

// egressBlockChain: what a site user may open on the loopback. `return` goes back to the output chain (the
// measurement jump after it still sees the packet); the last rule rejects, counts and logs everything else.
// Replies of established connections pass, so a site's own server can answer whoever was allowed to reach it
// (Caddy, itself).
func egressBlockChain(extra []int) string {
	ports := []string{"53", "80", "443", "3306", "6379"}
	for _, p := range extra {
		ports = append(ports, strconv.Itoa(p))
	}
	return "\tchain egress_block_local {\n" +
		"\t\tct state established,related return\n" +
		"\t\ttcp dport { " + strings.Join(ports, ", ") + " } return\n" +
		"\t\tudp dport 53 return\n" +
		"\t\tmeta skuid . tcp dport @site_own_ports return\n" +
		"\t\tcounter name egr_lo_blocked limit rate 10/second burst 20 packets log prefix \"bektos-egress lo-block: \" flags skuid reject\n" +
		"\t\treject\n" +
		"\t}\n"
}

// uidPort is one site's own app port (Node, Next.js, ...): that site's user may connect to it on the loopback.
type uidPort struct{ UID, Port int }

// egressSets are the dynamic contents of the table: the site uids and their own ports.
type egressSets struct {
	UIDs []int
	Own  []uidPort
}

func (e egressSets) ownElements() string {
	var ps []string
	for _, o := range e.Own {
		ps = append(ps, strconv.Itoa(o.UID)+" . "+strconv.Itoa(o.Port))
	}
	return strings.Join(ps, ", ")
}

// egressObjects declares the uid sets and the named counters the output chain uses (before the chains, like the
// other sets of the table).
func egressObjects(e egressSets) string {
	uids := e.UIDs
	s := "\tset site_uids {\n\t\ttype uid\n"
	if len(uids) > 0 {
		var ps []string
		for _, u := range uids {
			ps = append(ps, strconv.Itoa(u))
		}
		s += "\t\telements = { " + strings.Join(ps, ", ") + " }\n"
	}
	s += "\t}\n"
	s += "\tset site_own_ports {\n\t\ttype uid . inet_service\n"
	if len(e.Own) > 0 {
		s += "\t\telements = { " + e.ownElements() + " }\n"
	}
	s += "\t}\n"
	for _, c := range egressCounterNames {
		s += "\tcounter " + c + " {\n\t}\n"
	}
	return s
}

// siteUIDs lists the uids that own a site folder (one per site, see useradd in wordpress.go and friends). Root and
// system accounts are left out: a mistake here must never put a system service into the measured set.
func (l *Linux) siteUIDs(ctx context.Context) []int { return l.egressContents(ctx).UIDs }

var proxyPortRe = regexp.MustCompile(`reverse_proxy\s+127\.0\.0\.1:(\d+)`)

// egressContents reads the site uids (owner of each /srv/sites/<domain>) and each site's own app port (from the
// reverse_proxy line of its Caddy vhost, which is where Node, Next.js and catalog apps get their port).
func (l *Linux) egressContents(ctx context.Context) egressSets {
	var e egressSets
	out, err := l.H.Run(ctx, "", "find", sitesRoot, "-mindepth", "1", "-maxdepth", "1", "-printf", "%f %U\n")
	if err != nil {
		return e
	}
	owner := map[string]int{}
	seen := map[int]bool{}
	for _, ln := range strings.Split(out, "\n") {
		f := strings.Fields(ln)
		if len(f) != 2 {
			continue
		}
		if n, e2 := strconv.Atoi(f[1]); e2 == nil && n >= 1000 && n < 65534 {
			owner[f[0]] = n
			if !seen[n] {
				seen[n] = true
				e.UIDs = append(e.UIDs, n)
			}
		}
	}
	sort.Ints(e.UIDs)
	if pout, perr := l.H.Run(ctx, "", "grep", "-rEoH", "reverse_proxy[[:space:]]+127\\.0\\.0\\.1:[0-9]+", "--", caddyDir); perr == nil {
		dup := map[uidPort]bool{}
		for _, ln := range strings.Split(pout, "\n") {
			i := strings.Index(ln, ":reverse_proxy")
			if i < 0 {
				continue
			}
			domain := strings.TrimSuffix(path.Base(ln[:i]), ".caddy")
			m := proxyPortRe.FindStringSubmatch(ln[i:])
			uid, ok := owner[domain]
			if m == nil || !ok {
				continue
			}
			if p, e2 := strconv.Atoi(m[1]); e2 == nil && p > 0 && p < 65536 && !dup[uidPort{uid, p}] {
				dup[uidPort{uid, p}] = true
				e.Own = append(e.Own, uidPort{uid, p})
			}
		}
		sort.Slice(e.Own, func(i, j int) bool {
			if e.Own[i].UID != e.Own[j].UID {
				return e.Own[i].UID < e.Own[j].UID
			}
			return e.Own[i].Port < e.Own[j].Port
		})
	}
	return e
}

// EgressSync refreshes the uid set in the live table (new sites appear, deleted ones go) in one nft transaction.
// It does nothing unless measurement mode is on and the table is loaded.
func (l *Linux) EgressSync() {
	l.mu.Lock()
	defer l.mu.Unlock()
	ctx := context.Background()
	if !egressOn(l.fwLoad(ctx)) {
		return
	}
	if _, e := l.H.Run(ctx, "", "nft", "list", "table", "inet", "bektos"); e != nil {
		return
	}
	e := l.egressContents(ctx)
	script := "flush set inet bektos site_uids\nflush set inet bektos site_own_ports\n"
	if len(e.UIDs) > 0 {
		var ps []string
		for _, u := range e.UIDs {
			ps = append(ps, strconv.Itoa(u))
		}
		script += "add element inet bektos site_uids { " + strings.Join(ps, ", ") + " }\n"
	}
	if len(e.Own) > 0 {
		script += "add element inet bektos site_own_ports { " + e.ownElements() + " }\n"
	}
	_, _ = l.H.Run(ctx, script, "nft", "-f", "-")
}

// EgressSyncLoop runs EgressSync now and then every `every`. A site created between two runs is measured from the
// next run on (a gap of at most `every`).
func (l *Linux) EgressSyncLoop(every time.Duration) {
	for {
		l.EgressSync()
		time.Sleep(every)
	}
}

var egressCounterRe = regexp.MustCompile(`counter (egr_[a-z_]+) \{\s*packets (\d+) bytes \d+`)

func (l *Linux) egressCounts(ctx context.Context) map[string]int64 {
	out, err := l.H.Run(ctx, "", "nft", "list", "counters", "table", "inet", "bektos")
	m := map[string]int64{}
	if err != nil {
		return m
	}
	for _, g := range egressCounterRe.FindAllStringSubmatch(out, -1) {
		if n, e := strconv.ParseInt(g[2], 10, 64); e == nil {
			m[g[1]] = n
		}
	}
	return m
}
