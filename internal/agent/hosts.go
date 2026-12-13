package agent

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

// Alt alan adları, park alan adları ve ek alan adları. Her adres kendi Caddy dosyasıdır (<ad>.caddy): ilk satır
// yönetilen işarettir (sites.HostMarker), liste oradan geri okunur; böylece sitenin kendi vhost'una dokunulmaz ve
// kaldırmak dosyayı silmekten ibarettir. SSL Caddy'nin otomatik sertifikasıdır (A kaydı bu sunucuya yönlenmeli).
// Belge kökü sitenin public klasörünün altında bir klasördür (dosya yöneticisi, SFTP ve yedekler onu zaten kapsar);
// klasör sembolik bağlantı olamaz ve public dışına çıkamaz. Kaldırma dosyaları SİLMEZ.

const hostIndexHTML = `<!doctype html><html lang="tr"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Alan adı hazır</title>
<style>body{font-family:system-ui,sans-serif;display:grid;place-items:center;min-height:100vh;margin:0;background:#fafafa;color:#222}main{max-width:32rem;padding:2rem}h1{margin:0 0 .5rem}</style></head>
<body><main><h1>Alan adı hazır</h1><p>Bu sayfayı kendi dosyalarınızla değiştirin: panelden Dosyalar, ya da SFTP ile bu adresin belge köküne yükleyin.</p></main></body></html>
`

var (
	hostSockRe   = regexp.MustCompile(`php_fastcgi\s+unix/(/run/php/[A-Za-z0-9._-]+\.sock)`)
	hostLabelRe  = regexp.MustCompile(`^[^#\s{}][^#{}]* \{$`)
	hostLabelCmd = `^[^#[:space:]{}][^#{}]* [{]$`
)

type hostRec struct {
	Entry sites.HostEntry
	Site  string
}

func hostPath(host string) string { return caddyDir + "/" + host + ".caddy" }

// listHostRecs reads every managed host file back from its first-line marker (one grep, no shell).
func (l *Linux) listHostRecs(ctx context.Context) []hostRec {
	out, _ := l.H.Run(ctx, "", "grep", "-r", "-H", "-m", "1", "-e", "^# bektOS host ", "--", caddyDir)
	var recs []hostRec
	for _, line := range strings.Split(out, "\n") {
		i := strings.Index(line, ".caddy:# bektOS host ")
		if i < 0 {
			continue
		}
		file, text := line[:i]+".caddy", line[i+len(".caddy:"):]
		e, site, ok := sites.ParseHostMarker(text)
		if !ok || file != hostPath(e.Host) {
			continue
		}
		recs = append(recs, hostRec{Entry: e, Site: site})
	}
	return recs
}

// hostsOf: the extra addresses of one site, in display order.
func (l *Linux) hostsOf(ctx context.Context, primary string) []sites.HostEntry {
	out := []sites.HostEntry{}
	for _, r := range l.listHostRecs(ctx) {
		if r.Site == primary {
			out = append(out, r.Entry)
		}
	}
	order := func(k string) int {
		for i, x := range sites.HostKinds {
			if x == k {
				return i
			}
		}
		return len(sites.HostKinds)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if order(out[i].Kind) != order(out[j].Kind) {
			return order(out[i].Kind) < order(out[j].Kind)
		}
		return out[i].Host < out[j].Host
	})
	return out
}

// hostEntryExists: a managed host file for this name exists (a new site must not take the name).
func (l *Linux) hostEntryExists(ctx context.Context, name string) bool {
	out, e := l.H.Run(ctx, "", "cat", "--", hostPath(name))
	return e == nil && strings.Contains(out, "# bektOS host ")
}

