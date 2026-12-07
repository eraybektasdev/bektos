package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

// Site yönlendirmeleri, özel hata sayfaları ve bakım modu. Hepsi sitenin kendi Caddy vhost'unda tek bir yönetilen
// blokta durur (protect bloğu gibi, açılış satırının hemen altında). Kural ve bakım ayarları bloktaki yorum
// satırlarında saklanır (geri okunur); hata sayfaları /etc/caddy/pages/<alan>/<kod>.html dosyalarıdır (Caddy
// kullanıcısı okuyabilsin diye /var/lib/bektos dışında). Kullanıcı girdisi Caddy söz dizimine yalnızca
// sites.NormRedirectRule / NormMaintenance'tan geçtikten sonra girer; her değişiklik caddy validate ile
// doğrulanır, başarısızsa hem vhost hem sayfa dosyaları eski hâline döner.
const (
	redirBegin = "\t# BEGIN bektOS redirects\n"
	redirEnd   = "\t# END bektOS redirects\n"
	pagesDir   = "/etc/caddy/pages"
)

var pageFileRe = regexp.MustCompile(`^([0-9]{3})\.html$`)

func pageDir(domain string) string { return pagesDir + "/" + domain }

// sameFrom: rule r is the one for path p (case-insensitive; a prefix rule is stored without its trailing slash).
func sameFrom(r sites.RedirectRule, p string) bool {
	if strings.EqualFold(r.From, p) {
		return true
	}
	return r.Prefix && len(p) > 1 && strings.EqualFold(r.From, strings.TrimRight(p, "/"))
}

func modeWord(r sites.RedirectRule) string {
	switch {
	case !r.Prefix:
		return "exact"
	case r.KeepRest:
		return "prefix-keep"
	}
	return "prefix"
}

// parseRedirectBlock reads the saved rules and maintenance settings back from the vhost. Anything that no longer
// passes validation is dropped rather than trusted.
func parseRedirectBlock(conf string) (rules []sites.RedirectRule, maint sites.Maintenance) {
	i := strings.Index(conf, redirBegin)
	j := strings.Index(conf, redirEnd)
	if i < 0 || j < i {
		return nil, sites.Maintenance{}
	}
	for _, line := range strings.Split(conf[i+len(redirBegin):j], "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "# rule "):
			f := strings.Fields(line)
			if len(f) != 6 { // # rule <code> <mode> <from> <to>
				continue
			}
			code, err := strconv.Atoi(f[2])
			if err != nil {
				continue
			}
			r := sites.RedirectRule{Code: code, From: f[4], To: f[5]}
			switch f[3] {
			case "prefix":
				r.Prefix = true
			case "prefix-keep":
				r.Prefix, r.KeepRest = true, true
			case "exact":
			default:
				continue
			}
			if n, err := sites.NormRedirectRule(r); err == nil && n == r {
				rules = append(rules, n)
			}
		case strings.HasPrefix(line, "# maint "):
			var m sites.Maintenance
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "# maint ")), &m) == nil {
				if n, err := sites.NormMaintenance(m); err == nil {
					n.Enabled = m.Enabled
					maint = n
				}
			}
		}
	}
	return rules, maint
}

// ruleMatcher is the named matcher line for rule n (the matcher is called @bkr<n>).
func ruleMatcher(n int, r sites.RedirectRule) string {
	name := "bkr" + strconv.Itoa(n)
	switch {
	case !r.Prefix:
		return fmt.Sprintf("@%s path %s", name, r.From)
	case r.KeepRest:
		base := strings.TrimRight(r.From, "/")
		return fmt.Sprintf("@%s path_regexp %s (?i)^%s%s$", name, name, regexp.QuoteMeta(base), sites.RedirectRestPattern)
	case r.From == "/":
		return fmt.Sprintf("@%s path /*", name)
	}
	return fmt.Sprintf("@%s path %s %s/*", name, r.From, r.From)
}

