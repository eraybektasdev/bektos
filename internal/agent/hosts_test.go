package agent

import (
	"context"
	"errors"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// hxHost is a small virtual machine: files, folders, symlinks and the handful of commands the host feature uses.
type hxHost struct {
	files      map[string]string
	dirs       map[string]bool
	links      map[string]bool
	owners     map[string]string
	cmds       []string
	validateOK bool
	reloadOK   bool
	validates  int
	reloads    int
}

const hxDom = "ornek.com"

func newHX(kind string) *hxHost {
	h := &hxHost{files: map[string]string{}, dirs: map[string]bool{}, links: map[string]bool{}, owners: map[string]string{}, validateOK: true, reloadOK: true}
	home := sitesRoot + "/" + hxDom
	h.dirs[home], h.dirs[home+"/public"] = true, true
	switch kind {
	case "wordpress":
		h.files[home+"/public/wp-config.php"] = "x"
		h.files[caddyDir+"/"+hxDom+".caddy"] = caddyConf(hxDom, home+"/public", "/run/php/xyz.sock")
	case "static":
		h.files[home+"/.bektos-static"] = "static\n"
		h.files[caddyDir+"/"+hxDom+".caddy"] = staticCaddyConf(hxDom, home+"/public")
	case "app":
		h.dirs[home+"/releases"] = true
		h.files[home+"/releases/1"] = "x"
		h.files[caddyDir+"/"+hxDom+".caddy"] = appCaddyConf(hxDom, 24001)
	}
	return h
}

func (h *hxHost) child(dir string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if strings.HasPrefix(p, dir+"/") {
			n := strings.SplitN(p[len(dir)+1:], "/", 2)[0]
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	for p := range h.files {
		add(p)
	}
	for p := range h.dirs {
		add(p)
	}
	sort.Strings(out)
	return out
}

func (h *hxHost) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	h.cmds = append(h.cmds, c)
	last := ""
	if len(args) > 0 {
		last = args[len(args)-1]
	}
	switch name {
	case "cat":
		if v, ok := h.files[last]; ok {
			return strings.TrimSpace(v), nil
		}
		return "", errors.New("no such file")
	case "test":
		switch args[0] {
		case "-L":
			if h.links[last] {
				return "", nil
			}
			return "", errNo
		case "-f":
			if _, ok := h.files[last]; ok {
				return "", nil
			}
			return "", errNo
		case "-d":
			if h.dirs[last] || len(h.child(last)) > 0 {
				return "", nil
			}
			return "", errNo
		}
		if _, ok := h.files[last]; ok || h.dirs[last] || len(h.child(last)) > 0 {
			return "", nil
		}
		return "", errNo
	case "ls":
		kids := h.child(last)
		if len(kids) == 0 && !h.dirs[last] {
			return "", errors.New("no such directory")
		}
		return strings.Join(kids, "\n"), nil
	case "find": // find <public> -mindepth 1 -maxdepth 2 -type d
		root := args[0]
		var out []string
		for d := range h.dirs {
			if strings.HasPrefix(d, root+"/") && strings.Count(d[len(root)+1:], "/") <= 1 {
				out = append(out, d)
			}
		}
		sort.Strings(out)
		return strings.Join(out, "\n"), nil
	case "grep":
		return h.grep(args)
	case "install":
		dir := args[len(args)-1]
		h.dirs[dir] = true
		h.owners[dir] = c
	case "rmdir":
		if len(h.child(last)) > 0 {
			return "", errors.New("not empty")
		}
		delete(h.dirs, last)
	case "rm":
		for p := range h.files {
			if p == last || strings.HasPrefix(p, last+"/") {
				delete(h.files, p)
			}
		}
	case "readlink":
		return last, nil
	case "caddy":
		h.validates++
		if !h.validateOK {
			return "", errors.New("caddy: Error: adapting config: unrecognized directive")
		}
	case "systemctl":
		if len(args) > 0 && args[0] == "reload" && args[1] == "caddy" {
			h.reloads++
			if !h.reloadOK {
				return "", errors.New("reload failed")
			}
		}
	case "curl":
		return "200", nil
	}
	return "", nil
}

// grep: the two forms the host feature uses (-r -H -m 1 -e PAT -- DIR, and -r -h -E -e PAT -- PATH...).
func (h *hxHost) grep(args []string) (string, error) {
	var pat string
	var paths []string
	withName, first := false, false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-H":
			withName = true
		case "-m":
			first = true
			i++
		case "-e":
			pat = args[i+1]
			i++
		case "--":
			paths = args[i+1:]
			i = len(args)
		}
	}
	re := regexp.MustCompile(pat)
	var names []string
	for p := range h.files {
		for _, root := range paths {
			if p == root || strings.HasPrefix(p, root+"/") {
				names = append(names, p)
			}
		}
	}
	sort.Strings(names)
	var out []string
	for _, p := range names {
		for _, line := range strings.Split(h.files[p], "\n") {
			if re.MatchString(line) {
				if withName {
					out = append(out, p+":"+line)
				} else {
					out = append(out, line)
				}
				if first {
					break
				}
			}
		}
	}
	if len(out) == 0 {
		return "", errors.New("exit status 1")
	}
	return strings.Join(out, "\n"), nil
}

