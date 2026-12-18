package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/bektos/bektos/internal/sites"
)

// Server-wide PHP version manager. Rules that keep it safe:
//   - only versions from sites.PHPInstallable; every package name is derived from the validated version, never typed in
//   - one apt job at a time (phpJobs); a PHP job and a SysUpdates check/apply exclude each other in both directions
//     (phpJobs.sys); every apt command has a time limit and a lock timeout; output is shortened
//   - removal is refused while any PHP-FPM pool (site, webmail, Adminer) of that version exists, while a suspended
//     site recorded that version (its pool is moved aside during suspension), for the default `php` version, when
//     the default cannot be read, and for the last installed version; the check is repeated under l.mu right before
//     apt runs, and l.mu stays held until apt ends so no site can move to the version meanwhile
//   - the third-party Ondřej Surý repository is never added unless the admin asks for it explicitly (repo_add)
const (
	phpUpdateLimit  = 3 * time.Minute
	phpInstallLimit = 9 * time.Minute // OSHost.Run caps every command at 10 minutes anyway
	phpRemoveLimit  = 5 * time.Minute
	phpOutMax       = 1200
)

// phpJobs holds the one background install/remove and what it reported. It lives in memory: a restart of
// panel-agent forgets a finished job (the packages themselves are on disk).
type phpJobs struct {
	mu   sync.Mutex
	cur  *sites.PHPJob
	done chan struct{}
	sys  int // SysUpdates check/apply calls in progress (they run apt too)
}

var errPHPJobApt = errors.New("bir PHP kurulumu/kaldırması sürüyor (apt kilitli); bitince yeniden deneyin")

// sysBegin marks a SysUpdates apt run, unless a PHP job is running. Check and mark happen under one lock, so a PHP
// job and a system update can never both pass their checks.
func (p *phpJobs) sysBegin() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cur != nil && p.cur.State == "running" {
		return errPHPJobApt
	}
	p.sys++
	return nil
}

func (p *phpJobs) sysEnd() {
	p.mu.Lock()
	p.sys--
	p.mu.Unlock()
}

func (p *phpJobs) sysRunning() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sys > 0
}

var errSysUpdApt = errors.New("Sistem güncellemeleri apt'yi kullanıyor; bitince yeniden deneyin")

func (p *phpJobs) snapshot() *sites.PHPJob {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cur == nil {
		return nil
	}
	c := *p.cur
	c.Steps = append([]string{}, p.cur.Steps...)
	return &c
}

func (p *phpJobs) running() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cur != nil && p.cur.State == "running"
}

// wait blocks until the current job has ended (tests).
func (p *phpJobs) wait() {
	p.mu.Lock()
	d := p.done
	p.mu.Unlock()
	if d != nil {
		<-d
	}
}

type phpJobCtl struct{ p *phpJobs }

func (c phpJobCtl) step(s string) {
	c.p.mu.Lock()
	c.p.cur.Step = s
	c.p.mu.Unlock()
}

func (c phpJobCtl) did(s string) {
	c.p.mu.Lock()
	c.p.cur.Steps = append(c.p.cur.Steps, s)
	c.p.mu.Unlock()
}

func (c phpJobCtl) out(s string) {
	c.p.mu.Lock()
	c.p.cur.Output = tailOut(s)
	c.p.mu.Unlock()
}

var ansiRe = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")

// tailOut keeps the end of a command's output: printable text only, at most phpOutMax bytes.
func tailOut(s string) string {
	s = ansiRe.ReplaceAllString(strings.ToValidUTF8(s, ""), "")
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= ' ' && r != 0x7f {
			return r
		}
		return -1
	}, s)
	s = strings.TrimSpace(s)
	if len(s) > phpOutMax {
		s = s[len(s)-phpOutMax:]
		for len(s) > 0 && !utf8.RuneStart(s[0]) {
			s = s[1:]
		}
		s = "…" + s
	}
	return s
}