// redirectBlock renders the managed block. rules must be validated; the maintenance page is rendered from the
// fixed template. An empty configuration renders nothing.
func redirectBlock(domain string, rules []sites.RedirectRule, m sites.Maintenance, pages []int) string {
	saved := m.Title != "" // normalized settings always carry a title; the zero value means "never configured"
	if len(rules) == 0 && !saved && len(pages) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(redirBegin)
	sorted := sites.SortedRedirectRules(rules)
	for _, r := range sorted {
		fmt.Fprintf(&b, "\t# rule %d %s %s %s\n", r.Code, modeWord(r), r.From, r.To)
	}
	if saved {
		j, _ := json.Marshal(m)
		fmt.Fprintf(&b, "\t# maint %s\n", j)
	}
	if len(sorted) > 0 || m.Enabled {
		b.WriteString("\troute {\n")
		if m.Enabled {
			if len(m.Allow) > 0 {
				fmt.Fprintf(&b, "\t\t@bkm not remote_ip %s\n", strings.Join(m.Allow, " "))
			} else {
				b.WriteString("\t\t@bkm path /*\n")
			}
			b.WriteString("\t\theader @bkm Cache-Control no-store\n")
			b.WriteString("\t\theader @bkm X-Robots-Tag noindex\n")
			b.WriteString("\t\theader @bkm X-Bektos-Maintenance 1\n") // the uptime monitor treats this 503 as planned
			fmt.Fprintf(&b, "\t\theader @bkm Retry-After %d\n", m.RetryAfter)
			b.WriteString("\t\theader @bkm Content-Type \"text/html; charset=utf-8\"\n")
			fmt.Fprintf(&b, "\t\trespond @bkm `%s` 503\n", strings.TrimRight(sites.RenderMaintenancePage(m), "\n"))
		}
		for i, r := range sorted {
			fmt.Fprintf(&b, "\t\t%s\n", ruleMatcher(i, r))
			to := r.To
			if r.KeepRest {
				to = r.TrimTarget() + fmt.Sprintf("{re.bkr%d.1}", i)
			}
			fmt.Fprintf(&b, "\t\tredir @bkr%d %s %d\n", i, to, r.Code)
		}
		b.WriteString("\t}\n")
	}
	if len(pages) > 0 {
		cs := append([]int(nil), pages...)
		sort.Ints(cs)
		b.WriteString("\thandle_errors {\n")
		fmt.Fprintf(&b, "\t\troot * %s\n", pageDir(domain))
		for _, c := range cs {
			fmt.Fprintf(&b, "\t\t@bke%d expression {http.error.status_code} == %d\n", c, c)
			fmt.Fprintf(&b, "\t\thandle @bke%d {\n\t\t\trewrite * /%d.html\n\t\t\tfile_server\n\t\t}\n", c, c)
		}
		b.WriteString("\t}\n")
	}
	b.WriteString(redirEnd)
	return b.String()
}

// withRedirects replaces the managed block of the site's own vhost (right after its opening line). ok is false when
// the vhost has no block for this domain at all.
func withRedirects(conf, domain string, rules []sites.RedirectRule, m sites.Maintenance, pages []int) (string, bool) {
	if i := strings.Index(conf, redirBegin); i >= 0 {
		if j := strings.Index(conf, redirEnd); j > i {
			conf = conf[:i] + conf[j+len(redirEnd):]
		}
	}
	blk := redirectBlock(domain, rules, m, pages)
	head := "\n" + domain + " {\n"
	if i := strings.Index(conf, head); i >= 0 {
		if blk == "" {
			return conf, true
		}
		i += len(head)
		i += ipBlockLen(conf[i:])
		return conf[:i] + blk + conf[i:], true
	}
	if strings.HasPrefix(conf, domain+" {\n") {
		if blk == "" {
			return conf, true
		}
		k := len(domain) + 3
		k += ipBlockLen(conf[k:])
		return conf[:k] + blk + conf[k:], true
	}
	return conf, false
}

// ipBlockLen is the length of the IP-block section when rest starts with it (0 otherwise): the redirect/maintenance
// block goes after it, so a blocked address is refused before it could be redirected or shown the maintenance page.
func ipBlockLen(rest string) int {
	if !strings.HasPrefix(rest, ipBegin) {
		return 0
	}
	if j := strings.Index(rest, ipEnd); j >= 0 {
		return j + len(ipEnd)
	}
	return 0
}

