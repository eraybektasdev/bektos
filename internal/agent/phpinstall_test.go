package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bektos/bektos/internal/sites"
)

// pinstHost emulates the apt/dpkg side of a server (thread-safe: the install job runs in a goroutine).
type pinstHost struct {
	mu         sync.Mutex
	cmds       []string
	installed  map[string]bool     // php<v>-fpm present
	pools      map[string][]string // pool files per version (besides www.conf)
	poolSeq    map[string][][]string
	def        string            // `php` command version
	cands      map[string]string // apt candidates
	flipDef    string            // installing this version's cli takes over `php`
	ubuntu     bool
	repo       bool
	df         string
	failApt    string        // substring of an apt-get command that fails
	failOut    string        // output of that failure
	holdInst   chan struct{} // holds the php package install/remove apt run
	started    chan struct{}
	holdSys    chan struct{} // holds SysUpdates' `apt-get update -qq`
	sysStarted chan struct{}
	failFlip   bool                // the failing apt install still lets flipDef take over `php`
	suspended  map[string]string   // files in suspendDir -> content
	suspSeq    []map[string]string // successive suspendDir states, one per listing
	aptRunning bool
}

func newPinst() *pinstHost {
	return &pinstHost{installed: map[string]bool{"8.3": true}, pools: map[string][]string{}, poolSeq: map[string][][]string{}, def: "8.3",
		cands: map[string]string{"8.3": "8.3.6-0ubuntu0.24.04.4", "8.4": "8.4.2-1+ubuntu24.04.1+deb.sury.org+1"}, ubuntu: true,
		df: "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/vda1 40000000 10000000 30000000 25% /\n/dev/vda1 40000000 10000000 30000000 25% /\n"}
}

func (h *pinstHost) count(sub string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, c := range h.cmds {
		if strings.Contains(c, sub) {
			n++
		}
	}
	return n
}

