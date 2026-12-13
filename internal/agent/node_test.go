package agent

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

func nodeReq() sites.Request {
	return sites.Request{Domain: "App.Ornek.com", Kind: "nextjs", Port: 20001,
		RepoURL: "https://github.com/ornek/app", Branch: "main",
		Env: map[string]string{"API_KEY": `a"b$c`, "DB": "x"}}
}

func TestProvisionNode(t *testing.T) {
	h := newFake()
	res, err := (&Linux{H: h}).Provision(nodeReq())
	if err != nil {
		t.Fatal(err)
	}
	id := ident("app.ornek.com")
	for _, want := range []string{"useradd", "git -c protocol.allow=never -c protocol.https.allow=always clone --depth 1 --branch main -- https://github.com/ornek/app",
		"npm --prefix", "run build --if-present", "ln -sfn", "systemctl enable --now bektos-app-" + id + ".service", "caddy validate", "systemctl reload caddy"} {
		if !h.has(want) {
			t.Errorf("komut eksik: %s", want)
		}
	}
	env := h.files["/srv/sites/app.ornek.com/.env"]
	if h.modes["/srv/sites/app.ornek.com/.env"] != 0o600 {
		t.Error(".env 0600 olmalı")
	}
	if !strings.HasSuffix(env, "PORT=20001\n") || !strings.Contains(env, `API_KEY="a\"b\$c"`) {
		t.Errorf(".env hatalı:\n%s", env)
	}
	unit := h.files["/etc/systemd/system/bektos-app-"+id+".service"]
	for _, w := range []string{"User=" + id, "NoNewPrivileges=true", "MemoryMax=1G", "ExecStart=/usr/bin/npm start", "ProtectSystem=strict"} {
		if !strings.Contains(unit, w) {
			t.Errorf("unit eksik: %s", w)
		}
	}
	if !strings.Contains(h.files["/etc/caddy/sites/app.ornek.com.caddy"], "reverse_proxy 127.0.0.1:20001") {
		t.Error("caddy reverse_proxy yok")
	}
	if len(res.Steps) < 6 {
		t.Errorf("adımlar eksik: %v", res.Steps)
	}
}

func TestNodeRejectsBadInput(t *testing.T) {
	l := &Linux{H: newFake()}
	bad := []func(*sites.Request){
		func(r *sites.Request) { r.RepoURL = "http://github.com/a/b" },
		func(r *sites.Request) { r.RepoURL = "https://user:pw@github.com/a/b" },
		func(r *sites.Request) { r.RepoURL = "ext::sh -c touch /tmp/x" },
		func(r *sites.Request) { r.RepoURL = "file:///etc" },
		func(r *sites.Request) { r.RepoURL = "https://github.com/a/b?x=1" },
		func(r *sites.Request) { r.Branch = "--upload-pack=evil" },
		func(r *sites.Request) { r.Port = 80 },
		func(r *sites.Request) { r.Env = map[string]string{"PORT": "1"} },
		func(r *sites.Request) { r.Env = map[string]string{"a b": "1"} },
		func(r *sites.Request) { r.Env = map[string]string{"A": "x\nB=1"} },
	}
	for i, m := range bad {
		r := nodeReq()
		m(&r)
		if _, err := l.Provision(r); err == nil {
			t.Errorf("durum %d reddedilmeliydi", i)
		}
		if _, err := l.Deploy(r); err == nil {
			t.Errorf("deploy durum %d reddedilmeliydi", i)
		}
	}
}

func TestProvisionNodeRollsBackOnUnhealthy(t *testing.T) {
	h := newFake()
	h.unhealthy = true
	if _, err := (&Linux{H: h}).Provision(nodeReq()); err == nil {
		t.Fatal("hata bekleniyordu")
	}
	if !h.has("userdel") || !h.has("disable --now") {
		t.Error("geri alma çalışmadı")
	}
}

func TestDeployRollsBackToPrevious(t *testing.T) {
	h := newFake()
	h.unhealthy = true
	h.prevLink = "/srv/sites/app.ornek.com/releases/20200101000000"
	r := nodeReq()
	r.Env = nil
	if _, err := (&Linux{H: h}).Deploy(r); err == nil || !strings.Contains(err.Error(), "önceki sürüme dönüldü") {
		t.Fatalf("geri dönüş hatası bekleniyordu: %v", err)
	}
	if !h.has("ln -sfn " + h.prevLink + " /srv/sites/app.ornek.com/current") {
		t.Error("önceki sürüme symlink geri alınmadı")
	}
	if _, ok := h.files["/srv/sites/app.ornek.com/.env"]; ok {
		t.Error("env nil iken .env yeniden yazılmamalı")
	}
}

