package agent

import (
	"compress/gzip"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// The tests below cover denetim 2. küme (DOSY-GUV-1, SITE-GUV-2, SITE-SAG-1, YEDE-GUV-1, YEDE-SAG-3): an untrusted SQL
// dump must never reach a mysql client that runs as root or logs in as MariaDB root, and a restore must never unpack
// into a folder the tenant owns.

// noRootSQLLoad fails when any dump is still fed to a root mysql client (the old `SOURCE file` pattern) and returns the
// loader invocations.
func noRootSQLLoad(t *testing.T, h *fakeHost) []string {
	t.Helper()
	var loads []string
	for i, c := range h.cmds {
		if strings.Contains(h.stdins[i], "SOURCE ") {
			t.Fatalf("dump still loaded by root's mysql client via SOURCE: %s <<< %q", c, h.stdins[i])
		}
		if strings.HasPrefix(c, "bash -c "+loadDumpScript+" _ ") {
			loads = append(loads, strings.TrimPrefix(c, "bash -c "+loadDumpScript+" _ "))
		}
	}
	return loads
}

// sqlHost answers what the restore asks about the site's wp-config.php and the unpacked archive.
type sqlHost struct {
	*bxHost
	wpConfig string // what the site user reads from public/wp-config.php
	special  string // what find reports as device/fifo/socket in the stage
}

func (s *sqlHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	switch {
	case name == "runuser" && strings.HasSuffix(c, "-- cat -- "+sitesRoot+"/ornek.com/public/wp-config.php"):
		s.rec(c)
		return s.wpConfig, nil
	case name == "find" && strings.Contains(c, "-type c"):
		s.rec(c)
		return s.special, nil
	}
	return s.bxHost.Run(ctx, stdin, name, args...)
}

func TestRestoreLoadsDumpAsSiteUserFromRootOnlyStage(t *testing.T) {
	id := ident("ornek.com")
	h := &sqlHost{bxHost: newBX(true, wpListing), wpConfig: "<?php define( 'DB_NAME', '" + id + "' );\ndefine( 'DB_PASSWORD', 'site-parola-123' );"}
	if _, err := (&Linux{H: h}).Restore("ornek.com", "20200101000000.tar.gz"); err != nil {
		t.Fatal(err)
	}
	f := h.fakeHost
	stage := sitesRoot + "/.restore-ornek.com"
	// the stage is root's, outside the site home, and nothing is ever handed to the tenant inside it before the end
	if !f.has("install -d -o root -g root -m 0700 " + stage) {
		t.Fatalf("stage must be root-only: %v", f.cmds)
	}
	for _, c := range f.cmds {
		if strings.Contains(c, sitesRoot+"/ornek.com/.restore") {
			t.Fatalf("stage inside the tenant's home: %s", c)
		}
		if strings.HasPrefix(c, "tar ") && strings.Contains(c, "-xzf") && (!strings.Contains(c, "--no-same-owner") || strings.Contains(c, " --same-owner")) {
			t.Fatalf("archive ownership must not be applied: %s", c)
		}
		if strings.HasPrefix(c, "install -d -o "+id) && strings.Contains(c, stage) {
			t.Fatalf("stage owned by the tenant: %s", c)
		}
	}
	if !f.has("chown -R -h " + id + ":" + id + " " + stage + "/public") {
		t.Fatalf("files must be given to the site explicitly (no link follow): %v", f.cmds)
	}
	if i := idx(f, "find "+stage); i < 0 || i > idx(f, "chown -R -h") {
		t.Fatalf("special files must be checked right after unpacking: %v", f.cmds)
	}
	loads := noRootSQLLoad(t, f)
	if len(loads) != 1 { // the extra database is gone in this fake (listExtraDBs finds none), only db.sql loads
		t.Fatalf("loads: %v", loads)
	}
	if want := stage + "/db.sql " + sqlTmpPrefix + "Ab12Cd/client.cnf " + id + " plain " + id; loads[0] != want {
		t.Fatalf("load = %q, want %q", loads[0], want)
	}
	// the site's own login (read as the site user), not root and not a throw-away user
	cnf := f.files[sqlTmpPrefix+"Ab12Cd/client.cnf"]
	if !strings.Contains(cnf, "user=\""+id+"\"") || !strings.Contains(cnf, "password=\"site-parola-123\"") || f.modes[sqlTmpPrefix+"Ab12Cd/client.cnf"] != 0o400 {
		t.Fatalf("login file: %q", cnf)
	}
	if f.has("cat -- "+sitesRoot+"/ornek.com/public/wp-config.php") && !f.has("runuser -u "+id+" -- cat -- ") {
		t.Fatal("wp-config.php must be read as the site user")
	}
	if strings.Contains(strings.Join(f.stdins, "\n"), "CREATE USER 'bkimp_") {
		t.Fatal("site login known: no throw-away user needed")
	}
}

func TestRestoreFallsBackToTmpLoginForOddPasswords(t *testing.T) {
	id := ident("ornek.com")
	// a newline would start a new option line in the login file (e.g. a different user): never written, a throw-away
	// account with rights on this database only is used instead
	for _, cfg := range []string{"", "define('DB_PASSWORD', 'x\nuser=root');", "define('DB_PASSWORD', 'a\\b');"} {
		h := &sqlHost{bxHost: newBX(true, "db.sql\npublic/wp-config.php"), wpConfig: cfg}
		if _, err := (&Linux{H: h}).Restore("ornek.com", "20200101000000.tar.gz"); err != nil {
			t.Fatal(err)
		}
		all := strings.Join(h.fakeHost.stdins, "\n")
		if !strings.Contains(all, "GRANT ALL PRIVILEGES ON `"+id+"`.* TO 'bkimp_") || strings.Contains(all, "ON *.*") || !strings.Contains(all, "DROP USER IF EXISTS 'bkimp_") {
			t.Fatalf("%q: throw-away login expected: %s", cfg, all)
		}
		if c := h.fakeHost.files[sqlTmpPrefix+"Ab12Cd/client.cnf"]; strings.Contains(c, "root") || strings.Count(c, "\n") != 4 {
			t.Fatalf("%q: login file: %q", cfg, c)
		}
		if len(noRootSQLLoad(t, h.fakeHost)) != 1 {
			t.Fatal("one load expected")
		}
	}
}

func TestRestoreExtraDBsUseScopedLoginAsSiteUser(t *testing.T) {
	l, h := newXDBHost("ornek.com")
	if _, err := l.ExtraDB("ornek.com", sites.ExtraDBOp{Op: "create", Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	h.fakeHost.cmds, h.fakeHost.stdins = nil, nil
	id := ident("ornek.com")
	l.restoreExtraDBs(context.Background(), id, "/stage", "db.sql\nextra-shop.sql", func(string) {})
	loads := noRootSQLLoad(t, h.fakeHost)
	if len(loads) != 1 || loads[0] != "/stage/extra-shop.sql "+sqlTmpPrefix+"Ab12Cd/client.cnf "+id+"_shop plain "+id {
		t.Fatalf("loads: %v", loads)
	}
	all := strings.Join(h.fakeHost.stdins, "\n")
	if !strings.Contains(all, "GRANT ALL PRIVILEGES ON `"+id+"_shop`.* TO 'bkimp_") || strings.Contains(all, "ON *.*") {
		t.Fatalf("scoped login: %s", all)
	}
}

func TestRestoreRefusesDeviceNodes(t *testing.T) {
	h := &sqlHost{bxHost: newBX(true, wpListing), special: sitesRoot + "/.restore-ornek.com/public/mem"}
	if _, err := (&Linux{H: h}).Restore("ornek.com", "20200101000000.tar.gz"); err == nil || !strings.Contains(err.Error(), "aygıt") {
		t.Fatalf("archive with a device node accepted: %v", err)
	}
	if h.has("/.public.old") || h.has("chown -R") || len(noRootSQLLoad(t, h.fakeHost)) != 0 {
		t.Fatalf("nothing may be restored: %v", h.cmds)
	}
	if !h.has("rm -rf -- " + sitesRoot + "/.restore-ornek.com") {
		t.Fatal("stage must be cleaned up")
	}

	hp := &sqlHost{bxHost: newBX(true, wpListing), special: "x"}
	if _, err := (&Linux{H: hp}).BackupAdmin("ornek.com", sites.BackupOp{Op: "restore_path", Name: "20200101000000.tar.gz", Path: "wp-content/uploads/a.jpg"}); err == nil {
		t.Fatal("single-file restore of a device accepted")
	}
	if hp.has("cp -aT") {
		t.Fatal("nothing may be copied")
	}
}

func TestRestorePathStageNotTenantOwned(t *testing.T) {
	h := newBX(true, wpListing)
	if _, err := (&Linux{H: h}).BackupAdmin("ornek.com", sites.BackupOp{Op: "restore_path", Name: "20200101000000.tar.gz", Path: "wp-content/uploads/a.jpg"}); err != nil {
		t.Fatal(err)
	}
	id := ident("ornek.com")
	stage := sitesRoot + "/.restore-path-ornek.com"
	// root owns the folder; the site's group may only pass through it (the copy runs as the site user)
	if !h.has("install -d -o root -g " + id + " -m 0710 " + stage) {
		t.Fatalf("stage: %v", h.cmds)
	}
	for _, c := range h.cmds {
		if strings.Contains(c, sitesRoot+"/ornek.com/.restore") || strings.Contains(c, " --same-owner") || c == "chown -R "+id+":"+id+" "+stage {
			t.Fatalf("unsafe step: %s", c)
		}
	}
	if !h.has("tar --acls --no-same-owner --no-wildcards") || !h.has("chown -R -h "+id+":"+id+" "+stage+"/public") {
		t.Fatalf("extract/chown: %v", h.cmds)
	}
}

func TestCloneLoadsDumpAsNewSiteUser(t *testing.T) {
	h := newClone()
	if _, err := (&Linux{H: h}).Clone("src.com", "dst.com", "", false); err != nil {
		t.Fatal(err)
	}
	did := ident("dst.com")
	loads := noRootSQLLoad(t, h.fakeHost)
	if len(loads) != 1 || loads[0] != backupRoot+"/.clone-"+did+"/db.sql "+sqlTmpPrefix+"Ab12Cd/client.cnf "+did+" plain "+did {
		t.Fatalf("loads: %v", loads)
	}
	// the login is the new site's own account (the password CREATE USER got), never root
	m := regexp.MustCompile(`CREATE USER '` + did + `'@'localhost' IDENTIFIED BY '([0-9a-f]+)'`).FindStringSubmatch(strings.Join(h.stdins, "\n"))
	cnf := h.files[sqlTmpPrefix+"Ab12Cd/client.cnf"]
	if m == nil || !strings.Contains(cnf, "user=\""+did+"\"") || !strings.Contains(cnf, "password=\""+m[1]+"\"") {
		t.Fatalf("login file %q", cnf)
	}
	for _, c := range h.cmds {
		if strings.Contains(c, m[1]) {
			t.Fatalf("password on a command line: %s", c)
		}
	}
}

func TestCloneFromArchiveIgnoresArchiveOwnership(t *testing.T) {
	h := newClone()
	if _, err := (&Linux{H: h}).Clone("src.com", "dst.com", "20200101000000.tar.gz", false); err != nil {
		t.Fatal(err)
	}
	if !h.has("tar --acls --no-same-owner -xzf") || !h.has("find "+backupRoot+"/.clone-"+ident("dst.com")+" ( -type b -o -type c") {
		t.Fatalf("extract: %v", h.cmds)
	}
	noRootSQLLoad(t, h.fakeHost)
}

func TestCnfValueOK(t *testing.T) {
	for v, want := range map[string]bool{
		"abcDEF123": true, "a b#c;d'e$`": true, "": false, "a\"b": false, "a\\b": false, "a\nuser=root": false,
		"çok": false, strings.Repeat("a", 201): false,
	} {
		if got := cnfValueOK(v); got != want {
			t.Errorf("%q: %v", v, got)
		}
	}
}

// TestLoadDumpScriptRealShell runs the real loader script with bash, gzip and cat, with stand-ins for runuser and mysql
// that record how they were called. ASSUMPTION (stand-ins): runuser takes `-u USER -- CMD...` and execs CMD as USER;
// MariaDB's `mysql --help` lists "--sandbox" when the client supports it. What only a real server can show: that the
// MariaDB client in sandbox mode, or as the unprivileged user, really leaves `\! ...` without root effect.
func TestLoadDumpScriptRealShell(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash yok")
	}
	if _, err := exec.LookPath("gzip"); err != nil {
		t.Skip("gzip yok")
	}
	bin, logDir, work := t.TempDir(), t.TempDir(), t.TempDir()
	stub := func(name, body string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stub("runuser", `[ "$1" = -u ] && [ "$3" = -- ] || exit 9
printf '%s' "$2" > "$LOG/runuser-user"
shift 3
exec "$@"
`)
	stub("mysql", `if [ "$1" = --help ]; then cat "$HELP"; exit 0; fi
for a in "$@"; do printf '%s\n' "$a"; done > "$LOG/mysql-args"
cat > "$LOG/mysql-stdin"
`)
	payload := "\\! touch /tmp/kok\nsystem id\nsource /etc/shadow\nINSERT INTO t VALUES (1);\n"
	plain := filepath.Join(work, "dump.sql")
	if err := os.WriteFile(plain, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	gzPath := filepath.Join(work, "dump.sql.gz")
	{
		f, _ := os.Create(gzPath)
		zw := gzip.NewWriter(f)
		_, _ = zw.Write([]byte(payload))
		_ = zw.Close()
		_ = f.Close()
	}
	link := filepath.Join(work, "link.sql")
	if err := os.Symlink(plain, link); err != nil {
		t.Fatal(err)
	}
	help := filepath.Join(work, "help")
	run := func(helpText, dump, mode string) (string, error) {
		_ = os.WriteFile(help, []byte(helpText), 0o600)
		for _, f := range []string{"mysql-args", "mysql-stdin", "runuser-user"} {
			_ = os.Remove(filepath.Join(logDir, f))
		}
		cmd := exec.Command(bash, "-c", loadDumpScript, "_", dump, "/x/client.cnf", "w0123456789a", mode, "w0123456789a")
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "LOG=" + logDir, "HELP=" + help}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	read := func(n string) string { b, _ := os.ReadFile(filepath.Join(logDir, n)); return string(b) }

	if out, err := run("  --sandbox   Disallow commands that access the file system\n", plain, "plain"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if read("runuser-user") != "w0123456789a" {
		t.Fatal("mysql must run through runuser as the site user")
	}
	args := strings.Split(strings.TrimSpace(read("mysql-args")), "\n")
	if args[0] != "--defaults-extra-file=/x/client.cnf" || args[len(args)-1] != "w0123456789a" || !strings.Contains(read("mysql-args"), "--sandbox\n") {
		t.Fatalf("mysql args: %q", args)
	}
	if read("mysql-stdin") != payload {
		t.Fatalf("dump must reach the client unchanged on stdin: %q", read("mysql-stdin"))
	}

	// an older client without --sandbox: still run as the site user, the option is not passed
	if out, err := run("  --batch  Don't use history file\n", gzPath, "gz"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if strings.Contains(read("mysql-args"), "--sandbox") || read("mysql-stdin") != payload || read("runuser-user") != "w0123456789a" {
		t.Fatalf("gz / no sandbox: %q %q", read("mysql-args"), read("mysql-stdin"))
	}

	// a dump path that is a symlink (or missing) is refused before any client starts
	for _, p := range []string{link, filepath.Join(work, "yok.sql")} {
		if out, err := run("--sandbox", p, "plain"); err == nil || !strings.Contains(out, "düz bir dosya değil") {
			t.Fatalf("%s accepted: %v %s", p, err, out)
		}
		if read("mysql-args") != "" || read("mysql-stdin") != "" {
			t.Fatalf("%s: client started", p)
		}
	}

	// a failing client fails the whole pipeline (pipefail)
	stub("mysql", `if [ "$1" = --help ]; then exit 0; fi
cat >/dev/null; echo "ERROR 1064" >&2; exit 1
`)
	if _, err := run("", plain, "plain"); err == nil {
		t.Fatal("client error must fail the load")
	}
}

// impHost answers what Import asks about an unpacked foreign archive (SITE-GUV-2).
type impHost struct{ *fakeHost }

const impStage = "/var/tmp/bektos-import.Ab12Cd"

func (h impHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	out, err := h.fakeHost.Run(ctx, stdin, name, args...)
	if err != nil {
		return out, err
	}
	c := name + " " + strings.Join(args, " ")
	switch {
	case name == "find" && strings.Contains(c, "-name wp-config.php"):
		return impStage + "/public_html/wp-config.php", nil
	case name == "find" && strings.Contains(c, "-name *.sql -type f"):
		return impStage + "/db.sql", nil
	case name == "cat" && strings.HasSuffix(c, impStage+"/public_html/wp-config.php"):
		return "define('DB_NAME', 'eski_db');", nil
	case name == "cat" && strings.HasSuffix(c, "/public/wp-config.php"):
		return "define('DB_PASSWORD', 'site-parola-9');", nil
	}
	return out, nil
}

func TestImportLoadsForeignDumpAsSiteUser(t *testing.T) {
	h := impHost{newFake()}
	if _, err := (&Linux{H: h}).Import("ornek.com", sites.ImportOp{File: "yedek.tar.gz"}); err != nil {
		t.Fatal(err)
	}
	id := ident("ornek.com")
	loads := noRootSQLLoad(t, h.fakeHost)
	if len(loads) != 1 || loads[0] != impStage+"/db.sql "+sqlTmpPrefix+"Ab12Cd/client.cnf "+id+" plain "+id {
		t.Fatalf("loads: %v", loads)
	}
	if cnf := h.files[sqlTmpPrefix+"Ab12Cd/client.cnf"]; !strings.Contains(cnf, "user=\""+id+"\"") || !strings.Contains(cnf, "password=\"site-parola-9\"") {
		t.Fatalf("login file %q", cnf)
	}
}

// push copies the staging database into live: staging's table names (tenant-chosen) end up in mysqldump's "--" comment
// lines, so that dump is not trusted either.
func TestPushLoadsStagingDumpAsLiveSiteUser(t *testing.T) {
	h := newPush()
	if _, err := (&Linux{H: h}).Push("src.com", "dst.com", "db"); err != nil {
		t.Fatal(err)
	}
	did := ident("dst.com")
	loads := noRootSQLLoad(t, h.fakeHost)
	if len(loads) != 1 || loads[0] != backupRoot+"/.push-"+did+"/db.sql "+sqlTmpPrefix+"Ab12Cd/client.cnf "+did+" plain "+did {
		t.Fatalf("loads: %v", loads)
	}
	if !strings.Contains(strings.Join(h.stdins, "\n"), "GRANT ALL PRIVILEGES ON `"+did+"`.* TO 'bkimp_") {
		t.Fatal("no readable live password in this fake: a login scoped to the live database is expected")
	}
}

// A trial load (into a scratch database whose login has no rights on the tenant database) must accept the dumps the
// real load accepts, among them dumps made with --databases / "add CREATE DATABASE", which name the tenant database in
// USE / CREATE DATABASE / DROP DATABASE. Run through the real script and a real sed: those statements are pointed at
// the scratch database, nothing else in the dump changes, and a real (non-trial) load passes the dump through untouched.
func TestLoadDumpScriptTrialRewritesTenantDatabaseStatements(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash yok")
	}
	bin, logDir, work := t.TempDir(), t.TempDir(), t.TempDir()
	stub := func(name, body string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stub("runuser", "shift 3\nexec \"$@\"\n")
	stub("mysql", "if [ \"$1\" = --help ]; then exit 0; fi\ncat > \"$LOG/mysql-stdin\"\n")
	const tenant, scratch = "w0123456789a", "bektos_chk_0123456789ab"
	dump := strings.Join([]string{
		"/*!40101 SET NAMES utf8mb4 */;",
		"/*!40000 DROP DATABASE IF EXISTS `" + tenant + "`*/;",
		"CREATE DATABASE /*!32312 IF NOT EXISTS*/ `" + tenant + "` /*!40100 DEFAULT CHARACTER SET utf8mb4 */;",
		"USE `" + tenant + "`;",
		"use " + tenant + ";",
		"  Create Database If Not Exists `" + tenant + "`;",
		"DROP TABLE IF EXISTS `wp_options`;",
		"CREATE TABLE `" + tenant + "_x` (a int);",
		"INSERT INTO `wp_options` VALUES ('USE " + tenant + ";','a');",
		"USE `other_db`;",
		"",
	}, "\n")
	want := strings.Join([]string{
		"/*!40101 SET NAMES utf8mb4 */;",
		"/*!40000 DROP DATABASE IF EXISTS `" + scratch + "`*/;",
		"CREATE DATABASE /*!32312 IF NOT EXISTS*/ `" + scratch + "` /*!40100 DEFAULT CHARACTER SET utf8mb4 */;",
		"USE `" + scratch + "`;",
		"use " + scratch + ";",
		"  Create Database If Not Exists `" + scratch + "`;",
		"DROP TABLE IF EXISTS `wp_options`;",
		"CREATE TABLE `" + tenant + "_x` (a int);",
		"INSERT INTO `wp_options` VALUES ('USE " + tenant + ";','a');",
		"USE `other_db`;",
		"",
	}, "\n")
	file := filepath.Join(work, "dump.sql")
	if err := os.WriteFile(file, []byte(dump), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(db string, extra ...string) string {
		_ = os.Remove(filepath.Join(logDir, "mysql-stdin"))
		args := append([]string{"-c", loadDumpScript, "_", file, "/x/client.cnf", db, "plain", tenant}, extra...)
		if len(extra) == 0 {
			args = args[:len(args)-1] // a real load has no 6th argument
		}
		cmd := exec.Command(bash, args...)
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "LOG=" + logDir}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		b, _ := os.ReadFile(filepath.Join(logDir, "mysql-stdin"))
		return string(b)
	}
	if got := run(scratch, tenant); got != want {
		t.Fatalf("deneme yüklemesinde yalnız kiracı veritabanını adlandıran USE/CREATE/DROP DATABASE satırları değişmeli:\n%s\n---\n%s", got, want)
	}
	if got := run(tenant); got != dump {
		t.Fatalf("gerçek yükleme dökümü olduğu gibi geçirmeli:\n%s", got)
	}
	// the trial refuses a database name that could break out of the sed expression
	l, h := newDBT(dbtDom)
	_ = h
	if err := l.loadDumpAs(context.Background(), "w0123456789a", sqlLogin{"u", "p"}, scratch, "/x/dump.sql", false, "a/b;rm"); err == nil {
		t.Fatal("geçersiz kiracı veritabanı adı reddedilmeli")
	}
}
