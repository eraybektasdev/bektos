package agent

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

const (
	adPool   = "bektos-adminer"
	adSock   = "/run/php/bektos-adminer.sock"
	adMarker = "# bektOS adminer"
)

var adUserRe = regexp.MustCompile(`^[a-z][a-z0-9_]{2,31}$`)
var bcryptRe = regexp.MustCompile(`^\$2[aby]\$[0-9]{2}\$[./A-Za-z0-9]{53}$`)

func adVhost(host, user, hash string) string {
	return host + " {\n\t" + adMarker + "\n" +
		"\tbasic_auth {\n\t\t" + user + " " + hash + "\n\t}\n" +
		"\troot * /etc/adminer\n" +
		"\t@other not path / /conf.php\n\trespond @other 404\n" +
		"\theader {\n\t\tX-Frame-Options DENY\n\t\tX-Content-Type-Options nosniff\n\t\tReferrer-Policy no-referrer\n\t\tX-Robots-Tag noindex\n\t}\n" +
		"\trewrite / /conf.php\n" +
		"\tphp_fastcgi unix/" + adSock + "\n}\n"
}

// extAdminer serves Adminer (database browser) from the distribution on its own host name behind HTTP basic auth.
// Logging in to the database itself still needs a site's database user, so it never gets more than that.
func (l *Linux) extAdminer(op sites.ExtOp) (sites.ExtResult, error) {
	ctx := context.Background()
	run := func(stdin, n string, a ...string) error { _, e := l.H.Run(ctx, stdin, n, a...); return e }
	host := op.Str["host"]
	if !sites.ValidHostname(host) {
		return sites.ExtResult{}, fmt.Errorf("geçersiz alan adı")
	}
	caddyPath := caddyDir + "/_adminer-" + host + ".caddy"
	on := func() bool {
		out, e := l.H.Run(ctx, "", "cat", "--", caddyPath)
		return e == nil && strings.Contains(out, adMarker)
	}
	if op.Op == "adminer.status" {
		return jsonResult(map[string]any{"enabled": on(), "host": host})
	}
	ver := ""
	if out, e := l.H.Run(ctx, "", "php", "-r", `echo PHP_MAJOR_VERSION.".".PHP_MINOR_VERSION;`); e == nil {
		ver = strings.TrimSpace(out)
	}
	if !validPHPVer(ver) {
		return sites.ExtResult{}, fmt.Errorf("PHP bulunamadı; Adminer için PHP-FPM gerekli")
	}
	poolPath := poolFile(ver, adPool)
	var steps []string
	reload := func(restore string) error {
		if e := run("", "caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"); e != nil {
			if restore == "" {
				_ = l.H.Remove(caddyPath)
			} else {
				_ = l.H.WriteFile(caddyPath, []byte(restore), 0o644)
			}
			return fmt.Errorf("Caddy yapılandırması geçersiz: %s", shortErr(e))
		}
		if e := run("", "systemctl", "reload", "caddy"); e != nil {
			return fmt.Errorf("Caddy yeniden yüklenemedi: %s", shortErr(e))
		}
		return nil
	}

	switch op.Op {
	case "adminer.disable":
		if !on() {
			return jsonResult(map[string]any{"enabled": false, "host": host})
		}
		old, _ := l.H.Run(ctx, "", "cat", "--", caddyPath)
		if e := l.H.Remove(caddyPath); e != nil {
			return sites.ExtResult{}, e
		}
		if e := reload(old); e != nil {
			return sites.ExtResult{}, e
		}
		_ = l.H.Remove(poolPath)
		_ = l.reloadPHP(ctx, ver)
		return jsonResult(map[string]any{"enabled": false, "host": host}, "Adminer kapatıldı")
	case "adminer.enable":
		user, hash := op.Str["user"], op.Str["hash"]
		if !adUserRe.MatchString(user) || !bcryptRe.MatchString(hash) {
			return sites.ExtResult{}, fmt.Errorf("geçersiz kullanıcı adı ya da parola özeti")
		}
		if e := run("", "test", "-f", "/etc/adminer/conf.php"); e != nil {
			if rhelFamily {
				return sites.ExtResult{}, rhelUnsupported("Adminer")
			}
			if e := run("", "env", "DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_SUSPEND=1", "apt-get", "-o", "DPkg::Lock::Timeout=120", "install", "-y", "--no-install-recommends", "adminer"); e != nil {
				return sites.ExtResult{}, fmt.Errorf("Adminer kurulamadı: %s", shortErr(e))
			}
			steps = append(steps, "Adminer kuruldu")
		}
		pool := "[" + adPool + "]\nuser = www-data\ngroup = www-data\nlisten = " + adSock + "\nlisten.owner = " + webUser + "\nlisten.group = " + webUser + "\nlisten.mode = 0660\n" +
			"pm = ondemand\npm.max_children = 4\npm.process_idle_timeout = 30s\n" +
			"php_admin_value[expose_php] = off\nphp_admin_value[session.cookie_httponly] = 1\n" +
			"php_admin_value[open_basedir] = /usr/share/adminer:/etc/adminer:/usr/share/php:/var/lib/php/sessions:/tmp\n"
		if e := l.H.WriteFile(poolPath, []byte(pool), 0o644); e != nil {
			return sites.ExtResult{}, e
		}
		if e := l.reloadPHP(ctx, ver); e != nil {
			_ = l.H.Remove(poolPath)
			return sites.ExtResult{}, fmt.Errorf("PHP-FPM yeniden yüklenemedi: %s", shortErr(e))
		}
		old, _ := l.H.Run(ctx, "", "cat", "--", caddyPath)
		if e := l.H.WriteFile(caddyPath, []byte(adVhost(host, user, hash)), 0o644); e != nil {
			return sites.ExtResult{}, e
		}
		if e := reload(old); e != nil {
			return sites.ExtResult{}, e
		}
		steps = append(steps, "Adminer https://"+host+" adresinde yayında")
		return jsonResult(map[string]any{"enabled": true, "host": host}, steps...)
	}
	return sites.ExtResult{}, fmt.Errorf("bilinmeyen işlem")
}
