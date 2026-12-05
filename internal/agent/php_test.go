package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// phpHost emulates /etc/php with several versions, the pool file, and the HTTP answer of the site.
type phpHost struct {
	*bkHost
	versions []string          // installed (have /usr/sbin/php-fpm<v>)
	dirs     []string          // /etc/php entries
	mods     map[string]string // php<v> -m output
	http     []string          // successive curl http_code answers
	fpmTest  string            // version whose `php-fpm -t` fails
	reloads  []string
}

func (p *phpHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	switch {
	case name == "ls" && len(args) > 0 && args[len(args)-1] == "/etc/php":
		p.bkHost.rec(c)
		return strings.Join(p.dirs, "\n"), nil
	case name == "test" && len(args) == 2 && args[0] == "-x":
		p.bkHost.rec(c)
		for _, v := range p.versions {
			if args[1] == "/usr/sbin/php-fpm"+v {
				return "", nil
			}
		}
		return "", errNo
	case name == "test" && len(args) == 2 && args[0] == "-f" && strings.Contains(args[1], "/fpm/pool.d/"):
		p.bkHost.rec(c)
		if _, ok := p.fakeHost.files[args[1]]; ok {
			return "", nil
		}
		return "", errNo
	case name == "cat":
		p.bkHost.rec(c)
		if v, ok := p.fakeHost.files[args[len(args)-1]]; ok {
			return v, nil
		}
		return "", errNo
	case strings.HasPrefix(name, "php") && len(args) == 1 && args[0] == "-m":
		p.bkHost.rec(c)
		return p.mods[strings.TrimPrefix(name, "php")], nil
	case name == "php-fpm8.2" || name == "php-fpm8.3":
		p.bkHost.rec(c)
		if p.fpmTest == strings.TrimPrefix(name, "php-fpm") {
			return "", errString("config bozuk")
		}
		return "", nil
	case name == "systemctl" && args[0] == "reload":
		p.bkHost.rec(c)
		p.reloads = append(p.reloads, args[1])
		return "", nil
	case name == "curl" && strings.Contains(c, "--resolve"):
		p.bkHost.rec(c)
		if len(p.http) == 0 {
			return "200", nil
		}
		v := p.http[0]
		p.http = p.http[1:]
		return v, nil
	}
	return p.bkHost.Run(ctx, stdin, name, args...)
}

// Remove deletes like a real disk would, so later lookups do not see stale pools.
func (p *phpHost) Remove(path string) error {
	delete(p.fakeHost.files, path)
	return p.fakeHost.Remove(path)
}

const okMods = "[PHP Modules]\nmysqli\ncurl\nmbstring\nxml\ngd\n"

func newPHP() (*Linux, *phpHost) {
	h := &phpHost{bkHost: &bkHost{fakeHost: newFake(), wp: true}, versions: []string{"8.2", "8.3"}, dirs: []string{"8.2", "8.3"},
		mods: map[string]string{"8.2": okMods, "8.3": okMods}}
	id := ident("ornek.com")
	h.files[poolFile("8.3", id)] = poolConf(id, "/srv/sites/ornek.com", "/run/php/"+id+".sock")
	return &Linux{H: h}, h
}

func TestPHPInfoAndLimits(t *testing.T) {
	l, h := newPHP()
	id := ident("ornek.com")
	r, err := l.PHP("ornek.com", sites.PHPOp{Op: "info"})
	if err != nil || r.Version != "8.3" || len(r.Installed) != 2 || r.Settings.MemoryLimit != "" {
		t.Fatalf("%v %+v", err, r)
	}
	r, err = l.PHP("ornek.com", sites.PHPOp{Op: "set", Settings: &sites.PHPSettings{MemoryLimit: "512M", UploadMax: "64M", PostMax: "80M", MaxExecution: 120, MaxInputVars: 5000}})
	if err != nil {
		t.Fatal(err)
	}
	conf := h.files[poolFile("8.3", id)]
	for _, want := range []string{"php_admin_value[memory_limit] = 512M", "php_admin_value[upload_max_filesize] = 64M", "php_admin_value[post_max_size] = 80M", "php_admin_value[max_execution_time] = 120", "php_admin_value[max_input_vars] = 5000",
		"user = " + id, "php_admin_value[open_basedir]", "disable_functions"} {
		if !strings.Contains(conf, want) {
			t.Errorf("havuzda %q yok:\n%s", want, conf)
		}
	}
	if len(h.reloads) != 1 || h.reloads[0] != "php8.3-fpm" {
		t.Fatalf("yeniden yükleme: %v", h.reloads)
	}
	// setting again replaces, not duplicates
	l.PHP("ornek.com", sites.PHPOp{Op: "set", Settings: &sites.PHPSettings{MemoryLimit: "256M"}})
	conf = h.files[poolFile("8.3", id)]
	if strings.Count(conf, "memory_limit") != 1 || strings.Contains(conf, "upload_max_filesize") || !strings.Contains(conf, "= 256M") {
		t.Fatalf("eski satırlar temizlenmeli:\n%s", conf)
	}
	// unchanged -> nothing reloaded
	n := len(h.reloads)
	l.PHP("ornek.com", sites.PHPOp{Op: "set", Settings: &sites.PHPSettings{MemoryLimit: "256M"}})
	if len(h.reloads) != n {
		t.Fatal("değişiklik yokken yeniden yükleme olmamalı")
	}
}

