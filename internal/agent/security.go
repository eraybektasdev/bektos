package agent

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

const (
	wafSnippet = caddyDir + "/_bektos_waf.caddy"
	wafImport  = "import bektos_waf"
	quarRoot   = backupRoot // /var/backups/bektos/<domain>/quarantine, root-only like backups
)

// wafConf is deliberately conservative: only patterns that have no business in a normal URL. It is a first
// line against scanners and the most common injection probes, not a replacement for a full WAF.
const wafConf = "(bektos_waf) {\n" +
	"\t@bektos_attack expression `{http.request.uri}.matches(\"(?i)(\\\\.\\\\./|%2e%2e(/|%2f)|union(%20|\\\\+| )+(all(%20|\\\\+| )+)?select|<script|%3cscript|/etc/passwd|base64_decode\\\\(|eval\\\\()\")`\n" +
	"\t@bektos_scanner header_regexp bektos_ua User-Agent (?i)(sqlmap|nikto|acunetix|nessus|masscan|wpscan|havij|nmap)\n" +
	"\trespond @bektos_attack 403\n" +
	"\trespond @bektos_scanner 403\n" +
	"}\n"

type malwareRule struct{ name, sev, pattern string }

var malwareRules = []malwareRule{
	{"eval-kodlu", "high", `eval[[:space:]]*\([[:space:]]*(base64_decode|gzinflate|gzuncompress|str_rot13|rawurldecode)`},
	{"girdiyi-calistirma", "critical", `(eval|assert|system|passthru|shell_exec|exec|popen|proc_open)[[:space:]]*\([[:space:]]*\$_(POST|GET|REQUEST|COOKIE)`},
	{"bilinen-webshell", "critical", `(c99shell|r57shell|WSO[[:space:]]+[0-9]|FilesMan|b374k|Weevely|IndoXploit)`},
	{"uzun-base64", "high", `base64_decode[[:space:]]*\([[:space:]]*['"][A-Za-z0-9+/=]{300,}`},
	{"preg-replace-e", "high", `preg_replace[[:space:]]*\([[:space:]]*['"][^'"]*/e['"]`},
	{"gizli-baglanti", "medium", `display[[:space:]]*:[[:space:]]*none[^>]*>[[:space:]]*<a[[:space:]]+href`},
}

func (l *Linux) wafEnabled(ctx context.Context) bool {
	_, e := l.H.Run(ctx, "", "test", "-f", wafSnippet)
	return e == nil
}

func withImport(conf, domain, imp string) string {
	if strings.Contains(conf, imp) {
		return conf
	}
	head := "\n" + domain + " {\n"
	i := strings.Index(conf, head)
	if i < 0 && strings.HasPrefix(conf, domain+" {\n") {
		return domain + " {\n\t" + imp + "\n" + conf[len(domain)+3:]
	}
	if i < 0 {
		return conf
	}
	i += len(head)
	return conf[:i] + "\t" + imp + "\n" + conf[i:]
}

func withoutImport(conf, imp string) string {
	return strings.ReplaceAll(conf, "\t"+imp+"\n", "")
}

// maybeWAF adds the filter import to a freshly generated vhost when the filter is switched on.
// Ayrıca www adı DNS'te kesin yoksa www yönlendirme bloğunu çıkarır (www.go); tüm yeni vhost yolları buradan geçer.
func (l *Linux) maybeWAF(ctx context.Context, conf, domain string) string {
	conf = l.maybeWWW(ctx, conf, domain)
	if l.wafEnabled(ctx) {
		return withImport(conf, domain, wafImport)
	}
	return conf
}

// siteVhosts lists the generated vhosts of PHP and app sites with their content.
func (l *Linux) siteVhosts(ctx context.Context) (map[string]string, []string, error) {
	list, err := l.H.Run(ctx, "", "ls", "-1", caddyDir)
	if err != nil {
		return nil, nil, err
	}
	out := map[string]string{}
	var names []string
	for _, f := range strings.Fields(list) {
		if !strings.HasSuffix(f, ".caddy") || strings.HasPrefix(f, "_") {
			continue
		}
		if _, e := sites.ValidateDomain(strings.TrimSuffix(f, ".caddy")); e != nil {
			continue
		}
		conf, e := l.H.Run(ctx, "", "cat", "--", caddyDir+"/"+f)
		if e != nil || !(strings.Contains(conf, "php_fastcgi") || strings.Contains(conf, "reverse_proxy")) {
			continue
		}
		out[f] = conf
		names = append(names, f)
	}
	return out, names, nil
}