// hostTaken: the name is already served by this machine (a site, a redirect alias, a webmail host, the panel ...).
func (l *Linux) hostTaken(ctx context.Context, names ...string) (string, bool) {
	used := map[string]bool{}
	out, _ := l.H.Run(ctx, "", "grep", "-r", "-h", "-E", "-e", hostLabelCmd, "--", caddyDir, "/etc/caddy/Caddyfile")
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !hostLabelRe.MatchString(line) {
			continue
		}
		for _, a := range strings.Split(strings.TrimSuffix(line, " {"), ",") {
			a = strings.ToLower(strings.TrimSpace(a))
			a = strings.TrimPrefix(strings.TrimPrefix(a, "https://"), "http://")
			if i := strings.Index(a, ":"); i >= 0 {
				a = a[:i]
			}
			used[a] = true
		}
	}
	for _, n := range names {
		if used[n] {
			return n, true
		}
		if _, e := l.H.Run(ctx, "", "test", "-e", sitesRoot+"/"+n); e == nil {
			return n, true
		}
	}
	return "", false
}

// hostConf renders the Caddy file of one extra address. The site's own kind decides the body (the same templates the
// site itself uses, with the document root swapped); a subdomain has no www counterpart.
func hostConf(e sites.HostEntry, site, public, kind, sock string, port int) (string, error) {
	root := public
	if sites.HostHasRoot(e.Kind) {
		root = public + "/" + e.Root
	}
	var c string
	switch kind {
	case "wordpress":
		c = caddyConf(e.Host, root, sock)
	case "static":
		c = staticCaddyConf(e.Host, root)
	case "app":
		if e.Kind != sites.HostParked {
			return "", fmt.Errorf("uygulama sitelerinde ayrı belge kökü olmaz; yalnızca park alan adı eklenebilir")
		}
		if port == 0 {
			return "", fmt.Errorf("uygulamanın bağlantı noktası sitenin Caddy yapılandırmasında bulunamadı")
		}
		c = appCaddyConf(e.Host, port)
	default:
		return "", fmt.Errorf("site türü tanınamadı")
	}
	if !e.WWW {
		if i := strings.Index(c, "\n\n"); i >= 0 {
			c = c[i+2:]
		}
	}
	return sites.HostMarker(e, site) + "\n" + c, nil
}

// hostSuspendedConf is the 503 page of an extra address of a suspended site (the marker stays, so it is still listed).
func hostSuspendedConf(e sites.HostEntry, site string) string {
	body := strings.TrimPrefix(suspendedConf(e.Host), suspendedMarker)
	if !e.WWW {
		if i := strings.Index(body, "\n\n"); i >= 0 {
			body = body[i+2:]
		}
	}
	return suspendedMarker + sites.HostMarker(e, site) + "\n" + body
}

type hostSiteInfo struct {
	kind string
	conf string
	sock string
	port int
}

func (l *Linux) hostSite(ctx context.Context, primary, home string) (hostSiteInfo, error) {
	kind, err := l.siteKind(ctx, home)
	if err != nil {
		return hostSiteInfo{}, fmt.Errorf("site türü tanınamadı")
	}
	hs := hostSiteInfo{kind: kind, sock: "/run/php/" + ident(primary) + ".sock"}
	src := caddyDir + "/" + primary + ".caddy"
	if l.isSuspended(ctx, primary) {
		src = suspendPath(primary, "caddy")
	}
	if conf, e := l.H.Run(ctx, "", "cat", "--", src); e == nil {
		hs.conf = conf
		if m := hostSockRe.FindStringSubmatch(conf); m != nil {
			hs.sock = m[1]
		}
		if m := appPortRe.FindStringSubmatch(conf); m != nil {
			hs.port, _ = strconv.Atoi(m[1])
		}
	}
	return hs, nil
}

// docrootDirs lists existing folders below public (two levels) that can serve as a document root.
func (l *Linux) docrootDirs(ctx context.Context, public string) []string {
	out, e := l.H.Run(ctx, "", "find", public, "-mindepth", "1", "-maxdepth", "2", "-type", "d")
	dirs := []string{}
	if e != nil && out == "" {
		return dirs
	}
	for _, p := range strings.Split(out, "\n") {
		rel := strings.TrimPrefix(strings.TrimSpace(p), public+"/")
		if rel == "" || rel == p {
			continue
		}
		if n, err := sites.NormHostRoot(rel, "x"); err != nil || n != rel {
			continue
		}
		dirs = append(dirs, rel)
		if len(dirs) >= 200 {
			break
		}
	}
	sort.Strings(dirs)
	return dirs
}

