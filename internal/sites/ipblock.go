package sites

import (
	"fmt"
	"net/netip"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Site bazlı IP engeli, izin listesi ve hotlink koruması. Sitenin kendi Caddy vhost'unda tek bir yönetilen blokta
// durur (ajan üretir). Kullanıcı girdisi Caddy söz dizimine hiçbir zaman doğrudan gömülmez: IP/CIDR netip ile
// ayrıştırılıp yeniden yazılır, yollar ve alan adları dar bir karakter kümesine karşı doğrulanır.

const (
	MaxIPDeny      = 200
	MaxIPAllow     = 50
	MaxIPNote      = 60
	MaxIPOnlyPaths = 10
	MaxHotExt      = 30
	MaxHotAllowed  = 20
)

// DefaultHotlinkExtensions is what hotlink protection covers when none is chosen.
var DefaultHotlinkExtensions = []string{"jpg", "jpeg", "png", "gif", "webp", "avif", "svg", "ico", "bmp", "mp4", "webm", "mp3", "ogg", "wav"}

// IPEntry is one IP address or CIDR range with an optional human note ("saldırgan", "ofis").
type IPEntry struct {
	Value string `json:"value"`
	Note  string `json:"note,omitempty"`
}

// Hotlink is the hotlink-protection setting: requests for the listed file types whose Referer is another site get 403.
// The site's own domain (and its subdomains) is always allowed; Allowed adds more referring domains (each also covers
// its subdomains). Settings stay saved when protection is switched off.
type Hotlink struct {
	Enabled    bool     `json:"enabled"`
	Extensions []string `json:"extensions,omitempty"`
	Allowed    []string `json:"allowed,omitempty"`
	BlockEmpty bool     `json:"block_empty,omitempty"` // also block requests with no Referer (direct visits to the file)
}

// IPBlockConfig is everything this feature manages for one site.
//
// Evaluation order (first match wins): an Allow entry always passes; a Deny entry gets 403; with AllowOnly every
// address that is not in Allow gets 403 (for the whole site, or only OnlyPaths when given).
type IPBlockConfig struct {
	Deny      []IPEntry `json:"deny"`
	Allow     []IPEntry `json:"allow"`
	AllowOnly bool      `json:"allow_only"`
	OnlyPaths []string  `json:"only_paths"`
	Hotlink   Hotlink   `json:"hotlink"`
}

// IPBlockOp is one typed operation.
//
//	get
//	deny_add / allow_add   Entry (an existing value is replaced: its note changes)
//	deny_del / allow_del   Value
//	mode_set               AllowOnly, Paths (only meaningful with AllowOnly; empty = whole site)
//	hotlink_set            Hotlink
type IPBlockOp struct {
	Op        string   `json:"op"`
	Entry     *IPEntry `json:"entry,omitempty"`
	Value     string   `json:"value,omitempty"`
	AllowOnly bool     `json:"allow_only,omitempty"`
	Paths     []string `json:"paths,omitempty"`
	Hotlink   *Hotlink `json:"hotlink,omitempty"`
}

// IPBlockResult is the agent's answer: the site's configuration after the operation.
type IPBlockResult struct {
	Config IPBlockConfig `json:"config"`
	Steps  []string      `json:"steps,omitempty"`
}

// EmptyIPBlock is the configuration of a site that never used the feature.
func EmptyIPBlock() IPBlockConfig {
	return IPBlockConfig{Deny: []IPEntry{}, Allow: []IPEntry{}, OnlyPaths: []string{}}
}

var hotExtRe = regexp.MustCompile(`^[a-z0-9]{1,8}$`)

// NormIP canonicalizes an IP address or CIDR range: masked prefix, a single-address prefix written as the address,
// IPv4-mapped IPv6 unwrapped. The whole internet (/0), unspecified and multicast addresses are refused: use the
// allow-list mode to close a site instead.
func NormIP(s string) (string, error) {
	s = strings.TrimSpace(s)
	bad := fmt.Errorf("geçersiz IP ya da CIDR: %s", clipStr(s, 45))
	if s == "" || len(s) > 45 {
		return "", bad
	}
	if p, err := netip.ParsePrefix(s); err == nil {
		a := p.Addr()
		if p.Bits() == 0 {
			return "", fmt.Errorf("0 uzunluklu önek (tüm internet) engellenemez; siteyi kapatmak için “yalnız izinli IP’ler” kipini kullanın")
		}
		if a.Zone() != "" || a.Is4In6() {
			return "", bad
		}
		p = p.Masked()
		if p.Addr().IsUnspecified() || p.Addr().IsMulticast() {
			return "", bad
		}
		if p.Bits() == p.Addr().BitLen() {
			return p.Addr().String(), nil
		}
		return p.String(), nil
	}
	if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
		a = a.Unmap()
		if a.IsUnspecified() || a.IsMulticast() {
			return "", bad
		}
		return a.String(), nil
	}
	return "", bad
}