func (h *hxHost) WriteFile(p string, d []byte, _ os.FileMode) error {
	h.files[p] = string(d)
	return nil
}
func (h *hxHost) Remove(p string) error { delete(h.files, p); return nil }

func hxAdd(l *Linux, kind, host, root string) (sites.HostResult, error) {
	return l.Hosts(hxDom, sites.HostOp{Op: "add", Kind: kind, Host: host, Root: root})
}

func hxConf(h *hxHost, host string) string { return h.files[caddyDir+"/"+host+".caddy"] }

func TestHostsAddSubdomainWordPress(t *testing.T) {
	h := newHX("wordpress")
	l := &Linux{H: h}
	res, err := hxAdd(l, "subdomain", "Blog.ornek.com", "")
	if err != nil {
		t.Fatal(err)
	}
	conf := hxConf(h, "blog.ornek.com")
	for _, want := range []string{
		"# bektOS host kind=subdomain site=ornek.com host=blog.ornek.com root=blog.ornek.com\n",
		"blog.ornek.com {\n", "root * /srv/sites/ornek.com/public/blog.ornek.com\n", "php_fastcgi unix//run/php/xyz.sock", "@blocked path /wp-config.php",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("eksik %q:\n%s", want, conf)
		}
	}
	if strings.Contains(conf, "www.blog") || strings.Contains(conf, "redir") {
		t.Errorf("alt alan adının www karşılığı olmamalı:\n%s", conf)
	}
	dir := "/srv/sites/ornek.com/public/blog.ornek.com"
	if !h.dirs[dir] || !strings.Contains(h.owners[dir], "-o "+ident(hxDom)+" -g "+ident(hxDom)) {
		t.Errorf("belge kökü site kullanıcısıyla oluşturulmalı: %q", h.owners[dir])
	}
	if h.files[dir+"/index.html"] != hostIndexHTML {
		t.Error("örnek sayfa yazılmadı")
	}
	if h.validates != 1 || h.reloads != 1 {
		t.Errorf("tek doğrulama + tek yükleme beklenir: %d %d", h.validates, h.reloads)
	}
	if len(res.Hosts) != 1 || res.Hosts[0].Host != "blog.ornek.com" || res.Hosts[0].Root != "blog.ornek.com" || res.Info.SiteKind != "wordpress" || !res.Info.Docroots {
		t.Fatalf("%+v", res)
	}
	if len(res.Info.Dirs) != 1 || res.Info.Dirs[0] != "blog.ornek.com" {
		t.Errorf("klasör listesi: %v", res.Info.Dirs)
	}
	// own folder name with sub levels
	if _, err := hxAdd(l, "subdomain", "shop.ornek.com", "siteler/magaza"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(hxConf(h, "shop.ornek.com"), "root * /srv/sites/ornek.com/public/siteler/magaza\n") {
		t.Error("özel belge kökü")
	}
	// the site's own vhost is never touched
	if hxConf(h, hxDom) != caddyConf(hxDom, "/srv/sites/ornek.com/public", "/run/php/xyz.sock") {
		t.Error("ana vhost değişmemeli")
	}
}

