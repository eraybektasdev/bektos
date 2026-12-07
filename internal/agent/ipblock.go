package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

// Site bazlı IP engeli, izin listesi ve hotlink koruması. Sitenin kendi Caddy vhost'unda tek bir yönetilen blokta
// durur (açılış satırının hemen altında, yönlendirme/bakım bloğundan ÖNCE: engelli IP yönlendirilmez ve bakım
// sayfasını görmez, 403 alır). Ayarlar bloktaki yorum satırlarında saklanır (geri okunur). Kullanıcı girdisi Caddy
// söz dizimine yalnızca sites.NormIPBlock'tan geçtikten sonra girer; her değişiklik caddy validate ile doğrulanır,
// başarısızsa vhost eski hâline döner.
//
// Not: basic_auth (dizin parolası) Caddy'de bu bloktan önce çalışır; engelli bir IP korumalı yolda 403 yerine önce
// parola isteğini (401) görür, ama içerik yine verilmez.
const (
	ipBegin = "\t# BEGIN bektOS ipblock\n"
	ipEnd   = "\t# END bektOS ipblock\n"
)

func defaultHotExt() []string { return append([]string(nil), sites.DefaultHotlinkExtensions...) }

// ipSaved reports whether the configuration holds anything worth writing into the vhost.
func ipSaved(c sites.IPBlockConfig) bool {
	h := c.Hotlink
	hotSaved := h.Enabled || h.BlockEmpty || len(h.Allowed) > 0 || !slices.Equal(h.Extensions, sites.DefaultHotlinkExtensions)
	return len(c.Deny)+len(c.Allow) > 0 || c.AllowOnly || hotSaved
}

type ipMode struct {
	AllowOnly bool     `json:"allow_only"`
	Paths     []string `json:"paths,omitempty"`
}

// parseIPBlock reads the saved configuration back from the vhost; anything that no longer passes validation is
// dropped rather than trusted.
func parseIPBlock(conf string) sites.IPBlockConfig {
	c := sites.EmptyIPBlock()
	c.Hotlink.Extensions = defaultHotExt()
	i := strings.Index(conf, ipBegin)
	j := strings.Index(conf, ipEnd)
	if i < 0 || j < i {
		return c
	}
	for _, line := range strings.Split(conf[i+len(ipBegin):j], "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "# deny ") || strings.HasPrefix(line, "# allow "):
			f := strings.SplitN(line, " ", 4) // # deny <value> [note]
			e := sites.IPEntry{Value: f[2]}
			if len(f) == 4 {
				e.Note = f[3]
			}
			n, err := sites.NormIPEntry(e)
			if err != nil || n.Value != e.Value {
				continue
			}
			if f[1] == "deny" {
				c.Deny = append(c.Deny, n)
			} else {
				c.Allow = append(c.Allow, n)
			}
		case strings.HasPrefix(line, "# mode "):
			var m ipMode
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "# mode ")), &m) == nil {
				if p, err := sites.NormIPPaths(m.Paths); err == nil {
					c.AllowOnly, c.OnlyPaths = m.AllowOnly, p
				}
			}
		case strings.HasPrefix(line, "# hotlink "):
			var h sites.Hotlink
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "# hotlink ")), &h) == nil {
				if n, err := sites.NormHotlink(h); err == nil {
					n.Enabled = h.Enabled
					c.Hotlink = n
				}
			}
		}
	}
	if c.AllowOnly && len(c.Allow) == 0 {
		c.AllowOnly = false // a hand-edited file must never close the site to everybody
		c.OnlyPaths = []string{}
	}
	return c
}

func ipList(es []sites.IPEntry) string {
	v := make([]string, len(es))
	for i, e := range es {
		v[i] = e.Value
	}
	return strings.Join(v, " ")
}

// ipBlockBlock renders the managed block. c must be validated (sites.NormIPBlock). Nothing to say renders nothing.
func ipBlockBlock(domain string, c sites.IPBlockConfig) string {
	if !ipSaved(c) {
		return ""
	}
	var b strings.Builder
	b.WriteString(ipBegin)
	line := func(kind string, e sites.IPEntry) {
		fmt.Fprintf(&b, "\t# %s %s\n", kind, strings.TrimSpace(e.Value+" "+e.Note))
	}
	for _, e := range c.Deny {
		line("deny", e)
	}
	for _, e := range c.Allow {
		line("allow", e)
	}
	if c.AllowOnly {
		j, _ := json.Marshal(ipMode{AllowOnly: true, Paths: c.OnlyPaths})
		fmt.Fprintf(&b, "\t# mode %s\n", j)
	}
	hj, _ := json.Marshal(c.Hotlink)
	fmt.Fprintf(&b, "\t# hotlink %s\n", hj)
	if len(c.Deny) > 0 || c.AllowOnly || c.Hotlink.Enabled {
		b.WriteString("\troute {\n")
		if len(c.Deny) > 0 {
			b.WriteString("\t\t@bkid {\n")
			fmt.Fprintf(&b, "\t\t\tremote_ip %s\n", ipList(c.Deny))
			if len(c.Allow) > 0 {
				fmt.Fprintf(&b, "\t\t\tnot remote_ip %s\n", ipList(c.Allow))
			}
			b.WriteString("\t\t}\n\t\trespond @bkid \"Forbidden\" 403\n")
		}
		if c.AllowOnly {
			b.WriteString("\t\t@bkia {\n")
			fmt.Fprintf(&b, "\t\t\tnot remote_ip %s\n", ipList(c.Allow))
			if len(c.OnlyPaths) > 0 {
				var ps []string
				for _, p := range c.OnlyPaths {
					ps = append(ps, p, p+"/*")
				}
				fmt.Fprintf(&b, "\t\t\tpath %s\n", strings.Join(ps, " "))
				fmt.Fprintf(&b, "\t\t\tnot path %s\n", sites.IPAjaxPath)
			}
			b.WriteString("\t\t}\n\t\trespond @bkia \"Forbidden\" 403\n")
		}
		if h := c.Hotlink; h.Enabled {
			re := sites.HotlinkPathRe(h.Extensions)
			fmt.Fprintf(&b, "\t\t@bkhx path_regexp %s\n", re)
			b.WriteString("\t\theader @bkhx +Vary Referer\n") // a cache must not reuse an answer for another Referer
			b.WriteString("\t\t@bkhl {\n")
			fmt.Fprintf(&b, "\t\t\tpath_regexp %s\n", re)
			if !h.BlockEmpty {
				b.WriteString("\t\t\theader Referer *\n")
			}
			fmt.Fprintf(&b, "\t\t\tnot header_regexp Referer %s\n", sites.HotlinkRefererRe(domain, h.Allowed))
			b.WriteString("\t\t}\n\t\trespond @bkhl \"Forbidden\" 403\n")
		}
		b.WriteString("\t}\n")
	}
	b.WriteString(ipEnd)
	return b.String()
}