func (h *pinstHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	h.mu.Lock()
	h.cmds = append(h.cmds, c)
	defer h.mu.Unlock()
	switch {
	case name == "ls" && c == "ls -1 /etc/php":
		var vs []string
		for v := range h.installed {
			vs = append(vs, v)
		}
		return strings.Join(vs, "\n"), nil
	case name == "ls" && strings.HasSuffix(c, "/fpm/pool.d"):
		v := strings.Split(c, "/")[3]
		if !h.installed[v] {
			return "", errors.New("no such dir")
		}
		p := h.pools[v]
		if q := h.poolSeq[v]; len(q) > 0 {
			p, h.poolSeq[v] = q[0], q[1:]
		}
		return "www.conf\n" + strings.Join(p, "\n"), nil
	case name == "ls" && c == "ls -1 /etc/apt/sources.list.d":
		if h.repo {
			return "ubuntu.sources\nondrej-ubuntu-php-noble.sources", nil
		}
		return "ubuntu.sources", nil
	case name == "cat" && c == "cat /etc/os-release":
		if h.ubuntu {
			return "NAME=\"Ubuntu\"\nID=ubuntu\nVERSION_ID=\"24.04\"", nil
		}
		return "NAME=\"Debian GNU/Linux\"\nID=debian", nil
	case name == "test" && len(args) == 2 && args[0] == "-x":
		for v := range h.installed {
			if args[1] == "/usr/sbin/php-fpm"+v {
				return "", nil
			}
		}
		return "", errNo
	case c == "ls -1 "+suspendDir:
		if len(h.suspSeq) > 0 {
			h.suspended, h.suspSeq = h.suspSeq[0], h.suspSeq[1:]
		}
		var fs []string
		for f := range h.suspended {
			fs = append(fs, f)
		}
		return strings.Join(fs, "\n"), nil
	case name == "cat" && len(args) == 2 && strings.HasPrefix(args[1], suspendDir+"/"):
		b, ok := h.suspended[strings.TrimPrefix(args[1], suspendDir+"/")]
		if !ok {
			return "", errNo
		}
		return b, nil
	case h.holdSys != nil && (name == "apt-get" && len(args) > 0 && args[0] == "update" || name == "env" && strings.Contains(c, "apt-get -o DPkg::Lock::Timeout=120 update -qq")):
		hold, st := h.holdSys, h.sysStarted
		h.mu.Unlock()
		close(st)
		<-hold
		h.mu.Lock()
		return "", nil
	case name == "php" && len(args) > 0 && args[0] == "-r":
		if h.def == "" {
			return "", errNo
		}
		return h.def, nil
	case strings.HasPrefix(name, "php") && len(args) == 1 && args[0] == "-m":
		return okMods, nil
	case name == "apt-cache":
		var b strings.Builder
		for _, a := range args[1:] {
			v := strings.TrimSuffix(strings.TrimPrefix(a, "php"), "-fpm")
			cand := h.cands[v]
			if cand == "" {
				cand = "(none)"
			}
			fmt.Fprintf(&b, "%s:\n  Installed: (none)\n  Candidate: %s\n  Version table:\n", a, cand)
		}
		return b.String(), nil
	case name == "df":
		return h.df, nil
	case name == "dpkg-query":
		var b strings.Builder
		for _, a := range args[2:] {
			v := strings.TrimSuffix(strings.TrimPrefix(strings.Split(a, "-")[0], "php"), "")
			if h.installed[v] {
				fmt.Fprintf(&b, "%s install ok installed\n", a)
			}
		}
		return b.String(), nil
	case name == "update-alternatives":
		h.def = strings.TrimPrefix(args[len(args)-1], "/usr/bin/php")
		return "", nil
	case strings.Contains(c, "add-apt-repository"):
		h.repo = true
		return "", nil
	case strings.HasPrefix(name, "php-fpm") && len(args) == 1 && args[0] == "-t":
		return "", nil
	case name == "systemctl":
		return "", nil
	case name == "env" && len(args) > 2 && strings.Contains(c, "apt-get"):
		if h.failApt != "" && strings.Contains(c, h.failApt) {
			if h.failFlip && h.flipDef != "" {
				h.def = h.flipDef
			}
			return h.failOut, errors.New("apt-get: exit status 100")
		}
		verb := ""
		for i, a := range args {
			if a == "install" || a == "remove" || a == "update" {
				verb = a
				args = args[i:]
				break
			}
		}
		if h.holdInst != nil && (verb == "install" || verb == "remove") && strings.Contains(c, "-fpm") {
			hold, st := h.holdInst, h.started
			h.mu.Unlock()
			close(st)
			<-hold
			h.mu.Lock()
		}
		switch verb {
		case "install":
			for _, a := range args {
				if strings.HasSuffix(a, "-fpm") {
					v := strings.TrimSuffix(strings.TrimPrefix(a, "php"), "-fpm")
					h.installed[v] = true
					if h.flipDef == v {
						h.def = v
					}
				}
			}
		case "remove":
			for _, a := range args {
				if strings.HasSuffix(a, "-fpm") {
					delete(h.installed, strings.TrimSuffix(strings.TrimPrefix(a, "php"), "-fpm"))
				}
			}
		}
		return "", nil
	}
	return "", nil
}
func (h *pinstHost) WriteFile(string, []byte, os.FileMode) error { return nil }
func (h *pinstHost) Remove(string) error                         { return nil }

func finish(t *testing.T, l *Linux) *sites.PHPJob {
	t.Helper()
	done := make(chan struct{})
	go func() { l.phpj.wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("iş bitmedi")
	}
	return l.phpj.snapshot()
}

func TestPHPInstallList(t *testing.T) {
	h := newPinst()
	h.installed["8.2"] = true
	h.pools["8.2"] = []string{"w1.conf"}
	h.installed["7.4"] = true
	l := &Linux{H: h}
	r, err := l.PHPInstall(sites.PHPInstallOp{Op: "list"})
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]sites.PHPVersionInfo{}
	for _, v := range r.Versions {
		by[v.Version] = v
	}
	if len(r.Versions) != 5 || r.Versions[0].Version != "8.5" || r.Versions[4].Version != "7.4" {
		t.Fatalf("sıra/adet: %+v", r.Versions)
	}
	if v := by["8.3"]; !v.Installed || !v.Default || v.CanRemove || !strings.Contains(v.RemoveBlock, "varsayılan") || v.CanInstall {
		t.Errorf("8.3: %+v", v)
	}
	if v := by["8.2"]; !v.Installed || v.Pools != 1 || v.CanRemove || !strings.Contains(v.RemoveBlock, "1 PHP havuzu") {
		t.Errorf("8.2: %+v", v)
	}
	if v := by["8.4"]; v.Installed || !v.Available || !v.CanInstall || v.Candidate == "" {
		t.Errorf("8.4: %+v", v)
	}
	if v := by["8.5"]; v.Available || v.CanInstall {
		t.Errorf("8.5 depoda yok: %+v", v)
	}
	if v := by["7.4"]; v.Managed || v.CanRemove || !v.Installed {
		t.Errorf("7.4 yönetilmiyor: %+v", v)
	}
	if r.DiskFreeMB < 20000 || r.DiskNeededMB != sites.PHPInstallMinFreeMB || !r.Repo.Ubuntu || r.Repo.Enabled {
		t.Errorf("disk/depo: %+v", r)
	}
	if h.count("apt-get") != 0 {
		t.Error("listeleme apt-get çalıştırmamalı")
	}
}