// ensureDocroot creates the folder (owned by the site user) and checks that it stays inside public. made lists what
// was created, newest last, so a failed operation can take it back.
func (l *Linux) ensureDocroot(ctx context.Context, primary, public, root string) (made []string, created bool, err error) {
	id := ident(primary)
	home := sitesRoot + "/" + primary
	cur := public
	for _, seg := range strings.Split(root, "/") {
		cur += "/" + seg
		if _, e := l.H.Run(ctx, "", "test", "-L", cur); e == nil {
			l.undoDocroot(ctx, made)
			return nil, false, fmt.Errorf("%s bir sembolik bağlantı; belge kökü olarak kullanılamaz", strings.TrimPrefix(cur, public+"/"))
		}
		if _, e := l.H.Run(ctx, "", "test", "-d", cur); e == nil {
			created = false
			continue
		}
		if _, e := l.H.Run(ctx, "", "test", "-e", cur); e == nil {
			l.undoDocroot(ctx, made)
			return nil, false, fmt.Errorf("%s adında bir dosya var; başka bir klasör adı seçin", strings.TrimPrefix(cur, public+"/"))
		}
		// created through descriptors below the site home: a link swapped in for public/ or a parent cannot redirect it
		if e := l.mkdirOwned(ctx, home, cur, 0o750, id); e != nil {
			l.undoDocroot(ctx, made)
			return nil, false, fmt.Errorf("belge kökü oluşturulamadı: %s", shortErr(e))
		}
		made = append(made, cur)
		created = true
	}
	if out, e := l.H.Run(ctx, "", "readlink", "-f", "--", cur); e == nil && out != "" && !strings.HasPrefix(out, public+"/") {
		l.undoDocroot(ctx, made)
		return nil, false, fmt.Errorf("belge kökü sitenin public klasörünün dışına çıkıyor")
	}
	if created {
		idx := cur + "/index.html"
		if e := l.writeOwned(ctx, home, idx, []byte(hostIndexHTML), 0o644, id); e == nil {
			made = append(made, idx)
		}
	}
	return made, created, nil
}

// undoDocroot takes back what ensureDocroot made (files first, then empty folders, newest first).
func (l *Linux) undoDocroot(ctx context.Context, made []string) {
	for i := len(made) - 1; i >= 0; i-- {
		if strings.HasSuffix(made[i], "/index.html") {
			_ = l.H.Remove(made[i])
		} else {
			_, _ = l.H.Run(ctx, "", "rmdir", "--", made[i])
		}
	}
}