// loadPages lists the custom error pages of a site (with their HTML when withHTML).
func (l *Linux) loadPages(ctx context.Context, domain string, withHTML bool) (map[int]string, error) {
	out, err := l.H.Run(ctx, "", "ls", "-1", "--", pageDir(domain))
	pages := map[int]string{}
	if err != nil {
		return pages, nil // no directory: no pages
	}
	for _, f := range strings.Fields(out) {
		m := pageFileRe.FindStringSubmatch(f)
		if m == nil {
			continue
		}
		code, _ := strconv.Atoi(m[1])
		if !sites.ValidErrorCode(code) {
			continue
		}
		pages[code] = ""
		if withHTML {
			h, e := l.H.Run(ctx, "", "cat", "--", pageDir(domain)+"/"+f)
			if e != nil {
				return nil, fmt.Errorf("%d sayfası okunamadı", code)
			}
			pages[code] = h
		}
	}
	return pages, nil
}

func pageCodes(p map[int]string) []int {
	cs := make([]int, 0, len(p))
	for c := range p {
		cs = append(cs, c)
	}
	sort.Ints(cs)
	return cs
}

func redirConfig(rules []sites.RedirectRule, m sites.Maintenance, pages map[int]string) sites.RedirectConfig {
	cfg := sites.RedirectConfig{Rules: []sites.RedirectRule{}, Pages: []sites.ErrorPage{}, Maintenance: m}
	cfg.Rules = append(cfg.Rules, sites.SortedRedirectRules(rules)...)
	for _, c := range pageCodes(pages) {
		cfg.Pages = append(cfg.Pages, sites.ErrorPage{Code: c, HTML: pages[c]})
	}
	if m.Title == "" { // never configured: show the defaults the page would get
		d, _ := sites.NormMaintenance(sites.Maintenance{})
		cfg.Maintenance = d
	}
	return cfg
}

