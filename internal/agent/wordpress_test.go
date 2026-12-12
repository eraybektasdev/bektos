package agent

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

type fakeHost struct {
	cmds      []string // "name arg arg"
	stdins    []string
	files     map[string]string
	modes     map[string]os.FileMode
	removed   []string
	failOn    string // substring of command that should fail
	unhealthy bool   // health check returns 000
	prevLink  string // output of readlink
	static    bool   // the site under test is a static site
}

func newFake() *fakeHost {
	return &fakeHost{files: map[string]string{}, modes: map[string]os.FileMode{}}
}

func (f *fakeHost) Run(_ context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	f.cmds = append(f.cmds, c)
	f.stdins = append(f.stdins, stdin)
	if f.failOn != "" && strings.Contains(c, f.failOn) {
		return "", errors.New("boom")
	}
	if name == "test" && strings.Contains(c, ".bektos-static") && !f.static {
		return "", errors.New("not a static site")
	}
	switch name {
	case "php":
		return "8.3", nil
	case "curl":
		if strings.Contains(c, "http_code") {
			if f.unhealthy {
				return "000", nil
			}
			return "200", nil
		}
		return "define('AUTH_KEY','x');", nil
	case "readlink":
		return f.prevLink, nil
	case "mktemp": // like the real tool: the template with its X run filled in
		if len(args) > 0 {
			return strings.Replace(args[len(args)-1], "XXXXXX", "Ab12Cd", 1), nil
		}
	case "ls":
		return "20200101000000 20200102000000 20200103000000 20200104000000 notes.txt", nil
	}
	return "", nil
}
func (f *fakeHost) WriteFile(p string, d []byte, m os.FileMode) error {
	f.files[p] = string(d)
	f.modes[p] = m
	return nil
}
func (f *fakeHost) Remove(p string) error { f.removed = append(f.removed, p); return nil }

func (f *fakeHost) has(sub string) bool {
	for _, c := range f.cmds {
		if strings.Contains(c, sub) {
			return true
		}
	}
	return false
}

func TestProvisionWordPress(t *testing.T) {
	h := newFake()
	l := &Linux{H: h}
	res, err := l.Provision(sites.Request{Domain: "Blog.Ornek.com", Kind: "wordpress", AdminEmail: "a@ornek.com"})
	if err != nil {
		t.Fatal(err)
	}
	id := ident("blog.ornek.com")
	for _, want := range []string{"useradd", "setfacl", "wp core download", "wp core install", "caddy validate", "systemctl reload caddy", "systemctl reload php8.3-fpm"} {
		if !h.has(want) {
			t.Errorf("komut eksik: %s", want)
		}
	}
	pw := res.Credentials["password"]
	if len(pw) < 16 {
		t.Fatal("yönetici parolası üretilmedi")
	}
	for _, c := range h.cmds {
		if strings.Contains(c, pw) {
			t.Fatalf("parola komut satırında görünüyor: %s", c)
		}
	}
	// db parolası da argv'de olmamalı; wp-config içinde 0640 dosyada olmalı
	if !strings.Contains(h.files["/srv/sites/blog.ornek.com/public/wp-config.php"], "DB_NAME', '"+id) {
		t.Error("wp-config.php yazılmadı")
	}
	caddy := h.files["/etc/caddy/sites/blog.ornek.com.caddy"]
	if !strings.Contains(caddy, "php_fastcgi unix//run/php/"+id+".sock") || !strings.Contains(caddy, "redir https://blog.ornek.com") {
		t.Errorf("caddy yapılandırması hatalı:\n%s", caddy)
	}
	if !strings.Contains(h.files["/etc/php/8.3/fpm/pool.d/"+id+".conf"], "open_basedir") {
		t.Error("php havuzu open_basedir içermiyor")
	}
}

func TestProvisionRollsBack(t *testing.T) {
	h := newFake()
	h.failOn = "wp core install"
	l := &Linux{H: h}
	if _, err := l.Provision(sites.Request{Domain: "ornek.com", Kind: "wordpress", AdminEmail: "a@ornek.com"}); err == nil {
		t.Fatal("hata bekleniyordu")
	}
	if !h.has("userdel") || !h.has("DROP DATABASE") && !strings.Contains(strings.Join(h.stdins, ""), "DROP DATABASE") {
		t.Error("geri alma çalışmadı")
	}
	if len(h.removed) < 2 {
		t.Errorf("config dosyaları silinmedi: %v", h.removed)
	}
}

func TestRejectsBadInput(t *testing.T) {
	l := &Linux{H: newFake()}
	for _, d := range []string{"../etc", "a b.com", "x.com; rm -rf /", "bir"} {
		if _, err := l.Provision(sites.Request{Domain: d, Kind: "wordpress", AdminEmail: "a@b.com"}); err == nil {
			t.Errorf("%q reddedilmeliydi", d)
		}
		if err := l.Deprovision(d); err == nil {
			t.Errorf("deprovision %q reddedilmeliydi", d)
		}
	}
	if _, err := l.Provision(sites.Request{Domain: "ok.com", Kind: "wordpress", AdminEmail: "bad"}); err == nil {
		t.Error("kötü e-posta reddedilmeliydi")
	}
}

func TestDeprovision(t *testing.T) {
	h := newFake()
	if err := (&Linux{H: h}).Deprovision("ornek.com"); err != nil {
		t.Fatal(err)
	}
	if !h.has("userdel --remove "+ident("ornek.com")) || !h.has("pkill") {
		t.Error("kullanıcı silinmedi")
	}
}
