package agent

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

const keepReleases = 3

func unitName(id string) string { return "bektos-app-" + id + ".service" }

// provisionNode creates the user, service and proxy for a Node.js/Next.js app and deploys it.
func (l *Linux) provisionNode(req sites.Request) (res sites.Result, err error) {
	domain, err := validateNodeReq(&req)
	if err != nil {
		return res, err
	}
	defer l.lockSite(domain)()

	ctx := context.Background()
	id := ident(domain)
	home := sitesRoot + "/" + domain
	unit := unitName(id)
	unitPath := "/etc/systemd/system/" + unit
	caddyPath := caddyDir + "/" + domain + ".caddy"

	var undo []func()
	step := func(msg string, f func() error) error {
		if e := f(); e != nil {
			return fmt.Errorf("%s: %w", msg, e)
		}
		res.Steps = append(res.Steps, msg)
		return nil
	}
	defer func() {
		if err != nil {
			for i := len(undo) - 1; i >= 0; i-- {
				undo[i]()
			}
			res = sites.Result{}
		}
	}()
	run := func(stdin, name string, args ...string) error {
		_, e := l.H.Run(ctx, stdin, name, args...)
		return e
	}

	if err = step("sistem kullanıcısı ve dizinler oluşturuldu", func() error {
		if e := run("", "useradd", "--create-home", "--home-dir", home, "--shell", "/usr/sbin/nologin", id); e != nil {
			return e
		}
		undo = append(undo, func() { _ = run("", "userdel", "--remove", id) })
		for _, d := range []string{home, home + "/releases"} {
			if e := run("", "install", "-d", "-o", id, "-g", id, "-m", "0750", d); e != nil {
				return e
			}
		}
		return nil
	}); err != nil {
		return
	}

	if err = step("ortam değişkenleri yazıldı (0600)", func() error {
		return l.writeEnv(ctx, id, home, req.Port, req.Env)
	}); err != nil {
		return
	}

	if err = step("systemd servisi oluşturuldu", func() error {
		if e := l.H.WriteFile(unitPath, []byte(appUnit(domain, id, home)), 0o644); e != nil {
			return e
		}
		undo = append(undo, func() {
			_ = run("", "systemctl", "disable", "--now", unit)
			_ = l.H.Remove(unitPath)
			_ = run("", "systemctl", "daemon-reload")
		})
		return run("", "systemctl", "daemon-reload")
	}); err != nil {
		return
	}

	if err = l.release(ctx, &res, req, id, home, unit, true); err != nil {
		return
	}

	if err = step("Caddy yapılandırması yazıldı, SSL otomatik alınacak", func() error {
		if e := l.H.WriteFile(caddyPath, []byte(l.maybeWAF(ctx, appCaddyConf(domain, req.Port), domain)), 0o644); e != nil {
			return e
		}
		undo = append(undo, func() { _ = l.H.Remove(caddyPath); _ = run("", "systemctl", "reload", "caddy") })
		if e := run("", "caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"); e != nil {
			return e
		}
		return run("", "systemctl", "reload", "caddy")
	}); err != nil {
		return
	}
	l.recordSiteKind(ctx, domain, "app")
	return res, nil
}

// Deploy builds a new release of an existing app and switches to it (rolls back on failure).
func (l *Linux) Deploy(req sites.Request) (res sites.Result, err error) {
	domain, err := validateNodeReq(&req)
	if err != nil {
		return res, err
	}
	defer l.lockSite(domain)()
	ctx := context.Background()
	id := ident(domain)
	home := sitesRoot + "/" + domain
	if err = l.guardSuspended(ctx, domain); err != nil {
		return res, err
	}
	// req.Env (when set) is written by release itself, right before the switch, and put back if the deploy fails
	if err = l.release(ctx, &res, req, id, home, unitName(id), false); err != nil {
		return sites.Result{}, err
	}
	return res, nil
}

// Logs returns the app's recent service log.
func (l *Linux) Logs(domain string) (string, error) {
	domain, err := sites.ValidateDomain(domain)
	if err != nil {
		return "", err
	}
	return l.H.Run(context.Background(), "", "journalctl", "-u", unitName(ident(domain)), "-n", "200", "--no-pager", "-o", "short-iso")
}

