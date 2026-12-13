package install

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// helpers: betikteki "# >>> name" ... "# <<< name" bloğunu çıkarıp bash ile çalıştırır (gerçek betik kodu sınanır).
func helpers(t *testing.T, script, name string) string {
	t.Helper()
	b, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	i := strings.Index(s, "# >>> "+name)
	j := strings.Index(s, "# <<< "+name)
	if i < 0 || j < i {
		t.Fatalf("%s içinde %q bloğu yok", script, name)
	}
	return s[i:j]
}

func bash(t *testing.T, lib, body string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "lib.sh")
	if err := os.WriteFile(f, []byte(lib), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", "-c", "set -u; . "+f+"; "+body).CombinedOutput()
	if err != nil {
		t.Fatalf("bash: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// KURU-GUV-4 / KURU-SAG-3: sağlık adresi kurulu birimin -addr değerinden okunur (eskiden yalnız PANEL_ADDR ya da 8443).
func TestUpdateHealthAddrFromUnit(t *testing.T) {
	lib := helpers(t, "update.sh", "bektos-update-helpers")
	dir := t.TempDir()
	unit := write(t, filepath.Join(dir, "bektos.service"), "[Service]\nUser=bektos\nExecStart=/usr/local/bin/paneld -addr 127.0.0.1:9000 -secure-cookies -trust-proxy -db /var/lib/bektos/bektos.db -agent-socket /run/bektos/agent.sock\n")
	if got := bash(t, lib, "panel_addr_from_unit "+unit); got != "127.0.0.1:9000" {
		t.Fatalf("addr = %q", got)
	}
	none := write(t, filepath.Join(dir, "x.service"), "[Service]\nExecStart=/usr/local/bin/paneld -db x\n")
	if got := bash(t, lib, "panel_addr_from_unit "+none); got != "" {
		t.Fatalf("-addr yokken boş beklenir: %q", got)
	}
	if got := bash(t, lib, "panel_addr_from_unit "+filepath.Join(dir, "yok")); got != "" {
		t.Fatalf("dosya yokken boş beklenir: %q", got)
	}
	for in, want := range map[string]string{
		"127.0.0.1:9000": "http://127.0.0.1:9000/api/v1/health",
		":8443":          "http://127.0.0.1:8443/api/v1/health",
		"0.0.0.0:8443":   "http://127.0.0.1:8443/api/v1/health",
		"[::]:8443":      "http://[::1]:8443/api/v1/health",
		"[::1]:8443":     "http://[::1]:8443/api/v1/health",
	} {
		if got := bash(t, lib, "health_url '"+in+"'"); got != want {
			t.Errorf("health_url(%s) = %q, want %q", in, got, want)
		}
	}
}

// KURU-GUV-3 / KURU-SAG-1: WAL kipindeki canlı veritabanının yedeği son işlemleri de içermeli.
func TestUpdateDBBackupIncludesWAL(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 yok")
	}
	lib := helpers(t, "update.sh", "bektos-update-helpers")
	dir := t.TempDir()
	live := filepath.Join(dir, "bektos.db")
	db, err := sql.Open("sqlite", live+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE t(v TEXT); INSERT INTO t VALUES ('eski'); INSERT INTO t VALUES ('yeni-wal-da')`); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(live + "-wal"); err != nil || st.Size() == 0 {
		t.Skipf("WAL dosyası oluşmadı (%v): test geçerli değil", err)
	}
	// eski yöntem (düz cp) WAL'deki satırları taşımaz
	plain := filepath.Join(dir, "plain.db")
	if b, err := os.ReadFile(live); err != nil || os.WriteFile(plain, b, 0o600) != nil {
		t.Fatal(err)
	}
	if n := tryCountRows(plain); n == 2 {
		t.Log("düz cp bu sürümde tüm satırları taşıdı; yine de tutarlı yedek denenir")
	} else {
		t.Logf("düz cp (eski yöntem) %d satır taşıdı (-1: tablo bile yok): eski yedek bu yüzden güvenilmezdi", n)
	}
	bak := filepath.Join(dir, "bak.db")
	bash(t, lib, "db_backup '"+live+"' '"+bak+"'")
	if n := countRows(t, bak); n != 2 {
		t.Fatalf("yedekte %d satır var, 2 bekleniyordu (WAL'deki işlem eksik)", n)
	}
}

func tryCountRows(path string) int {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return -1
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM t`).Scan(&n); err != nil {
		return -1
	}
	return n
}

func countRows(t *testing.T, path string) int {
	t.Helper()
	n := tryCountRows(path)
	if n < 0 {
		t.Fatalf("%s okunamadı", path)
	}
	return n
}

// Yedek alınamazsa (sqlite3 yok ya da bozuk kaynak) db_backup 2 döner ve yarım dosya bırakmaz.
func TestUpdateDBBackupFailureLeavesNothing(t *testing.T) {
	lib := helpers(t, "update.sh", "bektos-update-helpers")
	dir := t.TempDir()
	bad := write(t, filepath.Join(dir, "bad.db"), "bu bir sqlite dosyası değil, ama yeterince uzun bir metin: 0123456789012345678901234567890123456789")
	out := bash(t, lib, "db_backup '"+bad+"' '"+dir+"/o.db'; echo rc=$?")
	if !strings.HasSuffix(out, "rc=2") {
		t.Fatalf("bozuk kaynak için rc=2 beklenir: %q", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "o.db")); err == nil {
		t.Fatal("başarısız yedek dosya bırakmamalı")
	}
}

// KURU-SAG-2: geri dönüşte veritabanı yedekten geri konur; yeni sürümün bıraktığı -wal/-shm eski dosyayla karışmaz.
func TestUpdateDBRestoreDropsStaleWAL(t *testing.T) {
	lib := helpers(t, "update.sh", "bektos-update-helpers")
	dir := t.TempDir()
	live := write(t, filepath.Join(dir, "bektos.db"), "YENI-SEMA")
	write(t, live+"-wal", "yeni wal")
	write(t, live+"-shm", "yeni shm")
	bak := write(t, filepath.Join(dir, "yedek.db"), "ESKI-SEMA")
	bash(t, lib, "db_restore '"+bak+"' '"+live+"'")
	if b, _ := os.ReadFile(live); string(b) != "ESKI-SEMA" {
		t.Fatalf("canlı db yedekten gelmedi: %q", b)
	}
	for _, s := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(live + s); err == nil {
			t.Fatalf("bayat %s kaldı", s)
		}
	}
}

// KURU-SAG-2: yedekler zaman damgalı dizinlerde tutulur, en yeni N kalır, ilgisiz girdilere dokunulmaz.
func TestUpdatePruneBackups(t *testing.T) {
	lib := helpers(t, "update.sh", "bektos-update-helpers")
	root := t.TempDir()
	names := []string{"20260101-010101", "20260102-010101", "20260103-010101", "20260104-010101", "20260105-010101", "20260106-010101", "20260107-010101"}
	for _, n := range names {
		if err := os.Mkdir(filepath.Join(root, n), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(root, "paneld"), "eski düzenden kalan dosya")
	bash(t, lib, "prune_backups '"+root+"' 5")
	for i, n := range names {
		_, err := os.Stat(filepath.Join(root, n))
		if i < 2 && err == nil {
			t.Errorf("%s silinmeliydi", n)
		}
		if i >= 2 && err != nil {
			t.Errorf("%s korunmalıydı", n)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "paneld")); err != nil {
		t.Error("ilgisiz dosyaya dokunulmamalı")
	}
}

// KURU-SAG-4: yeniden kurulumda mevcut birimdeki bayraklar ve panel alan adı okunur (düşürülmez).
func TestInstallRerunPreservesSettings(t *testing.T) {
	lib := helpers(t, "install.sh", "bektos-install-helpers")
	dir := t.TempDir()
	unit := write(t, filepath.Join(dir, "bektos.service"), "[Service]\nExecStart=/usr/local/bin/paneld -addr 127.0.0.1:9000 -secure-cookies -trust-proxy -db /var/lib/bektos/bektos.db\n")
	if got := bash(t, lib, "panel_addr_from_unit "+unit); got != "127.0.0.1:9000" {
		t.Fatalf("addr = %q", got)
	}
	for flag, want := range map[string]string{"-secure-cookies": "yes", "-trust-proxy": "yes", "-auto-update": "no", "-trust": "no"} {
		got := bash(t, lib, "if unit_has_flag "+unit+" "+flag+"; then echo yes; else echo no; fi")
		if got != want {
			t.Errorf("unit_has_flag %s = %s, want %s", flag, got, want)
		}
	}
	plain := write(t, filepath.Join(dir, "plain.service"), "[Service]\nExecStart=/usr/local/bin/paneld -addr 127.0.0.1:8443  -db /x\n")
	if got := bash(t, lib, "if unit_has_flag "+plain+" -trust-proxy; then echo yes; else echo no; fi"); got != "no" {
		t.Errorf("bayraksız birim: %s", got)
	}
	caddy := write(t, filepath.Join(dir, "_panel.caddy"), "Panel.Ornek.com {\n\tencode zstd gzip\n\treverse_proxy 127.0.0.1:9000 {\n\t\theader_up X-Bektos-Proxy abc\n\t}\n}\n")
	if got := bash(t, lib, "panel_domain_from_caddy "+caddy); got != "panel.ornek.com" {
		t.Fatalf("domain = %q", got)
	}
	if got := bash(t, lib, "panel_domain_from_caddy "+filepath.Join(dir, "yok")); got != "" {
		t.Fatalf("dosya yokken boş beklenir: %q", got)
	}
}

// Temiz sunucuda (birim/Caddy dosyası yok) yardımcılar set -e -o pipefail altında betiği düşürmemeli:
// gerçek Debian 12 kurulumunda install.sh sessizce çıkış 2 ile bitmişti.
func TestHelpersSurviveStrictModeOnCleanServer(t *testing.T) {
	for _, tc := range []struct{ script, marker, call string }{
		{"install.sh", "bektos-install-helpers", "x=\"$(panel_addr_from_unit /yok/bektos.service)\"; y=\"$(panel_domain_from_caddy /yok/_panel.caddy)\"; echo ok${x}${y}"},
		{"update.sh", "bektos-update-helpers", "x=\"$(panel_addr_from_unit /yok/bektos.service)\"; echo ok${x}"},
	} {
		lib := helpers(t, tc.script, tc.marker)
		f := filepath.Join(t.TempDir(), "lib.sh")
		if err := os.WriteFile(f, []byte(lib), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("bash", "-c", "set -euo pipefail; . "+f+"; "+tc.call).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != "ok" {
			t.Fatalf("%s: err=%v out=%q", tc.script, err, out)
		}
	}
}

// Yeniden kurulumda (PANEL_DOMAIN eklenince) birim değişir; `enable --now` çalışan süreci yeniden başlatmaz.
// Gerçek Debian sunucuda panel -secure-cookies/-trust-proxy olmadan çalışmaya devam etmişti.
func TestInstallRestartsServicesAfterUnitChange(t *testing.T) {
	b, err := os.ReadFile("install.sh")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, "enable --now bektos-agent bektos") {
		t.Fatal("enable --now çalışan servisi yeniden başlatmaz; restart kullanın")
	}
	if !strings.Contains(s, "systemctl restart bektos-agent bektos") {
		t.Fatal("daemon-reload sonrası restart yok")
	}
}

// Ubuntu 22.04'te fail2ban paketi kurulunca servis etkin/başlamış olmuyordu (gerçek sunucuda "Could not find server").
func TestInstallEnablesFail2ban(t *testing.T) {
	b, err := os.ReadFile("install.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "systemctl enable --now fail2ban") {
		t.Fatal("install.sh fail2ban servisini etkinleştirmiyor")
	}
}

func TestGetShSyntaxAndSafety(t *testing.T) {
	if out, err := exec.Command("bash", "-n", "get.sh").CombinedOutput(); err != nil {
		t.Fatalf("bash -n get.sh: %v\n%s", err, out)
	}
	b, err := os.ReadFile("get.sh")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{
		"set -euo pipefail",
		`id -u`,        // root denetimi
		"sha256sum -c", // sağlama doğrulaması
		"SHA256SUMS",
		"uyuşmuyor", // uyuşmazlıkta iptal
		"--proto '=https'",
		"PANEL_DOMAIN",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("get.sh içinde %q yok", want)
		}
	}
	// Doğrulamadan önce bash'e boru yapılmamalı
	for _, ln := range strings.Split(s, "\n") {
		l := strings.TrimSpace(ln)
		if strings.HasPrefix(l, "#") {
			continue
		}
		if strings.HasSuffix(l, "| bash") || strings.HasSuffix(l, "| sh") || strings.Contains(l, "| bash ") {
			t.Errorf("get.sh doğrulanmamış içeriği kabuğa borulamamalı: %s", l)
		}
	}
	if strings.Index(s, "sha256sum -c") > strings.Index(s, "install/install.sh\" ] ||") {
		t.Error("SHA-256 doğrulaması install.sh çalıştırılmadan önce gelmeli")
	}
}

func TestGetShRefusesNonRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root olarak koşuluyor")
	}
	out, err := exec.Command("bash", "get.sh").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "root") {
		t.Fatalf("root değilken reddetmeli: %v\n%s", err, out)
	}
}

// /etc/os-release'i ana kabukta kaynak almak VERSION değişkenini ezer ("24.04.5 LTS (…)") ve get.sh
// BEKTOS_VERSION doğrulamasında düşer; gerçek sunucuda (Ubuntu 24.04) görüldü.
func TestGetShDoesNotSourceOsReleaseInMainShell(t *testing.T) {
	b, err := os.ReadFile("get.sh")
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), ". /etc/os-release") {
			t.Fatalf("get.sh:%d ana kabukta os-release kaynak alıyor; alt kabuk kullanın", i+1)
		}
	}
}
