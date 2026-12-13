package agent

import (
	"context"
	"fmt"
	"path"
	"strings"
)

// siteKindDir holds one root-owned file per site (<domain>.kind) with the site's kind: wordpress, static or app.
// The site user cannot touch it. Everything that branches on the kind (suspension, limits, backups, security scan,
// file manager, hosts) reads it from here.
const siteKindDir = "/var/lib/bektos/sites"

func siteKindPath(domain string) string { return siteKindDir + "/" + domain + ".kind" }

func validSiteKind(k string) bool { return k == "wordpress" || k == "static" || k == "app" }

// recordSiteKind stores a site's kind in the root-owned state file (best effort: the kind is also derived from
// root-owned artifacts when the file is missing).
func (l *Linux) recordSiteKind(ctx context.Context, domain, kind string) {
	if !validSiteKind(kind) {
		return
	}
	if _, e := l.H.Run(ctx, "", "mkdir", "-p", "-m", "0700", "--", siteKindDir); e != nil {
		return
	}
	_ = l.H.WriteFile(siteKindPath(domain), []byte(kind+"\n"), 0o600)
}

// forgetSiteKind removes the state file of a deleted site.
func (l *Linux) forgetSiteKind(domain string) { _ = l.H.Remove(siteKindPath(domain)) }

// rootKindHint derives the kind from artifacts only root can write: the app's systemd unit, the PHP-FPM pool and the
// content of the vhost. "php" means a PHP site (the pool exists); "" means nothing conclusive.
func (l *Linux) rootKindHint(ctx context.Context, domain string) string {
	id := ident(domain)
	if out, e := l.H.Run(ctx, "", "ls", "-1", "/etc/systemd/system"); e == nil {
		for _, n := range strings.Fields(out) {
			if n == unitName(id) {
				return "app"
			}
		}
	}
	if l.poolVersion(ctx, id) != "" {
		return "php"
	}
	if conf, e := l.H.Run(ctx, "", "cat", "--", caddyDir+"/"+domain+".caddy"); e == nil &&
		strings.Contains(conf, "file_server") && !strings.Contains(conf, "php_fastcgi") && !strings.Contains(conf, "reverse_proxy") {
		return "static"
	}
	return ""
}

// siteKind returns what is installed at home (/srv/sites/<domain>). The kind comes from root-owned state, never from
// files the site user can create or delete (public/wp-config.php, .bektos-static, releases): a tenant could otherwise
// make a static site look like WordPress and block its suspension. Order: the state file; the kind recorded with a
// suspension; what the root-owned artifacts show; and only if those are inconclusive, the files in the site's home
// (legacy sites). A kind found by the last two is saved, so it cannot change afterwards.
func (l *Linux) siteKind(ctx context.Context, home string) (string, error) {
	domain := path.Base(home)
	if out, e := l.H.Run(ctx, "", "cat", "--", siteKindPath(domain)); e == nil {
		if k := strings.TrimSpace(out); validSiteKind(k) {
			return k, nil
		}
	}
	if st, ok := l.suspendLoad(ctx, domain); ok && validSiteKind(st.Kind) { // the pool/unit are gone while suspended
		return st.Kind, nil
	}
	hint := l.rootKindHint(ctx, domain)
	if hint == "static" || hint == "app" {
		l.recordSiteKind(ctx, domain, hint)
		return hint, nil
	}
	kind := ""
	if _, e := l.H.Run(ctx, "", "test", "-f", home+"/public/wp-config.php"); e == nil {
		kind = "wordpress"
	} else if hint == "php" {
		// A PHP site is never static or an app, whatever files the tenant adds or removes.
	} else if _, e := l.H.Run(ctx, "", "test", "-f", home+"/.bektos-static"); e == nil {
		kind = "static"
	} else if _, e := l.H.Run(ctx, "", "test", "-d", home+"/releases"); e == nil {
		kind = "app"
	}
	if kind == "" {
		return "", fmt.Errorf("bu site için yedeklenecek bir şey bulunamadı")
	}
	if hint == "php" && kind == "wordpress" {
		l.recordSiteKind(ctx, domain, kind)
	}
	return kind, nil
}
