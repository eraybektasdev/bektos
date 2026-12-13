package sites

import (
	"fmt"
	"html"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Site yönlendirmeleri: yola dayalı 301/302 kuralları, özel hata sayfaları (403/404/500/502/503) ve bakım modu.
// Her şey sitenin kendi Caddy vhost'unda tek bir yönetilen blokta durur (ajan üretir); kullanıcı girdisi Caddy
// söz dizimine hiçbir zaman doğrudan gömülmez: her alan burada dar bir karakter kümesine karşı doğrulanır.

const (
	MaxRedirectRules  = 50
	MaxErrorPageBytes = 64 * 1024
	MaxRedirectFrom   = 200
	MaxRedirectTo     = 500
	MaxMaintTitle     = 100
	MaxMaintMessage   = 500
	MaxMaintAllow     = 10

	DefaultRetryAfter = 3600
	MinRetryAfter     = 60
	MaxRetryAfter     = 86400
)

// ErrorPageCodes are the statuses a site can have its own page for.
var ErrorPageCodes = []int{403, 404, 500, 502, 503}

// ValidErrorCode reports whether c is one of ErrorPageCodes.
func ValidErrorCode(c int) bool {
	for _, x := range ErrorPageCodes {
		if x == c {
			return true
		}
	}
	return false
}

// RedirectRule sends visitors from a path of the site to somewhere else.
type RedirectRule struct {
	From     string `json:"from"`                // "/old": the site path (no query, no wildcard)
	To       string `json:"to"`                  // "/new" or "https://other.example/new"
	Code     int    `json:"code"`                // 301 (permanent) | 302 (temporary)
	Prefix   bool   `json:"prefix,omitempty"`    // false: exactly From; true: From and everything below it
	KeepRest bool   `json:"keep_rest,omitempty"` // prefix only: what follows From is appended to To
}

// Maintenance is the maintenance-mode state. The page is generated from a fixed template; Title and Message are
// escaped when the page is rendered. Settings stay saved when maintenance is switched off.
type Maintenance struct {
	Enabled    bool     `json:"enabled"`
	Title      string   `json:"title,omitempty"`
	Message    string   `json:"message,omitempty"`
	Style      string   `json:"style,omitempty"`       // light | dark
	RetryAfter int      `json:"retry_after,omitempty"` // seconds, sent as Retry-After
	Allow      []string `json:"allow,omitempty"`       // IPs / CIDRs that still reach the real site
}

// ErrorPage is one custom page (HTML served with the original status code).
type ErrorPage struct {
	Code int    `json:"code"`
	HTML string `json:"html"`
}

// RedirectConfig is everything this feature manages for one site.
type RedirectConfig struct {
	Rules       []RedirectRule `json:"rules"`
	Pages       []ErrorPage    `json:"pages"`
	Maintenance Maintenance    `json:"maintenance"`
}

// RedirectOp is one typed operation.
//
//	get                                   → Config
//	rule_set   Rule (replaces the rule with the same From)
//	rule_del   From
//	page_set   Code, HTML
//	page_del   Code
//	maint_on   Maint (settings; enables)  maint_off (keeps the saved settings)
type RedirectOp struct {
	Op    string        `json:"op"`
	Rule  *RedirectRule `json:"rule,omitempty"`
	From  string        `json:"from,omitempty"`
	Code  int           `json:"code,omitempty"`
	HTML  string        `json:"html,omitempty"`
	Maint *Maintenance  `json:"maint,omitempty"`
}

// RedirectResult is the agent's answer: the site's configuration after the operation.
type RedirectResult struct {
	Config RedirectConfig `json:"config"`
	Steps  []string       `json:"steps,omitempty"`
}

var (
	redirFromRe = regexp.MustCompile(`^/[A-Za-z0-9._~/-]{0,` + fmt.Sprint(MaxRedirectFrom-1) + `}$`)
	redirToRe   = regexp.MustCompile(`^[A-Za-z0-9._~/%?#&=+:@,;-]{1,` + fmt.Sprint(MaxRedirectTo) + `}$`)
)

func hasDotDot(s string) bool { return strings.Contains(s, "..") }

// ValidRedirectFrom accepts a plain site path: "/" or "/old-page"; no wildcard, "..", "//" or query.
func ValidRedirectFrom(p string) bool {
	return redirFromRe.MatchString(p) && !hasDotDot(p) && !strings.Contains(p, "//")
}

// ValidRedirectTo accepts a site path ("/new") or an absolute http(s) URL on a real host name; no spaces, quotes,
// braces (Caddy placeholders), backticks or backslashes, no user:password@ part.
func ValidRedirectTo(to string) bool {
	if !redirToRe.MatchString(to) || hasDotDot(to) {
		return false
	}
	if strings.HasPrefix(to, "/") {
		return !strings.HasPrefix(to, "//")
	}
	u, err := url.Parse(to)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Opaque != "" {
		return false
	}
	if !strings.HasPrefix(to, u.Scheme+"://"+u.Host) || u.Host == "" {
		return false
	}
	if _, err := ValidateDomain(u.Hostname()); err != nil {
		return false
	}
	if p := u.Port(); p != "" && len(p) > 5 {
		return false
	}
	return true
}

// NormRedirectRule validates one rule and returns it in canonical form (a prefix has no trailing slash;
// code defaults to 301).
func NormRedirectRule(r RedirectRule) (RedirectRule, error) {
	r.From, r.To = strings.TrimSpace(r.From), strings.TrimSpace(r.To)
	if r.Code == 0 {
		r.Code = 301
	}
	if r.Code != 301 && r.Code != 302 {
		return r, fmt.Errorf("yönlendirme kodu 301 (kalıcı) ya da 302 (geçici) olmalı")
	}
	if !ValidRedirectFrom(r.From) {
		return r, fmt.Errorf("kaynak yol / ile başlamalı (örn. /eski-sayfa); joker, .., // ve sorgu dizesi kullanılamaz (en fazla %d karakter)", MaxRedirectFrom)
	}
	if !ValidRedirectTo(r.To) {
		return r, fmt.Errorf("hedef / ile başlayan bir yol ya da http(s):// ile başlayan tam adres olmalı; boşluk, tırnak, süslü parantez, \\ ve kullanıcı:parola içeremez (en fazla %d karakter)", MaxRedirectTo)
	}
	if !r.Prefix {
		r.KeepRest = false
	}
	if r.Prefix && len(r.From) > 1 {
		r.From = strings.TrimRight(r.From, "/")
	}
	if r.KeepRest && strings.ContainsAny(r.To, "?#") {
		return r, fmt.Errorf("“alt yolu hedefe ekle” seçiliyken hedef ? ya da # içeremez")
	}
	if r.KeepRest && r.TrimTarget() == "" {
		return r, fmt.Errorf("“alt yolu hedefe ekle” seçiliyken hedef tek başına / olamaz (örn. /yeni kullanın)")
	}
	return r, nil
}

// sortedRules orders rules the way they are rendered (first match wins): exact rules first, then prefixes from the
// longest to the shortest, ties by path so the output is stable.
func sortedRules(rs []RedirectRule) []RedirectRule {
	out := append([]RedirectRule(nil), rs...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Prefix != b.Prefix {
			return !a.Prefix
		}
		if len(a.From) != len(b.From) {
			return len(a.From) > len(b.From)
		}
		return a.From < b.From
	})
	return out
}