func TestPHPInstallFlow(t *testing.T) {
	h := newPinst()
	l := &Linux{H: h}
	r, err := l.PHPInstall(sites.PHPInstallOp{Op: "install", Version: "8.4"})
	if err != nil || r.Job == nil || r.Job.Action != "install" || r.Job.Version != "8.4" {
		t.Fatalf("%v %+v", err, r.Job)
	}
	j := finish(t, l)
	if j.State != "done" || j.Error != "" || j.Finished == nil {
		t.Fatalf("%+v", j)
	}
	// exactly the derived package set, in one install command, after an update
	want := "install -- php8.4-fpm php8.4-cli php8.4-common php8.4-mysql php8.4-curl php8.4-gd php8.4-mbstring php8.4-xml php8.4-zip php8.4-intl"
	var inst, upd bool
	for _, c := range h.cmds {
		if strings.Contains(c, "apt-get") {
			if strings.HasSuffix(c, want) {
				inst = true
				if !upd {
					t.Error("önce paket listesi yenilenmeli")
				}
				for _, o := range []string{"DEBIAN_FRONTEND=noninteractive", "DPkg::Lock::Timeout=120", "-y"} {
					if !strings.Contains(c, o) {
						t.Errorf("%q yok: %s", o, c)
					}
				}
			}
			if strings.HasSuffix(c, " update") {
				upd = true
			}
		}
	}
	if !inst || h.count("php-fpm8.4 -t") != 1 || h.count("systemctl enable --now php8.4-fpm") != 1 {
		t.Fatalf("komutlar: %v", h.cmds)
	}
	if h.count("update-alternatives") != 0 {
		t.Error("varsayılan değişmediyse update-alternatives çalışmamalı")
	}
	// the new version shows up as installed afterwards
	r, _ = l.PHPInstall(sites.PHPInstallOp{Op: "list"})
	for _, v := range r.Versions {
		if v.Version == "8.4" && !v.Installed {
			t.Error("8.4 kurulu görünmeli")
		}
	}
	if _, err = l.PHPInstall(sites.PHPInstallOp{Op: "install", Version: "8.4"}); err == nil || !strings.Contains(err.Error(), "zaten kurulu") {
		t.Errorf("ikinci kurulum: %v", err)
	}
}

func TestPHPInstallKeepsDefault(t *testing.T) {
	h := newPinst()
	h.flipDef = "8.4"
	l := &Linux{H: h}
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "install", Version: "8.4"}); err != nil {
		t.Fatal(err)
	}
	j := finish(t, l)
	if j.State != "done" || h.def != "8.3" || h.count("update-alternatives --set php /usr/bin/php8.3") != 1 {
		t.Fatalf("varsayılan korunmadı: def=%s %+v %v", h.def, j, h.cmds)
	}
}

func TestPHPInstallRejectsBadInput(t *testing.T) {
	h := newPinst()
	l := &Linux{H: h}
	for _, v := range []string{"", "7.4", "8.1", "9.9", "8.4; rm -rf /", "php8.4", "8.4-fpm", "../8.4", "8.4 ", "8.44"} {
		if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "install", Version: v}); err == nil {
			t.Errorf("%q kabul edildi", v)
		}
		if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "remove", Version: v}); err == nil {
			t.Errorf("%q kaldırma kabul edildi", v)
		}
	}
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "purge"}); err == nil {
		t.Error("bilinmeyen işlem")
	}
	if n := h.count("apt-get"); n != 0 {
		t.Fatalf("geçersiz girdide apt çalıştı (%d)", n)
	}
}

