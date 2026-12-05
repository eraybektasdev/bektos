package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

const (
	appsDir   = "/var/lib/bektos/apps" // root-only
	appsState = appsDir + "/state.json"
	appPrefix = "bektos-app-"
)

type appSt struct {
	Apps map[string]sites.AppInst // by instance id
}

func (l *Linux) appsLoad(ctx context.Context) appSt {
	st := appSt{Apps: map[string]sites.AppInst{}}
	if out, e := l.H.Run(ctx, "", "cat", "--", appsState); e == nil {
		_ = json.Unmarshal([]byte(out), &st)
	}
	if st.Apps == nil {
		st.Apps = map[string]sites.AppInst{}
	}
	return st
}

func (l *Linux) appsSave(ctx context.Context, st appSt) error {
	b, _ := json.Marshal(st)
	_, _ = l.H.Run(ctx, "", "install", "-d", "-m", "0700", appsDir)
	return l.H.WriteFile(appsState, b, 0o600)
}

func appID(slug, domain string) string {
	h := sha256.Sum256([]byte(domain))
	return slug + "-" + hex.EncodeToString(h[:])[:6]
}

func appVhost(id, domain string, port int) string {
	return domain + " {\n\t# bektOS app " + id + "\n\tencode zstd gzip\n\treverse_proxy 127.0.0.1:" + strconv.Itoa(port) + "\n}\n"
}

// appRunArgs is the whole `docker run` command line. Nothing in it comes from user input except the
// instance id and port, which the agent derives itself; the container is published on loopback only.
func appRunArgs(id string, a sites.AppDef, port int) []string {
	return []string{
		"run", "-d", "--name", appPrefix + id,
		"--restart", "unless-stopped",
		"--label", "bektos.app=" + a.Slug,
		"-p", "127.0.0.1:" + strconv.Itoa(port) + ":" + strconv.Itoa(a.Port),
		"-v", appPrefix + id + ":" + a.Volume,
		"--security-opt", "no-new-privileges",
		"--memory", "512m", "--pids-limit", "512",
		a.Image,
	}
}

// pickAppPort returns the first port in the panel range that no app, vhost or listener already uses.
func (l *Linux) pickAppPort(ctx context.Context, st appSt) (int, error) {
	used := map[int]bool{}
	for _, a := range st.Apps {
		used[a.Port] = true
	}
	if out, e := l.H.Run(ctx, "", "ss", "-ltnH"); e == nil {
		for _, line := range strings.Split(out, "\n") {
			f := strings.Fields(line)
			if len(f) >= 4 {
				if i := strings.LastIndex(f[3], ":"); i >= 0 {
					if p, e := strconv.Atoi(f[3][i+1:]); e == nil {
						used[p] = true
					}
				}
			}
		}
	}
	if out, e := l.H.Run(ctx, "", "grep", "-rhoE", `127\.0\.0\.1:[0-9]+`, caddyDir); e == nil {
		for _, m := range strings.Fields(out) {
			if p, e := strconv.Atoi(m[strings.LastIndex(m, ":")+1:]); e == nil {
				used[p] = true
			}
		}
	}
	for p := sites.PortMin; p <= sites.PortMax; p++ {
		if !used[p] {
			return p, nil
		}
	}
	return 0, fmt.Errorf("boş port kalmadı")
}

func (l *Linux) dockerReady(ctx context.Context) bool {
	_, e := l.H.Run(ctx, "", "docker", "version", "--format", "{{.Server.Version}}")
	return e == nil
}

func (l *Linux) appsRunning(ctx context.Context) map[string]bool {
	r := map[string]bool{}
	if out, e := l.H.Run(ctx, "", "docker", "ps", "--filter", "label=bektos.app", "--format", "{{.Names}}"); e == nil {
		for _, n := range strings.Fields(out) {
			r[strings.TrimPrefix(n, appPrefix)] = true
		}
	}
	return r
}

func (l *Linux) appsList(ctx context.Context, res *sites.AppResult) {
	res.Catalog = sites.AppCatalog()
	res.DockerInstalled = l.dockerReady(ctx)
	res.Installed = []sites.AppInst{}
	run := map[string]bool{}
	if res.DockerInstalled {
		run = l.appsRunning(ctx)
	}
	st := l.appsLoad(ctx)
	for id, a := range st.Apps {
		a.Running = run[id]
		res.Installed = append(res.Installed, a)
	}
	sort.Slice(res.Installed, func(i, j int) bool { return res.Installed[i].ID < res.Installed[j].ID })
}

