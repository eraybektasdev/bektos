package agent

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

var (
	wpToolSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,99}$`)
	wpLoginRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.@-]{0,59}$`)
)

// extWP runs the WordPress Toolkit style actions: plugin/theme management, a few site switches and the
// one-click admin login. Everything runs as the site's own user through wp-cli; slugs and values are validated.
func (l *Linux) extWP(op sites.ExtOp) (sites.ExtResult, error) {
	domain, err := sites.ValidateDomain(op.Domain)
	if err != nil {
		return sites.ExtResult{}, err
	}
	defer l.lockSiteWP(domain)() // wp-cli runs tenant code: the site's own lock only, never the agent-wide one
	ctx := context.Background()
	home := sitesRoot + "/" + domain
	if k, e := l.siteKind(ctx, home); e != nil || k != "wordpress" {
		return sites.ExtResult{}, fmt.Errorf("bu işlem yalnızca WordPress siteleri için")
	}
	if err := l.guardSuspended(ctx, domain); err != nil {
		return sites.ExtResult{}, err
	}
	id, public := ident(domain), home+"/public"
	wp := func(args ...string) (string, error) {
		a := append([]string{"-u", id, "--", "wp", "--path=" + public, "--skip-plugins", "--skip-themes"}, args...)
		return l.H.Run(ctx, "", "runuser", a...)
	}
	switch op.Op {
	case "wp.settings":
		return jsonResult(l.wpSettings(wp))
	case "wp.setting":
		return l.wpSetting(wp, op.Str["name"], op.Str["value"] == "on")
	case "wp.plugin", "wp.theme":
		kind := strings.TrimPrefix(op.Op, "wp.")
		act, slug := op.Str["action"], op.Str["slug"]
		if !wpToolSlugRe.MatchString(slug) {
			return sites.ExtResult{}, fmt.Errorf("geçersiz ad")
		}
		okAct := map[string]bool{"activate": true, "update": true, "delete": true, "deactivate": kind == "plugin"}
		if !okAct[act] {
			return sites.ExtResult{}, fmt.Errorf("geçersiz işlem")
		}
		if act == "delete" && kind == "theme" {
			if out, _ := wp("theme", "list", "--status=active", "--field=name"); strings.TrimSpace(out) == slug {
				return sites.ExtResult{}, fmt.Errorf("etkin tema silinemez")
			}
		}
		if act == "update" {
			// the same guarded path as the "update" screen: backup first, the site loaded with every plugin and theme
			// afterwards, the backup restored when it does not load (a bare `wp plugin update` left a broken site behind)
			r, e := l.wpUpdateLocked(ctx, domain, wpPlan{plugins: kind == "plugin", themes: kind == "theme", slug: slug})
			return sites.ExtResult{Steps: r.Steps}, e
		}
		before := l.httpCode(ctx, domain)
		prevTheme := ""
		if act == "activate" && kind == "theme" {
			out, _ := wp("theme", "list", "--status=active", "--field=name")
			prevTheme = strings.TrimSpace(lastLine(out))
		}
		args := []string{kind, act, slug}
		if act == "delete" && kind == "plugin" {
			args = []string{"plugin", "delete", slug, "--deactivate"}
		}
		if out, e := wp(args...); e != nil {
			return sites.ExtResult{}, fmt.Errorf("%s", shortErr(fmt.Errorf("%s", firstLine(out, e))))
		}
		if act == "activate" {
			broke := ""
			// loads WordPress WITH all plugins and themes: a fatal error in the new one shows here even when the
			// error page answers HTTP 200
			if out, e := l.H.Run(ctx, "", "runuser", "-u", id, "--", "wp", "--path="+public, "eval", "echo 'bektos-ok';"); e != nil || !strings.Contains(out, "bektos-ok") {
				broke = "site yüklenemedi: " + shortErr(e)
			} else if after := l.httpCode(ctx, domain); before > 0 && before < 500 && (after == 0 || after >= 500) {
				broke = fmt.Sprintf("HTTP %d", after)
			}
			if broke != "" {
				// a plugin is switched off again; a theme cannot be deactivated, so the previous one is activated
				var re error
				switch {
				case kind == "plugin":
					_, re = wp("plugin", "deactivate", slug)
				case prevTheme != "" && prevTheme != slug:
					_, re = wp("theme", "activate", prevTheme)
				default:
					re = fmt.Errorf("önceki tema bilinmiyor")
				}
				if re != nil {
					return sites.ExtResult{}, fmt.Errorf("etkinleştirme siteyi bozdu (%s); geri ALINAMADI (%s): %s %s elle değiştirilmeli", broke, shortErr(re), kind, slug)
				}
				return sites.ExtResult{}, fmt.Errorf("etkinleştirme siteyi bozdu (%s), geri alındı", broke)
			}
		}
		return sites.ExtResult{Steps: []string{kind + " " + slug + ": " + act}}, nil
	case "wp.login":
		return l.wpAdminLogin(ctx, domain, id, public, wp)
	}
	return sites.ExtResult{}, fmt.Errorf("bilinmeyen işlem")
}