// SortedRedirectRules is the order in which rules are applied.
func SortedRedirectRules(rs []RedirectRule) []RedirectRule { return sortedRules(rs) }

// restRe is what may follow a prefix rule's path when the rest is carried to the target: plain path segments (no
// "//", no %-escapes, no spaces). The agent's Caddy matcher uses the same shape (RedirectRestPattern), so a path
// outside it is simply not redirected, and nothing a visitor sends can turn the target into another host.
var restRe = regexp.MustCompile(`^(/[A-Za-z0-9._~+-]+)*/?$`)

// RedirectRestPattern is the regular-expression group (without anchors) that captures the carried rest.
const RedirectRestPattern = `((?:/[A-Za-z0-9._~+-]+)*/?)`

// TrimTarget is To without trailing slashes: the rest (which starts with "/") is appended to it.
func (r RedirectRule) TrimTarget() string { return strings.TrimRight(r.To, "/") }

func (r RedirectRule) matches(path string) (rest string, ok bool) {
	pl, fl := strings.ToLower(path), strings.ToLower(r.From)
	if !r.Prefix {
		return "", pl == fl
	}
	base := strings.TrimRight(fl, "/")
	if !strings.HasPrefix(pl, base) {
		return "", false
	}
	rest = path[len(base):]
	if rest != "" && rest[0] != '/' {
		return "", false // "/oldx" is not below "/old"
	}
	if r.KeepRest && !restRe.MatchString(rest) {
		return "", false
	}
	return rest, true
}

