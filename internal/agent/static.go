package agent

import (
	"context"
	"fmt"

	"github.com/bektos/bektos/internal/sites"
)

const staticIndex = `<!doctype html><html lang="tr"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Siteniz hazır</title>
<style>body{font-family:system-ui,sans-serif;display:grid;place-items:center;min-height:100vh;margin:0;background:#fafafa;color:#222}main{max-width:32rem;padding:2rem}h1{margin:0 0 .5rem}</style></head>
<body><main><h1>Siteniz hazır 🎉</h1><p>Bu sayfayı kendi dosyalarınızla değiştirin: panelden Dosyalar, ya da SFTP ile <code>public</code> klasörüne yükleyin.</p></main></body></html>
`

func staticCaddyConf(domain, public string) string {
	return fmt.Sprintf(`www.%[1]s {
	redir https://%[1]s{uri} permanent
}

%[1]s {
	root * %[2]s
	encode zstd gzip
	@blocked path /.git/* /.env *.sql
	respond @blocked 404
	file_server
}
`, domain, public)
}

// provisionStatic creates a plain file site: its own unix user, a public folder served by Caddy, automatic SSL.
func (l *Linux) provisionStatic(req sites.Request) (res sites.Result, err error) {
	domain, err := sites.ValidateDomain(req.Domain)
	if err != nil {
		return res, err
	}
	defer l.lockSite(domain)()
	ctx := context.Background()
	id := ident(domain)
	home := sitesRoot + "/" + domain
	public := home + "/public"
	caddyPath := caddyDir + "/" + domain + ".caddy"
	var undo []func()
	defer func() {
		if err != nil {
			for i := len(undo) - 1; i >= 0; i-- {
				undo[i]()
			}
			res = sites.Result{}
		}
	}()
	run := func(stdin, name string, args ...string) error { _, e := l.H.Run(ctx, stdin, name, args...); return e }
	step := func(msg string, f func() error) error {
		if e := f(); e != nil {
			return fmt.Errorf("%s: %w", msg, e)
		}
		res.Steps = append(res.Steps, msg)
		return nil
	}
	if err = step("sistem kullanıcısı ve dizin oluşturuldu", func() error {
		if e := run("", "useradd", "--create-home", "--home-dir", home, "--shell", "/usr/sbin/nologin", id); e != nil {
			return e
		}
		undo = append(undo, func() { _ = run("", "userdel", "--remove", id) })
		for _, d := range []string{home, public, home + "/tmp"} {
			if e := run("", "install", "-d", "-o", id, "-g", id, "-m", "0750", d); e != nil {
				return e
			}
		}
		for _, a := range [][]string{{"-m", "u:" + webUser + ":x", home}, {"-R", "-m", "u:" + webUser + ":rX", public}, {"-R", "-d", "-m", "u:" + webUser + ":rX", public}} {
			if e := run("", "setfacl", a...); e != nil {
				return e
			}
		}
		if e := l.H.WriteFile(home+"/.bektos-static", []byte("static\n"), 0o644); e != nil {
			return e
		}
		return nil
	}); err != nil {
		return
	}
	if err = step("örnek sayfa yazıldı", func() error {
		if e := l.H.WriteFile(public+"/index.html", []byte(staticIndex), 0o644); e != nil {
			return e
		}
		return run("", "chown", id+":"+id, public+"/index.html")
	}); err != nil {
		return
	}
	if err = step("Caddy yapılandırması yazıldı, SSL otomatik alınacak", func() error {
		if e := l.H.WriteFile(caddyPath, []byte(l.maybeWAF(ctx, l.maybeLog(ctx, staticCaddyConf(domain, public), domain), domain)), 0o644); e != nil {
			return e
		}
		undo = append(undo, func() { _ = l.H.Remove(caddyPath); _ = run("", "systemctl", "reload", "caddy") })
		if e := run("", "caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"); e != nil {
			return e
		}
		return run("", "systemctl", "reload", "caddy")
	}); err != nil {
		return
	}
	l.recordSiteKind(ctx, domain, "static")
	res.Credentials = map[string]string{"login_url": "https://" + domain + "/", "note": "Dosyalarınızı panelden Dosyalar bölümü ya da SFTP ile public klasörüne yükleyin."}
	return res, nil
}