func TestPHPInstallDiskGuard(t *testing.T) {
	h := newPinst()
	h.df = "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/a 100 1 5000000 1% /\n/dev/b 100 1 300000 1% /var\n"
	l := &Linux{H: h}
	_, err := l.PHPInstall(sites.PHPInstallOp{Op: "install", Version: "8.4"})
	if err == nil || !strings.Contains(err.Error(), "yeterli boş alan yok") || !strings.Contains(err.Error(), "292 MB") {
		t.Fatalf("küçük disk: %v", err)
	}
	h.df = "garbage"
	if _, err = l.PHPInstall(sites.PHPInstallOp{Op: "install", Version: "8.4"}); err == nil || !strings.Contains(err.Error(), "okunamadı") {
		t.Fatalf("okunamayan disk: %v", err)
	}
	if h.count("apt-get") != 0 || l.phpj.snapshot() != nil {
		t.Error("disk denetimi başarısızken iş başlamamalı")
	}
}

func TestPHPInstallExpiredVersion(t *testing.T) {
	old := sites.PHPInstallable
	sites.PHPInstallable = append([]sites.PHPVerSpec{{Version: "8.4", EOL: "2020-01-01"}}, old...)
	defer func() { sites.PHPInstallable = old }()
	l := &Linux{H: newPinst()}
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "install", Version: "8.4"}); err == nil || !strings.Contains(err.Error(), "güvenlik desteği") {
		t.Fatalf("%v", err)
	}
	r, _ := l.PHPInstall(sites.PHPInstallOp{Op: "list"})
	for _, v := range r.Versions {
		if v.Version == "8.4" && (!v.Expired || v.CanInstall) {
			t.Errorf("süresi dolmuş sürüm kurulabilir görünüyor: %+v", v)
		}
	}
}

func TestPHPInstallFailureShortensOutput(t *testing.T) {
	h := newPinst()
	h.failApt = "install --"
	h.failOut = strings.Repeat("E: satır\n", 500) + "\x1b[31mE: Unable to locate package php8.4-fpm\x1b[0m\xff\n"
	l := &Linux{H: h}
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "install", Version: "8.4"}); err != nil {
		t.Fatal(err)
	}
	j := finish(t, l)
	if j.State != "failed" || !strings.Contains(j.Error, "paketler kurulamadı") || j.Finished == nil {
		t.Fatalf("%+v", j)
	}
	if len(j.Output) > phpOutMax+8 || !utf8.ValidString(j.Output) || strings.Contains(j.Output, "\x1b") || !strings.Contains(j.Output, "Unable to locate package") {
		t.Fatalf("çıktı kısaltılmadı/temizlenmedi (%d): %q", len(j.Output), j.Output)
	}
	if h.count("php-fpm8.4 -t") != 0 {
		t.Error("başarısız kurulumdan sonra doğrulama çalışmamalı")
	}
	// a failed job does not block the next one
	h.failApt = ""
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "install", Version: "8.4"}); err != nil {
		t.Fatalf("yeniden deneme: %v", err)
	}
	if j := finish(t, l); j.State != "done" {
		t.Fatalf("%+v", j)
	}
}

func TestPHPInstallNotInRepo(t *testing.T) {
	h := newPinst()
	l := &Linux{H: h}
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "install", Version: "8.5"}); err != nil {
		t.Fatal(err)
	}
	j := finish(t, l)
	if j.State != "failed" || !strings.Contains(j.Error, "Ondřej") {
		t.Fatalf("%+v", j)
	}
	if h.count("-- php8.5-fpm") != 0 {
		t.Error("depoda olmayan sürüm için kurulum denenmemeli")
	}
}

func TestPHPAptIsSingleLocked(t *testing.T) {
	h := newPinst()
	h.holdInst, h.started = make(chan struct{}), make(chan struct{})
	h.installed["8.2"] = true
	l := &Linux{H: h}
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "install", Version: "8.4"}); err != nil {
		t.Fatal(err)
	}
	<-h.started
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "install", Version: "8.4"}); err == nil || !strings.Contains(err.Error(), "sürüyor") {
		t.Errorf("ikinci iş: %v", err)
	}
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "remove", Version: "8.2"}); err == nil {
		t.Error("kurulum sürerken kaldırma başlamamalı")
	}
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "repo_add"}); err == nil {
		t.Error("kurulum sürerken depo ekleme başlamamalı")
	}
	if _, err := l.SysUpdates(sites.UpdOp{Op: "apply"}); err == nil || !strings.Contains(err.Error(), "apt kilitli") {
		t.Errorf("sistem güncellemesi apt kilidine saygı göstermeli: %v", err)
	}
	st, _ := l.PHPInstall(sites.PHPInstallOp{Op: "status"})
	if st.Job == nil || st.Job.State != "running" || st.Job.Step == "" {
		t.Errorf("durum: %+v", st.Job)
	}
	close(h.holdInst)
	if j := finish(t, l); j.State != "done" {
		t.Fatalf("%+v", j)
	}
}