// ApplyRedirect finds the rule that would answer for path (the way Caddy evaluates them) and the Location it sends.
func ApplyRedirect(rs []RedirectRule, path string) (to string, rule RedirectRule, ok bool) {
	for _, r := range sortedRules(rs) {
		if rest, m := r.matches(path); m {
			to = r.To
			if r.KeepRest {
				to = r.TrimTarget() + rest
			}
			return to, r, true
		}
	}
	return "", RedirectRule{}, false
}

func localPath(to string) (string, bool) {
	if !strings.HasPrefix(to, "/") {
		return "", false
	}
	if i := strings.IndexAny(to, "?#"); i >= 0 {
		to = to[:i]
	}
	return to, true
}

// ValidateRedirectRules checks the whole set: size, duplicates and redirect loops among the site's own paths.
// Every rule must be in canonical form (NormRedirectRule).
func ValidateRedirectRules(rs []RedirectRule) error {
	if len(rs) > MaxRedirectRules {
		return fmt.Errorf("en fazla %d yönlendirme kuralı", MaxRedirectRules)
	}
	seen := map[string]bool{}
	for _, r := range rs {
		n, err := NormRedirectRule(r)
		if err != nil || n != r {
			if err == nil {
				err = fmt.Errorf("kural kanonik biçimde değil: %s", r.From)
			}
			return err
		}
		k := strings.ToLower(r.From)
		if seen[k] {
			return fmt.Errorf("aynı kaynak yol için tek kural olabilir: %s", r.From)
		}
		seen[k] = true
	}
	// Loop check: follow every rule's own path (and a path below a prefix) through the rule set.
	for _, r := range rs {
		starts := []string{r.From}
		if r.Prefix {
			starts = append(starts, strings.TrimRight(r.From, "/")+"/x")
		}
		for _, p := range starts {
			cur := p
			for hop := 0; ; hop++ {
				to, _, ok := ApplyRedirect(rs, cur)
				if !ok {
					break
				}
				lp, local := localPath(to)
				if !local {
					break
				}
				if hop >= 10 {
					return fmt.Errorf("yönlendirme döngüsü: %s yolundan başlayan yönlendirmeler sonsuza gider", r.From)
				}
				cur = lp
			}
		}
	}
	return nil
}

// ValidateErrorPageHTML checks a custom page: not empty, UTF-8, at most 64 KiB, no NUL.
func ValidateErrorPageHTML(h string) error {
	if strings.TrimSpace(h) == "" {
		return fmt.Errorf("sayfa içeriği boş olamaz")
	}
	if len(h) > MaxErrorPageBytes {
		return fmt.Errorf("sayfa en fazla %d KB olabilir", MaxErrorPageBytes/1024)
	}
	if !utf8.ValidString(h) || strings.ContainsRune(h, 0) {
		return fmt.Errorf("sayfa geçerli UTF-8 metin olmalı")
	}
	return nil
}

func hasCtl(s string, allowNL bool) bool {
	for _, c := range s {
		if c < 32 && !(allowNL && c == '\n') || c == 127 {
			return true
		}
	}
	return false
}

// NormMaintenance validates the settings and returns them in canonical form (defaults filled, IPs normalized).
func NormMaintenance(m Maintenance) (Maintenance, error) {
	m.Title = strings.TrimSpace(m.Title)
	m.Message = strings.TrimSpace(strings.ReplaceAll(m.Message, "\r\n", "\n"))
	if m.Title == "" {
		m.Title = "Bakımdayız"
	}
	if m.Message == "" {
		m.Message = "Sitemiz kısa süreliğine bakımda. Lütfen biraz sonra yeniden deneyin."
	}
	if utf8.RuneCountInString(m.Title) > MaxMaintTitle || hasCtl(m.Title, false) {
		return m, fmt.Errorf("başlık en fazla %d karakter olmalı (satır sonu içeremez)", MaxMaintTitle)
	}
	if utf8.RuneCountInString(m.Message) > MaxMaintMessage || hasCtl(m.Message, true) {
		return m, fmt.Errorf("ileti en fazla %d karakter olmalı", MaxMaintMessage)
	}
	// The page is placed in the web server's configuration as a literal: braces would be read as placeholders.
	if strings.ContainsAny(m.Title+m.Message, "{}`") {
		return m, fmt.Errorf("başlık ve ileti { } ve ` karakterlerini içeremez")
	}
	switch m.Style {
	case "":
		m.Style = "light"
	case "light", "dark":
	default:
		return m, fmt.Errorf("görünüm light ya da dark olmalı")
	}
	if m.RetryAfter == 0 {
		m.RetryAfter = DefaultRetryAfter
	}
	if m.RetryAfter < MinRetryAfter || m.RetryAfter > MaxRetryAfter {
		return m, fmt.Errorf("yeniden deneme süresi %d-%d saniye olmalı", MinRetryAfter, MaxRetryAfter)
	}
	if len(m.Allow) > MaxMaintAllow {
		return m, fmt.Errorf("en fazla %d izinli IP", MaxMaintAllow)
	}
	var allow []string
	seen := map[string]bool{}
	for _, a := range m.Allow {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		n, ok := normAllow(a)
		if !ok {
			return m, fmt.Errorf("geçersiz IP ya da CIDR: %s", clipStr(a, 40))
		}
		if !seen[n] {
			seen[n] = true
			allow = append(allow, n)
		}
	}
	m.Allow = allow
	return m, nil
}