// Redirects manages path redirects, custom error pages and maintenance mode of a site.
func (l *Linux) Redirects(domain string, op sites.RedirectOp) (res sites.RedirectResult, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return res, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	ctx := context.Background()
	suspended := l.isSuspended(ctx, domain)
	vhost := caddyDir + "/" + domain + ".caddy"
	src := vhost
	if suspended {
		if op.Op != "get" {
			return res, errSuspended
		}
		src = suspendPath(domain, "caddy") // asıl vhost askı sırasında burada saklanır
	}
	conf, e := l.H.Run(ctx, "", "cat", "--", src)
	if e != nil || strings.TrimSpace(conf) == "" {
		return res, fmt.Errorf("sitenin Caddy yapılandırması okunamadı")
	}
	conf = strings.TrimRight(conf, "\n") + "\n" // Run trims its output; keep the file's final newline
	if _, ok := withRedirects(conf, domain, nil, sites.Maintenance{}, nil); !ok {
		return res, fmt.Errorf("sitenin Caddy yapılandırmasında bu alan adının bloğu bulunamadı")
	}
	rules, maint := parseRedirectBlock(conf)
	pages, e := l.loadPages(ctx, domain, true)
	if e != nil {
		return res, e
	}
	if op.Op == "get" {
		res.Config = redirConfig(rules, maint, pages)
		return res, nil
	}

	var undoPage func()
	var step string
	switch op.Op {
	case "rule_set":
		if op.Rule == nil {
			return res, fmt.Errorf("geçersiz istek")
		}
		n, e := sites.NormRedirectRule(*op.Rule)
		if e != nil {
			return res, e
		}
		out := make([]sites.RedirectRule, 0, len(rules)+1)
		for _, r := range rules {
			if !sameFrom(r, n.From) {
				out = append(out, r)
			}
		}
		rules = append(out, n)
		step = "yönlendirme kuralı kaydedildi: " + n.From
	case "rule_del":
		from := strings.TrimSpace(op.From)
		if !sites.ValidRedirectFrom(from) {
			return res, fmt.Errorf("geçersiz kaynak yol")
		}
		out := make([]sites.RedirectRule, 0, len(rules))
		for _, r := range rules {
			if !sameFrom(r, from) {
				out = append(out, r)
			}
		}
		if len(out) == len(rules) {
			return res, fmt.Errorf("bu yol için yönlendirme kuralı yok")
		}
		rules = out
		step = "yönlendirme kuralı silindi: " + from
	case "page_set":
		if !sites.ValidErrorCode(op.Code) {
			return res, fmt.Errorf("özel sayfa yalnızca %v kodları için olabilir", sites.ErrorPageCodes)
		}
		if e := sites.ValidateErrorPageHTML(op.HTML); e != nil {
			return res, e
		}
		old, had := pages[op.Code]
		path := fmt.Sprintf("%s/%d.html", pageDir(domain), op.Code)
		if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0755", "-o", "root", "-g", "root", pagesDir, pageDir(domain)); e != nil {
			return res, fmt.Errorf("sayfa dizini hazırlanamadı: %s", shortErr(e))
		}
		if e := l.H.WriteFile(path, []byte(op.HTML), 0o644); e != nil {
			return res, e
		}
		undoPage = func() {
			if had {
				_ = l.H.WriteFile(path, []byte(old), 0o644)
			} else {
				_ = l.H.Remove(path)
			}
		}
		pages[op.Code] = op.HTML
		step = fmt.Sprintf("%d sayfası kaydedildi", op.Code)
	case "page_del":
		if !sites.ValidErrorCode(op.Code) {
			return res, fmt.Errorf("geçersiz durum kodu")
		}
		old, had := pages[op.Code]
		if !had {
			return res, fmt.Errorf("%d için özel sayfa yok", op.Code)
		}
		path := fmt.Sprintf("%s/%d.html", pageDir(domain), op.Code)
		if e := l.H.Remove(path); e != nil {
			return res, e
		}
		undoPage = func() { _ = l.H.WriteFile(path, []byte(old), 0o644) }
		delete(pages, op.Code)
		step = fmt.Sprintf("%d sayfası silindi", op.Code)
	case "maint_on", "maint_off":
		m := maint
		if op.Maint != nil {
			m = *op.Maint
		}
		n, e := sites.NormMaintenance(m)
		if e != nil {
			return res, e
		}
		n.Enabled = op.Op == "maint_on"
		maint = n
		if n.Enabled {
			step = "bakım modu açıldı"
		} else {
			step = "bakım modu kapatıldı"
		}
	default:
		return res, fmt.Errorf("bilinmeyen işlem")
	}
	if e := sites.ValidateRedirectRules(rules); e != nil {
		if undoPage != nil {
			undoPage()
		}
		return res, e
	}

	next, _ := withRedirects(conf, domain, rules, maint, pageCodes(pages))
	if next != conf {
		if e := l.H.WriteFile(vhost, []byte(next), 0o644); e != nil {
			if undoPage != nil {
				undoPage()
			}
			return res, e
		}
		restore := func(reload bool) {
			_ = l.H.WriteFile(vhost, []byte(conf), 0o644)
			if undoPage != nil {
				undoPage()
			}
			if reload {
				_, _ = l.H.Run(ctx, "", "systemctl", "reload", "caddy")
			}
		}
		if _, e := l.H.Run(ctx, "", "caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"); e != nil {
			restore(false)
			return res, fmt.Errorf("Caddy yapılandırması geçersiz, değişiklik geri alındı: %s", shortErr(e))
		}
		if _, e := l.H.Run(ctx, "", "systemctl", "reload", "caddy"); e != nil {
			restore(true)
			return res, fmt.Errorf("Caddy yeniden yüklenemedi, değişiklik geri alındı: %s", shortErr(e))
		}
		res.Steps = []string{step, "Caddy yapılandırması doğrulandı ve yeniden yüklendi"}
	} else {
		res.Steps = []string{step, "yapılandırma zaten böyleydi"}
	}
	res.Config = redirConfig(rules, maint, pages)
	return res, nil
}