func TestPHPRemove(t *testing.T) {
	h := newPinst()
	h.installed["8.2"] = true
	h.installed["8.4"] = true
	h.pools["8.4"] = []string{"bektos-webmail.conf"}
	l := &Linux{H: h}
	for v, want := range map[string]string{"8.3": "varsayılan", "8.4": "1 PHP havuzu", "8.5": "kurulu değil", "7.4": "izinli listede değil"} {
		if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "remove", Version: v}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", v, err)
		}
	}
	if h.count("apt-get") != 0 {
		t.Fatal("reddedilen kaldırmada apt çalıştı")
	}
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "remove", Version: "8.2"}); err != nil {
		t.Fatal(err)
	}
	j := finish(t, l)
	if j.State != "done" || h.installed["8.2"] || !h.installed["8.3"] {
		t.Fatalf("%+v %v", j, h.installed)
	}
	if h.count("remove -- php8.2-fpm php8.2-cli") != 1 || h.count("purge") != 0 {
		t.Fatalf("komutlar: %v", h.cmds)
	}
}

func TestPHPRemoveLastVersionAndRecheck(t *testing.T) {
	h := newPinst()
	l := &Linux{H: h}
	h.def = ""
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "remove", Version: "8.3"}); err == nil || !strings.Contains(err.Error(), "tek PHP") {
		t.Fatalf("tek sürüm: %v", err)
	}
	// a pool appears between the request and the job: the job re-checks and refuses
	h = newPinst()
	h.installed["8.2"] = true
	h.poolSeq["8.2"] = [][]string{{}, {"wabc.conf"}}
	l = &Linux{H: h}
	if err := l.phpRemoveStart(context.Background(), "8.2"); err != nil { // not PHPInstall: its trailing list would also read the pools
		t.Fatal(err)
	}
	j := finish(t, l)
	if j.State != "failed" || !strings.Contains(j.Error, "1 PHP havuzu") || h.count("apt-get") != 0 || !h.installed["8.2"] {
		t.Fatalf("yeniden denetim: %+v %v", j, h.cmds)
	}
}

func TestPHPRepoAdd(t *testing.T) {
	h := newPinst()
	h.ubuntu = false
	l := &Linux{H: h}
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "repo_add"}); err == nil || !strings.Contains(err.Error(), "Ubuntu") {
		t.Fatalf("debian: %v", err)
	}
	h.ubuntu = true
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "repo_add"}); err != nil {
		t.Fatal(err)
	}
	j := finish(t, l)
	if j.State != "done" || h.count("add-apt-repository -y --no-update ppa:ondrej/php") != 1 || h.count("install -- software-properties-common ca-certificates") != 1 {
		t.Fatalf("%+v %v", j, h.cmds)
	}
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "repo_add"}); err == nil || !strings.Contains(err.Error(), "zaten etkin") {
		t.Fatalf("ikinci ekleme: %v", err)
	}
	r, _ := l.PHPInstall(sites.PHPInstallOp{Op: "list"})
	if !r.Repo.Enabled {
		t.Error("depo etkin görünmeli")
	}
}

func TestPHPAptTimeout(t *testing.T) {
	h := &slowApt{pinstHost: newPinst()}
	l := &Linux{H: h}
	out, err := l.aptRun(20*time.Millisecond, "update")
	if err == nil || !strings.Contains(err.Error(), "zaman aşımı") || out != "" {
		t.Fatalf("%q %v", out, err)
	}
}

type slowApt struct{ *pinstHost }

func (s *slowApt) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