// normAllow canonicalizes an IP address or CIDR range (no zone, IPv4-mapped IPv6 unwrapped).
func normAllow(a string) (string, bool) {
	if p, err := netip.ParsePrefix(a); err == nil {
		if p.Addr().Zone() != "" || p.Addr().Is4In6() {
			return "", false
		}
		return p.Masked().String(), true
	}
	if ip, err := netip.ParseAddr(a); err == nil && ip.Zone() == "" {
		return ip.Unmap().String(), true
	}
	return "", false
}

func clipStr(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

var statusText = map[int][2]string{
	403: {"Erişim engellendi", "Bu sayfayı görüntülemek için izniniz yok."},
	404: {"Sayfa bulunamadı", "Aradığınız sayfa taşınmış ya da kaldırılmış olabilir."},
	500: {"Bir şeyler ters gitti", "Sunucuda beklenmeyen bir hata oluştu. Lütfen biraz sonra yeniden deneyin."},
	502: {"Geçici bağlantı sorunu", "Site şu anda yanıt vermiyor. Lütfen biraz sonra yeniden deneyin."},
	503: {"Hizmet geçici olarak kullanılamıyor", "Site şu anda isteği karşılayamıyor. Lütfen biraz sonra yeniden deneyin."},
}

type palette struct{ bg, fg, muted string }

func paletteOf(style string) palette {
	if style == "dark" {
		return palette{"#14171c", "#eceff4", "#aab2c0"}
	}
	return palette{"#f5f6f8", "#222", "#555"}
}

// page builds one self-contained page. Styles are inline attributes (no braces), so the result can sit inside a
// Caddy "respond" literal as well as in a file; every dynamic part goes through html.EscapeString.
func page(code int, title string, lines []string, style string) string {
	p := paletteOf(style)
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="tr"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex"><title>`)
	b.WriteString(html.EscapeString(title))
	b.WriteString(`</title></head><body style="margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;font-family:system-ui,-apple-system,Segoe UI,sans-serif;background:` + p.bg + `;color:` + p.fg + `">`)
	b.WriteString(`<main style="max-width:34rem;padding:2rem;text-align:center">`)
	if code > 0 {
		fmt.Fprintf(&b, `<p style="font-size:4rem;font-weight:700;opacity:.25;margin:0">%d</p>`, code)
	}
	b.WriteString(`<h1 style="font-size:1.6rem;margin:.25rem 0 .75rem">` + html.EscapeString(title) + `</h1>`)
	for _, l := range lines {
		b.WriteString(`<p style="margin:.4rem 0;line-height:1.5;color:` + p.muted + `">` + html.EscapeString(l) + `</p>`)
	}
	b.WriteString("</main></body></html>\n")
	return b.String()
}

// DefaultErrorPage is the starting point offered for a status code ("" for an unsupported code).
func DefaultErrorPage(code int) string {
	t, ok := statusText[code]
	if !ok {
		return ""
	}
	return page(code, t[0], []string{t[1]}, "light")
}

// RenderMaintenancePage builds the maintenance page from the fixed template; m must be normalized
// (NormMaintenance), which also guarantees the text holds no brace or backtick. The result is safe inside a
// Caddy backtick literal.
func RenderMaintenancePage(m Maintenance) string {
	var ls []string
	for _, l := range strings.Split(m.Message, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			ls = append(ls, l)
		}
	}
	return page(0, m.Title, ls, m.Style)
}