func firstLine(out string, e error) string {
	for _, ln := range strings.Split(out, "\n") {
		if t := strings.TrimSpace(ln); t != "" {
			return t
		}
	}
	return e.Error()
}

type wpSwitches struct {
	Maintenance   bool `json:"maintenance"`
	SearchVisible bool `json:"search_visible"`
	Debug         bool `json:"debug"`
}

func (l *Linux) wpSettings(wp func(...string) (string, error)) wpSwitches {
	var s wpSwitches
	if out, _ := wp("maintenance-mode", "status"); strings.Contains(strings.ToLower(out), "is active") {
		s.Maintenance = true
	}
	out, _ := wp("option", "get", "blog_public")
	s.SearchVisible = strings.TrimSpace(out) != "0"
	out, _ = wp("config", "get", "WP_DEBUG")
	s.Debug = strings.EqualFold(strings.TrimSpace(out), "true") || strings.TrimSpace(out) == "1"
	return s
}

func (l *Linux) wpSetting(wp func(...string) (string, error), name string, on bool) (sites.ExtResult, error) {
	var err error
	step := ""
	switch name {
	case "maintenance":
		act := "deactivate"
		if on {
			act = "activate"
		}
		_, err = wp("maintenance-mode", act)
		step = "bakım modu " + map[bool]string{true: "açıldı", false: "kapatıldı"}[on]
	case "search_visible":
		v := "0"
		if on {
			v = "1"
		}
		_, err = wp("option", "update", "blog_public", v)
		step = "arama motoru görünürlüğü " + map[bool]string{true: "açıldı", false: "kapatıldı"}[on]
	case "debug":
		v := "false"
		if on {
			v = "true"
		}
		for _, c := range [][2]string{{"WP_DEBUG", v}, {"WP_DEBUG_LOG", v}, {"WP_DEBUG_DISPLAY", "false"}} { // never print errors to visitors
			if _, err = wp("config", "set", c[0], c[1], "--raw", "--anchor=require_once ABSPATH . 'wp-settings.php';", "--placement=before"); err != nil {
				break
			}
		}
		step = "hata ayıklama " + map[bool]string{true: "açıldı (günlük wp-content/debug.log)", false: "kapatıldı"}[on]
	default:
		return sites.ExtResult{}, fmt.Errorf("bilinmeyen ayar")
	}
	if err != nil {
		return sites.ExtResult{}, fmt.Errorf("uygulanamadı: %v", err)
	}
	return sites.ExtResult{Steps: []string{step}}, nil
}

// wpAdminLogin leaves a one-time PHP file in the web root that signs the first administrator in and deletes itself;
// it also expires after two minutes and older leftovers are swept away first.
func (l *Linux) wpAdminLogin(ctx context.Context, domain, id, public string, wp func(...string) (string, error)) (sites.ExtResult, error) {
	out, err := wp("user", "list", "--role=administrator", "--field=user_login", "--number=1", "--orderby=ID")
	user := strings.TrimSpace(strings.Split(strings.TrimSpace(out), "\n")[0])
	if err != nil || !wpLoginRe.MatchString(user) {
		return sites.ExtResult{}, fmt.Errorf("yönetici kullanıcı bulunamadı")
	}
	_, _ = l.H.Run(ctx, "", "find", public, "-maxdepth", "1", "-name", "bektos-sso-*.php", "-mmin", "+5", "-delete")
	token, err := randHex(16)
	if err != nil {
		return sites.ExtResult{}, err
	}
	name := "bektos-sso-" + token + ".php"
	code := fmt.Sprintf(`<?php
if (time() > %d) { @unlink(__FILE__); http_response_code(404); exit; }
@unlink(__FILE__);
define('WP_USE_THEMES', false);
require __DIR__ . '/wp-load.php';
$u = get_user_by('login', '%s');
if (!$u) { http_response_code(404); exit; }
wp_set_current_user($u->ID);
wp_set_auth_cookie($u->ID, false, true);
wp_safe_redirect(admin_url());
exit;
`, time.Now().Add(2*time.Minute).Unix(), user)
	path := public + "/" + name
	if e := l.writeOwned(ctx, sitesRoot+"/"+domain, path, []byte(code), 0o644, id); e != nil {
		return sites.ExtResult{}, e
	}
	return jsonResult(map[string]string{"url": "https://" + domain + "/" + name, "user": user})
}