func (l *Linux) setWAF(ctx context.Context, enable bool, add func(string)) error {
	vh, names, err := l.siteVhosts(ctx)
	if err != nil {
		return err
	}
	orig := map[string]string{}
	for _, f := range names {
		conf := vh[f]
		var n string
		if enable {
			n = withImport(conf, strings.TrimSuffix(f, ".caddy"), wafImport)
		} else {
			n = withoutImport(conf, wafImport)
		}
		if n != conf {
			orig[f] = conf
			if e := l.H.WriteFile(caddyDir+"/"+f, []byte(n), 0o644); e != nil {
				l.restoreVhosts(orig)
				return e
			}
		}
	}
	hadSnippet := l.wafEnabled(ctx)
	if enable {
		if e := l.H.WriteFile(wafSnippet, []byte(wafConf), 0o644); e != nil {
			l.restoreVhosts(orig)
			return e
		}
	} else {
		_ = l.H.Remove(wafSnippet)
	}
	rollback := func() {
		l.restoreVhosts(orig)
		if enable && !hadSnippet {
			_ = l.H.Remove(wafSnippet)
		}
		if !enable && hadSnippet {
			_ = l.H.WriteFile(wafSnippet, []byte(wafConf), 0o644)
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
	if enable {
		add(fmt.Sprintf("istek filtresi %d sitede açıldı", len(orig)))
	} else {
		add("istek filtresi kapatıldı")
	}
	return nil
}

// Security runs the request filter switch, the malware scan and the quarantine.
//
// The scan only reads (grep, find, clamscan, wp-cli checksums) and can take hours on a large site, so it does NOT hold
// the agent-wide l.mu: it has its own lock instead and a second scan is refused while one runs. The other operations
// change vhosts or site files and keep l.mu.
//
// Over the agent socket a scan is a background job (scan_start / scan_status, scanjob.go): the panel's connection
// lasts at most 15 minutes while a scan may run for up to scanJobLimit, and a dropped connection must not lose the
// result. Op "scan" is the same scan run in the caller's goroutine; the job runner uses it, and the socket refuses it.
func (l *Linux) Security(domain string, op sites.SecurityOp) (res sites.SecurityResult, err error) {
	switch op.Op {
	case "scan_start":
		return l.scanStart(domain)
	case "scan_status":
		return l.scanStatus(domain)
	case "scan":
		if !l.scanMu.TryLock() {
			return res, errScanBusy
		}
		defer l.scanMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), scanJobLimit)
		defer cancel()
		return l.scanRun(ctx, domain, func(string) {})
	}
	switch op.Op {
	case "waf_status", "waf": // every vhost and the Caddy reload: shared resources
		l.mu.Lock()
		defer l.mu.Unlock()
	case "quarantine", "core_repair": // one site's files; core_repair runs wp-cli (tenant code) for minutes: the site lock only
		d, e := sites.ValidateDomain(domain)
		if e != nil {
			return res, e
		}
		defer l.lockSiteWP(d)()
	default:
		return res, fmt.Errorf("bilinmeyen işlem")
	}
	ctx := context.Background()
	add := func(m string) { res.Steps = append(res.Steps, m) }
	res.Findings, res.CoreModified, res.Clam = []sites.MalwareFinding{}, []string{}, "skipped"
	defer func() {
		if err == nil {
			res.WAF = l.wafEnabled(ctx)
		}
	}()

	switch op.Op {
	case "waf_status":
		return res, nil
	case "waf":
		return res, l.setWAF(ctx, op.Enabled, add)
	}
	root, kind, err := l.scanTarget(ctx, domain)
	if err != nil {
		return res, err
	}
	domain, _ = sites.ValidateDomain(domain)
	if op.Op == "quarantine" {
		return res, l.quarantine(ctx, domain, root, op.Path, add)
	}
	if kind != "wordpress" {
		return res, fmt.Errorf("çekirdek onarımı yalnızca WordPress siteleri için")
	}
	return res, l.repairWPCore(ctx, domain, root, &res, add)
}

