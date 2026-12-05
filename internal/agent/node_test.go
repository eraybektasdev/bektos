package agent

import (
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