func TestTailOut(t *testing.T) {
	if got := tailOut("  \x1b[1mhello\x1b[0m\x00\n"); got != "hello" {
		t.Errorf("%q", got)
	}
	long := strings.Repeat("ç", 2000)
	if got := tailOut(long); len(got) > phpOutMax+4 || !utf8.ValidString(got) || !strings.HasPrefix(got, "…") {
		t.Errorf("%d", len(got))
	}
}

// a failed apt install whose php-cli already took over `php` still gets the old default back
func TestPHPInstallFailureKeepsDefault(t *testing.T) {
	h := newPinst()
	h.flipDef, h.failFlip = "8.4", true
	h.failApt = "install --"
	l := &Linux{H: h}
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "install", Version: "8.4"}); err != nil {
		t.Fatal(err)
	}
	j := finish(t, l)
	if j.State != "failed" || !strings.Contains(j.Error, "paketler kurulamadı") {
		t.Fatalf("%+v", j)
	}
	if h.def != "8.3" || h.count("update-alternatives --set php /usr/bin/php8.3") != 1 {
		t.Fatalf("başarısız kurulumda varsayılan geri alınmadı: def=%s %v", h.def, h.cmds)
	}
	if !strings.Contains(strings.Join(j.Steps, "|"), "PHP 8.3 olarak korundu") {
		t.Errorf("adım yazılmadı: %v", j.Steps)
	}
	// nothing changed: no update-alternatives call
	h2 := newPinst()
	h2.failApt = "install --"
	l2 := &Linux{H: h2}
	if _, err := l2.PHPInstall(sites.PHPInstallOp{Op: "install", Version: "8.4"}); err != nil {
		t.Fatal(err)
	}
	if j := finish(t, l2); j.State != "failed" || h2.count("update-alternatives") != 0 {
		t.Fatalf("%+v %v", j, h2.cmds)
	}
}

// an unreadable default `php` must not disable the default-version guard
func TestPHPRemoveRefusesUnknownDefault(t *testing.T) {
	h := newPinst()
	h.installed["8.2"] = true
	h.def = ""
	l := &Linux{H: h}
	_, err := l.PHPInstall(sites.PHPInstallOp{Op: "remove", Version: "8.2"})
	if err == nil || !strings.Contains(err.Error(), "varsayılan PHP sürümü okunamadı") {
		t.Fatalf("%v", err)
	}
	r, _ := l.PHPInstall(sites.PHPInstallOp{Op: "list"})
	for _, v := range r.Versions {
		if v.Installed && v.Managed && v.CanRemove {
			t.Errorf("varsayılan okunamazken kaldırılabilir görünüyor: %+v", v)
		}
	}
	if h.count("apt-get") != 0 || l.phpj.snapshot() != nil {
		t.Error("iş başlamamalı")
	}
}

// a suspended WordPress site has no pool file (suspend.go moves it aside) but still needs its version to resume
func TestPHPRemoveRefusesSuspendedSite(t *testing.T) {
	h := newPinst()
	h.installed["8.2"] = true
	h.suspended = map[string]string{
		"a.example.json":  `{"at":"2026-12-01T00:00:00Z","kind":"wordpress","php_ver":"8.2"}`,
		"a.example.pool":  "[wabc]",
		"a.example.caddy": "a.example {}",
		"s.example.json":  `{"at":"2026-12-01T00:00:00Z","kind":"static"}`,
		"e.example.json":  "",
	}
	l := &Linux{H: h}
	_, err := l.PHPInstall(sites.PHPInstallOp{Op: "remove", Version: "8.2"})
	if err == nil || !strings.Contains(err.Error(), "1 askıdaki site") {
		t.Fatalf("askıdaki site sayılmadı: %v", err)
	}
	r, _ := l.PHPInstall(sites.PHPInstallOp{Op: "list"})
	for _, v := range r.Versions {
		if v.Version == "8.2" && (v.CanRemove || !strings.Contains(v.RemoveBlock, "askıdaki")) {
			t.Errorf("liste: %+v", v)
		}
	}
	// an unreadable state file refuses too
	h.suspended = map[string]string{"b.example.json": "{bozuk"}
	if _, err = l.PHPInstall(sites.PHPInstallOp{Op: "remove", Version: "8.2"}); err == nil || !strings.Contains(err.Error(), "askıdaki siteler okunamadı") {
		t.Fatalf("bozuk durum dosyası: %v", err)
	}
	if h.count("apt-get") != 0 {
		t.Fatal("reddedilen kaldırmada apt çalıştı")
	}
	// a site suspended on another version does not block; the job re-checks and then removes
	h.suspended = map[string]string{"c.example.json": `{"kind":"wordpress","php_ver":"8.3"}`}
	if _, err = l.PHPInstall(sites.PHPInstallOp{Op: "remove", Version: "8.2"}); err != nil {
		t.Fatal(err)
	}
	if j := finish(t, l); j.State != "done" || h.installed["8.2"] {
		t.Fatalf("%+v", j)
	}
}

