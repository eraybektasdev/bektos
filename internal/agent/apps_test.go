package agent

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/bektos/bektos/internal/sites"
)

func withAppCPUs(t *testing.T, n int) {
	t.Helper()
	old := appCPUCount
	appCPUCount = func() int { return n }
	t.Cleanup(func() { appCPUCount = old })
}

func TestAppRunArgsLoopbackOnlyAndLimited(t *testing.T) {
	withAppCPUs(t, 8)
	for _, a := range sites.AppCatalog() {
		args := strings.Join(appRunArgs("x-abc123", a, 20001), " ")
		for _, want := range []string{"-p 127.0.0.1:20001:", "--security-opt no-new-privileges", "--cap-drop ALL", "--cpus 2", "--memory 512m", "--restart unless-stopped", " " + a.Image} {
			if !strings.Contains(args, want) {
				t.Errorf("%s: eksik %q", a.Slug, want)
			}
		}
		if strings.Contains(args, "--privileged") || strings.Contains(args, "docker.sock") {
			t.Errorf("%s: ayrıcalıklı", a.Slug)
		}
	}
}

// `docker run --cpus 2` on a one-vCPU server fails ("Range of CPUs is from 0.01 to 1.00"): the limit follows the host.
func TestAppRunArgsCPULimitFollowsHost(t *testing.T) {
	a := sites.AppCatalog()[0]
	for _, c := range []struct {
		cpus int
		want string
	}{{1, "1"}, {2, "2"}, {4, "2"}, {64, "2"}, {0, "1"}} {
		withAppCPUs(t, c.cpus)
		args := appRunArgs("x-abc123", a, 20001)
		got := ""
		for i, v := range args {
			if v == "--cpus" {
				got = args[i+1]
			}
		}
		if got != c.want {
			t.Errorf("%d işlemcili sunucuda --cpus %q, beklenen %q", c.cpus, got, c.want)
		}
	}
}

func TestAppCatalogSane(t *testing.T) {
	seen := map[string]bool{}
	for _, a := range sites.AppCatalog() {
		if seen[a.Slug] || a.Port < 1 || !strings.HasPrefix(a.Volume, "/") || a.Image == "" {
			t.Errorf("hatalı kayıt: %+v", a)
		}
		seen[a.Slug] = true
		if !sites.ValidAppID(appID(a.Slug, "a.example.com")) {
			t.Errorf("kimlik geçersiz: %s", a.Slug)
		}
	}
}

func TestAppVhost(t *testing.T) {
	v := appVhost("n8n-abc123", "flow.example.com", 20005, "")
	if !strings.Contains(v, "flow.example.com {") || !strings.Contains(v, "reverse_proxy 127.0.0.1:20005") || strings.Contains(v, "basic_auth") {
		t.Fatal(v)
	}
	g := appVhost("n8n-abc123", "flow.example.com", 20005, "$2a$10$abcdefghijklmnopqrstuv")
	if !strings.Contains(g, "basic_auth {\n\t\tbektos $2a$10$abcdefghijklmnopqrstuv\n\t}\n") || strings.Index(g, "basic_auth") > strings.Index(g, "reverse_proxy") {
		t.Fatal(g)
	}
	if withoutAppGate(g) != v {
		t.Fatalf("kapı kaldırılınca düz vhost kalmalı:\n%s", withoutAppGate(g))
	}
}

// Katalogdaki her görüntü içerik özetiyle (digest) sabitlenmiş olmalı: kayan etiket (latest/1/stable) yeni
// kurulumda başka bir görüntü getirebilir (yayıncı hesabı ele geçirilirse kötü amaçlı görüntü).
func TestAppCatalogImagesPinnedByDigest(t *testing.T) {
	re := regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)
	for _, a := range sites.AppCatalog() {
		if !re.MatchString(a.Image) {
			t.Errorf("%s: görüntü digest ile sabitlenmemiş: %s", a.Slug, a.Image)
		}
	}
}