var errScanBusy = fmt.Errorf("başka bir güvenlik taraması sürüyor; bitince yeniden deneyin")

// scanTarget validates the domain and returns the web root to look at and the site kind.
func (l *Linux) scanTarget(ctx context.Context, domain string) (root, kind string, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return "", "", err
	}
	home := sitesRoot + "/" + domain
	kind, err = l.siteKind(ctx, home)
	if err != nil {
		return "", "", fmt.Errorf("bu site için tarama yok")
	}
	if kind == "wordpress" || kind == "static" {
		return home + "/public", kind, nil
	}
	return home + "/current", kind, nil
}

// scanRun is the whole read-only scan of one site. The caller holds scanMu and sets the time ceiling in ctx: when it
// runs out, the commands still pending fail at once and the result is marked incomplete (never "clean"). step reports
// the stage for the job status.
func (l *Linux) scanRun(ctx context.Context, domain string, step func(string)) (res sites.SecurityResult, err error) {
	res.Findings, res.CoreModified, res.Clam = []sites.MalwareFinding{}, []string{}, "skipped"
	root, kind, err := l.scanTarget(ctx, domain)
	if err != nil {
		return res, err
	}
	domain, _ = sites.ValidateDomain(domain)
	l.scanFiles(ctx, root, &res, step)
	if kind == "wordpress" {
		step("WordPress çekirdek sağlama toplamları")
		l.scanWPCore(ctx, ident(domain), root, &res)
	}
	step("ClamAV")
	l.scanClam(ctx, root, &res)
	if ctx.Err() != nil { // the job ceiling ended the scan: whatever was not reached stays unknown
		res.Incomplete = true
	}
	res.WAF = l.wafEnabled(context.WithoutCancel(ctx))
	return res, nil
}

var grepLineRe = regexp.MustCompile(`^(.+?):([0-9]+):(.*)$`)

func (l *Linux) scanFiles(ctx context.Context, root string, res *sites.SecurityResult, step func(string)) {
	seen := map[string]bool{}
	add := func(f sites.MalwareFinding) {
		k := f.File + "|" + f.Rule
		if seen[k] {
			return
		}
		seen[k] = true
		if len(res.Findings) >= sites.MaxFindings {
			res.Truncated = true
			return
		}
		res.Findings = append(res.Findings, f)
	}
	gctx := longCtx(ctx) // büyük sitede tek grep 10 dakikayı aşabilir (komut başına 3 sa); işin tamamı scanJobLimit ile sınırlı, kesilirse sonuç "temiz" sayılmaz
	for i, r := range malwareRules {
		step(fmt.Sprintf("imza taraması %d/%d", i+1, len(malwareRules)))
		out, gerr := l.H.Run(gctx, "", "grep", "-rInE", "-m", "3", "--include=*.php", "--include=*.phtml", "--include=*.php5", "--include=*.php7", "--include=*.inc",
			"--exclude-dir=node_modules", "-e", r.pattern, "--", root)
		if gerr != nil && exitCode(gerr) != 1 { // grep: 0 eşleşme, 1 eşleşme yok; 2/öldürüldü = tarama eksik
			res.Incomplete = true
		}
		for _, line := range strings.Split(out, "\n") {
			m := grepLineRe.FindStringSubmatch(line)
			if m == nil || !strings.HasPrefix(m[1], root+"/") {
				continue
			}
			n, _ := strconv.Atoi(m[2])
			snip := strings.TrimSpace(m[3])
			if len(snip) > 120 {
				snip = snip[:120] + "…"
			}
			add(sites.MalwareFinding{File: strings.TrimPrefix(m[1], root+"/"), Line: n, Rule: r.name, Severity: r.sev, Snippet: snip})
		}
	}
	step("yüklemelerde çalıştırılabilir dosya")
	// executable code in upload folders is almost never legitimate
	if out, e := l.H.Run(ctx, "", "find", root+"/wp-content/uploads", "-type", "f", "-iregex", `.*\.\(php[0-9]?\|phtml\|phar\)`); e == nil {
		for _, f := range strings.Split(out, "\n") {
			if strings.HasPrefix(f, root+"/") {
				add(sites.MalwareFinding{File: strings.TrimPrefix(f, root+"/"), Rule: "yuklemelerde-php", Severity: "high", Snippet: "yükleme klasöründe çalıştırılabilir dosya"})
			}
		}
	}
}