// Hosts manages the subdomains, parked domains and addon domains of a site.
func (l *Linux) Hosts(domain string, op sites.HostOp) (res sites.HostResult, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return res, err
	}
	defer l.lockSite(domain)()
	ctx := context.Background()
	home := sitesRoot + "/" + domain
	public := home + "/public"
	if _, e := l.H.Run(ctx, "", "test", "-d", home); e != nil {
		return res, fmt.Errorf("site bulunamadı")
	}
	hs, err := l.hostSite(ctx, domain, home)
	if err != nil {
		return res, err
	}
	suspended := l.isSuspended(ctx, domain)
	finish := func(steps ...string) sites.HostResult {
		return sites.HostResult{Hosts: l.hostsOf(ctx, domain), Suspended: suspended, Steps: steps, Info: sites.HostInfo{
			SiteKind: hs.kind, Docroots: hs.kind != "app", Public: public, Dirs: l.docrootDirs(ctx, public)}}
	}
	if op.Op == "list" {
		return finish(), nil
	}
	if suspended {
		return res, errSuspended
	}
	mine := l.hostsOf(ctx, domain)
	find := func(h string) (sites.HostEntry, bool) {
		for _, e := range mine {
			if e.Host == h {
				return e, true
			}
		}
		return sites.HostEntry{}, false
	}
	// apply writes (or removes) one host file, validates Caddy and reloads; on any failure the previous state returns.
	apply := func(path, content, old string, hadOld bool) error {
		restore := func(reload bool) {
			if hadOld {
				_ = l.H.WriteFile(path, []byte(old+"\n"), 0o644)
			} else {
				_ = l.H.Remove(path)
			}
			if reload {
				_, _ = l.H.Run(ctx, "", "systemctl", "reload", "caddy")
			}
		}
		if content == "" {
			if e := l.H.Remove(path); e != nil {
				return e
			}
		} else if e := l.H.WriteFile(path, []byte(content), 0o644); e != nil {
			return e
		}
		if _, e := l.H.Run(ctx, "", "caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"); e != nil {
			restore(false)
			return fmt.Errorf("Caddy yapılandırması geçersiz, değişiklik geri alındı: %s", shortErr(e))
		}
		if _, e := l.H.Run(ctx, "", "systemctl", "reload", "caddy"); e != nil {
			restore(true)
			return fmt.Errorf("Caddy yeniden yüklenemedi, değişiklik geri alındı: %s", shortErr(e))
		}
		return nil
	}
	render := func(e sites.HostEntry) (string, error) {
		c, err := hostConf(e, domain, public, hs.kind, hs.sock, hs.port)
		if err != nil {
			return "", err
		}
		return l.maybeWAF(ctx, l.maybeLog(ctx, c, e.Host), e.Host), nil
	}

	switch op.Op {
	case "add":
		host, err := sites.NormHostName(domain, op.Kind, op.Host)
		if err != nil {
			return res, err
		}
		e := sites.HostEntry{Host: host, Kind: op.Kind, WWW: sites.HostHasWWW(op.Kind)}
		if sites.HostHasRoot(e.Kind) {
			if hs.kind == "app" {
				return res, fmt.Errorf("uygulama sitelerinde ayrı belge kökü olmaz; yalnızca park alan adı eklenebilir")
			}
			if e.Root, err = sites.NormHostRoot(op.Root, host); err != nil {
				return res, err
			}
		} else if strings.TrimSpace(op.Root) != "" {
			return res, fmt.Errorf("park alan adının belge kökü seçilmez: ana sitenin içeriğini sunar")
		}
		if len(mine) >= sites.MaxHostsPerSite {
			return res, fmt.Errorf("bir siteye en fazla %d ek adres eklenebilir", sites.MaxHostsPerSite)
		}
		names := []string{host}
		if e.WWW {
			names = append(names, "www."+host)
		}
		if used, bad := l.hostTaken(ctx, names...); bad {
			return res, fmt.Errorf("%s bu sunucuda zaten kullanılıyor (başka bir site, yönlendirme ya da adres)", used)
		}
		conf, err := render(e)
		if err != nil {
			return res, err
		}
		var made []string
		if sites.HostHasRoot(e.Kind) {
			if made, _, err = l.ensureDocroot(ctx, domain, public, e.Root); err != nil {
				return res, err
			}
		}
		if err := apply(hostPath(host), conf, "", false); err != nil {
			l.undoDocroot(ctx, made)
			return res, err
		}
		steps := []string{host + " eklendi (" + hostKindWord(e.Kind) + ")"}
		if e.Root != "" {
			steps = append(steps, "belge kökü: public/"+e.Root)
		}
		steps = append(steps, "Caddy yapılandırması doğrulandı ve yeniden yüklendi; SSL, A kaydı bu sunucuya yönlenince otomatik alınır")
		return finish(steps...), nil

	case "set_root":
		host := strings.ToLower(strings.TrimSpace(op.Host))
		e, ok := find(host)
		if !ok {
			return res, fmt.Errorf("bu adres sitenin ek adresleri arasında yok")
		}
		if !sites.HostHasRoot(e.Kind) {
			return res, fmt.Errorf("park alan adının belge kökü yoktur: ana sitenin içeriğini sunar")
		}
		root, err := sites.NormHostRoot(op.Root, host)
		if err != nil {
			return res, err
		}
		if root == e.Root {
			return finish("belge kökü zaten böyleydi"), nil
		}
		old, e2 := l.H.Run(ctx, "", "cat", "--", hostPath(host))
		if e2 != nil {
			return res, fmt.Errorf("adresin Caddy yapılandırması okunamadı")
		}
		ne := e
		ne.Root = root
		conf, err := render(ne)
		if err != nil {
			return res, err
		}
		made, _, err := l.ensureDocroot(ctx, domain, public, root)
		if err != nil {
			return res, err
		}
		if err := apply(hostPath(host), conf, old, true); err != nil {
			l.undoDocroot(ctx, made)
			return res, err
		}
		return finish(host+" belge kökü public/"+root+" olarak değiştirildi", "önceki klasördeki dosyalar silinmedi"), nil

	case "del":
		host := strings.ToLower(strings.TrimSpace(op.Host))
		e, ok := find(host)
		if !ok {
			return res, fmt.Errorf("bu adres sitenin ek adresleri arasında yok")
		}
		old, e2 := l.H.Run(ctx, "", "cat", "--", hostPath(host))
		if e2 != nil {
			return res, fmt.Errorf("adresin Caddy yapılandırması okunamadı")
		}
		if err := apply(hostPath(host), "", old, true); err != nil {
			return res, err
		}
		steps := []string{host + " kaldırıldı", "Caddy yapılandırması doğrulandı ve yeniden yüklendi"}
		if sites.HostHasRoot(e.Kind) {
			if l.cleanDocroot(ctx, public, e.Root, mine, host) {
				steps = append(steps, "boş belge kökü klasörü silindi")
			} else {
				steps = append(steps, "belge kökündeki dosyalar silinmedi (public/"+e.Root+")")
			}
		}
		return finish(steps...), nil
	}
	return res, fmt.Errorf("bilinmeyen işlem")
}