// runPHPJob starts fn in the background unless another job is running. fn reports through the controller and
// returns the error that ends the job (nil = done).
func (l *Linux) runPHPJob(action, ver string, fn func(c phpJobCtl) error) error {
	p := &l.phpj
	p.mu.Lock()
	if p.sys > 0 {
		p.mu.Unlock()
		return errSysUpdApt
	}
	if p.cur != nil && p.cur.State == "running" {
		a := map[string]string{"install": "kurulumu", "remove": "kaldırması", "repo_add": "deposu ekleme"}[p.cur.Action]
		p.mu.Unlock()
		return fmt.Errorf("başka bir PHP işlemi sürüyor (%s %s); bitmesini bekleyin", p.cur.Version, a)
	}
	done := make(chan struct{})
	p.cur = &sites.PHPJob{Action: action, Version: ver, State: "running", Step: "başlıyor", Steps: []string{}, Started: time.Now().UTC()}
	p.done = done
	p.mu.Unlock()
	go func() {
		defer close(done)
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("beklenmeyen hata: %v", r)
				}
			}()
			err = fn(phpJobCtl{p})
		}()
		now := time.Now().UTC()
		p.mu.Lock()
		p.cur.Finished = &now
		if err != nil {
			p.cur.State, p.cur.Error = "failed", err.Error()
		} else {
			p.cur.State, p.cur.Step = "done", "tamamlandı"
		}
		p.mu.Unlock()
	}()
	return nil
}

// aptRun runs apt-get with a time limit, a lock timeout (another dpkg user, e.g. unattended-upgrades) and no prompts.
func (l *Linux) aptRun(limit time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	a := append([]string{"DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_SUSPEND=1", "apt-get", "-y", "-q",
		"-o", "DPkg::Lock::Timeout=120", "-o", "Acquire::http::Timeout=30", "-o", "Acquire::https::Timeout=30",
		"-o", "Dpkg::Options::=--force-confold"}, args...)
	out, err := l.H.Run(ctx, "", "env", a...)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return out, fmt.Errorf("zaman aşımı (%d dakika); yarım kalan bir kurulum varsa sunucuda `dpkg --configure -a` çalıştırın", int(limit.Minutes()))
	}
	return out, err
}

func (l *Linux) defaultPHP(ctx context.Context) string {
	out, e := l.H.Run(ctx, "", "php", "-r", `echo PHP_MAJOR_VERSION.".".PHP_MINOR_VERSION;`)
	if v := strings.TrimSpace(out); e == nil && validPHPVer(v) {
		return v
	}
	return ""
}

var policyHead = regexp.MustCompile(`^php(\d+\.\d+)-fpm:$`)

// phpCandidates reads `apt-cache policy` for the allow-list: version -> candidate package version ("" = not offered).
func (l *Linux) phpCandidates(ctx context.Context) map[string]string {
	args := []string{"policy"}
	for _, s := range sites.PHPInstallable {
		args = append(args, "php"+s.Version+"-fpm")
	}
	out, _ := l.H.Run(ctx, "", "apt-cache", args...)
	res := map[string]string{}
	cur := ""
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		if m := policyHead.FindStringSubmatch(t); m != nil && !strings.HasPrefix(line, " ") {
			cur = m[1]
			continue
		}
		if cur != "" && strings.HasPrefix(t, "Candidate:") {
			if c := strings.TrimSpace(strings.TrimPrefix(t, "Candidate:")); c != "(none)" {
				res[cur] = c
			}
			cur = ""
		}
	}
	return res
}

var ubuntuRe = regexp.MustCompile(`(?m)^ID="?ubuntu"?\s*$`)

func (l *Linux) phpRepoState(ctx context.Context) sites.PHPRepo {
	var r sites.PHPRepo
	if out, e := l.H.Run(ctx, "", "cat", "/etc/os-release"); e == nil {
		r.Ubuntu = ubuntuRe.MatchString(out)
	}
	if out, e := l.H.Run(ctx, "", "ls", "-1", "/etc/apt/sources.list.d"); e == nil {
		for _, f := range strings.Fields(out) {
			f = strings.ToLower(f)
			r.Enabled = r.Enabled || strings.Contains(f, "ondrej") && strings.Contains(f, "php")
		}
	}
	return r
}

