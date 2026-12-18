package agent

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

// modules a PHP version must have to run WordPress; a version lacking them would break the site.
var phpNeeded = []string{"mysqli", "curl", "mbstring", "xml", "gd"}

var phpManaged = []string{"memory_limit", "upload_max_filesize", "post_max_size", "max_execution_time", "max_input_vars"}

func poolFile(ver, id string) string { return fpmPoolDir(ver) + "/" + id + ".conf" }

// phpVersions lists PHP versions that have an FPM installed.
func (l *Linux) phpVersions(ctx context.Context) []string {
	if rhelFamily {
		if v := l.rhelPHPVersion(ctx); v != "" {
			return []string{v}
		}
		return nil
	}
	out, err := l.H.Run(ctx, "", "ls", "-1", "/etc/php")
	if err != nil {
		return nil
	}
	var vs []string
	for _, v := range strings.Fields(out) {
		if validPHPVer(v) {
			if _, e := l.H.Run(ctx, "", "test", "-x", fpmBinary(v)); e == nil {
				vs = append(vs, v)
			}
		}
	}
	return vs
}

// poolVersion finds the PHP version whose FPM currently serves the site's pool ("" if none).
func (l *Linux) poolVersion(ctx context.Context, id string) string {
	if rhelFamily {
		if v := l.rhelPHPVersion(ctx); v != "" {
			if _, e := l.H.Run(ctx, "", "test", "-f", poolFile(v, id)); e == nil {
				return v
			}
		}
		return ""
	}
	out, err := l.H.Run(ctx, "", "ls", "-1", "/etc/php")
	if err != nil {
		return ""
	}
	for _, v := range strings.Fields(out) {
		if validPHPVer(v) {
			if _, e := l.H.Run(ctx, "", "test", "-f", poolFile(v, id)); e == nil {
				return v
			}
		}
	}
	return ""
}

func parsePool(conf string) sites.PHPSettings {
	var s sites.PHPSettings
	for _, line := range strings.Split(conf, "\n") {
		line = strings.TrimSpace(line)
		for _, k := range phpManaged {
			p := "php_admin_value[" + k + "]"
			if !strings.HasPrefix(line, p) {
				continue
			}
			v := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(strings.TrimPrefix(line, p)), "="))
			switch k {
			case "memory_limit":
				s.MemoryLimit = v
			case "upload_max_filesize":
				s.UploadMax = v
			case "post_max_size":
				s.PostMax = v
			case "max_execution_time":
				s.MaxExecution, _ = strconv.Atoi(v)
			case "max_input_vars":
				s.MaxInputVars, _ = strconv.Atoi(v)
			}
		}
	}
	return s
}

var managedLineRe = regexp.MustCompile(`^\s*php(_admin)?_value\[(memory_limit|upload_max_filesize|post_max_size|max_execution_time|max_input_vars)\]`)

// applyPool rewrites only the managed lines of a pool file and leaves everything else (user, socket, sandbox) as is.
func applyPool(conf string, s sites.PHPSettings) string {
	var keep []string
	for _, line := range strings.Split(strings.TrimRight(conf, "\n"), "\n") {
		if !managedLineRe.MatchString(line) {
			keep = append(keep, line)
		}
	}
	add := func(k, v string) {
		if v != "" && v != "0" {
			keep = append(keep, "php_admin_value["+k+"] = "+v)
		}
	}
	add("memory_limit", s.MemoryLimit)
	add("upload_max_filesize", s.UploadMax)
	add("post_max_size", s.PostMax)
	if s.MaxExecution != 0 {
		add("max_execution_time", strconv.Itoa(s.MaxExecution))
	}
	if s.MaxInputVars != 0 {
		add("max_input_vars", strconv.Itoa(s.MaxInputVars))
	}
	return strings.Join(keep, "\n") + "\n"
}

// httpOK: the site answers with something below 500 (a 4xx page still proves PHP-FPM and Caddy work).
func (l *Linux) httpCode(ctx context.Context, domain string) int {
	out, _ := l.H.Run(ctx, "", "curl", "-sk", "-o", "/dev/null", "-m", "20", "-w", "%{http_code}", "--resolve", domain+":443:127.0.0.1", "https://"+domain+"/")
	n, _ := strconv.Atoi(strings.TrimSpace(out))
	return n
}

