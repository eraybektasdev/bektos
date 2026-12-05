package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

const redirMarker = "# bektOS redirect: "

type redirAlias struct {
	Alias string `json:"alias"`
	To    string `json:"to"`
}

func redirVhost(alias, primary string) string {
	return redirMarker + primary + "\n" + alias + " {\n\tredir https://" + primary + "{uri} permanent\n}\n"
}

// extDomains manages extra host names that permanently redirect to a site (aliases, old domains, www variants).
// Each one is its own small Caddy file, so no site config has to be rewritten and removal is just deleting it.
func (l *Linux) extDomains(op sites.ExtOp) (sites.ExtResult, error) {
	ctx := context.Background()
	primary, err := sites.ValidateDomain(op.Domain)
	if err != nil {
		return sites.ExtResult{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	run := func(a ...string) error { _, e := l.H.Run(ctx, "", a[0], a[1:]...); return e }
	list := func() []redirAlias {
		out := []redirAlias{}
		names, _ := l.H.Run(ctx, "", "ls", "-1", caddyDir)
		for _, n := range strings.Fields(names) {
			if !strings.HasPrefix(n, "_redir-") || !strings.HasSuffix(n, ".caddy") {
				continue
			}
			conf, e := l.H.Run(ctx, "", "cat", "--", caddyDir+"/"+n)
			if e != nil || !strings.HasPrefix(conf, redirMarker) {
				continue
			}
			to := strings.TrimSpace(strings.SplitN(strings.TrimPrefix(conf, redirMarker), "\n", 2)[0])
			if to == primary {
				out = append(out, redirAlias{Alias: strings.TrimSuffix(strings.TrimPrefix(n, "_redir-"), ".caddy"), To: to})
			}
		}
		return out
	}
	reload := func(restore func()) error {
		if e := run("caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"); e != nil {
			restore()
			return fmt.Errorf("Caddy yapılandırması geçersiz: %s", shortErr(e))
		}
		if e := run("systemctl", "reload", "caddy"); e != nil {
			restore()
			return fmt.Errorf("Caddy yeniden yüklenemedi: %s", shortErr(e))
		}
		return nil
	}
	if e := run("test", "-d", sitesRoot+"/"+primary); e != nil {
		return sites.ExtResult{}, fmt.Errorf("site bulunamadı")
	}
	alias := ""
	if op.Op != "domains.list" {
		if alias, err = sites.ValidateDomain(op.Str["alias"]); err != nil {
			return sites.ExtResult{}, err
		}
	}
	path := caddyDir + "/_redir-" + alias + ".caddy"
	switch op.Op {
	case "domains.list":
		return jsonResult(list())
	case "domains.add":
		if alias == primary {
			return sites.ExtResult{}, fmt.Errorf("bu zaten sitenin kendi adresi")
		}
		if run("test", "-e", sitesRoot+"/"+alias) == nil || run("test", "-e", caddyDir+"/"+alias+".caddy") == nil {
			return sites.ExtResult{}, fmt.Errorf("bu alan adı başka bir site olarak kullanılıyor")
		}
		if old, e := l.H.Run(ctx, "", "cat", "--", path); e == nil && !strings.HasPrefix(old, redirMarker+primary+"\n") {
			return sites.ExtResult{}, fmt.Errorf("bu alan adı başka bir siteye yönlendiriliyor")
		}
		if e := l.H.WriteFile(path, []byte(redirVhost(alias, primary)), 0o644); e != nil {
			return sites.ExtResult{}, e
		}
		if e := reload(func() { _ = l.H.Remove(path) }); e != nil {
			return sites.ExtResult{}, e
		}
		return jsonResult(list(), alias+" → "+primary+" yönlendirmesi eklendi (A kaydı bu sunucuya yönlenmeli)")
	case "domains.del":
		old, e := l.H.Run(ctx, "", "cat", "--", path)
		if e != nil || !strings.HasPrefix(old, redirMarker+primary+"\n") {
			return sites.ExtResult{}, fmt.Errorf("yönlendirme bulunamadı")
		}
		if e := l.H.Remove(path); e != nil {
			return sites.ExtResult{}, e
		}
		if e := reload(func() { _ = l.H.WriteFile(path, []byte(old), 0o644) }); e != nil {
			return sites.ExtResult{}, e
		}
		return jsonResult(list(), alias+" yönlendirmesi kaldırıldı")
	}
	return sites.ExtResult{}, fmt.Errorf("bilinmeyen işlem")
}

// removeRedirects drops every alias that pointed at a site that is being deleted.
func (l *Linux) removeRedirects(ctx context.Context, primary string) {
	names, _ := l.H.Run(ctx, "", "ls", "-1", caddyDir)
	for _, n := range strings.Fields(names) {
		if !strings.HasPrefix(n, "_redir-") {
			continue
		}
		if conf, e := l.H.Run(ctx, "", "cat", "--", caddyDir+"/"+n); e == nil && strings.HasPrefix(conf, redirMarker+primary+"\n") {
			_ = l.H.Remove(caddyDir + "/" + n)
		}
	}
}