// freeMB is the smaller free space of /usr and /var in MB (-1 = could not be read).
func (l *Linux) freeMB(ctx context.Context) int64 {
	out, err := l.H.Run(ctx, "", "df", "-Pk", "/usr", "/var")
	if err != nil {
		return -1
	}
	min := int64(-1)
	for _, line := range strings.Split(out, "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		kb, e := strconv.ParseInt(f[3], 10, 64)
		if e != nil {
			continue
		}
		if mb := kb / 1024; min < 0 || mb < min {
			min = mb
		}
	}
	return min
}

// phpPools counts the pool files of a version except the distribution's default www.conf.
func (l *Linux) phpPools(ctx context.Context, ver string) (int, error) {
	out, err := l.H.Run(ctx, "", "ls", "-1", fpmPoolDir(ver))
	if err != nil {
		return 0, err
	}
	n := 0
	for _, f := range strings.Fields(out) {
		if strings.HasSuffix(f, ".conf") && f != "www.conf" {
			n++
		}
	}
	return n, nil
}

// phpMissingPkgs: WordPress extensions the installed version lacks, as package names.
func (l *Linux) phpMissingPkgs(ctx context.Context, ver string) []string {
	mods, e := l.H.Run(ctx, "", phpCLI(ver), "-m")
	if e != nil {
		return nil
	}
	var missing []string
	for _, m := range phpNeeded {
		if !strings.Contains("\n"+strings.ToLower(mods)+"\n", "\n"+m+"\n") {
			if rhelFamily {
				missing = append(missing, "php-"+strings.ReplaceAll(m, "mysqli", "mysqlnd"))
			} else {
				missing = append(missing, "php"+ver+"-"+strings.ReplaceAll(m, "mysqli", "mysql"))
			}
		}
	}
	return missing
}