// appsHost is fakeHost plus a tiny file view: `cat` serves what WriteFile stored and `test -e` sees it.
type appsHost struct {
	*fakeHost
	failValidate bool
	noVolume     bool // `docker volume inspect` finds nothing
}

func (h *appsHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	switch {
	case name == "cat" && len(args) == 2:
		if v, ok := h.files[args[1]]; ok {
			h.fakeHost.cmds = append(h.fakeHost.cmds, c)
			return v, nil
		}
		return "", errors.New("yok")
	case name == "test" && len(args) == 2 && args[0] == "-e":
		if _, ok := h.files[args[1]]; ok {
			return "", nil
		}
		return "", errors.New("yok")
	case h.noVolume && name == "docker" && len(args) >= 2 && args[0] == "volume" && args[1] == "inspect":
		h.fakeHost.cmds = append(h.fakeHost.cmds, c)
		return "", errors.New("no such volume")
	case h.failValidate && name == "caddy" && len(args) > 0 && args[0] == "validate":
		h.fakeHost.cmds = append(h.fakeHost.cmds, c)
		return "", errors.New("boom")
	}
	return h.fakeHost.Run(ctx, stdin, name, args...)
}

// Kurulum, ilk hesabı kimse kapmadan önce siteyi parola kapısının arkasına almalı; parola yalnızca yanıtta
// döner (komut satırında ve durum dosyasında düz hâliyle bulunmaz), "open" kapıyı kaldırır.
func TestAppInstallGatesVhostUntilOpened(t *testing.T) {
	h := &appsHost{fakeHost: newFake()}
	l := &Linux{H: h}
	res, err := l.Apps(sites.AppOp{Op: "install", App: "n8n", Domain: "flow.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if res.GateUser != "bektos" || len(res.GatePass) < 20 {
		t.Fatalf("kapı bilgisi dönmedi: %q %q", res.GateUser, res.GatePass)
	}
	conf := h.files[caddyDir+"/flow.example.com.caddy"]
	m := regexp.MustCompile(`(?m)^\t\tbektos (\$2[aby]\$\d\d\$\S+)$`).FindStringSubmatch(conf)
	if m == nil || !strings.Contains(conf, "basic_auth {") || strings.Index(conf, "basic_auth") > strings.Index(conf, "reverse_proxy") {
		t.Fatalf("vhost parola kapısı olmadan yayında:\n%s", conf)
	}
	if bcrypt.CompareHashAndPassword([]byte(m[1]), []byte(res.GatePass)) != nil {
		t.Fatal("vhost'taki özet yanıttaki parolaya uymuyor")
	}
	for _, c := range h.cmds {
		if strings.Contains(c, res.GatePass) {
			t.Fatalf("parola komut satırında: %s", c)
		}
	}
	for p, v := range h.files {
		if strings.Contains(v, res.GatePass) {
			t.Fatalf("parola düz metin olarak %s dosyasında", p)
		}
	}
	if len(res.Installed) != 1 || !res.Installed[0].Gated {
		t.Fatalf("kurulu uygulama kapılı görünmeli: %+v", res.Installed)
	}
	if again, _ := l.Apps(sites.AppOp{Op: "list"}); len(again.Installed) != 1 || again.GatePass != "" {
		t.Fatal("liste parola döndürmemeli")
	}

	// Kapı açılırken Caddy yapılandırması geçersiz çıkarsa eski (kapılı) vhost geri yazılır, durum değişmez.
	id := res.Installed[0].ID
	h.failValidate = true
	if _, err := l.Apps(sites.AppOp{Op: "open", ID: id}); err == nil {
		t.Fatal("geçersiz yapılandırmada hata bekleniyordu")
	}
	h.failValidate = false
	if got := h.files[caddyDir+"/flow.example.com.caddy"]; got != conf {
		t.Fatalf("hata sonrası eski vhost geri yazılmadı:\n%s", got)
	}
	if st, _ := l.appsLoad(context.Background()); !st.Apps[id].Gated {
		t.Fatal("hata sonrası durum kapılı kalmalı")
	}

	res, err = l.Apps(sites.AppOp{Op: "open", ID: id})
	if err != nil {
		t.Fatal(err)
	}
	if got := h.files[caddyDir+"/flow.example.com.caddy"]; strings.Contains(got, "basic_auth") || !strings.Contains(got, "reverse_proxy 127.0.0.1:") {
		t.Fatalf("kapı kaldırılmadı:\n%s", got)
	}
	if res.Installed[0].Gated {
		t.Fatal("durum güncellenmedi")
	}
	if _, err := l.Apps(sites.AppOp{Op: "open", ID: id}); err == nil {
		t.Fatal("zaten açık uygulama için hata bekleniyordu")
	}
	if _, err := l.Apps(sites.AppOp{Op: "open", ID: "../../etc"}); err == nil {
		t.Fatal("geçersiz kimlik kabul edildi")
	}
}

// install.sh kök olarak üçüncü taraf kod indirir: wp-cli sürüm+sha256 ile sabit, apt anahtarları parmak iziyle doğrulanır.
func TestInstallScriptVerifiesDownloads(t *testing.T) {
	b, err := os.ReadFile("../../install/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, "gh-pages") {
		t.Error("wp-cli değişebilen gh-pages dalından indirilmemeli")
	}
	for _, want := range []string{"WP_CLI_VERSION=", "sha256sum -c", "65760C51EDEA2017CEA2CA15155B6D79CA56EA34", "6F71F525282841EEDAF851B42F59B5F99B1BE0B4"} {
		if !strings.Contains(s, want) {
			t.Errorf("install.sh'ta %q yok", want)
		}
	}
	if regexp.MustCompile(`curl[^\n]*gpg\.key[^\n]*\|\s*gpg`).MatchString(s) || regexp.MustCompile(`curl[^\n]*gpgkey[^\n]*\|\s*gpg`).MatchString(s) {
		t.Error("apt anahtarı doğrulanmadan gpg'ye borulanıyor")
	}
}

func TestAppsRejectBadInput(t *testing.T) {
	l := &Linux{H: &fakeHost{}}
	for _, op := range []sites.AppOp{
		{Op: "install", App: "nope", Domain: "a.example.com"},
		{Op: "install", App: "n8n", Domain: "bad domain;rm"},
		{Op: "remove", ID: "../../etc"},
		{Op: "stop", ID: "n8n-abc123"}, // valid shape but not installed
		{Op: "wat"},
	} {
		if _, err := l.Apps(op); err == nil {
			t.Errorf("%+v kabul edilmemeliydi", op)
		}
	}
}

func installedApp(t *testing.T, h *appsHost) (*Linux, string) {
	t.Helper()
	l := &Linux{H: h}
	res, err := l.Apps(sites.AppOp{Op: "install", App: "n8n", Domain: "flow.example.com"})
	if err != nil || len(res.Installed) != 1 {
		t.Fatalf("%v %+v", err, res)
	}
	return l, res.Installed[0].ID
}

// A failing `docker rm -f` used to be ignored: the record was deleted and "konteyner kaldırıldı" reported while the
// container kept running (port held, no longer listed, impossible to remove again from the panel).
func TestAppRemoveKeepsRecordWhenContainerCannotBeRemoved(t *testing.T) {
	h := &appsHost{fakeHost: newFake()}
	l, id := installedApp(t, h)
	h.failOn = "docker rm -f"
	_, err := l.Apps(sites.AppOp{Op: "remove", ID: id})
	if err == nil || !strings.Contains(err.Error(), "kayıt korundu") {
		t.Fatalf("hata bekleniyordu: %v", err)
	}
	if _, ok := h.files[caddyDir+"/flow.example.com.caddy"]; !ok {
		t.Fatal("konteyner silinemediyse sanal host da kalmalı")
	}
	h.failOn = ""
	if res, _ := l.Apps(sites.AppOp{Op: "list"}); len(res.Installed) != 1 {
		t.Fatalf("kayıt korunmalı: %+v", res.Installed)
	}
	res, err := l.Apps(sites.AppOp{Op: "remove", ID: id})
	if err != nil || len(res.Installed) != 0 {
		t.Fatalf("yeniden deneme başarılı olmalı: %v %+v", err, res)
	}
}

func TestAppRemovePurgeFailureIsNotReportedAsDeleted(t *testing.T) {
	h := &appsHost{fakeHost: newFake()}
	l, id := installedApp(t, h)
	h.failOn = "docker volume rm"
	res, err := l.Apps(sites.AppOp{Op: "remove", ID: id, Purge: true})
	if err != nil {
		t.Fatal(err)
	}
	steps := strings.Join(res.Steps, "|")
	if strings.Contains(steps, "veri silindi") || !strings.Contains(steps, "UYARI: veri silinemedi") {
		t.Fatalf("başarısız silme başarılı diye yazılmamalı: %v", res.Steps)
	}
}

// docker run can create the container and then fail to start it (port bind): it has to be cleaned up, or every retry
// ends in "name already in use". A volume that was there before (data kept by an earlier remove) is never deleted.
func TestAppInstallRunFailureCleansUpContainer(t *testing.T) {
	h := &appsHost{fakeHost: newFake(), noVolume: true}
	l := &Linux{H: h}
	h.failOn = "docker run"
	if _, err := l.Apps(sites.AppOp{Op: "install", App: "n8n", Domain: "flow.example.com"}); err == nil {
		t.Fatal("hata bekleniyordu")
	}
	run, rm, vol := idx(h.fakeHost, "docker run"), idx(h.fakeHost, "docker rm -f "+appPrefix), idx(h.fakeHost, "docker volume rm "+appPrefix)
	if run < 0 || rm < run || vol < rm {
		t.Fatalf("yarım kalan konteyner ve (yeni) volume silinmeli: %v", h.cmds)
	}
	if _, ok := h.files[caddyDir+"/flow.example.com.caddy"]; ok {
		t.Fatal("vhost yazılmamalı")
	}

	h = &appsHost{fakeHost: newFake()} // the volume exists: it holds the kept data of an earlier install
	l = &Linux{H: h}
	h.failOn = "docker run"
	if _, err := l.Apps(sites.AppOp{Op: "install", App: "n8n", Domain: "flow.example.com"}); err == nil {
		t.Fatal("hata bekleniyordu")
	}
	if !h.has("docker rm -f "+appPrefix) || h.has("docker volume rm") {
		t.Fatalf("mevcut volume'a dokunulmamalı: %v", h.cmds)
	}
}

// An unreadable record file used to read as "no apps"; the next install/remove then saved over every record.
func TestAppsCorruptStateIsNeverOverwritten(t *testing.T) {
	h := &appsHost{fakeHost: newFake()}
	l := &Linux{H: h}
	h.files[appsState] = `{"Apps": {"n8n-abc123": {"ID": "n8n-abc` // truncated
	for _, op := range []sites.AppOp{{Op: "list"}, {Op: "install", App: "n8n", Domain: "flow.example.com"}, {Op: "remove", ID: "n8n-abc123"}, {Op: "stop", ID: "n8n-abc123"}} {
		if _, err := l.Apps(op); err == nil || !strings.Contains(err.Error(), "bozuk") {
			t.Fatalf("%+v: bozuk kayıt hata vermeli: %v", op, err)
		}
	}
	if h.files[appsState] != `{"Apps": {"n8n-abc123": {"ID": "n8n-abc` {
		t.Fatalf("bozuk dosyanın üzerine yazıldı: %q", h.files[appsState])
	}
	if h.has("docker pull") || h.has("docker run") || h.has("docker rm") {
		t.Fatalf("hiçbir docker komutu çalışmamalı: %v", h.cmds)
	}
}

// legacyApp stands in for an app installed by an older agent: no gate in the vhost, no "hardened" mark in the record.
func legacyApp(t *testing.T, h *appsHost) (*Linux, string) {
	t.Helper()
	l := &Linux{H: h}
	id := appID("n8n", "old.example.com")
	h.files[caddyDir+"/old.example.com.caddy"] = appVhost(id, "old.example.com", 20007, "") + "\timport waf\n"
	if err := l.appsSave(context.Background(), appSt{Apps: map[string]sites.AppInst{id: {ID: id, App: "n8n", Domain: "old.example.com", Port: 20007}}}); err != nil {
		t.Fatal(err)
	}
	return l, id
}

func TestAppInstallMarksRecordHardened(t *testing.T) {
	h := &appsHost{fakeHost: newFake()}
	_, _ = installedApp(t, h)
	l := &Linux{H: h}
	res, _ := l.Apps(sites.AppOp{Op: "list"})
	if len(res.Installed) != 1 || !res.Installed[0].Hardened {
		t.Fatalf("yeni kurulum 'sertleştirilmiş' işaretli olmalı: %+v", res.Installed)
	}
}

// An app from before the gate existed is open to the first visitor (admin sign-up). "gate" puts it behind basic_auth
// again; the list tells the legacy record apart (Hardened false) so the panel can warn.
func TestAppGateOnLegacyInstall(t *testing.T) {
	h := &appsHost{fakeHost: newFake()}
	l, id := legacyApp(t, h)
	list, _ := l.Apps(sites.AppOp{Op: "list"})
	if len(list.Installed) != 1 || list.Installed[0].Hardened || list.Installed[0].Gated {
		t.Fatalf("eski kurulum 'sertleştirilmemiş' görünmeli: %+v", list.Installed)
	}
	orig := h.files[caddyDir+"/old.example.com.caddy"]

	// a vhost Caddy refuses is rolled back and the record stays ungated
	h.failValidate = true
	if _, err := l.Apps(sites.AppOp{Op: "gate", ID: id}); err == nil {
		t.Fatal("geçersiz yapılandırmada hata bekleniyordu")
	}
	h.failValidate = false
	if got := h.files[caddyDir+"/old.example.com.caddy"]; strings.TrimSpace(got) != strings.TrimSpace(orig) {
		t.Fatalf("hata sonrası eski vhost geri yazılmadı:\n%s", got)
	}
	if st, _ := l.appsLoad(context.Background()); st.Apps[id].Gated {
		t.Fatal("hata sonrası durum kapılı olmamalı")
	}

	res, err := l.Apps(sites.AppOp{Op: "gate", ID: id})
	if err != nil {
		t.Fatal(err)
	}
	conf := h.files[caddyDir+"/old.example.com.caddy"]
	m := regexp.MustCompile(`(?m)^\t\tbektos (\$2[aby]\$\d\d\$\S+)$`).FindStringSubmatch(conf)
	if m == nil || strings.Index(conf, "basic_auth") > strings.Index(conf, "reverse_proxy") || !strings.Contains(conf, "import waf") {
		t.Fatalf("kapı konmadı ya da vhost bozuldu:\n%s", conf)
	}
	if res.GateUser != "bektos" || bcrypt.CompareHashAndPassword([]byte(m[1]), []byte(res.GatePass)) != nil {
		t.Fatalf("dönen parola vhost'taki özete uymuyor: %q", res.GatePass)
	}
	for _, c := range h.cmds {
		if strings.Contains(c, res.GatePass) {
			t.Fatalf("parola komut satırında: %s", c)
		}
	}
	for p, v := range h.files {
		if strings.Contains(v, res.GatePass) {
			t.Fatalf("parola düz metin olarak %s dosyasında", p)
		}
	}
	if len(res.Installed) != 1 || !res.Installed[0].Gated {
		t.Fatalf("kayıt kapılı olmalı: %+v", res.Installed)
	}
	if _, err := l.Apps(sites.AppOp{Op: "gate", ID: id}); err == nil {
		t.Fatal("zaten kapılı uygulamaya ikinci kapı konmamalı")
	}
	// the gate comes off again with "open" and leaves the vhost as it was
	if _, err := l.Apps(sites.AppOp{Op: "open", ID: id}); err != nil {
		t.Fatal(err)
	}
	if got := h.files[caddyDir+"/old.example.com.caddy"]; strings.TrimSpace(got) != strings.TrimSpace(orig) {
		t.Fatalf("kapı kalkınca vhost eski hâline dönmedi:\n%s\n--\n%s", got, orig)
	}
	for _, bad := range []sites.AppOp{{Op: "gate", ID: "../../etc"}, {Op: "gate", ID: "n8n-abc123"}} {
		if _, err := l.Apps(bad); err == nil {
			t.Errorf("%+v kabul edilmemeliydi", bad)
		}
	}
}

func TestWithAppGateRefusesOddVhost(t *testing.T) {
	if _, ok := withAppGate("not a vhost", "x"); ok {
		t.Fatal("biçimsiz vhost kabul edildi")
	}
	if _, ok := withAppGate("a.com {\n\tbasic_auth {\n\t\tu h\n\t}\n}\n", "x"); ok {
		t.Fatal("zaten korumalı vhost'a ikinci kapı konuldu")
	}
}

// aaHost: Docker AppArmor'u açık bildirir; apparmor_parser kurulu olup olmadığı ayarlanır.
type aaHost struct {
	*fakeHost
	parser bool
}

func (h *aaHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	switch {
	case name == "docker" && len(args) > 0 && args[0] == "info":
		return "[name=apparmor name=seccomp,profile=builtin]", nil
	case name == "sh" && strings.Contains(c, "apparmor_parser"):
		if h.parser {
			return "", nil
		}
		return "", errors.New("yok")
	}
	return h.fakeHost.Run(ctx, stdin, name, args...)
}

// Debian 12'de apparmor paketi yoksa Docker hiçbir konteyneri başlatmaz: paket kurulmalı, Docker yeniden başlatılmalı.
func TestEnsureAppArmorInstallsMissingPackage(t *testing.T) {
	h := &aaHost{fakeHost: &fakeHost{}}
	if e := (&Linux{H: h}).ensureAppArmor(context.Background()); e != nil {
		t.Fatal(e)
	}
	all := strings.Join(h.fakeHost.cmds, "\n")
	if !strings.Contains(all, "apt-get") || !strings.Contains(all, "install -y --no-install-recommends apparmor") {
		t.Fatalf("apparmor kurulmadı:\n%s", all)
	}
	if !strings.Contains(all, "systemctl restart docker") {
		t.Fatalf("Docker yeniden başlatılmadı:\n%s", all)
	}
}

func TestEnsureAppArmorNoopWhenPresentOrDisabled(t *testing.T) {
	h := &aaHost{fakeHost: &fakeHost{}, parser: true}
	if e := (&Linux{H: h}).ensureAppArmor(context.Background()); e != nil {
		t.Fatal(e)
	}
	for _, c := range h.fakeHost.cmds {
		if strings.Contains(c, "apt-get") || strings.Contains(c, "restart docker") {
			t.Fatalf("apparmor_parser varken kurulum yapıldı: %s", c)
		}
	}
	// Docker AppArmor'u kapalı bildiriyorsa (fakeHost "docker info" için boş döner) hiçbir şey yapılmaz.
	f := &fakeHost{}
	if e := (&Linux{H: f}).ensureAppArmor(context.Background()); e != nil {
		t.Fatal(e)
	}
	for _, c := range f.cmds {
		if strings.Contains(c, "apt-get") {
			t.Fatalf("AppArmor kapalıyken kurulum yapıldı: %s", c)
		}
	}
}

func TestPullHintOnlyForTarHeaderError(t *testing.T) {
	if h := pullHint(errors.New("failed to register layer: archive/tar: invalid tar header")); !strings.Contains(h, "Docker sürümü eski") {
		t.Fatalf("ipucu yok: %q", h)
	}
	if pullHint(errors.New("network unreachable")) != "" || pullHint(nil) != "" {
		t.Fatal("başka hatalarda ipucu olmamalı")
	}
}