func TestHostsParkedAndAddon(t *testing.T) {
	h := newHX("static")
	l := &Linux{H: h}
	if _, err := hxAdd(l, "parked", "park.org", ""); err != nil {
		t.Fatal(err)
	}
	c := hxConf(h, "park.org")
	for _, want := range []string{"kind=parked site=ornek.com host=park.org www=1\n", "www.park.org {\n\tredir https://park.org{uri} permanent\n}", "park.org {\n", "root * /srv/sites/ornek.com/public\n", "file_server"} {
		if !strings.Contains(c, want) {
			t.Errorf("park: eksik %q:\n%s", want, c)
		}
	}
	if strings.Contains(c, "php_fastcgi") {
		t.Error("statik sitede PHP olmaz")
	}
	for p := range h.dirs {
		if strings.Contains(p, "park.org") {
			t.Errorf("park alan adı klasör oluşturmaz: %s", p)
		}
	}
	res, err := hxAdd(l, "addon", "ek-site.net", "ek")
	if err != nil {
		t.Fatal(err)
	}
	a := hxConf(h, "ek-site.net")
	for _, want := range []string{"kind=addon site=ornek.com host=ek-site.net root=ek www=1\n", "www.ek-site.net {", "root * /srv/sites/ornek.com/public/ek\n"} {
		if !strings.Contains(a, want) {
			t.Errorf("addon: eksik %q:\n%s", want, a)
		}
	}
	if len(res.Hosts) != 2 || res.Hosts[0].Kind != "parked" || res.Hosts[1].Kind != "addon" {
		t.Fatalf("sıra: %+v", res.Hosts)
	}
	// list reads the same thing back
	l2, err := l.Hosts(hxDom, sites.HostOp{Op: "list"})
	if err != nil || len(l2.Hosts) != 2 || l2.Hosts[1].Root != "ek" || !l2.Hosts[1].WWW {
		t.Fatalf("%+v %v", l2, err)
	}
}