func TestDeployPrunesOldReleases(t *testing.T) {
	h := newFake()
	if _, err := (&Linux{H: h}).Deploy(func() sites.Request { r := nodeReq(); r.Env = nil; return r }()); err != nil {
		t.Fatal(err)
	}
	if !h.has("rm -rf -- /srv/sites/app.ornek.com/releases/20200101000000") || h.has("rm -rf -- /srv/sites/app.ornek.com/releases/20200103000000") {
		t.Errorf("eski sürümler hatalı temizlendi: %v", h.cmds)
	}
}

// envHost answers `cat .env` as the site user with the app's current environment and records every write in command
// order, so a test can tell whether the old file was back in place before the old release was restarted.
type envHost struct {
	*fakeHost
	old string
}

func (h *envHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "runuser" && strings.Contains(strings.Join(args, " "), "cat -- /srv/sites/app.ornek.com/.env") {
		h.cmds = append(h.cmds, name+" "+strings.Join(args, " "))
		h.stdins = append(h.stdins, stdin)
		return strings.TrimSpace(h.old), nil
	}
	return h.fakeHost.Run(ctx, stdin, name, args...)
}

func (h *envHost) WriteFile(p string, d []byte, m os.FileMode) error {
	if strings.HasSuffix(p, "/.env") {
		h.cmds = append(h.cmds, "WRITE "+p+" "+string(d))
		h.stdins = append(h.stdins, "")
	}
	return h.fakeHost.WriteFile(p, d, m)
}

func newEnvHost(old string) *envHost {
	h := &envHost{fakeHost: newFake(), old: old}
	h.prevLink = "/srv/sites/app.ornek.com/releases/20200101000000"
	return h
}

const oldEnvFile = "DATABASE_URL=\"postgres://good\"\nPORT=20001\n"

// A deploy that sends new variables and does not come up must leave the previous release running with its OLD .env:
// the unit reads that file, so the rollback restart has to see it restored.
func TestDeployRestoresEnvBeforeRollbackRestart(t *testing.T) {
	h := newEnvHost(oldEnvFile)
	h.unhealthy = true
	r := nodeReq()
	r.Env = map[string]string{"DATABASE_URL": "postgres://broken"}
	if _, err := (&Linux{H: h}).Deploy(r); err == nil || !strings.Contains(err.Error(), "önceki sürüme dönüldü") {
		t.Fatalf("geri dönüş hatası bekleniyordu: %v", err)
	}
	var writes []int
	lastRestart := -1
	for i, c := range h.cmds {
		if strings.HasPrefix(c, "WRITE ") {
			writes = append(writes, i)
		}
		if strings.HasPrefix(c, "systemctl restart") {
			lastRestart = i
		}
	}
	if len(writes) != 2 || !strings.Contains(h.cmds[writes[0]], "postgres://broken") || h.cmds[writes[1]] != "WRITE /srv/sites/app.ornek.com/.env "+oldEnvFile {
		t.Fatalf("yeni ortam yazılıp eskisi geri konmalı: %q", h.cmds)
	}
	if lastRestart < 0 || writes[1] > lastRestart {
		t.Fatalf("eski .env, önceki sürüm yeniden başlatılmadan ÖNCE geri konmalı (yazma=%d restart=%d)", writes[1], lastRestart)
	}
	if got := h.files["/srv/sites/app.ornek.com/.env"]; got != oldEnvFile {
		t.Fatalf("son .env: %q", got)
	}
}

// A build failure must not touch .env at all (it used to be overwritten before the build and never put back).
func TestDeployBuildFailureLeavesEnvAlone(t *testing.T) {
	h := newEnvHost(oldEnvFile)
	h.failOn = "run build"
	r := nodeReq()
	r.Env = map[string]string{"DATABASE_URL": "postgres://broken"}
	if _, err := (&Linux{H: h}).Deploy(r); err == nil {
		t.Fatal("hata bekleniyordu")
	}
	for _, c := range h.cmds {
		if strings.HasPrefix(c, "WRITE ") && strings.Contains(c, "broken") {
			t.Fatalf("derleme başarısızken .env yeniden yazılmamalı: %s", c)
		}
	}
	if _, ok := h.files["/srv/sites/app.ornek.com/.env"]; ok && h.files["/srv/sites/app.ornek.com/.env"] != oldEnvFile {
		t.Fatalf(".env değişti: %q", h.files["/srv/sites/app.ornek.com/.env"])
	}
}

// A healthy deploy keeps the new variables.
func TestDeployKeepsNewEnvOnSuccess(t *testing.T) {
	h := newEnvHost(oldEnvFile)
	r := nodeReq()
	r.Env = map[string]string{"DATABASE_URL": "postgres://new"}
	if _, err := (&Linux{H: h}).Deploy(r); err != nil {
		t.Fatal(err)
	}
	if got := h.files["/srv/sites/app.ornek.com/.env"]; !strings.Contains(got, "postgres://new") || strings.Contains(got, "good") {
		t.Fatalf(".env: %q", got)
	}
}