func validateNodeReq(req *sites.Request) (string, error) {
	domain, err := sites.ValidateDomain(req.Domain) // the agent never trusts its caller
	if err != nil {
		return "", err
	}
	if req.Branch == "" {
		req.Branch = "main"
	}
	if err := sites.ValidateRepoURL(req.RepoURL); err != nil {
		return "", err
	}
	if err := sites.ValidateBranch(req.Branch); err != nil {
		return "", err
	}
	if req.Port < sites.PortMin || req.Port > sites.PortMax {
		return "", fmt.Errorf("geçersiz port")
	}
	if err := sites.ValidateEnv(req.Env); err != nil {
		return "", err
	}
	return domain, nil
}

func (l *Linux) writeEnv(ctx context.Context, id, home string, port int, env map[string]string) error {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		v := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`).Replace(env[k])
		fmt.Fprintf(&b, "%s=\"%s\"\n", k, v)
	}
	fmt.Fprintf(&b, "PORT=%d\n", port) // last: always wins
	path := home + "/.env"
	// home belongs to the site user (their code can plant links there): write without following any
	return l.writeOwned(ctx, home, path, []byte(b.String()), 0o600, id)
}

// release clones, builds and activates a new release. first=true enables the unit.
func (l *Linux) release(ctx context.Context, res *sites.Result, req sites.Request, id, home, unit string, first bool) (err error) {
	ts := time.Now().UTC().Format("20060102150405")
	dir := home + "/releases/" + ts
	cur := home + "/current"
	userRun := func(args ...string) (string, error) {
		a := append([]string{"-u", id, "--", "env", "HOME=" + home, "npm_config_cache=" + home + "/.npm",
			"NEXT_TELEMETRY_DISABLED=1", "CI=1"}, args...)
		return l.H.Run(ctx, "", "runuser", a...)
	}
	add := func(m string) { res.Steps = append(res.Steps, m) }
	fail := func(m string, e error) error { return fmt.Errorf("%s: %w", m, e) }

	previous, _ := l.H.Run(ctx, "", "readlink", cur) // empty on first deploy
	// The new environment replaces <home>/.env only after the build, and the old file is put back whenever the deploy
	// fails, before the previous release is restarted (the unit reads that file: restarting it with the new, possibly
	// broken, variables would leave the rollback as broken as the deploy).
	restoreEnv := func() {}
	defer func() {
		if err != nil { // never leave a half-built release around
			_, _ = l.H.Run(ctx, "", "rm", "-rf", "--", dir)
			restoreEnv()
		}
	}()
	rollback := func() {
		restoreEnv()
		l.rollback(ctx, id, previous, cur, unit)
	}

	if _, e := userRun("git", "-c", "protocol.allow=never", "-c", "protocol.https.allow=always",
		"clone", "--depth", "1", "--branch", req.Branch, "--", req.RepoURL, dir); e != nil {
		return fail("depo indirilemedi", e)
	}
	add("kaynak kod indirildi (" + req.Branch + ")")

	install := "ci"
	if _, e := userRun("test", "-f", dir+"/package-lock.json"); e != nil {
		install = "install"
	}
	if _, e := userRun("npm", "--prefix", dir, install, "--no-audit", "--no-fund"); e != nil {
		return fail("npm "+install+" başarısız", e)
	}
	add("bağımlılıklar kuruldu")
	if _, e := userRun("npm", "--prefix", dir, "run", "build", "--if-present"); e != nil {
		return fail("derleme başarısız", e)
	}
	add("derleme tamamlandı")

	if !first && req.Env != nil {
		envPath := home + "/.env"
		old, oldErr := l.readAsSite(ctx, id, envPath)
		if e := l.writeEnv(ctx, id, home, req.Port, req.Env); e != nil {
			restoreEnv = func() { l.restoreEnvFile(id, home, old, oldErr) }
			return fail("ortam değişkenleri yazılamadı", e)
		}
		var once bool
		restoreEnv = func() {
			if !once {
				once = true
				l.restoreEnvFile(id, home, old, oldErr)
			}
		}
		add("ortam değişkenleri güncellendi")
	}
	if _, e := userRun("ln", "-sfn", dir, cur); e != nil {
		return fail("sürüm değiştirilemedi", e)
	}
	relabelPath(cur) // SELinux: systemd'nin WorkingDirectory için izleyebilmesi (bkz. selinux.go)
	if first {
		if _, e := l.H.Run(ctx, "", "systemctl", "enable", "--now", unit); e != nil {
			return fail("servis başlatılamadı", e)
		}
	} else if _, e := l.H.Run(ctx, "", "systemctl", "restart", unit); e != nil {
		rollback()
		return fail("servis yeniden başlatılamadı", e)
	}

	if e := l.waitHealthy(ctx, req.Port); e != nil {
		logs, _ := l.H.Run(ctx, "", "journalctl", "-u", unit, "-n", "15", "--no-pager", "-o", "cat")
		if !first {
			rollback()
			return fmt.Errorf("uygulama yanıt vermedi, önceki sürüme dönüldü. Son günlük:\n%s", logs)
		}
		return fmt.Errorf("uygulama yanıt vermedi. Son günlük:\n%s", logs)
	}
	add("uygulama çalışıyor (port " + strconv.Itoa(req.Port) + ")")
	l.pruneReleases(ctx, home)
	return nil
}

// restoreEnvFile puts the previous <home>/.env content back (best effort, on a fresh context: the one in use may be the
// reason for the failure). A file that could not be read before (it did not exist) is left as written.
func (l *Linux) restoreEnvFile(id, home, old string, readErr error) {
	if readErr != nil {
		return
	}
	if old != "" && !strings.HasSuffix(old, "\n") { // Host.Run trims the output
		old += "\n"
	}
	_ = l.writeOwned(context.Background(), home, home+"/.env", []byte(old), 0o600, id)
}

func (l *Linux) rollback(ctx context.Context, id, previous, cur, unit string) {
	if previous == "" {
		return
	}
	_, _ = l.H.Run(ctx, "", "runuser", "-u", id, "--", "ln", "-sfn", previous, cur)
	relabelPath(cur)
	_, _ = l.H.Run(ctx, "", "systemctl", "restart", unit)
}

func (l *Linux) waitHealthy(ctx context.Context, port int) error {
	url := "http://127.0.0.1:" + strconv.Itoa(port) + "/"
	for i := 0; i < 30; i++ {
		out, _ := l.H.Run(ctx, "", "curl", "-s", "-o", "/dev/null", "-m", "3", "-w", "%{http_code}", url)
		if out != "" && out != "000" {
			return nil
		}
		_, _ = l.H.Run(ctx, "", "sleep", "2")
	}
	return fmt.Errorf("zaman aşımı")
}

func (l *Linux) pruneReleases(ctx context.Context, home string) {
	out, err := l.H.Run(ctx, "", "ls", "-1", home+"/releases")
	if err != nil {
		return
	}
	var names []string
	for _, n := range strings.Fields(out) {
		if len(n) == 14 && strings.Trim(n, "0123456789") == "" { // only our timestamp dirs
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for len(names) > keepReleases {
		_, _ = l.H.Run(ctx, "", "rm", "-rf", "--", home+"/releases/"+names[0])
		names = names[1:]
	}
}

func appUnit(domain, id, home string) string {
	return fmt.Sprintf(`[Unit]
Description=bektOS app %[1]s
After=network.target

[Service]
User=%[2]s
Group=%[2]s
WorkingDirectory=%[3]s/current
EnvironmentFile=%[3]s/.env
Environment=NODE_ENV=production
Environment=HOME=%[3]s
ExecStart=/usr/bin/npm start
Restart=always
RestartSec=3
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectKernelTunables=true
ProtectControlGroups=true
ReadWritePaths=%[3]s
MemoryMax=1G
CPUQuota=100%%
TasksMax=512

[Install]
WantedBy=multi-user.target
`, domain, id, home)
}

func appCaddyConf(domain string, port int) string {
	return fmt.Sprintf(`www.%[1]s {
	redir https://%[1]s{uri} permanent
}

%[1]s {
	encode zstd gzip
	reverse_proxy 127.0.0.1:%[2]d
}
`, domain, port)
}