// the suspension appears between the request and the job: the re-check under l.mu refuses
func TestPHPRemoveRecheckSeesSuspension(t *testing.T) {
	h := newPinst()
	h.installed["8.2"] = true
	h.suspSeq = []map[string]string{{}, {"a.example.json": `{"kind":"wordpress","php_ver":"8.2"}`}}
	l := &Linux{H: h}
	if err := l.phpRemoveStart(context.Background(), "8.2"); err != nil { // not PHPInstall: its trailing list would also read the state
		t.Fatal(err)
	}
	j := finish(t, l)
	if j.State != "failed" || !strings.Contains(j.Error, "askıdaki site") || h.count("apt-get") != 0 || !h.installed["8.2"] {
		t.Fatalf("yeniden denetim: %+v %v", j, h.cmds)
	}
}

func waitOrFail(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("%s beklemede kaldı (reddedilmeliydi)", what)
	}
}

// reverse direction: while Sistem güncellemeleri runs apt, no PHP job starts (and none waits on l.mu)
func TestPHPJobRefusedDuringSysUpdates(t *testing.T) {
	h := newPinst()
	h.installed["8.2"] = true
	h.holdSys, h.sysStarted = make(chan struct{}), make(chan struct{})
	l := &Linux{H: h}
	sysErr := make(chan error, 1)
	go func() { _, e := l.SysUpdates(sites.UpdOp{Op: "check"}); sysErr <- e }()
	<-h.sysStarted
	for _, op := range []sites.PHPInstallOp{{Op: "install", Version: "8.4"}, {Op: "remove", Version: "8.2"}, {Op: "repo_add"}} {
		op := op
		waitOrFail(t, op.Op, func() {
			if _, err := l.PHPInstall(op); err == nil || !strings.Contains(err.Error(), "Sistem güncellemeleri") {
				t.Errorf("%s: %v", op.Op, err)
			}
		})
	}
	if l.phpj.snapshot() != nil || h.count("env DEBIAN_FRONTEND") != 1 { // 1: the held `apt-get update` of SysUpdates itself
		t.Fatalf("güncelleme sürerken PHP işi başladı: %v", h.cmds)
	}
	close(h.holdSys)
	if e := <-sysErr; e != nil {
		t.Fatal(e)
	}
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "install", Version: "8.4"}); err != nil {
		t.Fatalf("güncelleme bitince kurulum: %v", err)
	}
	if j := finish(t, l); j.State != "done" {
		t.Fatalf("%+v", j)
	}
}

// while a removal holds l.mu for its apt run, Sistem güncellemeleri refuses at once instead of hanging on the lock
func TestSysUpdatesRefusedDuringRemoval(t *testing.T) {
	h := newPinst()
	h.installed["8.2"] = true
	h.holdInst, h.started = make(chan struct{}), make(chan struct{})
	l := &Linux{H: h}
	if _, err := l.PHPInstall(sites.PHPInstallOp{Op: "remove", Version: "8.2"}); err != nil {
		t.Fatal(err)
	}
	<-h.started
	for _, op := range []string{"check", "apply"} {
		op := op
		waitOrFail(t, op, func() {
			if _, err := l.SysUpdates(sites.UpdOp{Op: op}); err == nil || !strings.Contains(err.Error(), "apt kilitli") {
				t.Errorf("%s: %v", op, err)
			}
		})
	}
	waitOrFail(t, "list", func() {
		if _, err := l.SysUpdates(sites.UpdOp{Op: "list"}); err != nil {
			t.Errorf("list: %v", err)
		}
	})
	close(h.holdInst)
	if j := finish(t, l); j.State != "done" || h.installed["8.2"] {
		t.Fatalf("%+v", j)
	}
	if _, err := l.SysUpdates(sites.UpdOp{Op: "check"}); err != nil {
		t.Fatalf("kaldırma bitince güncelleme: %v", err)
	}
}
