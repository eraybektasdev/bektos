package sites

import (
	"fmt"
	"regexp"
	"strings"
)

// Alt alan adları, park alan adları ve ek alan adları: bir sitenin (aynı sistem kullanıcısı, aynı PHP havuzu /
// uygulama) ek adresleri. Her biri kendi küçük Caddy dosyasıdır (<ad>.caddy, ilk satırda yönetilen işaret);
// kullanıcı girdisi Caddy söz dizimine yalnızca burada doğrulanmış hâliyle girer.
//
//	subdomain: ana alan adının alt alan adı (blog.ornek.com); kendi belge kökü vardır.
//	parked:    başka bir alan adı, ana sitenin AYNI içeriğini sunar (belge kökü seçilmez).
//	addon:     başka bir alan adı, siteye ait ayrı bir belge köküyle (kendi dosyaları) yayınlanır.

const (
	HostSubdomain = "subdomain"
	HostParked    = "parked"
	HostAddon     = "addon"

	MaxHostsPerSite = 25
	MaxHostRoot     = 100
)

// HostKinds is the display order.
var HostKinds = []string{HostSubdomain, HostParked, HostAddon}

// ValidHostKind reports whether k is one of HostKinds.
func ValidHostKind(k string) bool {
	for _, x := range HostKinds {
		if x == k {
			return true
		}
	}
	return false
}

// HostHasRoot: the kinds that have their own document root (a folder under the site's public folder).
func HostHasRoot(kind string) bool { return kind == HostSubdomain || kind == HostAddon }

// HostHasWWW: the kinds that also answer on www.<host> (a permanent redirect to <host>, like a site's own address).
func HostHasWWW(kind string) bool { return kind == HostParked || kind == HostAddon }

// HostEntry is one extra address of a site.
type HostEntry struct {
	Host string `json:"host"`
	Kind string `json:"kind"`
	Root string `json:"root,omitempty"` // subdomain | addon: folder below the site's public folder
	WWW  bool   `json:"www,omitempty"`  // www.<host> redirects to <host> (parked, addon)
}

// HostInfo describes what the site can do.
type HostInfo struct {
	SiteKind string   `json:"site_kind"` // wordpress | static | app
	Docroots bool     `json:"docroots"`  // the site can have separate document roots (wordpress, static)
	Public   string   `json:"public"`    // the site's public folder (document roots are relative to it)
	Dirs     []string `json:"dirs"`      // existing folders below public (up to 2 levels), usable as a document root
}

// HostOp is one typed operation.
//
//	list
//	add       Kind, Host, Root (subdomain | addon; empty = a folder named like the host)
//	set_root  Host, Root
//	del       Host (files are never deleted)
type HostOp struct {
	Op   string `json:"op"`
	Kind string `json:"kind,omitempty"`
	Host string `json:"host,omitempty"`
	Root string `json:"root,omitempty"`
}

// HostResult is the agent's answer: the site's extra addresses after the operation.
type HostResult struct {
	Hosts     []HostEntry `json:"hosts"`
	Info      HostInfo    `json:"info"`
	Suspended bool        `json:"suspended,omitempty"`
	Steps     []string    `json:"steps,omitempty"`
}

var hostRootSegRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// reservedRootDirs are WordPress core folders: a document root there would mix two sites in one tree.
var reservedRootDirs = map[string]bool{"wp-admin": true, "wp-content": true, "wp-includes": true}

// NormHostRoot validates a document root (a folder below the site's public folder) and returns it in canonical form:
// no leading/trailing slash, at most 4 levels, plain path segments (no "..", no hidden folders), and not inside a
// WordPress core folder. An empty root defaults to a folder named like the host.
func NormHostRoot(root, host string) (string, error) {
	r := strings.Trim(strings.TrimSpace(root), "/")
	if r == "" {
		r = host
	}
	if len(r) > MaxHostRoot {
		return "", fmt.Errorf("belge kökü en fazla %d karakter olmalı", MaxHostRoot)
	}
	segs := strings.Split(r, "/")
	if len(segs) > 4 {
		return "", fmt.Errorf("belge kökü en fazla 4 klasör derinliğinde olabilir")
	}
	for _, s := range segs {
		if !hostRootSegRe.MatchString(s) || strings.Contains(s, "..") || strings.HasSuffix(s, ".") {
			return "", fmt.Errorf("belge kökü harf, rakam, . _ - içeren klasör adlarından oluşmalı (örn. blog ya da siteler/blog); .., gizli klasör ve boşluk kullanılamaz")
		}
	}
	if reservedRootDirs[strings.ToLower(segs[0])] {
		return "", fmt.Errorf("belge kökü WordPress çekirdek klasörlerinde (wp-admin, wp-content, wp-includes) olamaz")
	}
	return r, nil
}

// NormHostName validates the host of an extra address for a site and returns it normalized (lower case).
//
//	subdomain: must be a proper subdomain of the site's own domain; "www" itself is the site's own alias.
//	parked/addon: another domain; a name below the site's domain is a subdomain, not an addon.
func NormHostName(site, kind, host string) (string, error) {
	if !ValidHostKind(kind) {
		return "", fmt.Errorf("tür subdomain, parked ya da addon olmalı")
	}
	h, err := ValidateDomain(host)
	if err != nil {
		return "", err
	}
	if h == site || h == "www."+site {
		return "", fmt.Errorf("bu zaten sitenin kendi adresi")
	}
	below := strings.HasSuffix(h, "."+site)
	switch {
	case kind == HostSubdomain && !below:
		return "", fmt.Errorf("alt alan adı %s alan adının altında olmalı (örn. blog.%s); başka bir alan adı için park ya da ek alan adı ekleyin", site, site)
	case kind != HostSubdomain && below:
		return "", fmt.Errorf("%s sitenin alt alan adı: tür olarak alt alan adını seçin", h)
	}
	return h, nil
}

// HostMarker is the managed first line of a host's Caddy file; the agent reads entries back from it.
func HostMarker(e HostEntry, site string) string {
	m := "# bektOS host kind=" + e.Kind + " site=" + site + " host=" + e.Host
	if e.Root != "" {
		m += " root=" + e.Root
	}
	if e.WWW {
		m += " www=1"
	}
	return m
}

var hostMarkerRe = regexp.MustCompile(`^# bektOS host kind=([a-z]+) site=([a-z0-9.-]+) host=([a-z0-9.-]+)(?: root=([A-Za-z0-9._/-]+))?( www=1)?$`)

// ParseHostMarker reads a marker line back. Anything that no longer passes validation is not trusted (ok=false).
func ParseHostMarker(line string) (e HostEntry, site string, ok bool) {
	m := hostMarkerRe.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return e, "", false
	}
	site, err := ValidateDomain(m[2])
	if err != nil {
		return e, "", false
	}
	host, err := NormHostName(site, m[1], m[3])
	if err != nil || host != m[3] {
		return e, "", false
	}
	e = HostEntry{Host: host, Kind: m[1], WWW: m[5] != ""}
	if HostHasRoot(e.Kind) {
		r, err := NormHostRoot(m[4], host)
		if err != nil || r != m[4] {
			return e, "", false
		}
		e.Root = r
	} else if m[4] != "" {
		return e, "", false
	}
	if e.WWW != HostHasWWW(e.Kind) {
		return e, "", false
	}
	return e, site, true
}