func TestHostsAppSite(t *testing.T) {
	h := newHX("app")
	l := &Linux{H: h}
	if _, err := hxAdd(l, "subdomain", "api.ornek.com", ""); err == nil || !strings.Contains(err.Error(), "yalnızca park") {
		t.Errorf("uygulamada alt alan adı belge kökü olmaz: %v", err)
	}
	if _, err := hxAdd(l, "addon", "yeni.net", ""); err == nil {
		t.Error("uygulamada ek alan adı olmaz")
	}
	res, err := hxAdd(l, "parked", "uyg.net", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(hxConf(h, "uyg.net"), "reverse_proxy 127.0.0.1:24001") || res.Info.Docroots {
		t.Errorf("%s %+v", hxConf(h, "uyg.net"), res.Info)
	}
}

func TestHostsValidation(t *testing.T) {
	h := newHX("wordpress")
	l := &Linux{H: h}
	h.files[caddyDir+"/_redir-eski.net.caddy"] = redirVhost("eski.net", hxDom)
	h.files[caddyDir+"/baska.com.caddy"] = "baska.com {\n\trespond 200\n}\n"
	h.dirs[sitesRoot+"/diger.com"] = true
	h.files[caddyDir+"/web.ornek.com.caddy"] = "multi.ornek.com, other.ornek.com {\n\trespond 200\n}\n"
	before := len(h.files)
	bad := []sites.HostOp{
		{Op: "add", Kind: "subdomain", Host: "ornek.com"}, {Op: "add", Kind: "subdomain", Host: "www.ornek.com"}, {Op: "add", Kind: "subdomain", Host: "baska.org"},
		{Op: "add", Kind: "subdomain", Host: "a b.ornek.com"}, {Op: "add", Kind: "subdomain", Host: "x.ornek.com;rm"}, {Op: "add", Kind: "subdomain", Host: "../x.ornek.com"},
		{Op: "add", Kind: "parked", Host: "blog.ornek.com"}, {Op: "add", Kind: "addon", Host: "ornek.com"}, {Op: "add", Kind: "nope", Host: "x.ornek.com"},
		{Op: "add", Kind: "parked", Host: "park.org", Root: "klasor"}, {Op: "add", Kind: "subdomain", Host: "a.ornek.com", Root: "../etc"},
		{Op: "add", Kind: "subdomain", Host: "a.ornek.com", Root: "a/../../etc"}, {Op: "add", Kind: "subdomain", Host: "a.ornek.com", Root: "wp-content/x"},
		{Op: "add", Kind: "subdomain", Host: "a.ornek.com", Root: "WP-Admin"}, {Op: "add", Kind: "subdomain", Host: "a.ornek.com", Root: ".git"},
		{Op: "add", Kind: "subdomain", Host: "a.ornek.com", Root: "a b"}, {Op: "add", Kind: "subdomain", Host: "a.ornek.com", Root: "a\nrespond 200"},
		{Op: "add", Kind: "subdomain", Host: "a.ornek.com", Root: "a/b/c/d/e"}, {Op: "add", Kind: "subdomain", Host: "a.ornek.com", Root: "x{http.request.uri}"},
		{Op: "add", Kind: "subdomain", Host: "a.ornek.com", Root: strings.Repeat("a", 101)},
		// already in use on this machine
		{Op: "add", Kind: "parked", Host: "eski.net"}, {Op: "add", Kind: "parked", Host: "baska.com"}, {Op: "add", Kind: "addon", Host: "diger.com"},
		{Op: "add", Kind: "subdomain", Host: "multi.ornek.com"}, {Op: "add", Kind: "subdomain", Host: "other.ornek.com"},
		{Op: "set_root", Host: "yok.ornek.com", Root: "x"}, {Op: "del", Host: "yok.ornek.com"}, {Op: "nope"},
	}
	for _, op := range bad {
		if _, err := l.Hosts(hxDom, op); err == nil {
			t.Errorf("kabul edildi: %+v", op)
		}
	}
	if len(h.files) != before || h.validates != 0 {
		t.Fatalf("geçersiz girdi hiçbir şey yazmamalı / Caddy'ye ulaşmamalı: %d dosya, %d doğrulama", len(h.files)-before, h.validates)
	}
	if _, err := l.Hosts("../x", sites.HostOp{Op: "list"}); err == nil {
		t.Error("kötü alan adı")
	}
	if _, err := l.Hosts("yok.com", sites.HostOp{Op: "list"}); err == nil || !strings.Contains(err.Error(), "bulunamadı") {
		t.Errorf("site yok: %v", err)
	}
	// duplicates and the same name twice
	if _, err := hxAdd(l, "subdomain", "a.ornek.com", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := hxAdd(l, "subdomain", "a.ornek.com", ""); err == nil {
		t.Error("aynı adres iki kez eklenemez")
	}
}

func TestHostsSymlinkAndFileRootsRejected(t *testing.T) {
	h := newHX("static")
	l := &Linux{H: h}
	pub := sitesRoot + "/" + hxDom + "/public"
	h.dirs[pub+"/link"], h.links[pub+"/link"] = true, true
	h.files[pub+"/dosya"] = "x"
	if _, err := hxAdd(l, "subdomain", "a.ornek.com", "link"); err == nil || !strings.Contains(err.Error(), "sembolik") {
		t.Errorf("sembolik bağlantı: %v", err)
	}
	if _, err := hxAdd(l, "subdomain", "b.ornek.com", "dosya"); err == nil || !strings.Contains(err.Error(), "dosya var") {
		t.Errorf("dosya: %v", err)
	}
	if _, err := hxAdd(l, "subdomain", "c.ornek.com", "link/alt"); err == nil {
		t.Error("sembolik bağlantının altı")
	}
	for _, p := range []string{"a", "b", "c"} {
		if _, ok := h.files[caddyDir+"/"+p+".ornek.com.caddy"]; ok {
			t.Errorf("%s yazılmamalıydı", p)
		}
	}
	if h.validates != 0 {
		t.Error("Caddy'ye ulaşmamalı")
	}
}

func TestHostsLimit(t *testing.T) {
	h := newHX("static")
	l := &Linux{H: h}
	for i := 0; i < sites.MaxHostsPerSite; i++ {
		if _, err := hxAdd(l, "parked", "park"+string(rune('a'+i))+".org", ""); err != nil {
			t.Fatalf("%d: %v", i, err)
		}
	}
	if _, err := hxAdd(l, "parked", "fazla.org", ""); err == nil || !strings.Contains(err.Error(), "en fazla") {
		t.Errorf("sınır: %v", err)
	}
}

func TestHostsCaddyFailureRollsBack(t *testing.T) {
	h := newHX("wordpress")
	l := &Linux{H: h}
	h.validateOK = false
	if _, err := hxAdd(l, "subdomain", "blog.ornek.com", ""); err == nil || !strings.Contains(err.Error(), "geri alındı") {
		t.Fatalf("hata beklenirdi: %v", err)
	}
	if _, ok := h.files[caddyDir+"/blog.ornek.com.caddy"]; ok {
		t.Error("dosya geri alınmadı")
	}
	if len(h.dirs) != 2 || len(h.files) != 2 {
		t.Errorf("belge kökü ve örnek sayfa geri alınmalı: %v %v", h.dirs, h.files)
	}
	if h.reloads != 0 {
		t.Error("doğrulama başarısızken yükleme yapılmamalı")
	}
	h.validateOK, h.reloadOK = true, false
	if _, err := hxAdd(l, "parked", "park.org", ""); err == nil || !strings.Contains(err.Error(), "yeniden yüklenemedi") {
		t.Fatalf("yükleme hatası: %v", err)
	}
	if _, ok := h.files[caddyDir+"/park.org.caddy"]; ok || h.reloads != 2 {
		t.Errorf("geri alındı ve eski yapılandırma yeniden yüklenmeli (yükleme=%d)", h.reloads)
	}
	// a failing set_root / del restores the old file
	h.reloadOK = true
	if _, err := hxAdd(l, "subdomain", "blog.ornek.com", "a"); err != nil {
		t.Fatal(err)
	}
	old := hxConf(h, "blog.ornek.com")
	h.validateOK = false
	if _, err := l.Hosts(hxDom, sites.HostOp{Op: "set_root", Host: "blog.ornek.com", Root: "b"}); err == nil {
		t.Fatal("set_root hata beklenirdi")
	}
	if hxConf(h, "blog.ornek.com") != strings.TrimRight(old, "\n")+"\n" || h.dirs[sitesRoot+"/"+hxDom+"/public/b"] {
		t.Error("set_root geri alınmalı")
	}
	if _, err := l.Hosts(hxDom, sites.HostOp{Op: "del", Host: "blog.ornek.com"}); err == nil {
		t.Fatal("del hata beklenirdi")
	}
	if !strings.Contains(hxConf(h, "blog.ornek.com"), "host=blog.ornek.com") {
		t.Error("del geri alınmalı")
	}
}

func TestHostsSetRootAndDelete(t *testing.T) {
	h := newHX("wordpress")
	l := &Linux{H: h}
	pub := sitesRoot + "/" + hxDom + "/public"
	if _, err := hxAdd(l, "subdomain", "blog.ornek.com", "blog"); err != nil {
		t.Fatal(err)
	}
	if _, err := hxAdd(l, "addon", "ek.net", "ek"); err != nil {
		t.Fatal(err)
	}
	h.files[pub+"/blog/yazi.html"] = "kullanıcı dosyası"
	res, err := l.Hosts(hxDom, sites.HostOp{Op: "set_root", Host: "blog.ornek.com", Root: "/yeni/blog/"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(hxConf(h, "blog.ornek.com"), "root * "+pub+"/yeni/blog\n") || !strings.Contains(hxConf(h, "blog.ornek.com"), "root=yeni/blog") || !h.dirs[pub+"/yeni/blog"] {
		t.Errorf("belge kökü değişmedi:\n%s", hxConf(h, "blog.ornek.com"))
	}
	if h.files[pub+"/blog/yazi.html"] == "" {
		t.Error("eski klasördeki dosya silinmemeli")
	}
	steps := strings.Join(res.Steps, " ")
	if !strings.Contains(steps, "silinmedi") {
		t.Errorf("adımlar: %v", res.Steps)
	}
	if res2, err := l.Hosts(hxDom, sites.HostOp{Op: "set_root", Host: "blog.ornek.com", Root: "yeni/blog"}); err != nil || !strings.Contains(strings.Join(res2.Steps, " "), "zaten") {
		t.Errorf("aynı kök: %v %v", res2.Steps, err)
	}
	if _, err := hxAdd(l, "parked", "park.org", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Hosts(hxDom, sites.HostOp{Op: "set_root", Host: "park.org", Root: "x"}); err == nil {
		t.Error("park alan adının belge kökü olmaz")
	}
	// delete: file gone, user data kept; an untouched placeholder folder is tidied
	if _, err := l.Hosts(hxDom, sites.HostOp{Op: "del", Host: "blog.ornek.com"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.files[caddyDir+"/blog.ornek.com.caddy"]; ok {
		t.Error("dosya silinmedi")
	}
	if h.files[pub+"/blog/yazi.html"] == "" {
		t.Error("kullanıcı dosyası silinmemeli")
	}
	res, err = l.Hosts(hxDom, sites.HostOp{Op: "del", Host: "ek.net"})
	if err != nil {
		t.Fatal(err)
	}
	if h.dirs[pub+"/ek"] || !strings.Contains(strings.Join(res.Steps, " "), "boş belge kökü") {
		t.Errorf("dokunulmamış örnek klasör temizlenmeli: %v %v", h.dirs, res.Steps)
	}
	if len(res.Hosts) != 1 || res.Hosts[0].Host != "park.org" {
		t.Errorf("%+v", res.Hosts)
	}
	// two addresses on one folder: removing one keeps the folder
	if _, err := hxAdd(l, "subdomain", "a.ornek.com", "ortak"); err != nil {
		t.Fatal(err)
	}
	if _, err := hxAdd(l, "addon", "b.net", "ortak"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Hosts(hxDom, sites.HostOp{Op: "del", Host: "a.ornek.com"}); err != nil {
		t.Fatal(err)
	}
	if !h.dirs[pub+"/ortak"] {
		t.Error("başka adres kullanıyor, klasör silinmemeli")
	}
}

func TestHostsMarkerIsValidatedOnRead(t *testing.T) {
	h := newHX("wordpress")
	l := &Linux{H: h}
	h.files[caddyDir+"/evil.ornek.com.caddy"] = "# bektOS host kind=subdomain site=ornek.com host=evil.ornek.com root=../../etc\nevil.ornek.com {\n}\n"
	h.files[caddyDir+"/liar.caddy"] = "# bektOS host kind=subdomain site=ornek.com host=baska.ornek.com root=x\nbaska.ornek.com {\n}\n" // file name does not match
	h.files[caddyDir+"/other.net.caddy"] = "# bektOS host kind=parked site=baska.com host=other.net www=1\nother.net {\n}\n"            // another site's
	h.files[caddyDir+"/park2.org.caddy"] = "# bektOS host kind=parked site=ornek.com host=park2.org root=x www=1\npark2.org {\n}\n"     // parked with a root
	res, err := l.Hosts(hxDom, sites.HostOp{Op: "list"})
	if err != nil || len(res.Hosts) != 0 {
		t.Fatalf("hiçbiri güvenilmemeli: %+v %v", res.Hosts, err)
	}
	if _, err := l.Hosts(hxDom, sites.HostOp{Op: "del", Host: "other.net"}); err == nil {
		t.Error("başka sitenin adresi silinemez")
	}
	if _, err := l.Hosts(hxDom, sites.HostOp{Op: "del", Host: "evil.ornek.com"}); err == nil {
		t.Error("bozuk işaretli dosya yönetilemez")
	}
}

func TestHostsSuspendAndResume(t *testing.T) {
	h := newHX("wordpress")
	id := ident(hxDom)
	h.files["/etc/php/8.3/fpm/pool.d/"+id+".conf"] = "[" + id + "]\nuser = " + id
	h.dirs["/etc/php/8.3"] = true
	l := &Linux{H: h}
	if _, err := hxAdd(l, "subdomain", "blog.ornek.com", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := hxAdd(l, "addon", "ek.net", "ek"); err != nil {
		t.Fatal(err)
	}
	origBlog, origEk := hxConf(h, "blog.ornek.com"), hxConf(h, "ek.net")
	if _, err := l.Ext(sites.ExtOp{Op: "suspend.on", Domain: hxDom}); err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"blog.ornek.com", "ek.net"} {
		c := hxConf(h, host)
		if !strings.HasPrefix(c, suspendedMarker) || !strings.Contains(c, "503") || strings.Contains(c, "php_fastcgi") || !strings.Contains(c, "# bektOS host kind=") {
			t.Errorf("%s askı sayfasına geçmeli (işaret kalmalı):\n%s", host, c)
		}
	}
	if strings.Contains(hxConf(h, "blog.ornek.com"), "www.") || !strings.Contains(hxConf(h, "ek.net"), "www.ek.net {") {
		t.Error("askı sayfasında www bloğu yalnızca www'li türlerde olmalı")
	}
	if h.files[hostsSuspendDir(hxDom)+"/blog.ornek.com.caddy"] != origBlog {
		t.Error("asıl dosya saklanmadı")
	}
	res, err := l.Hosts(hxDom, sites.HostOp{Op: "list"})
	if err != nil || len(res.Hosts) != 2 || !res.Suspended {
		t.Fatalf("askıdayken liste okunmalı: %+v %v", res, err)
	}
	if _, err := hxAdd(l, "parked", "yeni.org", ""); !errors.Is(err, errSuspended) {
		t.Errorf("askıdayken ekleme reddedilmeli: %v", err)
	}
	if _, err := l.Hosts(hxDom, sites.HostOp{Op: "del", Host: "ek.net"}); !errors.Is(err, errSuspended) {
		t.Errorf("askıdayken silme reddedilmeli: %v", err)
	}
	// second suspend.on is harmless; resume restores byte for byte
	if _, err := l.Ext(sites.ExtOp{Op: "suspend.on", Domain: hxDom}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Ext(sites.ExtOp{Op: "suspend.off", Domain: hxDom}); err != nil {
		t.Fatal(err)
	}
	if hxConf(h, "blog.ornek.com") != strings.TrimRight(origBlog, "\n")+"\n" || hxConf(h, "ek.net") != strings.TrimRight(origEk, "\n")+"\n" {
		t.Errorf("geri açınca eski yapılandırma dönmeli:\n%s", hxConf(h, "blog.ornek.com"))
	}
	for p := range h.files {
		if strings.HasPrefix(p, hostsSuspendDir(hxDom)) {
			t.Errorf("artık: %s", p)
		}
	}
	// a Caddy failure while suspending leaves the extra addresses as they were
	h.validateOK = false
	if _, err := l.Ext(sites.ExtOp{Op: "suspend.on", Domain: hxDom}); err == nil {
		t.Fatal("hata beklenirdi")
	}
	if strings.HasPrefix(hxConf(h, "blog.ornek.com"), suspendedMarker) {
		t.Error("başarısız askıya alma ek adresleri değiştirmemeli")
	}
}

func TestHostsRemovedWithSiteAndNameReserved(t *testing.T) {
	h := newHX("static")
	l := &Linux{H: h}
	if _, err := hxAdd(l, "subdomain", "blog.ornek.com", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := hxAdd(l, "parked", "park.org", ""); err != nil {
		t.Fatal(err)
	}
	// another site cannot be created on a name that is an extra address
	if _, err := l.Provision(sites.Request{Domain: "park.org", Kind: "static"}); err == nil || !strings.Contains(err.Error(), "ek alan adı") {
		t.Errorf("rezerve ad: %v", err)
	}
	if _, err := l.Provision(sites.Request{Domain: "blog.ornek.com", Kind: "wordpress", AdminEmail: "a@b.co"}); err == nil || !strings.Contains(err.Error(), "ek alan adı") {
		t.Errorf("rezerve ad: %v", err)
	}
	if err := l.Deprovision(hxDom); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"blog.ornek.com", "park.org"} {
		if _, ok := h.files[caddyDir+"/"+f+".caddy"]; ok {
			t.Errorf("%s site silinince kalmamalı", f)
		}
	}
}

func TestHostsSharedTemplatesMatchSiteVhost(t *testing.T) {
	// the extra address of a site is rendered with the same template as the site itself, only the root differs
	e := sites.HostEntry{Host: "park.org", Kind: "parked", WWW: true}
	c, err := hostConf(e, hxDom, "/srv/sites/ornek.com/public", "wordpress", "/run/php/x.sock", 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := sites.HostMarker(e, hxDom) + "\n" + caddyConf("park.org", "/srv/sites/ornek.com/public", "/run/php/x.sock"); c != want {
		t.Errorf("park şablonu site şablonuyla aynı olmalı:\n%s\n---\n%s", c, want)
	}
	// Caddy placeholders / directives can never come from a host name
	for _, bad := range []string{"a{b}.ornek.com", "a`.ornek.com", "a\".ornek.com", "a\n.ornek.com", "a.ornek.com }"} {
		if _, err := sites.NormHostName(hxDom, "subdomain", bad); err == nil {
			t.Errorf("kabul edildi: %q", bad)
		}
	}
}