// withIPBlock replaces the managed block of the site's own vhost (right after its opening line). ok is false when the
// vhost has no block for this domain at all.
func withIPBlock(conf, domain string, c sites.IPBlockConfig) (string, bool) {
	if i := strings.Index(conf, ipBegin); i >= 0 {
		if j := strings.Index(conf, ipEnd); j > i {
			conf = conf[:i] + conf[j+len(ipEnd):]
		}
	}
	blk := ipBlockBlock(domain, c)
	head := "\n" + domain + " {\n"
	if i := strings.Index(conf, head); i >= 0 {
		if blk == "" {
			return conf, true
		}
		i += len(head)
		return conf[:i] + blk + conf[i:], true
	}
	if strings.HasPrefix(conf, domain+" {\n") {
		if blk == "" {
			return conf, true
		}
		k := len(domain) + 3
		return conf[:k] + blk + conf[k:], true
	}
	return conf, false
}

// IPBlock manages the IP deny list, allow list and hotlink protection of a site.
func (l *Linux) IPBlock(domain string, op sites.IPBlockOp) (res sites.IPBlockResult, err error) {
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
	if _, ok := withIPBlock(conf, domain, sites.EmptyIPBlock()); !ok {
		return res, fmt.Errorf("sitenin Caddy yapılandırmasında bu alan adının bloğu bulunamadı")
	}
	cfg := parseIPBlock(conf)
	if op.Op == "get" {
		res.Config = cfg
		return res, nil
	}

	var step string
	switch op.Op {
	case "deny_add", "allow_add":
		if op.Entry == nil {
			return res, fmt.Errorf("geçersiz istek")
		}
		n, e := sites.NormIPEntry(*op.Entry)
		if e != nil {
			return res, e
		}
		list := &cfg.Deny
		step = "IP engellendi: " + n.Value
		if op.Op == "allow_add" {
			list, step = &cfg.Allow, "IP izinli listeye eklendi: "+n.Value
		}
		out := make([]sites.IPEntry, 0, len(*list)+1)
		for _, x := range *list {
			if x.Value != n.Value {
				out = append(out, x)
			}
		}
		*list = append(out, n)
	case "deny_del", "allow_del":
		v, e := sites.NormIP(op.Value)
		if e != nil {
			return res, e
		}
		list := &cfg.Deny
		step = "IP engeli kaldırıldı: " + v
		if op.Op == "allow_del" {
			list, step = &cfg.Allow, "IP izinli listeden çıkarıldı: "+v
		}
		out := make([]sites.IPEntry, 0, len(*list))
		for _, x := range *list {
			if x.Value != v {
				out = append(out, x)
			}
		}
		if len(out) == len(*list) {
			return res, fmt.Errorf("bu IP listede yok: %s", v)
		}
		*list = out
	case "mode_set":
		cfg.AllowOnly, cfg.OnlyPaths = op.AllowOnly, op.Paths
		if op.AllowOnly {
			step = "yalnız izinli IP'ler kipi açıldı"
		} else {
			step = "yalnız izinli IP'ler kipi kapatıldı"
		}
	case "hotlink_set":
		if op.Hotlink == nil {
			return res, fmt.Errorf("geçersiz istek")
		}
		n, e := sites.NormHotlink(*op.Hotlink)
		if e != nil {
			return res, e
		}
		n.Enabled = op.Hotlink.Enabled
		cfg.Hotlink = n
		if n.Enabled {
			step = "hotlink koruması açıldı"
		} else {
			step = "hotlink koruması kapatıldı"
		}
	default:
		return res, fmt.Errorf("bilinmeyen işlem")
	}
	if cfg, e = sites.NormIPBlock(cfg); e != nil {
		return res, e
	}

	next, _ := withIPBlock(conf, domain, cfg)
	if next != conf {
		if e := l.H.WriteFile(vhost, []byte(next), 0o644); e != nil {
			return res, e
		}
		restore := func(reload bool) {
			_ = l.H.WriteFile(vhost, []byte(conf), 0o644)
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
	res.Config = cfg
	return res, nil
}