func TestPHPValidation(t *testing.T) {
	l, h := newPHP()
	for _, s := range []sites.PHPSettings{
		{MemoryLimit: "10M"}, {MemoryLimit: "256"}, {MemoryLimit: "256M\nphp_admin_value[disable_functions]="}, {UploadMax: "64M", PostMax: "8M"},
		{MaxExecution: 1}, {MaxExecution: 9999}, {MaxInputVars: 10}, {UploadMax: "-1"}, {UploadMax: "1G"},
	} {
		if _, err := l.PHP("ornek.com", sites.PHPOp{Op: "set", Settings: &s}); err == nil {
			t.Errorf("kabul edildi: %+v", s)
		}
	}
	if len(h.removed) != 0 || len(h.reloads) != 0 {
		t.Fatal("geçersiz girdi bir şey değiştirmemeli")
	}
}

func TestPHPVersionSwitch(t *testing.T) {
	l, h := newPHP()
	id := ident("ornek.com")
	old := h.files[poolFile("8.3", id)]
	r, err := l.PHP("ornek.com", sites.PHPOp{Op: "set", Version: "8.2", Settings: &sites.PHPSettings{MemoryLimit: "256M"}})
	if err != nil || r.Version != "8.2" {
		t.Fatalf("%v %+v", err, r)
	}
	if _, ok := h.files[poolFile("8.3", id)]; ok && len(h.removed) == 0 {
		t.Fatal("eski havuz kaldırılmalı")
	}
	if len(h.removed) != 1 || h.removed[0] != poolFile("8.3", id) || !strings.Contains(h.files[poolFile("8.2", id)], "listen = /run/php/"+id+".sock") {
		t.Fatalf("havuz taşınmadı: %v", h.removed)
	}
	// old pool stopped before the new one starts (never two owners of the socket)
	if len(h.reloads) != 2 || h.reloads[0] != "php8.3-fpm" || h.reloads[1] != "php8.2-fpm" {
		t.Fatalf("sıra: %v", h.reloads)
	}
	_ = old
}

func TestPHPSwitchRefusals(t *testing.T) {
	l, h := newPHP()
	s := &sites.PHPSettings{}
	if _, err := l.PHP("ornek.com", sites.PHPOp{Op: "set", Version: "7.4", Settings: s}); err == nil || !strings.Contains(err.Error(), "kurulu değil") {
		t.Fatalf("kurulu olmayan sürüm: %v", err)
	}
	h.mods["8.2"] = "[PHP Modules]\ncurl\nmbstring\n"
	if _, err := l.PHP("ornek.com", sites.PHPOp{Op: "set", Version: "8.2", Settings: s}); err == nil || !strings.Contains(err.Error(), "apt install php8.2-mysql") {
		t.Fatalf("eksik eklenti: %v", err)
	}
	for _, v := range []string{"../x", "8.2;rm", "9"} {
		if _, err := l.PHP("ornek.com", sites.PHPOp{Op: "set", Version: v, Settings: s}); err == nil {
			t.Errorf("kabul edildi: %q", v)
		}
	}
	if len(h.removed) != 0 || len(h.reloads) != 0 {
		t.Fatal("reddedilen istek bir şey değiştirmemeli")
	}
}

func TestPHPRollbackOnBadConfigAndDeadSite(t *testing.T) {
	l, h := newPHP()
	id := ident("ornek.com")
	old := h.files[poolFile("8.3", id)]
	// config test fails on the new version: nothing moves
	h.fpmTest = "8.2"
	if _, err := l.PHP("ornek.com", sites.PHPOp{Op: "set", Version: "8.2", Settings: &sites.PHPSettings{}}); err == nil {
		t.Fatal("hata beklenirdi")
	}
	if h.files[poolFile("8.3", id)] != old || len(h.reloads) != 0 {
		t.Fatalf("eski havuz korunmalı: %v", h.reloads)
	}
	if _, ok := h.files[poolFile("8.2", id)]; ok && !has(h.removed, poolFile("8.2", id)) {
		t.Fatal("yeni havuz dosyası temizlenmeli")
	}
	// site answered before, dead after: revert
	h.fpmTest = ""
	h.removed = nil
	h.reloads = nil
	h.http = []string{"200", "502"}
	_, err := l.PHP("ornek.com", sites.PHPOp{Op: "set", Version: "8.2", Settings: &sites.PHPSettings{}})
	if err == nil || !strings.Contains(err.Error(), "eski hâle dönüldü") {
		t.Fatalf("geri alma beklenirdi: %v", err)
	}
	if h.files[poolFile("8.3", id)] != old || !has(h.removed, poolFile("8.2", id)) {
		t.Fatalf("geri alınmadı: %v", h.removed)
	}
	// a site that was already failing does not block the change
	h.http = []string{"500", "500"}
	if _, err := l.PHP("ornek.com", sites.PHPOp{Op: "set", Settings: &sites.PHPSettings{MemoryLimit: "300M"}}); err != nil {
		t.Fatalf("zaten bozuk site değişikliği engellememeli: %v", err)
	}
}

func TestPHPOnlyWordPress(t *testing.T) {
	l, h := newPHP()
	h.bkHost.wp, h.bkHost.app = false, true
	if _, err := l.PHP("ornek.com", sites.PHPOp{Op: "info"}); err == nil {
		t.Fatal("WordPress dışı reddedilmeli")
	}
}

func TestDeprovisionFindsMovedPool(t *testing.T) {
	l, h := newPHP()
	id := ident("ornek.com")
	h.files[poolFile("8.2", id)] = h.files[poolFile("8.3", id)]
	delete(h.files, poolFile("8.3", id))
	_ = l.Deprovision("ornek.com")
	if !has(h.removed, poolFile("8.2", id)) {
		t.Fatalf("taşınmış havuz silinmeli: %v", h.removed)
	}
}

func has(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
