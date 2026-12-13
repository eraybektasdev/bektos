package agent

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

const (
	protBegin = "\t# BEGIN bektOS protect\n"
	protEnd   = "\t# END bektOS protect\n"
)

type protRule struct{ Path, User, Hash string }

func parseProtect(conf string) []protRule {
	i := strings.Index(conf, protBegin)
	j := strings.Index(conf, protEnd)
	if i < 0 || j < i {
		return nil
	}
	var rs []protRule
	var cur *protRule
	for _, line := range strings.Split(conf[i+len(protBegin):j], "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) == 4 && f[0] == "#" && f[1] == "protect":
			rs = append(rs, protRule{Path: f[2], User: f[3]})
			cur = &rs[len(rs)-1]
		case len(f) == 2 && cur != nil && cur.Hash == "" && strings.HasPrefix(f[1], "$2"):
			cur.Hash = f[1]
		}
	}
	return rs
}

func protectBlock(rs []protRule) string {
	if len(rs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(protBegin)
	for i, r := range rs {
		n := strconv.Itoa(i)
		fmt.Fprintf(&b, "\t# protect %s %s\n", r.Path, r.User)
		p := strings.TrimRight(r.Path, "/")
		if p == "" {
			fmt.Fprintf(&b, "\t@bkp%s path /*\n", n)
		} else {
			fmt.Fprintf(&b, "\t@bkp%s path %s %s/*\n", n, p, p)
		}
		fmt.Fprintf(&b, "\tbasic_auth @bkp%s {\n\t\t%s %s\n\t}\n", n, r.User, r.Hash)
	}
	b.WriteString(protEnd)
	return b.String()
}

// withProtect replaces the protection block of the site's own vhost (right after its opening line).
func withProtect(conf, domain string, rs []protRule) string {
	if i := strings.Index(conf, protBegin); i >= 0 {
		if j := strings.Index(conf, protEnd); j > i {
			conf = conf[:i] + conf[j+len(protEnd):]
		}
	}
	blk := protectBlock(rs)
	if blk == "" {
		return conf
	}
	head := "\n" + domain + " {\n"
	if i := strings.Index(conf, head); i >= 0 {
		i += len(head)
		return conf[:i] + blk + conf[i:]
	}
	if strings.HasPrefix(conf, domain+" {\n") {
		k := len(domain) + 3
		return conf[:k] + blk + conf[k:]
	}
	return conf
}

// Protect manages password-protected paths of a site (Caddy basic_auth).
func (l *Linux) Protect(domain string, op sites.ProtectOp) (res sites.ProtectResult, err error) {
	if _, e := sites.ValidateDomain(domain); e != nil {
		return res, e
	}
	defer l.lockSite(domain)()
	ctx := context.Background()
	if op.Op != "list" {
		if err = l.guardSuspended(ctx, domain); err != nil {
			return res, err
		}
	}
	path := caddyDir + "/" + domain + ".caddy"
	conf, e := l.H.Run(ctx, "", "cat", "--", path)
	if e != nil {
		return res, fmt.Errorf("sitenin Caddy yapılandırması okunamadı")
	}
	if !strings.HasSuffix(conf, "\n") {
		conf += "\n" // Run çıktıyı kırpar; geri almada dosyanın sonundaki satır sonu kaybolmasın
	}
	rules := parseProtect(conf)
	show := func() {
		res.Rules = []sites.ProtectRule{}
		for _, r := range rules {
			res.Rules = append(res.Rules, sites.ProtectRule{Path: r.Path, User: r.User})
		}
	}
	switch op.Op {
	case "list":
		show()
		return res, nil
	case "add":
		if !sites.ValidProtectPath(op.Path) || !sites.ValidProtectUser(op.User) || !sites.ValidProtectHash(op.Hash) {
			return res, fmt.Errorf("geçersiz yol, kullanıcı ya da parola özeti")
		}
		out := rules[:0:0]
		for _, r := range rules {
			if strings.TrimRight(r.Path, "/") != strings.TrimRight(op.Path, "/") {
				out = append(out, r)
			}
		}
		if len(out) >= 20 {
			return res, fmt.Errorf("en fazla 20 korumalı yol")
		}
		rules = append(out, protRule{Path: op.Path, User: op.User, Hash: op.Hash})
	case "remove":
		out := rules[:0:0]
		for _, r := range rules {
			if r.Path != op.Path {
				out = append(out, r)
			}
		}
		if len(out) == len(rules) {
			return res, fmt.Errorf("bu yol korumalı değil")
		}
		rules = out
	default:
		return res, fmt.Errorf("bilinmeyen işlem")
	}
	if e := l.H.WriteFile(path, []byte(withProtect(conf, domain, rules)), 0o644); e != nil {
		return res, e
	}
	restore := func() {
		_ = l.H.WriteFile(path, []byte(conf), 0o644)
		_, _ = l.H.Run(ctx, "", "systemctl", "reload", "caddy")
	}
	if _, e := l.H.Run(ctx, "", "caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"); e != nil {
		restore()
		return res, fmt.Errorf("Caddy yapılandırması geçersiz: %s", shortErr(e))
	}
	if _, e := l.H.Run(ctx, "", "systemctl", "reload", "caddy"); e != nil {
		restore()
		return res, fmt.Errorf("Caddy yeniden yüklenemedi: %s", shortErr(e))
	}
	res.Steps = []string{"koruma güncellendi"}
	show()
	return res, nil
}
