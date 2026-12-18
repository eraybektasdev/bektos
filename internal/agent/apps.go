package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/crypto/bcrypt"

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

// appsLoad reads the app records. A missing file is an empty list (first install); an unreadable or corrupt file is an
// ERROR: returning an empty list instead made the next install/remove save over (and so erase) every record while the
// containers kept running, unowned.
func (l *Linux) appsLoad(ctx context.Context) (appSt, error) {
	st := appSt{Apps: map[string]sites.AppInst{}}
	if _, e := l.H.Run(ctx, "", "test", "-e", appsState); e != nil {
		return st, nil
	}
	out, e := l.H.Run(ctx, "", "cat", "--", appsState)
	if e != nil {
		return st, fmt.Errorf("uygulama kayıtları okunamadı (hiçbir şey değiştirilmedi): %s", shortErr(e))
	}
	if strings.TrimSpace(out) != "" {
		if e := json.Unmarshal([]byte(out), &st); e != nil {
			return appSt{Apps: map[string]sites.AppInst{}}, fmt.Errorf("uygulama kayıt dosyası bozuk (%s): elle düzeltilmeden değiştirilmez", appsState)
		}
	}
	if st.Apps == nil {
		st.Apps = map[string]sites.AppInst{}
	}
	return st, nil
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

// appGateUser is the basic_auth user of the first-setup gate.
const appGateUser = "bektos"

// appVhost writes the app's public vhost. With a non-empty gateHash the whole site sits behind basic_auth:
// every catalog app lets whoever reaches it first create the admin account (or sign up), and the certificate
// is public in Certificate Transparency logs within minutes, so the vhost must not be open before the owner
// has finished the first setup.
func appVhost(id, domain string, port int, gateHash string) string {
	gate := ""
	if gateHash != "" {
		gate = "\tbasic_auth {\n\t\t" + appGateUser + " " + gateHash + "\n\t}\n"
	}
	return domain + " {\n\t# bektOS app " + id + "\n" + gate + "\tencode zstd gzip\n\treverse_proxy 127.0.0.1:" + strconv.Itoa(port) + "\n}\n"
}

// withAppGate puts a basic_auth block into an existing app vhost (right after the site address line); false when the
// file does not look like one appVhost writes or already has a basic_auth.
func withAppGate(conf, gateHash string) (string, bool) {
	if strings.Contains(conf, "basic_auth") {
		return "", false
	}
	i := strings.Index(conf, " {\n")
	if i < 0 {
		return "", false
	}
	i += len(" {\n")
	return conf[:i] + "\tbasic_auth {\n\t\t" + appGateUser + " " + gateHash + "\n\t}\n" + conf[i:], true
}

// newAppGate returns a random gate password and its bcrypt hash.
func newAppGate() (pass, hash string, err error) {
	b := make([]byte, 18)
	if _, err = rand.Read(b); err != nil {
		return "", "", err
	}
	pass = base64.RawURLEncoding.EncodeToString(b)
	h, err := bcrypt.GenerateFromPassword([]byte(pass), 10)
	if err != nil {
		return "", "", err
	}
	return pass, string(h), nil
}

// withoutAppGate drops the basic_auth block appVhost wrote; every other line (WAF/log imports) stays.
func withoutAppGate(conf string) string {
	i := strings.Index(conf, "\tbasic_auth {\n")
	if i < 0 {
		return conf
	}
	j := strings.Index(conf[i:], "\n\t}\n")
	if j < 0 {
		return conf
	}
	return conf[:i] + conf[i+j+len("\n\t}\n"):]
}

// appCPUCount is the number of CPUs the host has (a variable so tests can play a one-vCPU server).
var appCPUCount = runtime.NumCPU

// appCPUs is the --cpus value: at most 2, never more than the host has. `docker run --cpus 2` on a single-vCPU server
// is refused by the daemon ("Range of CPUs is from 0.01 to 1.00"), so every install would fail there.
func appCPUs() string {
	n := appCPUCount()
	if n < 1 {
		n = 1
	}
	if n > 2 {
		n = 2
	}
	return strconv.Itoa(n)
}

// appRunArgs is the whole `docker run` command line. Nothing in it comes from user input except the
// instance id and port, which the agent derives itself; the container is published on loopback only.
// Capabilities: everything is dropped except the few the images' entrypoints need to chown the data volume,
// switch to their service user and bind the port (no SYS_ADMIN, NET_RAW, MKNOD, SYS_CHROOT, SETFCAP ...).
// --read-only is not used: the images write outside their volume and it cannot be checked without a real Docker.
func appRunArgs(id string, a sites.AppDef, port int) []string {
	return []string{
		"run", "-d", "--name", appPrefix + id,
		"--restart", "unless-stopped",
		"--label", "bektos.app=" + a.Slug,
		"-p", "127.0.0.1:" + strconv.Itoa(port) + ":" + strconv.Itoa(a.Port),
		"-v", appPrefix + id + ":" + a.Volume,
		"--security-opt", "no-new-privileges",
		"--cap-drop", "ALL",
		"--cap-add", "CHOWN", "--cap-add", "DAC_OVERRIDE", "--cap-add", "FOWNER", "--cap-add", "KILL",
		"--cap-add", "SETGID", "--cap-add", "SETUID", "--cap-add", "NET_BIND_SERVICE",
		"--memory", "512m", "--pids-limit", "512", "--cpus", appCPUs(),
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

// pullHint: Debian 12'nin docker.io paketi (20.10) zstd sıkıştırmalı katmanları açamaz ("invalid tar header"); n8n gibi
// yeni görüntüler bu yüzden inmez. Hatanın nedenini söyleyen bir ipucu ekler (başka hatalarda boş).
func pullHint(e error) string {
	if e != nil && strings.Contains(e.Error(), "invalid tar header") {
		return " (İpucu: Docker sürümü eski olabilir, Debian 12'deki docker.io 20.10 yeni görüntülerin katmanlarını açamaz; Docker'ı güncelleyin ya da Ubuntu 24.04 kullanın)"
	}
	return ""
}

// ensureAppArmor: Debian 12'de docker.io "--no-install-recommends" ile kurulunca (ya da elle, öneriler kapalıyken) apparmor
// paketi gelmez; çekirdekte AppArmor açık olduğundan Docker her konteyneri "AppArmor enabled on system but the docker-default
// profile could not be loaded" diye reddeder. Docker AppArmor'u açık sayıyor ama apparmor_parser yoksa paketi kurar ve
// profili yüklemesi için Docker'ı yeniden başlatır (bu durumda zaten hiçbir konteyner çalışamazdı).
func (l *Linux) ensureAppArmor(ctx context.Context) error {
	out, _ := l.H.Run(ctx, "", "docker", "info", "--format", "{{.SecurityOptions}}")
	if !strings.Contains(out, "apparmor") {
		return nil
	}
	if _, e := l.H.Run(ctx, "", "sh", "-c", "command -v apparmor_parser"); e == nil {
		return nil
	}
	if _, e := l.H.Run(ctx, "", "env", "DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_SUSPEND=1", "apt-get", "-o", "DPkg::Lock::Timeout=120",
		"install", "-y", "--no-install-recommends", "apparmor"); e != nil {
		return fmt.Errorf("AppArmor kurulamadı (Docker konteynerleri bunsuz başlamaz): %s", shortErr(e))
	}
	if _, e := l.H.Run(ctx, "", "systemctl", "restart", "docker"); e != nil {
		return fmt.Errorf("Docker yeniden başlatılamadı: %s", shortErr(e))
	}
	return nil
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

func (l *Linux) appsList(ctx context.Context, res *sites.AppResult) error {
	res.Catalog = sites.AppCatalog()
	res.DockerInstalled = l.dockerReady(ctx)
	res.Installed = []sites.AppInst{}
	run := map[string]bool{}
	if res.DockerInstalled {
		run = l.appsRunning(ctx)
	}
	st, err := l.appsLoad(ctx)
	if err != nil {
		return err
	}
	for id, a := range st.Apps {
		a.Running = run[id]
		res.Installed = append(res.Installed, a)
	}
	sort.Slice(res.Installed, func(i, j int) bool { return res.Installed[i].ID < res.Installed[j].ID })
	return nil
}

// appPrePull downloads the image of an install BEFORE the agent lock is taken: a pull takes minutes on a slow link (the
// command's own 10 minute ceiling applies) and used to hold l.mu all along, so every other site operation waited. The
// locked install pulls again afterwards, which only checks the layers (nothing is downloaded twice). It never decides
// anything: whenever the install would be refused anyway (bad input, name taken, damaged records, Docker missing) it does
// nothing and leaves the refusal to the locked path.
func (l *Linux) appPrePull(op sites.AppOp) error {
	def, ok := sites.AppBySlug(op.App)
	if !ok {
		return nil
	}
	domain, e := sites.ValidateDomain(op.Domain)
	if e != nil {
		return nil
	}
	ctx := context.Background()
	pull := func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		if _, e := l.H.Run(ctx, "", "test", "-e", caddyDir+"/"+domain+".caddy"); e == nil {
			return false
		}
		st, e := l.appsLoad(ctx)
		if e != nil {
			return false
		}
		if _, dup := st.Apps[appID(def.Slug, domain)]; dup {
			return false
		}
		return l.dockerReady(ctx)
	}()
	if !pull {
		return nil
	}
	if _, e := l.H.Run(ctx, "", "docker", "pull", def.Image); e != nil {
		return fmt.Errorf("görüntü indirilemedi: %s%s", shortErr(e), pullHint(e))
	}
	return nil
}

// Apps runs the Docker app store: install a catalog app behind Caddy on its own domain, or manage an installed one.
func (l *Linux) Apps(op sites.AppOp) (res sites.AppResult, err error) {
	if op.Op == "install" {
		if err = l.appPrePull(op); err != nil {
			return res, err
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	ctx := context.Background()
	add := func(s string) { res.Steps = append(res.Steps, s) }
	run := func(n string, a ...string) error { _, e := l.H.Run(ctx, "", n, a...); return e }

	switch op.Op {
	case "list":
		if err = l.appsList(ctx, &res); err != nil {
			return res, err
		}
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
		st, e := l.appsLoad(ctx)
		if e != nil {
			return res, e
		}
		id := appID(def.Slug, domain)
		if _, dup := st.Apps[id]; dup {
			return res, fmt.Errorf("bu uygulama bu alan adında zaten kurulu")
		}
		if !l.dockerReady(ctx) {
			if rhelFamily {
				return res, rhelUnsupported("Docker uygulama mağazası")
			}
			if e := run("env", "DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_SUSPEND=1", "apt-get", "-o", "DPkg::Lock::Timeout=120", "install", "-y", "--no-install-recommends", "docker.io", "apparmor"); e != nil {
				return res, fmt.Errorf("Docker kurulamadı: %s", shortErr(e))
			}
			_ = run("systemctl", "enable", "--now", "docker")
			if !l.dockerReady(ctx) {
				return res, fmt.Errorf("Docker kuruldu ama yanıt vermiyor")
			}
			add("Docker kuruldu")
		}
		if e := l.ensureAppArmor(ctx); e != nil {
			return res, e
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
			return fail(fmt.Errorf("görüntü indirilemedi: %s%s", shortErr(e), pullHint(e)))
		}
		add(def.Image + " indirildi")
		// A volume that already exists holds data kept by an earlier "remove" (no purge): a failed install must not delete it.
		volExisted := run("docker", "volume", "inspect", appPrefix+id) == nil
		// registered BEFORE docker run: a run that fails after creating the container (port bind error: it stays in
		// "Created") used to be left behind and made every retry fail with "name already in use"
		undo = append(undo, func() {
			_ = run("docker", "rm", "-f", appPrefix+id)
			if !volExisted {
				_ = run("docker", "volume", "rm", appPrefix+id)
			}
		})
		if e := run("docker", appRunArgs(id, def, port)...); e != nil {
			return fail(fmt.Errorf("konteyner başlatılamadı: %s", shortErr(e)))
		}
		add("konteyner 127.0.0.1:" + strconv.Itoa(port) + " üzerinde başlatıldı")
		gatePass, gateHash, e := newAppGate()
		if e != nil {
			return fail(fmt.Errorf("giriş parolası üretilemedi: %s", shortErr(e)))
		}
		conf := l.maybeWAF(ctx, l.maybeLog(ctx, appVhost(id, domain, port, gateHash), domain), domain)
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
		add("İlk kurulumu siz tamamlayana kadar site parola kapısının arkasında: kullanıcı " + appGateUser + ". İlk hesabı oluşturunca Uygulamalar sayfasından kapıyı açın.")
		st.Apps[id] = sites.AppInst{ID: id, App: def.Slug, Domain: domain, Port: port, Gated: true, Hardened: true}
		if e := l.appsSave(ctx, st); e != nil {
			return fail(e)
		}
		steps := res.Steps
		_ = l.appsList(ctx, &res) // the install itself is done and recorded; a list error must not hide the gate password
		res.Steps = steps
		res.GateUser, res.GatePass = appGateUser, gatePass
		return res, nil
	case "open":
		if !sites.ValidAppID(op.ID) {
			return res, fmt.Errorf("geçersiz uygulama kimliği")
		}
		st, e := l.appsLoad(ctx)
		if e != nil {
			return res, e
		}
		inst, ok := st.Apps[op.ID]
		if !ok {
			return res, fmt.Errorf("uygulama bulunamadı")
		}
		if !inst.Gated {
			return res, fmt.Errorf("uygulama zaten parola kapısı olmadan yayında")
		}
		caddyPath := caddyDir + "/" + inst.Domain + ".caddy"
		old, e := l.H.Run(ctx, "", "cat", "--", caddyPath)
		if e != nil {
			return res, fmt.Errorf("sanal host okunamadı: %s", shortErr(e))
		}
		if e := l.H.WriteFile(caddyPath, []byte(withoutAppGate(old)), 0o644); e != nil {
			return res, e
		}
		restore := func() {
			_ = l.H.WriteFile(caddyPath, []byte(withNewline(old)), 0o644)
			_ = run("systemctl", "reload", "caddy")
		}
		if e := run("caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"); e != nil {
			restore()
			return res, fmt.Errorf("Caddy yapılandırması geçersiz: %s", shortErr(e))
		}
		if e := run("systemctl", "reload", "caddy"); e != nil {
			restore()
			return res, fmt.Errorf("Caddy yeniden yüklenemedi: %s", shortErr(e))
		}
		inst.Gated = false
		st.Apps[op.ID] = inst
		if e := l.appsSave(ctx, st); e != nil {
			restore()
			return res, e
		}
		add(inst.Domain + ": parola kapısı kaldırıldı, uygulama herkese açık")
		steps := res.Steps
		_ = l.appsList(ctx, &res)
		res.Steps = steps
		return res, nil
	case "gate":
		// For apps installed before the first-setup gate existed (and for re-closing an opened one): put the vhost behind
		// basic_auth again. The login is returned once, exactly like at install.
		if !sites.ValidAppID(op.ID) {
			return res, fmt.Errorf("geçersiz uygulama kimliği")
		}
		st, e := l.appsLoad(ctx)
		if e != nil {
			return res, e
		}
		inst, ok := st.Apps[op.ID]
		if !ok {
			return res, fmt.Errorf("uygulama bulunamadı")
		}
		if inst.Gated {
			return res, fmt.Errorf("uygulama zaten parola kapısında")
		}
		caddyPath := caddyDir + "/" + inst.Domain + ".caddy"
		old, e := l.H.Run(ctx, "", "cat", "--", caddyPath)
		if e != nil {
			return res, fmt.Errorf("sanal host okunamadı: %s", shortErr(e))
		}
		gatePass, gateHash, e := newAppGate()
		if e != nil {
			return res, fmt.Errorf("giriş parolası üretilemedi: %s", shortErr(e))
		}
		conf, ok := withAppGate(old, gateHash)
		if !ok {
			return res, fmt.Errorf("sanal host beklenen biçimde değil ya da zaten bir parola korumasında; elle kontrol edin")
		}
		if e := l.H.WriteFile(caddyPath, []byte(conf), 0o644); e != nil {
			return res, e
		}
		restore := func() {
			_ = l.H.WriteFile(caddyPath, []byte(withNewline(old)), 0o644)
			_ = run("systemctl", "reload", "caddy")
		}
		if e := run("caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"); e != nil {
			restore()
			return res, fmt.Errorf("Caddy yapılandırması geçersiz: %s", shortErr(e))
		}
		if e := run("systemctl", "reload", "caddy"); e != nil {
			restore()
			return res, fmt.Errorf("Caddy yeniden yüklenemedi: %s", shortErr(e))
		}
		inst.Gated = true
		st.Apps[op.ID] = inst
		if e := l.appsSave(ctx, st); e != nil {
			restore()
			return res, e
		}
		add(inst.Domain + ": parola kapısı kondu (kullanıcı " + appGateUser + "); parola yalnızca şimdi gösterilir")
		steps := res.Steps
		_ = l.appsList(ctx, &res)
		res.Steps = steps
		res.GateUser, res.GatePass = appGateUser, gatePass
		return res, nil
	case "start", "stop", "remove":
		if !sites.ValidAppID(op.ID) {
			return res, fmt.Errorf("geçersiz uygulama kimliği")
		}
		st, e := l.appsLoad(ctx)
		if e != nil {
			return res, e
		}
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
			// The record is dropped only when the container is really gone: with a failing `docker rm -f` (daemon busy)
			// the container used to keep running and holding its port, unlisted and impossible to remove from the panel.
			if e := run("docker", "rm", "-f", appPrefix+op.ID); e != nil {
				return res, fmt.Errorf("konteyner kaldırılamadı, kayıt korundu (yeniden deneyin): %s", shortErr(e))
			}
			add("konteyner kaldırıldı")
			if e := l.H.Remove(caddyDir + "/" + inst.Domain + ".caddy"); e != nil {
				add("UYARI: sanal host dosyası silinemedi: " + shortErr(e))
			} else if e := run("systemctl", "reload", "caddy"); e != nil {
				add("UYARI: Caddy yeniden yüklenemedi: " + shortErr(e))
			} else {
				add("sanal host kaldırıldı")
			}
			if op.Purge {
				if e := run("docker", "volume", "rm", appPrefix+op.ID); e != nil {
					add("UYARI: veri silinemedi (volume " + appPrefix + op.ID + "): " + shortErr(e))
				} else {
					add("veri silindi")
				}
			} else {
				add("veri korundu (volume " + appPrefix + op.ID + ")")
			}
			delete(st.Apps, op.ID)
			if e := l.appsSave(ctx, st); e != nil {
				return res, e
			}
		}
		steps := res.Steps
		_ = l.appsList(ctx, &res)
		res.Steps = steps
		return res, nil
	}
	return res, fmt.Errorf("bilinmeyen işlem")
}