// IPPrefix parses a canonical entry value (NormIP output) as a prefix.
func IPPrefix(v string) (netip.Prefix, bool) {
	if p, err := netip.ParsePrefix(v); err == nil {
		return p, true
	}
	if a, err := netip.ParseAddr(v); err == nil {
		return netip.PrefixFrom(a, a.BitLen()), true
	}
	return netip.Prefix{}, false
}

// IPCovers reports whether the entry value (address or CIDR) contains ip.
func IPCovers(value, ip string) bool {
	p, ok := IPPrefix(value)
	if !ok {
		return false
	}
	a, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return false
	}
	return p.Contains(a.Unmap())
}

// IPWide reports whether an entry covers a very large range (IPv4 /8 or wider, IPv6 /32 or wider): blocking it needs
// the domain typed back.
func IPWide(value string) bool {
	p, ok := IPPrefix(value)
	if !ok {
		return false
	}
	if p.Addr().Is4() {
		return p.Bits() <= 8
	}
	return p.Bits() <= 32
}

func noteOK(n string) bool {
	for _, c := range n {
		if unicode.IsControl(c) || c == 0x2028 || c == 0x2029 {
			return false
		}
	}
	return true
}

// NormIPEntry validates one entry and returns it in canonical form.
func NormIPEntry(e IPEntry) (IPEntry, error) {
	v, err := NormIP(e.Value)
	if err != nil {
		return e, err
	}
	n := strings.TrimSpace(e.Note)
	if utf8.RuneCountInString(n) > MaxIPNote || !noteOK(n) {
		return e, fmt.Errorf("not en fazla %d karakter olmalı (satır sonu içeremez)", MaxIPNote)
	}
	return IPEntry{Value: v, Note: n}, nil
}

// NormIPPaths validates the paths an allow-only mode is limited to ("/wp-admin", "/giris"); "/" means the whole site
// and is returned as no path at all.
func NormIPPaths(ps []string) ([]string, error) {
	if len(ps) > MaxIPOnlyPaths {
		return nil, fmt.Errorf("en fazla %d yol", MaxIPOnlyPaths)
	}
	out := []string{}
	seen := map[string]bool{}
	for _, p := range ps {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !ValidRedirectFrom(p) {
			return nil, fmt.Errorf("yol / ile başlamalı (örn. /wp-admin); joker, .., // ve sorgu dizesi kullanılamaz: %s", clipStr(p, 40))
		}
		if p == "/" {
			return []string{}, nil
		}
		p = strings.TrimRight(p, "/")
		k := strings.ToLower(p)
		if !seen[k] {
			seen[k] = true
			out = append(out, p)
		}
	}
	return out, nil
}

// NormHotlink validates the setting and returns it canonical (extensions lower-case without dot, defaults filled in
// when enabled with none, domains normalized).
func NormHotlink(h Hotlink) (Hotlink, error) {
	var exts []string
	seen := map[string]bool{}
	for _, x := range h.Extensions {
		x = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(x), "."))
		if x == "" {
			continue
		}
		if !hotExtRe.MatchString(x) {
			return h, fmt.Errorf("geçersiz uzantı: %s (harf ve rakam, en fazla 8 karakter)", clipStr(x, 20))
		}
		if !seen[x] {
			seen[x] = true
			exts = append(exts, x)
		}
	}
	if len(exts) > MaxHotExt {
		return h, fmt.Errorf("en fazla %d uzantı", MaxHotExt)
	}
	if len(exts) == 0 {
		exts = append([]string(nil), DefaultHotlinkExtensions...)
	}
	var allowed []string
	seen = map[string]bool{}
	for _, d := range h.Allowed {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		n, err := ValidateDomain(strings.TrimPrefix(d, "*."))
		if err != nil {
			return h, fmt.Errorf("geçersiz alan adı: %s", clipStr(d, 60))
		}
		if !seen[n] {
			seen[n] = true
			allowed = append(allowed, n)
		}
	}
	if len(allowed) > MaxHotAllowed {
		return h, fmt.Errorf("en fazla %d izinli alan adı", MaxHotAllowed)
	}
	h.Extensions, h.Allowed = exts, allowed
	return h, nil
}

