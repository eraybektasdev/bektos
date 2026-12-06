package agent

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

var wpSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,100}$`)

// WPUpdate updates WordPress core, plugins and/or themes with a safety net: a full backup is
// taken first, and if the site fails to load afterwards it is restored automatically.
// target: core | plugin | theme | all; slug (plugin/theme only) limits it to one item.
func (l *Linux) WPUpdate(domain, target, slug string) (res sites.Result, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return res, err
	}
	switch target {
	case "core", "all":
		if slug != "" {
			return res, fmt.Errorf("slug yalnızca plugin/theme için")
		}
	case "plugin", "theme":
		if slug != "" && !wpSlugRe.MatchString(slug) {
			return res, fmt.Errorf("geçersiz eklenti/tema adı")
		}
	default:
		return res, fmt.Errorf("geçersiz hedef")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	ctx := context.Background()
	id := ident(domain)
	home := sitesRoot + "/" + domain
	public := home + "/public"
	if k, e := l.siteKind(ctx, home); e != nil || k != "wordpress" {
		return res, fmt.Errorf("bu bir WordPress sitesi değil")
	}
	if err = l.guardSuspended(ctx, domain); err != nil {
		return res, err
	}
	add := func(m string) { res.Steps = append(res.Steps, m) }
	wp := func(skip bool, args ...string) (string, error) {
		a := []string{"-u", id, "--", "wp", "--path=" + public}
		if skip {
			a = append(a, "--skip-plugins", "--skip-themes")
		}
		return l.H.Run(ctx, "", "runuser", append(a, args...)...)
	}

	pre, err := l.backupLocked(ctx, domain, false)
	if err != nil {
		return res, fmt.Errorf("güncellemeden önce yedek alınamadı, hiçbir şey değiştirilmedi: %w", err)
	}
	add("güvenlik yedeği alındı (" + pre.Name + ")")

	var failed error
	run := func(msg string, args ...string) {
		if failed != nil {
			return
		}
		if out, e := wp(true, args...); e != nil {
			failed = fmt.Errorf("%s: %w", msg, e)
		} else {
			add(msg + ": " + lastLine(out))
		}
	}
	if target == "core" || target == "all" {
		run("WordPress çekirdeği güncellendi", "core", "update")
		run("veritabanı şeması güncellendi", "core", "update-db")
	}
	if target == "plugin" || target == "all" {
		if slug != "" {
			run("eklenti güncellendi ("+slug+")", "plugin", "update", slug)
		} else {
			run("eklentiler güncellendi", "plugin", "update", "--all")
		}
	}
	if target == "theme" || target == "all" {
		if slug != "" {
			run("tema güncellendi ("+slug+")", "theme", "update", slug)
		} else {
			run("temalar güncellendi", "theme", "update", "--all")
		}
	}
	if failed == nil {
		// loads WordPress WITH all plugins and themes: a fatal error in an updated one fails here
		if out, e := wp(false, "eval", "echo 'bektos-ok';"); e != nil || !strings.Contains(out, "bektos-ok") {
			failed = fmt.Errorf("güncelleme sonrası site yüklenemedi (%s)", shortErr(e))
		} else {
			add("site güncelleme sonrası sorunsuz yükleniyor")
		}
	}
	if failed == nil {
		l.pruneBackups(ctx, backupRoot+"/"+domain)
		return res, nil
	}
	rb, e := l.restoreLocked(ctx, domain, pre.Name, false)
	if e != nil {
		return sites.Result{Steps: res.Steps}, fmt.Errorf("%v. Önceki duruma DÖNÜLEMEDİ (%v); yedek: %s", failed, e, pre.Name)
	}
	res.Steps = append(res.Steps, rb.Steps...)
	return sites.Result{Steps: res.Steps}, fmt.Errorf("%v. Site güncellemeden önceki haline geri yüklendi", failed)
}

// shortErr keeps the start of the (possibly multi-line, stack-trace) message of a wp-cli failure.
func shortErr(e error) string {
	if e == nil {
		return "beklenen yanıt gelmedi"
	}
	m := strings.ReplaceAll(e.Error(), "\n", " ")
	if i := strings.Index(m, "Uncaught"); i >= 0 {
		m = m[i:]
	}
	if len(m) > 160 {
		m = m[:160] + "…"
	}
	return m
}