func hostKindWord(k string) string {
	switch k {
	case sites.HostSubdomain:
		return "alt alan adı"
	case sites.HostParked:
		return "park alan adı"
	}
	return "ek alan adı"
}

// cleanDocroot removes a document root that holds nothing but the placeholder page this agent wrote, and only when
// no other address uses it. Anything else stays.
func (l *Linux) cleanDocroot(ctx context.Context, public, root string, mine []sites.HostEntry, except string) bool {
	for _, m := range mine {
		if m.Host != except && m.Root == root {
			return false
		}
	}
	dir := public + "/" + root
	if out, e := l.H.Run(ctx, "", "ls", "-A", "--", dir); e != nil || strings.TrimSpace(out) != "index.html" {
		return false
	}
	if idx, e := l.H.Run(ctx, "", "cat", "--", dir+"/index.html"); e != nil || strings.TrimSpace(idx) != strings.TrimSpace(hostIndexHTML) {
		return false
	}
	if e := l.H.Remove(dir + "/index.html"); e != nil {
		return false
	}
	_, e := l.H.Run(ctx, "", "rmdir", "--", dir)
	return e == nil
}

// removeHosts drops every extra address of a site that is being deleted (files in the site's folder go with the site).
func (l *Linux) removeHosts(ctx context.Context, primary string) {
	for _, r := range l.listHostRecs(ctx) {
		if r.Site == primary {
			_ = l.H.Remove(hostPath(r.Entry.Host))
		}
	}
	_, _ = l.H.Run(ctx, "", "rm", "-rf", "--", hostsSuspendDir(primary))
}

func hostsSuspendDir(primary string) string { return suspendDir + "/" + primary + ".hosts" }