// HotlinkPathRe is the Caddy path_regexp for the protected file types.
func HotlinkPathRe(exts []string) string {
	return `(?i)\.(` + strings.Join(exts, "|") + `)$`
}

// HotlinkRefererRe is the regular expression a Referer must match to be accepted: the site's own domain, any extra
// allowed domain, and subdomains of each, over http or https, with an optional port. Go's regexp (RE2) is what Caddy
// uses, so tests can run the very same expression.
func HotlinkRefererRe(domain string, allowed []string) string {
	hosts := []string{regexp.QuoteMeta(domain)}
	for _, a := range allowed {
		hosts = append(hosts, regexp.QuoteMeta(a))
	}
	return `(?i)^https?://([a-z0-9-]+\.)*(` + strings.Join(hosts, "|") + `)(:[0-9]+)?([/?]|$)`
}

// HotlinkBlocked tells whether a request for path with that Referer would be refused (the way the agent's matcher
// evaluates it). Used for the preview in the panel and by the tests.
func HotlinkBlocked(h Hotlink, domain, path, referer string) bool {
	if !h.Enabled {
		return false
	}
	if !regexp.MustCompile(HotlinkPathRe(h.Extensions)).MatchString(path) {
		return false
	}
	if referer == "" {
		return h.BlockEmpty
	}
	return !regexp.MustCompile(HotlinkRefererRe(domain, h.Allowed)).MatchString(referer)
}

// NormIPBlock validates the whole configuration (every part in canonical form) and checks the cross rules:
// sizes, duplicates, and "allow only" needing at least one allowed address.
func NormIPBlock(c IPBlockConfig) (IPBlockConfig, error) {
	if len(c.Deny) > MaxIPDeny {
		return c, fmt.Errorf("en fazla %d engelli IP", MaxIPDeny)
	}
	if len(c.Allow) > MaxIPAllow {
		return c, fmt.Errorf("en fazla %d izinli IP", MaxIPAllow)
	}
	norm := func(in []IPEntry) ([]IPEntry, error) {
		out := []IPEntry{}
		seen := map[string]bool{}
		for _, e := range in {
			n, err := NormIPEntry(e)
			if err != nil {
				return nil, err
			}
			if seen[n.Value] {
				return nil, fmt.Errorf("aynı IP iki kez: %s", n.Value)
			}
			seen[n.Value] = true
			out = append(out, n)
		}
		return out, nil
	}
	var err error
	if c.Deny, err = norm(c.Deny); err != nil {
		return c, err
	}
	if c.Allow, err = norm(c.Allow); err != nil {
		return c, err
	}
	if c.OnlyPaths, err = NormIPPaths(c.OnlyPaths); err != nil {
		return c, err
	}
	if !c.AllowOnly {
		c.OnlyPaths = []string{}
	}
	if c.AllowOnly && len(c.Allow) == 0 {
		return c, fmt.Errorf("“yalnız izinli IP’ler” kipi için izinli listede en az bir IP olmalı (yoksa site herkese kapanır)")
	}
	if c.Hotlink, err = NormHotlink(c.Hotlink); err != nil {
		return c, err
	}
	return c, nil
}

// IPBlockedBy tells how a visitor from ip is treated for path: "allow" (in the allow list), "deny" (in the deny
// list), "closed" (allow-only mode and not in the allow list) or "" (not affected). Used for the lock-out hint
// and by the tests.
func IPBlockedBy(c IPBlockConfig, ip, path string) string {
	for _, e := range c.Allow {
		if IPCovers(e.Value, ip) {
			return "allow"
		}
	}
	for _, e := range c.Deny {
		if IPCovers(e.Value, ip) {
			return "deny"
		}
	}
	if c.AllowOnly {
		if len(c.OnlyPaths) == 0 {
			return "closed"
		}
		if strings.EqualFold(path, IPAjaxPath) {
			return ""
		}
		for _, p := range c.OnlyPaths {
			lp, lq := strings.ToLower(path), strings.ToLower(p)
			if lp == lq || strings.HasPrefix(lp, lq+"/") {
				return "closed"
			}
		}
	}
	return ""
}

// IPAjaxPath is never closed by an allow-only path restriction: WordPress front ends call it for visitors.
const IPAjaxPath = "/wp-admin/admin-ajax.php"