// PHP reads or changes a WordPress site's PHP version and limits. Every change is checked (config test, then a
// real request through the web server) and undone automatically if the site stops answering.
func (l *Linux) PHP(domain string, op sites.PHPOp) (res sites.PHPResult, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return res, err
	}
	defer l.lockSite(domain)()
	ctx := context.Background()
	id := ident(domain)
	home := sitesRoot + "/" + domain
	if k, e := l.siteKind(ctx, home); e != nil || k != "wordpress" {
		return res, fmt.Errorf("PHP ayarları yalnızca WordPress siteleri için")
	}
	if err = l.guardSuspended(ctx, domain); err != nil {
		return res, err
	}
	cur := l.poolVersion(ctx, id)
	if cur == "" {
		return res, fmt.Errorf("sitenin PHP havuzu bulunamadı")
	}
	oldConf, err := l.H.Run(ctx, "", "cat", "--", poolFile(cur, id))
	if err != nil {
		return res, fmt.Errorf("havuz dosyası okunamadı: %w", err)
	}
	res = sites.PHPResult{Version: cur, Installed: l.phpVersions(ctx), Settings: parsePool(oldConf), Defaults: sites.PHPDefaults}
	switch op.Op {
	case "info":
		return res, nil
	case "set":
	default:
		return res, fmt.Errorf("bilinmeyen işlem")
	}
	if op.Settings == nil {
		return res, fmt.Errorf("ayarlar eksik")
	}
	if err = sites.ValidatePHPSettings(*op.Settings); err != nil {
		return res, err
	}
	target := cur
	if op.Version != "" && op.Version != cur {
		if !validPHPVer(op.Version) {
			return res, fmt.Errorf("geçersiz PHP sürümü")
		}
		target = op.Version
		found := false
		for _, v := range res.Installed {
			found = found || v == target
		}
		if !found {
			return res, fmt.Errorf("PHP %s bu sunucuda kurulu değil (kurulu: %s)", target, strings.Join(res.Installed, ", "))
		}
		mods, e := l.H.Run(ctx, "", phpCLI(target), "-m")
		if e != nil {
			return res, fmt.Errorf("php%s çalıştırılamadı: %w", target, e)
		}
		var missing []string
		for _, m := range phpNeeded {
			if !strings.Contains("\n"+strings.ToLower(mods)+"\n", "\n"+m+"\n") {
				missing = append(missing, "php"+target+"-"+strings.ReplaceAll(strings.ReplaceAll(m, "mysqli", "mysql"), "curl", "curl"))
			}
		}
		if len(missing) > 0 {
			return res, fmt.Errorf("PHP %s için gerekli eklentiler eksik, önce kurun: apt install %s", target, strings.Join(missing, " "))
		}
	}
	add := func(m string) { res.Steps = append(res.Steps, m) }

	newConf := applyPool(oldConf, *op.Settings)
	if target == cur && newConf == strings.TrimRight(oldConf, "\n")+"\n" {
		add("değişiklik yok")
		return res, nil
	}
	before := l.httpCode(ctx, domain)
	revert := func() {
		_ = l.H.WriteFile(poolFile(cur, id), []byte(oldConf), 0o644)
		if target != cur {
			_ = l.H.Remove(poolFile(target, id))
			_ = l.reloadPHP(ctx, target)
		}
		_ = l.reloadPHP(ctx, cur)
	}
	if err = l.H.WriteFile(poolFile(target, id), []byte(newConf), 0o644); err != nil {
		return res, err
	}
	if _, e := l.H.Run(ctx, "", fpmCmd(target), "-t"); e != nil {
		if target != cur {
			_ = l.H.Remove(poolFile(target, id))
		} else {
			_ = l.H.WriteFile(poolFile(cur, id), []byte(oldConf), 0o644)
		}
		return res, fmt.Errorf("PHP yapılandırma testi başarısız, hiçbir şey değiştirilmedi: %s", shortErr(e))
	}
	add("yapılandırma testi geçti")
	if target != cur {
		// two FPMs must never both own the socket: stop the old pool first, then start the new one
		if e := l.H.Remove(poolFile(cur, id)); e != nil {
			revert()
			return res, e
		}
		_ = l.reloadPHP(ctx, cur)
	}
	if e := l.reloadPHP(ctx, target); e != nil {
		revert()
		return res, fmt.Errorf("PHP-FPM yeniden yüklenemedi, eski hâle dönüldü: %s", shortErr(e))
	}
	add("PHP-FPM yeniden yüklendi")
	if after := l.httpCode(ctx, domain); before > 0 && before < 500 && (after == 0 || after >= 500) {
		revert()
		return res, fmt.Errorf("site değişiklikten sonra yanıt vermedi (HTTP %d), eski hâle dönüldü", after)
	}
	add("site yanıt veriyor")
	res.Version, res.Settings = target, *op.Settings
	if target != cur {
		add("PHP " + cur + " → " + target)
	}
	return res, nil
}

// checkPHPVersion makes sure PHP-FPM for that version is installed and has the extensions WordPress needs.
func (l *Linux) checkPHPVersion(ctx context.Context, target string) error {
	found := false
	inst := l.phpVersions(ctx)
	for _, v := range inst {
		found = found || v == target
	}
	if !found {
		return fmt.Errorf("PHP %s bu sunucuda kurulu değil (kurulu: %s)", target, strings.Join(inst, ", "))
	}
	mods, e := l.H.Run(ctx, "", phpCLI(target), "-m")
	if e != nil {
		return fmt.Errorf("php%s çalıştırılamadı: %w", target, e)
	}
	var missing []string
	for _, m := range phpNeeded {
		if !strings.Contains("\n"+strings.ToLower(mods)+"\n", "\n"+m+"\n") {
			missing = append(missing, "php"+target+"-"+strings.ReplaceAll(m, "mysqli", "mysql"))
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("PHP %s için gerekli eklentiler eksik, önce kurun: apt install %s", target, strings.Join(missing, " "))
	}
	return nil
}