var coreWarnRe = regexp.MustCompile(`^Warning: File (doesn't verify against checksum|should not exist): (.+)$`)

func (l *Linux) scanWPCore(ctx context.Context, id, root string, res *sites.SecurityResult) {
	out, err := l.H.Run(ctx, "", "runuser", "-u", id, "--", "wp", "--path="+root, "--skip-plugins", "--skip-themes", "core", "verify-checksums")
	if err != nil && !strings.Contains(out, "Warning:") { // network down or unsupported locale: do not claim a clean result
		return
	}
	res.CoreChecked = true
	for _, line := range strings.Split(out, "\n") {
		if m := coreWarnRe.FindStringSubmatch(strings.TrimSpace(line)); m != nil && len(res.CoreModified) < sites.MaxFindings {
			f := strings.TrimSpace(m[2])
			if _, e := sites.CleanRelPath(f); e == nil {
				res.CoreModified = append(res.CoreModified, f)
			}
		}
	}
}

var (
	wpVersionRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,3}$`)
	wpLocaleRe  = regexp.MustCompile(`^[a-z]{2,3}(_[A-Z]{2})?(_[a-z0-9]+)?$`)
)

// repairWPCore re-downloads the installed WordPress release over the core files (wp-content and
// wp-config.php are never touched) and moves stray files out of core folders into quarantine.
func (l *Linux) repairWPCore(ctx context.Context, domain, root string, res *sites.SecurityResult, add func(string)) error {
	id := ident(domain)
	wp := func(args ...string) (string, error) {
		a := append([]string{"-u", id, "--", "wp", "--path=" + root, "--skip-plugins", "--skip-themes"}, args...)
		return l.H.Run(ctx, "", "runuser", a...)
	}
	ver, err := wp("core", "version")
	ver = strings.TrimSpace(ver)
	if err != nil || !wpVersionRe.MatchString(ver) {
		return fmt.Errorf("WordPress sürümü okunamadı")
	}
	loc, _ := wp("eval", "echo get_locale();")
	loc = strings.TrimSpace(loc)
	if !wpLocaleRe.MatchString(loc) {
		loc = "en_US"
	}
	l.scanWPCore(ctx, id, root, res)
	before := append([]string(nil), res.CoreModified...)
	if !res.CoreChecked {
		return fmt.Errorf("sağlama toplamları alınamadı (sunucunun internet erişimi var mı?)")
	}
	if len(before) == 0 {
		add("çekirdek dosyaları zaten resmi sürümle aynı")
		return nil
	}
	if _, err = wp("core", "download", "--force", "--skip-content", "--version="+ver, "--locale="+loc); err != nil {
		return fmt.Errorf("çekirdek indirilemedi: %v", err)
	}
	add("WordPress " + ver + " çekirdek dosyaları yeniden indirildi (wp-content ve wp-config.php'ye dokunulmadı)")
	// files that do not belong to the release: quarantine (reversible) instead of deleting
	moved := 0
	res.CoreModified = nil
	l.scanWPCore(ctx, id, root, res)
	for _, f := range res.CoreModified {
		if strings.HasPrefix(f, "wp-content/") {
			continue
		}
		if l.quarantine(ctx, domain, root, f, func(string) {}) == nil {
			moved++
		}
	}
	if moved > 0 {
		add(fmt.Sprintf("%d yabancı dosya karantinaya alındı", moved))
	}
	res.CoreModified = nil
	l.scanWPCore(ctx, id, root, res)
	if len(res.CoreModified) > 0 {
		add(fmt.Sprintf("uyarı: %d dosya hâlâ resmi sürümle uyuşmuyor", len(res.CoreModified)))
	} else {
		add("doğrulama temiz")
	}
	return nil
}

func (l *Linux) scanClam(ctx context.Context, root string, res *sites.SecurityResult) {
	if _, e := l.H.Run(ctx, "", "test", "-x", "/usr/bin/clamscan"); e != nil {
		return
	}
	out, err := l.H.Run(longCtx(ctx), "", "clamscan", "-r", "-i", "--no-summary", "--max-filesize=20M", root)
	found := false
	for _, line := range strings.Split(out, "\n") {
		if i := strings.LastIndex(line, ": "); i > 0 && strings.HasSuffix(line, " FOUND") && strings.HasPrefix(line, root+"/") {
			found = true
			if len(res.Findings) < sites.MaxFindings {
				res.Findings = append(res.Findings, sites.MalwareFinding{File: strings.TrimPrefix(line[:i], root+"/"), Rule: "clamav: " + strings.TrimSuffix(line[i+2:], " FOUND"), Severity: "critical"})
			}
		}
	}
	// clamscan çıkış kodu: 0 temiz, 1 virüs bulundu, 2 hata (imza veritabanı yok, G/Ç hatası...). Zaman aşımında
	// süreç öldürülür ve çıktı yarımdır: bunların hiçbiri "temiz" sayılamaz.
	failed := err != nil && exitCode(err) != 1
	switch {
	case found || (err != nil && exitCode(err) == 1):
		res.Clam = "found"
	case failed:
		res.Clam = "error"
	default:
		res.Clam = "clean"
	}
	if failed {
		res.Incomplete = true
	}
}

// quarantine moves one regular file (never a symlink or directory) out of the web root into a root-only folder.
func (l *Linux) quarantine(ctx context.Context, domain, root, rel string, add func(string)) error {
	rel, err := sites.CleanRelPath(rel)
	if err != nil {
		return err
	}
	abs := root + "/" + rel
	real, e := l.H.Run(ctx, "", "realpath", "-e", "--", abs)
	if e != nil || strings.TrimSpace(real) != abs { // a symlink anywhere in the path resolves elsewhere
		return fmt.Errorf("dosya bulunamadı ya da sembolik bağlantı içeriyor")
	}
	if _, e := l.H.Run(ctx, "", "test", "-f", abs); e != nil {
		return fmt.Errorf("yalnızca normal dosyalar karantinaya alınabilir")
	}
	if _, e := l.H.Run(ctx, "", "test", "!", "-L", abs); e != nil {
		return fmt.Errorf("sembolik bağlantı karantinaya alınamaz")
	}
	dir := quarRoot + "/" + domain + "/quarantine"
	if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0700", "-o", "root", "-g", "root", quarRoot, quarRoot+"/"+domain, dir); e != nil {
		return e
	}
	suffix, e := randHex(3)
	if e != nil {
		return e
	}
	name := time.Now().UTC().Format("20060102150405") + "-" + suffix + "-" + strings.ReplaceAll(rel, "/", "__") + ".quar"
	if m, ok := l.H.(ownedFS); ok {
		// The checks above are separate path lookups; the site user can swap a folder for a link between them and the
		// move. The real host therefore re-opens the file through a no-link descriptor chain and copies it itself.
		if e := m.MoveOut(filepath.Dir(root), abs, dir+"/"+name); e != nil {
			return fmt.Errorf("taşınamadı: %s", shortErr(e))
		}
	} else {
		if _, e := l.H.Run(ctx, "", "mv", "-n", "--", abs, dir+"/"+name); e != nil {
			return fmt.Errorf("taşınamadı: %s", shortErr(e))
		}
		_, _ = l.H.Run(ctx, "", "chown", "-h", "root:root", dir+"/"+name) // mv keeps the site user's owner and ACLs
		_, _ = l.H.Run(ctx, "", "setfacl", "-b", dir+"/"+name)
		_, _ = l.H.Run(ctx, "", "chmod", "0600", dir+"/"+name)
	}
	add("dosya karantinaya alındı: " + dir + "/" + name)
	return nil
}