func verLess(a, b string) bool {
	pa, pb := strings.SplitN(a, ".", 2), strings.SplitN(b, ".", 2)
	for i := 0; i < 2; i++ {
		x, y := 0, 0
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// removeBlock says why a version cannot be removed ("" = it can). installed must already be known.
func (l *Linux) removeBlock(ctx context.Context, ver string, installed []string, def string) string {
	if _, ok := sites.PHPSpec(ver); !ok {
		return "panel yalnızca kendi izinli listesindeki sürümleri kaldırır"
	}
	if ver == def {
		return "varsayılan PHP sürümü (yeni siteler, webmail ve Adminer bunu kullanır)"
	}
	if len(installed) <= 1 {
		return "sunucudaki tek PHP sürümü"
	}
	if def == "" {
		// without the default the guard above cannot work; refusing is the safe side
		return "varsayılan PHP sürümü okunamadı (`php` komutu çalışmıyor); varsayılan sürümü kaldırmamak için kaldırma reddedildi"
	}
	n, err := l.phpPools(ctx, ver)
	if err != nil {
		return "havuz listesi okunamadı: " + shortErr(err)
	}
	if n > 0 {
		return fmt.Sprintf("%d PHP havuzu bu sürümü kullanıyor (siteler, webmail ya da Adminer); önce onları başka sürüme geçirin", n)
	}
	s, err := l.suspendedPHPUse(ctx, ver)
	if err != nil {
		return "askıdaki siteler okunamadı: " + shortErr(err)
	}
	if s > 0 {
		return fmt.Sprintf("%d askıdaki site bu sürümü kullanıyor (havuzu askı süresince kaldırıldı); önce siteyi geri açıp başka sürüme geçirin", s)
	}
	return ""
}

// suspendedPHPUse counts suspended sites recorded on that PHP version. Suspension deletes the site's pool file and
// keeps only the version in the state file (suspend.go), so phpPools does not see them; resuming writes the pool
// back to that version. An unreadable state file refuses (the caller treats the error as "cannot remove").
func (l *Linux) suspendedPHPUse(ctx context.Context, ver string) (int, error) {
	if _, e := l.H.Run(ctx, "", "test", "-d", suspendDir); e != nil {
		return 0, nil // nothing was ever suspended
	}
	out, err := l.H.Run(ctx, "", "ls", "-1", suspendDir)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, f := range strings.Fields(out) {
		if !strings.HasSuffix(f, ".json") {
			continue
		}
		b, e := l.H.Run(ctx, "", "cat", "--", suspendDir+"/"+f)
		if e != nil {
			return 0, fmt.Errorf("%s okunamadı: %s", f, shortErr(e))
		}
		if strings.TrimSpace(b) == "" {
			continue // suspendLoad treats an empty file as not suspended
		}
		var st suspendState
		if json.Unmarshal([]byte(b), &st) != nil {
			return 0, fmt.Errorf("%s çözümlenemedi", f)
		}
		if st.PHPVer == ver {
			n++
		}
	}
	return n, nil
}

func inList(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (l *Linux) phpInstList(ctx context.Context) sites.PHPInstallResult {
	inst := l.phpVersions(ctx)
	def := l.defaultPHP(ctx)
	cands := l.phpCandidates(ctx)
	now := time.Now()
	seen := map[string]bool{}
	var vers []string
	for _, s := range sites.PHPInstallable {
		vers = append(vers, s.Version)
		seen[s.Version] = true
	}
	for _, v := range inst {
		if !seen[v] {
			vers = append(vers, v)
		}
	}
	sort.Slice(vers, func(i, j int) bool { return verLess(vers[j], vers[i]) })
	res := sites.PHPInstallResult{Versions: []sites.PHPVersionInfo{}, Repo: l.phpRepoState(ctx), DiskFreeMB: l.freeMB(ctx), DiskNeededMB: sites.PHPInstallMinFreeMB, Job: l.phpj.snapshot()}
	for _, v := range vers {
		spec, managed := sites.PHPSpec(v)
		vi := sites.PHPVersionInfo{Version: v, Installed: inList(inst, v), Managed: managed, Candidate: cands[v], Default: v == def}
		vi.Available = vi.Candidate != ""
		if managed {
			vi.EOL, vi.Expired = spec.EOL, sites.PHPExpired(spec, now)
		}
		if vi.Installed {
			if n, err := l.phpPools(ctx, v); err == nil {
				vi.Pools = n
			}
			vi.Missing = l.phpMissingPkgs(ctx, v)
			vi.RemoveBlock = l.removeBlock(ctx, v, inst, def)
			vi.CanRemove = vi.RemoveBlock == ""
		}
		vi.CanInstall = managed && !vi.Installed && !vi.Expired && vi.Available
		res.Versions = append(res.Versions, vi)
	}
	return res
}

// PHPInstall lists, installs and removes PHP versions. install/remove/repo_add return as soon as the background job
// has started; poll with op "status" (or "list", which includes the job).
func (l *Linux) PHPInstall(op sites.PHPInstallOp) (res sites.PHPInstallResult, err error) {
	ctx := context.Background()
	if rhelFamily {
		return l.rhelPHPInstall(ctx, op)
	}
	switch op.Op {
	case "list":
		return l.phpInstList(ctx), nil
	case "status":
		return sites.PHPInstallResult{Versions: []sites.PHPVersionInfo{}, Job: l.phpj.snapshot()}, nil
	case "install":
		err = l.phpInstallStart(ctx, op.Version)
	case "remove":
		err = l.phpRemoveStart(ctx, op.Version)
	case "repo_add":
		err = l.phpRepoStart(ctx)
	default:
		return res, fmt.Errorf("bilinmeyen işlem")
	}
	if err != nil {
		return res, err
	}
	res = l.phpInstList(ctx)
	res.Steps = []string{"işlem arka planda başladı; ilerlemeyi durum bölümünden izleyin"}
	return res, nil
}

func (l *Linux) phpInstallStart(ctx context.Context, ver string) error {
	spec, err := sites.ValidatePHPInstallVersion(ver)
	if err != nil {
		return err
	}
	ver = spec.Version
	if sites.PHPExpired(spec, time.Now()) {
		return fmt.Errorf("PHP %s'in güvenlik desteği %s tarihinde bitti; panel bu sürümü kurmaz", ver, spec.EOL)
	}
	if inList(l.phpVersions(ctx), ver) {
		return fmt.Errorf("PHP %s zaten kurulu", ver)
	}
	free := l.freeMB(ctx)
	if free < 0 {
		return fmt.Errorf("diskteki boş alan okunamadı; kurulum başlatılmadı")
	}
	if free < sites.PHPInstallMinFreeMB {
		return fmt.Errorf("diskte yeterli boş alan yok: %d MB boş, kurulum için en az %d MB gerekli", free, sites.PHPInstallMinFreeMB)
	}
	return l.runPHPJob("install", ver, func(c phpJobCtl) error {
		c.step("paket listeleri yenileniyor")
		if out, e := l.aptRun(phpUpdateLimit, "update"); e != nil {
			c.out(out)
			return fmt.Errorf("paket listeleri yenilenemedi: %s", shortErr(e))
		}
		c.did("paket listeleri yenilendi")
		if _, ok := l.phpCandidates(context.Background())[ver]; !ok {
			if l.phpRepoState(context.Background()).Enabled {
				return fmt.Errorf("php%s-fpm depolarda bulunamadı", ver)
			}
			if !l.phpRepoState(context.Background()).Ubuntu {
				return fmt.Errorf("php%s-fpm bu sunucunun (Debian) kendi depolarında yok; panel Debian'a üçüncü taraf PHP deposu eklemez. Bu sürümü isteyen uygulamalar için Ubuntu 24.04 kullanın", ver)
			}
			return fmt.Errorf("php%s-fpm depolarda yok: Ubuntu'nun kendi deposu yalnızca bir PHP sürümü sunar. Ondřej Surý deposunu etkinleştirin (PHP yöneticisi → Depoyu etkinleştir)", ver)
		}
		ctx := context.Background()
		before := l.defaultPHP(ctx)
		// php-cli of a newer version would take over the `php` command (alternatives pick the highest priority);
		// new sites, webmail and Adminer follow that command, so the panel keeps what it was. This also runs when
		// apt fails: the new php-cli may already be configured even though another package broke.
		keepDefault := func() error {
			now := l.defaultPHP(ctx)
			if before == "" || now == before {
				return nil
			}
			if now == "" {
				now = "okunamayan bir sürüm"
			} else {
				now = "PHP " + now
			}
			if _, e := l.H.Run(ctx, "", "update-alternatives", "--set", "php", "/usr/bin/php"+before); e != nil {
				return fmt.Errorf("php komutu %s'e geçti ve PHP %s'e geri alınamadı: %s", now, before, shortErr(e))
			}
			c.did("varsayılan php komutu PHP " + before + " olarak korundu")
			return nil
		}
		c.step("PHP " + ver + " paketleri kuruluyor")
		if out, e := l.aptRun(phpInstallLimit, append([]string{"install", "--"}, sites.PHPPackages(ver)...)...); e != nil {
			c.out(out)
			fail := fmt.Errorf("paketler kurulamadı: %s", shortErr(e))
			if ke := keepDefault(); ke != nil {
				return fmt.Errorf("%v; ayrıca %v", fail, ke)
			}
			return fail
		}
		c.did("paketler kuruldu")
		c.step("kurulum doğrulanıyor")
		if e := keepDefault(); e != nil {
			return e
		}
		if e := l.checkPHPVersion(ctx, ver); e != nil {
			return fmt.Errorf("kuruldu ama kullanılamaz: %w", e)
		}
		if out, e := l.H.Run(ctx, "", "php-fpm"+ver, "-t"); e != nil {
			c.out(out)
			return fmt.Errorf("PHP-FPM yapılandırma testi başarısız: %s", shortErr(e))
		}
		if _, e := l.H.Run(ctx, "", "systemctl", "enable", "--now", "php"+ver+"-fpm"); e != nil {
			return fmt.Errorf("php%s-fpm hizmeti başlatılamadı: %s", ver, shortErr(e))
		}
		if w := l.mailLocalHook(ctx, ver); w != "" { // e-posta kuruluysa yerel gönderim sınırı bu sürüme de uygulanır
			c.did(w)
		}
		c.did("PHP " + ver + " kuruldu; siteler PHP yöneticisinden bu sürüme geçirilebilir")
		return nil
	})
}

var pkgStatusRe = regexp.MustCompile(`^(php\d+\.\d+-[a-z]+) install ok installed$`)

func (l *Linux) phpRemoveStart(ctx context.Context, ver string) error {
	spec, err := sites.ValidatePHPInstallVersion(ver)
	if err != nil {
		return err
	}
	ver = spec.Version
	// fail fast instead of waiting on l.mu, which a running system update holds for its whole apt run
	if l.phpj.sysRunning() {
		return errSysUpdApt
	}
	reason := func() string { // panic-safe: the agent lock is released even if a probe panics
		l.mu.Lock()
		defer l.mu.Unlock()
		inst := l.phpVersions(ctx)
		if !inList(inst, ver) {
			return "kurulu değil"
		}
		return l.removeBlock(ctx, ver, inst, l.defaultPHP(ctx))
	}()
	if reason != "" {
		return fmt.Errorf("PHP %s kaldırılamaz: %s", ver, reason)
	}
	return l.runPHPJob("remove", ver, func(c phpJobCtl) error {
		// the check is repeated while holding the provisioning lock, so no site can move to this version meanwhile.
		// The lock stays held until apt ends (at most phpRemoveLimit): site operations wait that long.
		l.mu.Lock()
		defer l.mu.Unlock()
		ctx := context.Background()
		c.step("kullanım yeniden denetleniyor")
		inst := l.phpVersions(ctx)
		if !inList(inst, ver) {
			return fmt.Errorf("PHP %s artık kurulu değil", ver)
		}
		if r := l.removeBlock(ctx, ver, inst, l.defaultPHP(ctx)); r != "" {
			return fmt.Errorf("PHP %s kaldırılamaz: %s", ver, r)
		}
		c.did("hiçbir site (askıdakiler dahil), webmail ya da Adminer bu sürümü kullanmıyor")
		args := append([]string{"-W", "-f=${Package} ${Status}\\n"}, sites.PHPPackages(ver)...)
		out, _ := l.H.Run(ctx, "", "dpkg-query", args...)
		var pk []string
		for _, line := range strings.Split(out, "\n") {
			if m := pkgStatusRe.FindStringSubmatch(strings.TrimSpace(line)); m != nil && inList(sites.PHPPackages(ver), m[1]) {
				pk = append(pk, m[1])
			}
		}
		if len(pk) == 0 {
			return fmt.Errorf("kaldırılacak php%s paketi bulunamadı", ver)
		}
		c.step("PHP " + ver + " paketleri kaldırılıyor")
		if o, e := l.aptRun(phpRemoveLimit, append([]string{"remove", "--"}, pk...)...); e != nil {
			c.out(o)
			return fmt.Errorf("paketler kaldırılamadı: %s", shortErr(e))
		}
		if _, e := l.H.Run(ctx, "", "test", "-x", "/usr/sbin/php-fpm"+ver); e == nil {
			return fmt.Errorf("paketler kaldırıldı ama php-fpm%s hâlâ duruyor", ver)
		}
		c.did(fmt.Sprintf("PHP %s kaldırıldı (%d paket; ayar dosyaları /etc/php/%s altında kaldı)", ver, len(pk), ver))
		return nil
	})
}

func (l *Linux) phpRepoStart(ctx context.Context) error {
	st := l.phpRepoState(ctx)
	if !st.Ubuntu {
		return fmt.Errorf("Ondřej Surý deposu yalnızca Ubuntu'da eklenebilir; Debian için deponun kendi yönergelerine bakın")
	}
	if st.Enabled {
		return fmt.Errorf("Ondřej Surý PHP deposu zaten etkin")
	}
	return l.runPHPJob("repo_add", "", func(c phpJobCtl) error {
		ctx := context.Background()
		c.step("gerekli paketler kuruluyor")
		if out, e := l.aptRun(phpInstallLimit, "install", "--", "software-properties-common", "ca-certificates"); e != nil {
			c.out(out)
			return fmt.Errorf("gerekli paketler kurulamadı: %s", shortErr(e))
		}
		c.step("depo ekleniyor (ppa:ondrej/php)")
		cctx, cancel := context.WithTimeout(ctx, phpUpdateLimit)
		// --no-update: add-apt-repository would otherwise run its own apt update without our lock timeout;
		// the aptRun update below does it with one
		out, e := l.H.Run(cctx, "", "env", "DEBIAN_FRONTEND=noninteractive", "add-apt-repository", "-y", "--no-update", "ppa:ondrej/php")
		cancel()
		if e != nil {
			c.out(out)
			return fmt.Errorf("depo eklenemedi: %s", shortErr(e))
		}
		c.did("depo eklendi")
		c.step("paket listeleri yenileniyor")
		if o, e := l.aptRun(phpUpdateLimit, "update"); e != nil {
			c.out(o)
			return fmt.Errorf("paket listeleri yenilenemedi: %s", shortErr(e))
		}
		if !l.phpRepoState(ctx).Enabled {
			return fmt.Errorf("depo eklendi görünüyor ama kaynak dosyası bulunamadı")
		}
		c.did("Ondřej Surý PHP deposu etkin")
		return nil
	})
}

// rhelPHPInstall: RHEL ailesinde (AlmaLinux/Rocky) dağıtım tek bir PHP sürümü sunar; panel sürüm kurup kaldırmaz ve
// üçüncü taraf (Remi) depo eklemez. Liste yalnız kurulu sürümü gösterir; install/remove/repo_add açık bir hata verir.
func (l *Linux) rhelPHPInstall(ctx context.Context, op sites.PHPInstallOp) (res sites.PHPInstallResult, err error) {
	switch op.Op {
	case "list", "status":
		res = sites.PHPInstallResult{Versions: []sites.PHPVersionInfo{}, Job: l.phpj.snapshot()}
		if op.Op == "status" {
			return res, nil
		}
		res.DiskFreeMB, res.DiskNeededMB = l.freeMB(ctx), sites.PHPInstallMinFreeMB
		if v := l.rhelPHPVersion(ctx); v != "" {
			vi := sites.PHPVersionInfo{Version: v, Installed: true, Default: true}
			if n, e := l.phpPools(ctx, v); e == nil {
				vi.Pools = n
			}
			vi.Missing = l.phpMissingPkgs(ctx, v)
			vi.RemoveBlock = "AlmaLinux/Rocky'de PHP sürümü dağıtımın tek sürümüdür; panel kaldırmaz"
			res.Versions = append(res.Versions, vi)
		}
		return res, nil
	case "install", "remove", "repo_add":
		return res, fmt.Errorf("AlmaLinux/Rocky'de dağıtım tek bir PHP sürümü sunar; panel PHP sürümü kurmaz/kaldırmaz ve üçüncü taraf PHP deposu eklemez. Başka bir sürüm için dağıtımın kendi PHP modüllerini kullanın")
	}
	return res, fmt.Errorf("bilinmeyen işlem")
}
