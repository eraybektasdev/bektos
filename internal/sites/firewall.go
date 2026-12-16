package sites

import (
	"fmt"
	"net"
	"sort"
	"strings"
)

// FirewallConfig is what the admin controls. In strict mode (DefaultDeny) only SSH, web, the panel and Ports are
// reachable from outside; Blocked addresses are dropped in either mode.
type FirewallConfig struct {
	DefaultDeny bool     `json:"default_deny"`
	Ports       []int    `json:"ports"`   // extra TCP ports opened in strict mode
	Blocked     []string `json:"blocked"` // IPs or CIDR ranges
	// EgressLog is the measurement mode for outbound traffic of site users: counts and logs what a later egress
	// filter would drop (other tenants' loopback ports, private networks, SMTP). It never drops anything.
	EgressLog bool `json:"egress_log"`
	// EgressBlockMeta rejects site users' connections to the cloud metadata address (169.254.0.0/16 and the AWS
	// IPv6 one). Independent of EgressLog; admin access and root are untouched.
	EgressBlockMeta bool `json:"egress_block_meta"`
	// EgressBlockLocal stops site users from opening connections to other local services: on the loopback they may
	// only reach web (80/443), DNS (53), MariaDB (3306), Redis (6379), EgressLoPorts and their own app port. This
	// closes the way from one tenant to another tenant's app (and to the panel).
	EgressBlockLocal bool  `json:"egress_block_local"`
	EgressLoPorts    []int `json:"egress_lo_ports"` // extra loopback ports site users may reach
}

// FirewallOp: status | apply | confirm | cancel | jail (ban/unban in fail2ban) | wplogin (WordPress login protection)
type FirewallOp struct {
	Op        string          `json:"op"`
	Config    *FirewallConfig `json:"config,omitempty"`
	Jail      string          `json:"jail,omitempty"`
	IP        string          `json:"ip,omitempty"`
	Action    string          `json:"action,omitempty"` // ban | unban
	Enabled   bool            `json:"enabled,omitempty"`
	PanelPort int             `json:"panel_port,omitempty"` // supplied by the panel: stays open so the admin is not locked out
	ClientIP  string          `json:"client_ip,omitempty"`  // supplied by the panel: refused as a block target
}

type F2BJail struct {
	Name   string   `json:"name"`
	Banned []string `json:"banned"`
	Total  int      `json:"total_banned"`
}

type FirewallResult struct {
	Config      FirewallConfig `json:"config"`
	Active      bool           `json:"active"`  // the nftables table is loaded
	Pending     bool           `json:"pending"` // applied but not yet confirmed; reverts by itself
	PendingSecs int            `json:"pending_seconds,omitempty"`
	AlwaysOpen  []int          `json:"always_open"` // ports strict mode never closes (ssh, web, panel)
	NftOK       bool           `json:"nft_installed"`
	F2BOK       bool           `json:"fail2ban_installed"`
	Jails       []F2BJail      `json:"jails"`
	WPLogin     bool           `json:"wp_login_protection"`
	Steps       []string       `json:"steps,omitempty"`
	// EgressCounts: packets per measurement counter (egr_lo_other, egr_lo_db, egr_lo_dns, egr_private, egr_smtp);
	// only filled while EgressLog is on. The counters restart whenever the rules are re-applied.
	// egr_meta_blocked counts the rejected metadata connections while EgressBlockMeta is on.
	EgressCounts map[string]int64 `json:"egress_counts,omitempty"`
}

const MaxBlocked = 500

// NormalizeBlock validates an IP or CIDR and returns its canonical form. Loopback, unspecified and very wide
// ranges are refused: blocking them can only be a mistake.
func NormalizeBlock(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 64 {
		return "", fmt.Errorf("geçersiz IP adresi")
	}
	if !strings.Contains(s, "/") {
		ip := net.ParseIP(s)
		if ip == nil {
			return "", fmt.Errorf("geçersiz IP adresi: %q", s)
		}
		if ip.IsLoopback() || ip.IsUnspecified() {
			return "", fmt.Errorf("bu adres engellenemez: %s", s)
		}
		return ip.String(), nil
	}
	ip, n, err := net.ParseCIDR(s)
	if err != nil {
		return "", fmt.Errorf("geçersiz IP aralığı: %q", s)
	}
	ones, bits := n.Mask.Size()
	if (bits == 32 && ones < 8) || (bits == 128 && ones < 16) {
		return "", fmt.Errorf("aralık çok geniş (IPv4 için en az /8, IPv6 için /16): %s", s)
	}
	if ip.IsLoopback() || ip.IsUnspecified() {
		return "", fmt.Errorf("bu adres engellenemez: %s", s)
	}
	return n.String(), nil
}

// Contains reports whether the block entry (IP or CIDR) covers ip.
func BlockCovers(entry, ip string) bool {
	c := net.ParseIP(ip)
	if c == nil {
		return false
	}
	if _, n, err := net.ParseCIDR(entry); err == nil {
		return n.Contains(c)
	}
	e := net.ParseIP(entry)
	return e != nil && e.Equal(c)
}

// NormalizeFirewall validates and canonicalises a whole config (sorted, de-duplicated).
func NormalizeFirewall(c FirewallConfig) (FirewallConfig, error) {
	out := FirewallConfig{DefaultDeny: c.DefaultDeny, EgressLog: c.EgressLog, EgressBlockMeta: c.EgressBlockMeta, EgressBlockLocal: c.EgressBlockLocal, EgressLoPorts: []int{}, Ports: []int{}, Blocked: []string{}}
	seenP := map[int]bool{}
	for _, p := range c.Ports {
		if p < 1 || p > 65535 {
			return out, fmt.Errorf("geçersiz port: %d", p)
		}
		if !seenP[p] {
			seenP[p] = true
			out.Ports = append(out.Ports, p)
		}
	}
	if len(out.Ports) > 30 {
		return out, fmt.Errorf("en fazla 30 ek port")
	}
	sort.Ints(out.Ports)
	seenL := map[int]bool{}
	for _, p := range c.EgressLoPorts {
		if p < 1 || p > 65535 {
			return out, fmt.Errorf("geçersiz yerel port: %d", p)
		}
		if !seenL[p] {
			seenL[p] = true
			out.EgressLoPorts = append(out.EgressLoPorts, p)
		}
	}
	if len(out.EgressLoPorts) > 20 {
		return out, fmt.Errorf("en fazla 20 ek yerel port")
	}
	sort.Ints(out.EgressLoPorts)
	seenB := map[string]bool{}
	for _, b := range c.Blocked {
		n, err := NormalizeBlock(b)
		if err != nil {
			return out, err
		}
		if !seenB[n] {
			seenB[n] = true
			out.Blocked = append(out.Blocked, n)
		}
	}
	if len(out.Blocked) > MaxBlocked {
		return out, fmt.Errorf("en fazla %d engelli adres", MaxBlocked)
	}
	sort.Strings(out.Blocked)
	return out, nil
}