// hostsSuspend puts the extra addresses of a site on the 503 page; the original files are kept (root only).
// The returned function takes it back (used when the rest of the suspension fails).
func (l *Linux) hostsSuspend(ctx context.Context, primary string) (func(), error) {
	var mine []sites.HostEntry
	for _, r := range l.listHostRecs(ctx) {
		if r.Site == primary {
			mine = append(mine, r.Entry)
		}
	}
	if len(mine) == 0 {
		return func() {}, nil
	}
	dir := hostsSuspendDir(primary)
	if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0700", "-o", "root", "-g", "root", dir); e != nil {
		return nil, e
	}
	origs := map[string]string{}
	undo := func() {
		for h, c := range origs {
			_ = l.H.WriteFile(hostPath(h), []byte(c), 0o644)
		}
	}
	for _, e := range mine {
		cur, err := l.H.Run(ctx, "", "cat", "--", hostPath(e.Host))
		if err != nil || strings.TrimSpace(cur) == "" {
			undo()
			return nil, fmt.Errorf("%s yapılandırması okunamadı", e.Host)
		}
		cur = strings.TrimRight(cur, "\n") + "\n"
		if strings.HasPrefix(cur, suspendedMarker) { // önceki yarım denemede zaten değişmiş; saklanan kopya yerinde
			continue
		}
		if err := l.H.WriteFile(dir+"/"+e.Host+".caddy", []byte(cur), 0o600); err != nil {
			undo()
			return nil, err
		}
		if err := l.H.WriteFile(hostPath(e.Host), []byte(hostSuspendedConf(e, primary)), 0o644); err != nil {
			undo()
			return nil, err
		}
		origs[e.Host] = cur
	}
	return undo, nil
}

// hostsResume brings the saved files back (log / filter imports are refreshed like the site's own vhost). The returned
// function puts the 503 pages back (used when Caddy refuses the reload).
func (l *Linux) hostsResume(ctx context.Context, primary string) (func(), error) {
	var mine []sites.HostEntry
	for _, r := range l.listHostRecs(ctx) {
		if r.Site == primary {
			mine = append(mine, r.Entry)
		}
	}
	stubs := map[string]string{}
	undo := func() {
		for h, c := range stubs {
			_ = l.H.WriteFile(hostPath(h), []byte(c), 0o644)
		}
	}
	type job struct{ host, conf string }
	var jobs []job
	for _, e := range mine {
		cur, err := l.H.Run(ctx, "", "cat", "--", hostPath(e.Host))
		if err != nil {
			return nil, fmt.Errorf("%s yapılandırması okunamadı", e.Host)
		}
		cur = strings.TrimRight(cur, "\n") + "\n"
		if !strings.HasPrefix(cur, suspendedMarker) {
			continue
		}
		saved, err := l.H.Run(ctx, "", "cat", "--", hostsSuspendDir(primary)+"/"+e.Host+".caddy")
		if err != nil || strings.TrimSpace(saved) == "" {
			return nil, fmt.Errorf("%s için saklanan yapılandırma bulunamadı; veri silinmedi, elle denetleyin", e.Host)
		}
		saved = strings.TrimRight(saved, "\n") + "\n"
		if l.logEnabled(ctx) {
			saved = withAccessLog(saved, e.Host)
		} else {
			saved = withoutImport(saved, logImport)
		}
		if l.wafEnabled(ctx) {
			saved = withImport(saved, e.Host, wafImport)
		} else {
			saved = withoutImport(saved, wafImport)
		}
		jobs = append(jobs, job{e.Host, saved})
		stubs[e.Host] = cur
	}
	for i, j := range jobs {
		if err := l.H.WriteFile(hostPath(j.host), []byte(j.conf), 0o644); err != nil {
			for _, k := range jobs[:i] {
				_ = l.H.WriteFile(hostPath(k.host), []byte(stubs[k.host]), 0o644)
			}
			return nil, err
		}
	}
	return undo, nil
}