// Apps runs the Docker app store: install a catalog app behind Caddy on its own domain, or manage an installed one.
func (l *Linux) Apps(op sites.AppOp) (res sites.AppResult, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ctx := context.Background()
	add := func(s string) { res.Steps = append(res.Steps, s) }
	run := func(n string, a ...string) error { _, e := l.H.Run(ctx, "", n, a...); return e }

	switch op.Op {
	case "list":
		l.appsList(ctx, &res)
		return res, nil
	case "install":
		def, ok := sites.AppBySlug(op.App)
		if !ok {
			return res, fmt.Errorf("bilinmeyen uygulama")
		}
		domain, e := sites.ValidateDomain(op.Domain)
		if e != nil {
			return res, e
		}
		caddyPath := caddyDir + "/" + domain + ".caddy"
		if run("test", "-e", caddyPath) == nil {
			return res, fmt.Errorf("%s için zaten bir site veya uygulama var", domain)
		}
		st := l.appsLoad(ctx)
		id := appID(def.Slug, domain)
		if _, dup := st.Apps[id]; dup {
			return res, fmt.Errorf("bu uygulama bu alan adında zaten kurulu")
		}
		if !l.dockerReady(ctx) {
			if e := run("env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "install", "-y", "--no-install-recommends", "docker.io"); e != nil {
				return res, fmt.Errorf("Docker kurulamadı: %s", shortErr(e))
			}
			_ = run("systemctl", "enable", "--now", "docker")
			if !l.dockerReady(ctx) {
				return res, fmt.Errorf("Docker kuruldu ama yanıt vermiyor")
			}
			add("Docker kuruldu")
		}
		port, e := l.pickAppPort(ctx, st)
		if e != nil {
			return res, e
		}
		var undo []func()
		fail := func(e error) (sites.AppResult, error) {
			for i := len(undo) - 1; i >= 0; i-- {
				undo[i]()
			}
			return res, e
		}
		if e := run("docker", "pull", def.Image); e != nil {
			return fail(fmt.Errorf("görüntü indirilemedi: %s", shortErr(e)))
		}
		add(def.Image + " indirildi")
		if e := run("docker", appRunArgs(id, def, port)...); e != nil {
			return fail(fmt.Errorf("konteyner başlatılamadı: %s", shortErr(e)))
		}
		undo = append(undo, func() { _ = run("docker", "rm", "-f", appPrefix+id); _ = run("docker", "volume", "rm", appPrefix+id) })
		add("konteyner 127.0.0.1:" + strconv.Itoa(port) + " üzerinde başlatıldı")
		conf := l.maybeWAF(ctx, l.maybeLog(ctx, appVhost(id, domain, port), domain), domain)
		if e := l.H.WriteFile(caddyPath, []byte(conf), 0o644); e != nil {
			return fail(e)
		}
		undo = append(undo, func() { _ = l.H.Remove(caddyPath); _ = run("systemctl", "reload", "caddy") })
		if e := run("caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"); e != nil {
			return fail(fmt.Errorf("Caddy yapılandırması geçersiz: %s", shortErr(e)))
		}
		if e := run("systemctl", "reload", "caddy"); e != nil {
			return fail(fmt.Errorf("Caddy yeniden yüklenemedi: %s", shortErr(e)))
		}
		add(domain + " için sanal host yazıldı, SSL otomatik istenir")
		st.Apps[id] = sites.AppInst{ID: id, App: def.Slug, Domain: domain, Port: port}
		if e := l.appsSave(ctx, st); e != nil {
			return fail(e)
		}
		steps := res.Steps
		l.appsList(ctx, &res)
		res.Steps = steps
		return res, nil
	case "start", "stop", "remove":
		if !sites.ValidAppID(op.ID) {
			return res, fmt.Errorf("geçersiz uygulama kimliği")
		}
		st := l.appsLoad(ctx)
		inst, ok := st.Apps[op.ID]
		if !ok {
			return res, fmt.Errorf("uygulama bulunamadı")
		}
		if op.Op != "remove" {
			if e := run("docker", op.Op, appPrefix+op.ID); e != nil {
				return res, fmt.Errorf("%s başarısız: %s", op.Op, shortErr(e))
			}
			add(op.ID + ": " + op.Op)
		} else {
			_ = run("docker", "rm", "-f", appPrefix+op.ID)
			_ = l.H.Remove(caddyDir + "/" + inst.Domain + ".caddy")
			_ = run("systemctl", "reload", "caddy")
			add("konteyner ve sanal host kaldırıldı")
			if op.Purge {
				_ = run("docker", "volume", "rm", appPrefix+op.ID)
				add("veri silindi")
			} else {
				add("veri korundu (volume " + appPrefix + op.ID + ")")
			}
			delete(st.Apps, op.ID)
			if e := l.appsSave(ctx, st); e != nil {
				return res, e
			}
		}
		steps := res.Steps
		l.appsList(ctx, &res)
		res.Steps = steps
		return res, nil
	}
	return res, fmt.Errorf("bilinmeyen işlem")
}
