package agent

import (
	"context"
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
func egressOn(cfg sites.FirewallConfig) bool { return cfg.EgressLog || cfg.EgressBlockMeta }

// egressOutput renders the measurement sub-chain (when on) and the output chain with the enabled rules.
func egressOutput(cfg sites.FirewallConfig) string {
	s := ""
	if cfg.EgressLog {
		s += egressChain
	}
	s += "\tchain output {\n\t\ttype filter hook output priority -10; policy accept;\n"
	if cfg.EgressBlockMeta {
		s += egressMetaRules
	}
	if cfg.EgressLog {
		s += egressMeasureJump
	}
	return s + "\t}\n"
}

var egressCounterNames = []string{"egr_lo_db", "egr_lo_dns", "egr_lo_other", "egr_private", "egr_smtp", "egr_meta_blocked"}

// egressObjects declares the uid set and the named counters the output chain uses (before the chains, like the
// other sets of the table).
func egressObjects(uids []int) string {
	s := "\tset site_uids {\n\t\ttype uid\n"
	if len(uids) > 0 {
		var ps []string
		for _, u := range uids {
			ps = append(ps, strconv.Itoa(u))
		}
		s += "\t\telements = { " + strings.Join(ps, ", ") + " }\n"
	}
	s += "\t}\n"
	for _, c := range egressCounterNames {
		s += "\tcounter " + c + " {\n\t}\n"
	}
	return s
}

// siteUIDs lists the uids that own a site folder (one per site, see useradd in wordpress.go and friends). Root and
// system accounts are left out: a mistake here must never put a system service into the measured set.
func (l *Linux) siteUIDs(ctx context.Context) []int {
	out, err := l.H.Run(ctx, "", "find", sitesRoot, "-mindepth", "1", "-maxdepth", "1", "-printf", "%U\n")
	if err != nil {
		return nil
	}
	seen := map[int]bool{}
	var uids []int
	for _, f := range strings.Fields(out) {
		if n, e := strconv.Atoi(f); e == nil && n >= 1000 && n < 65534 && !seen[n] {
			seen[n] = true
			uids = append(uids, n)
		}
	}
	sort.Ints(uids)
	return uids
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
	script := "flush set inet bektos site_uids\n"
	if uids := l.siteUIDs(ctx); len(uids) > 0 {
		var ps []string
		for _, u := range uids {
			ps = append(ps, strconv.Itoa(u))
		}
		script += "add element inet bektos site_uids { " + strings.Join(ps, ", ") + " }\n"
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
