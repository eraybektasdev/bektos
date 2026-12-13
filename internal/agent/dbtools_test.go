package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// dbtHost fakes MariaDB, ss, systemctl and the filesystem checks the database tools make. Every SQL statement is recorded in
// fakeHost.stdins; accounts are tracked by reading the CREATE USER / DROP USER statements it receives.
type dbtHost struct {
	*fakeHost
	domain         string
	tables         string // rows for the table listing
	maintOut       string // rows answered to CHECK/ANALYZE/OPTIMIZE/REPAIR
	userRows       string
	schemaRows     string
	globalRows     string
	accts          []string // "user\thost" of non-local accounts
	listen         string   // `ss` output
	linked         bool     // test -L succeeds
	noFile         bool     // the staged dump does not exist
	restartErr     error
	failMysql      string // a mysql statement containing this fails
	failBash       bool
	failBashN      int  // the first N bash runs (dump loads) fail
	bashOK         int  // the first N bash runs succeed before failBashN / failBash apply
	emptyAfterDrop bool // a DROP TABLE leaves the table list empty
	optionsN       string
	sleeps         int
	extraDBs       []string
	onBash         func() // called (once) when a dump load starts; the load then fails
	ctxAware       bool   // like OSHost: a command whose context is already cancelled does not run and returns ctx.Err()
}

func newDBT(domain string) (*Linux, *dbtHost) {
	h := &dbtHost{fakeHost: newFake(), domain: domain, optionsN: "1"}
	return &Linux{H: h}, h
}

var acctRe = regexp.MustCompile(`(CREATE|DROP) USER (?:IF EXISTS )?'([^']+)'@'([^']+)'`)

func (h *dbtHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if h.ctxAware && ctx.Err() != nil {
		return "", ctx.Err()
	}
	out, err := h.fakeHost.Run(ctx, stdin, name, args...)
	if err != nil {
		return out, err
	}
	switch name {
	case "test":
		if args[0] == "-f" && args[1] == dbRemoteCnf {
			if _, ok := h.fakeHost.files[dbRemoteCnf]; !ok {
				return "", errors.New("no such file")
			}
			return "", nil
		}
		if args[0] == "-L" {
			if h.linked {
				return "", nil
			}
			return "", errors.New("not a link")
		}
		if args[0] == "-f" && strings.HasPrefix(args[1], importDir+"/") && h.noFile {
			return "", errors.New("no such file")
		}
	case "mktemp":
		if strings.Contains(strings.Join(args, " "), "dbdump") {
			return "/var/tmp/bektos-dbdump.Ab12Cd", nil
		}
		if strings.Contains(strings.Join(args, " "), "dbimp") {
			return "/var/tmp/bektos-dbimp.Ab12Cd", nil
		}
	case "stat":
		return "2048", nil
	case "ss":
		return h.listen, nil
	case "bash":
		if h.onBash != nil {
			f := h.onBash
			h.onBash = nil
			f()
			return "", errors.New("signal: killed")
		}
		if h.bashOK > 0 {
			h.bashOK--
			return "", nil
		}
		if h.failBashN > 0 {
			h.failBashN--
			return "", errors.New("bash: mysql: ERROR 1064 (42000) at line 3: syntax error")
		}
		if h.failBash {
			return "", errors.New("bash: mysql: ERROR 1146 (42S02) at line 3: Table 'x' doesn't exist")
		}
	case "systemctl":
		if len(args) >= 2 && args[0] == "restart" && args[1] == "mariadb" {
			if h.restartErr != nil {
				return "", h.restartErr
			}
			if _, ok := h.fakeHost.files[dbRemoteCnf]; ok {
				h.listen = "LISTEN 0 80 0.0.0.0:3306 0.0.0.0:*"
			} else {
				h.listen = "LISTEN 0 80 127.0.0.1:3306 0.0.0.0:*"
			}
		}
	case "ls":
		if len(args) > 0 && args[len(args)-1] == "/etc/php" {
			return "8.3", nil
		}
	case "sleep":
		h.sleeps++
	case "runuser":
		if strings.Contains(strings.Join(args, " "), "db prefix") {
			return "wp_", nil
		}
	case "mysql":
		if h.emptyAfterDrop && strings.Contains(stdin, "DROP TABLE IF EXISTS") {
			h.tables = ""
		}
		if h.failMysql != "" && strings.Contains(stdin, h.failMysql) {
			return "", errors.New("ERROR 1064 (42000) near 'x'")
		}
		for _, m := range acctRe.FindAllStringSubmatch(stdin, -1) {
			row := m[2] + "\t" + m[3]
			if m[1] == "CREATE" {
				h.accts = append(h.accts, row)
			} else {
				var keep []string
				for _, a := range h.accts {
					if a != row {
						keep = append(keep, a)
					}
				}
				h.accts = keep
			}
		}
		switch {
		case strings.Contains(stdin, "information_schema.SCHEMATA"):
			var o []string
			for _, d := range h.extraDBs {
				o = append(o, d+"\t12\t3")
			}
			return strings.Join(o, "\n"), nil
		case strings.Contains(stdin, "COUNT(*) FROM information_schema.tables"):
			return h.optionsN, nil
		case strings.Contains(stdin, "FROM information_schema.tables WHERE table_schema="):
			return h.tables, nil
		case strings.Contains(stdin, "TABLE `"):
			return h.maintOut, nil
		case strings.Contains(stdin, "OR User LIKE") && strings.Contains(stdin, "max_user_connections"):
			return h.userRows, nil
		case strings.Contains(stdin, "SCHEMA_PRIVILEGES"):
			return h.schemaRows, nil
		case strings.Contains(stdin, "USER_PRIVILEGES"):
			return h.globalRows, nil
		case strings.Contains(stdin, "SELECT User, Host FROM mysql.user"):
			return strings.Join(h.accts, "\n"), nil
		case strings.Contains(stdin, "SELECT Host FROM mysql.user WHERE User="):
			var o []string
			for _, a := range h.accts {
				if f := strings.Split(a, "\t"); strings.Contains(stdin, "User='"+f[0]+"'") {
					o = append(o, f[1])
				}
			}
			return strings.Join(o, "\n"), nil
		case strings.Contains(stdin, "FROM information_schema.processlist"):
			return "4242\n", nil
		case strings.Contains(stdin, "SELECT max_user_connections FROM mysql.user WHERE User="):
			return "20", nil
		}
	}
	return out, nil
}

func (h *dbtHost) Remove(p string) error {
	delete(h.fakeHost.files, p)
	return h.fakeHost.Remove(p)
}

func (h *dbtHost) allSQL() string { return strings.Join(h.fakeHost.stdins, "\n") }

func (h *dbtHost) resetLog() { h.fakeHost.cmds, h.fakeHost.stdins = nil, nil }

const dbtDom = "ornek.com"

func dbtOp(l *Linux, op sites.DBToolOp) (sites.DBToolResult, error) { return l.DBTools(dbtDom, op) }

func TestDBToolsTablesAndSelection(t *testing.T) {
	l, h := newDBT(dbtDom)
	id := ident(dbtDom)
	h.tables = "wp_posts\tInnoDB\t120\t96\t32\t4\tutf8mb4_unicode_520_ci\nwp_odd name\tInnoDB\t1\t1\t1\t0\tx\nwp_options\tMyISAM\t10\t8\t2\t0\tNULL"
	res, err := dbtOp(l, sites.DBToolOp{Op: "tables"})
	if err != nil || res.DB != id || len(res.Tables) != 2 || res.Tables[0].Name != "wp_posts" || res.Tables[0].FreeKB != 4 || res.Tables[1].Engine != "MyISAM" {
		t.Fatalf("%+v %v", res, err)
	}
	if !strings.Contains(h.allSQL(), "table_schema='"+id+"'") || !strings.Contains(h.allSQL(), "table_type='BASE TABLE'") {
		t.Fatalf("sorgu: %s", h.allSQL())
	}
	// an additional database is selected by suffix and must exist
	if _, err = dbtOp(l, sites.DBToolOp{Op: "tables", DB: "shop"}); err == nil {
		t.Fatal("olmayan ek veritabanı reddedilmeli")
	}
	h.extraDBs = []string{id + "_shop"}
	res, err = dbtOp(l, sites.DBToolOp{Op: "tables", DB: "shop"})
	if err != nil || res.DB != id+"_shop" {
		t.Fatalf("%+v %v", res, err)
	}
	for _, bad := range []string{"Shop", "x;drop", "a b", "shop`"} {
		if _, err = dbtOp(l, sites.DBToolOp{Op: "tables", DB: bad}); err == nil {
			t.Errorf("geçersiz seçici kabul edildi: %q", bad)
		}
	}
	if _, err = l.DBTools("../x", sites.DBToolOp{Op: "tables"}); err == nil {
		t.Fatal("geçersiz alan adı")
	}
	if _, err = dbtOp(l, sites.DBToolOp{Op: "sql"}); err == nil {
		t.Fatal("bilinmeyen işlem")
	}
}

func TestDBToolsRefuseNonWordPress(t *testing.T) {
	l, h := newDBT(dbtDom)
	h.fakeHost.failOn = "wp-config.php"
	if _, err := dbtOp(l, sites.DBToolOp{Op: "tables"}); err == nil || !strings.Contains(err.Error(), "WordPress") {
		t.Fatalf("%v", err)
	}
}

func TestDBToolsMaintain(t *testing.T) {
	l, h := newDBT(dbtDom)
	id := ident(dbtDom)
	h.tables = "wp_options\tInnoDB\t1\t1\t1\t0\tx\nwp_posts\tMyISAM\t1\t1\t1\t0\tx"
	h.maintOut = id + ".wp_options\toptimize\tnote\tTable does not support optimize, doing recreate + analyze instead\n" +
		id + ".wp_options\toptimize\tstatus\tOK\n" +
		id + ".wp_posts\toptimize\tstatus\tTable is already up to date\n"
	res, err := dbtOp(l, sites.DBToolOp{Op: "maintain", Action: "optimize"})
	if err != nil || len(res.Results) != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	if res.Results[0].Status != "ok" || !strings.Contains(res.Results[0].Message, "recreate") || res.Results[1].Message != "Tamam" {
		t.Fatalf("%+v", res.Results)
	}
	sql := h.allSQL()
	if !strings.Contains(sql, "OPTIMIZE TABLE `"+id+"`.`wp_options`, `"+id+"`.`wp_posts`;") {
		t.Fatalf("sql: %s", sql)
	}
	if h.fakeHost.has("tar ") || strings.Contains(sql, "REPAIR") {
		t.Fatal("optimize yedek almamalı ya da onarmamalı")
	}

	// a table the database does not have is refused, never put into a statement
	h.resetLog()
	if _, err = dbtOp(l, sites.DBToolOp{Op: "maintain", Action: "check", Tables: []string{"wp_posts", "wp_yok"}}); err == nil || strings.Contains(h.allSQL(), "CHECK TABLE") {
		t.Fatalf("%v %s", err, h.allSQL())
	}
	for _, bad := range []sites.DBToolOp{
		{Op: "maintain", Action: "drop"}, {Op: "maintain", Action: ""}, {Op: "maintain", Action: "check", Tables: []string{"a`b"}},
		{Op: "maintain", Action: "check", Tables: []string{"a b"}}, {Op: "maintain", Action: "check", Tables: []string{"x; DROP TABLE y"}},
	} {
		if _, err = dbtOp(l, bad); err == nil {
			t.Errorf("kabul edildi: %+v", bad)
		}
	}

	// repair: safety backup first, errors surface per table
	h.resetLog()
	h.maintOut = id + ".wp_posts\trepair\terror\tCorrupt\n" + id + ".wp_posts\trepair\tstatus\tFailed\n"
	res, err = dbtOp(l, sites.DBToolOp{Op: "maintain", Action: "repair", Tables: []string{"wp_posts", "wp_posts"}})
	if err != nil || len(res.Results) != 1 || res.Results[0].Status != "error" || !strings.Contains(res.Results[0].Message, "Corrupt") {
		t.Fatalf("%+v %v", res, err)
	}
	bk, rp := -1, -1
	for i, c := range h.fakeHost.cmds {
		if strings.HasPrefix(c, "tar ") && bk < 0 {
			bk = i
		}
		if strings.Contains(h.fakeHost.stdins[i], "REPAIR TABLE") {
			rp = i
		}
	}
	if bk < 0 || rp < 0 || bk > rp || len(res.Steps) < 2 || !strings.Contains(res.Steps[0], "güvenlik yedeği") {
		t.Fatalf("yedek onarımdan önce alınmalı (%d,%d): %v", bk, rp, res.Steps)
	}
	// a failed backup stops the repair
	h.resetLog()
	h.fakeHost.failOn = "tar "
	if _, err = dbtOp(l, sites.DBToolOp{Op: "maintain", Action: "repair"}); err == nil || strings.Contains(h.allSQL(), "REPAIR TABLE") {
		t.Fatalf("yedeksiz onarım yapılmamalı: %v", err)
	}
}

func TestDBToolsPrivilegeMatrix(t *testing.T) {
	l, h := newDBT(dbtDom)
	id := ident(dbtDom)
	h.extraDBs = []string{id + "_shop"}
	h.userRows = id + "\tlocalhost\t20\n" + id + "_shop\tlocalhost\t20\n" + id + "_shop\t203.0.113.9\t20\nwdeadbeef000\tlocalhost\t5\n"
	var all []string
	for _, p := range schemaAllPrivs {
		all = append(all, "'"+id+"'@'localhost'\t"+id+"\t"+p)
		all = append(all, "'"+id+"_shop'@'localhost'\t"+id+"\\_shop\t"+p)
		all = append(all, "'"+id+"_shop'@'203.0.113.9'\t"+id+"\\_shop\t"+p)
	}
	// the shop user also reaches the main database with SELECT, another schema, and may pass its rights on
	all = append(all, "'"+id+"_shop'@'localhost'\t"+id+"\tSELECT", "'"+id+"_shop'@'localhost'\tother\tSELECT", "'"+id+"_shop'@'localhost'\t"+id+"\\_shop\tGRANT OPTION")
	h.schemaRows = strings.Join(all, "\n")
	h.globalRows = "'" + id + "'@'localhost'\tUSAGE\n'" + id + "_shop'@'localhost'\tFILE"
	res, err := dbtOp(l, sites.DBToolOp{Op: "privileges"})
	if err != nil || res.Matrix == nil {
		t.Fatalf("%+v %v", res, err)
	}
	m := res.Matrix
	if len(m.DBs) != 2 || m.DBs[0].Key != "main" || m.DBs[1].Key != "shop" || len(m.Users) != 3 {
		t.Fatalf("%+v", m)
	}
	by := map[string]sites.DBPrivUser{}
	for _, u := range m.Users {
		by[u.User+"@"+u.Host] = u
	}
	main := by[id+"@localhost"]
	if main.Grants["main"] != "all" || len(main.Grants) != 1 || len(main.Warnings) != 0 || main.Remote || main.MaxConn != 20 || len(main.Global) != 0 {
		t.Fatalf("ana kullanıcı: %+v", main)
	}
	shop := by[id+"_shop@localhost"]
	if shop.Grants["shop"] != "all" || shop.Grants["main"] != "custom" || !shop.GrantOption || len(shop.OtherSchemas) != 1 || shop.OtherSchemas[0] != "other" || len(shop.Global) != 1 {
		t.Fatalf("ek kullanıcı: %+v", shop)
	}
	for _, w := range []string{"başka bir veritabanına da yetkili: main", "sitenin dışındaki", "sunucu genelinde", "GRANT OPTION"} {
		found := false
		for _, x := range shop.Warnings {
			found = found || strings.Contains(x, w)
		}
		if !found {
			t.Errorf("uyarı yok: %s (%v)", w, shop.Warnings)
		}
	}
	rem := by[id+"_shop@203.0.113.9"]
	if !rem.Remote || rem.Grants["shop"] != "all" {
		t.Fatalf("uzak hesap: %+v", rem)
	}
	if _, bad := by["wdeadbeef000@localhost"]; bad {
		t.Fatal("başka sitenin kullanıcısı matriste olmamalı")
	}
	if !strings.Contains(h.allSQL(), "GRANTEE LIKE '\\'"+id+"%'") {
		t.Fatalf("sorgu sitenin kullanıcılarıyla sınırlı olmalı: %s", h.allSQL())
	}
}

func TestDBToolsImportRunsAsTemporaryUser(t *testing.T) {
	l, h := newDBT(dbtDom)
	id := ident(dbtDom)
	h.tables = "wp_posts\tInnoDB\t1\t1\t1\t0\tx\nwp_options\tInnoDB\t1\t1\t1\t0\tx"
	staged := "sql-7-yedek.sql.gz"
	res, err := dbtOp(l, sites.DBToolOp{Op: "import", File: staged, Wipe: true})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(h.fakeHost.cmds, "\n")
	idx := func(sub string) int {
		for i := range h.fakeHost.cmds {
			if strings.Contains(h.fakeHost.cmds[i]+" "+h.fakeHost.stdins[i], sub) {
				return i
			}
		}
		return -1
	}
	iBackup, iMove, iWipe := idx("tar --acls"), idx("mv -- "+importDir+"/"+staged), idx("DROP TABLE IF EXISTS `"+id+"`.`wp_posts`, `"+id+"`.`wp_options`")
	// wipe=true: the dump is tried in a scratch database first (user, load, drop user, drop database), then the tables go,
	// then the real load runs with its own throw-away user
	iTrialUser, iTrialRun, iTrialDrop := idx("CREATE USER 'bkimp_"), idx("bash -c"), idx("DROP USER IF EXISTS 'bkimp_")
	iRun, iDrop := lastIdxOf(h, "bash -c"), lastIdxOf(h, "DROP USER IF EXISTS 'bkimp_")
	iCreate := lastIdxOf(h, "CREATE USER 'bkimp_")
	if iBackup < 0 || iMove < 0 || iWipe < 0 || iCreate < 0 || iRun < 0 || iDrop < 0 || iTrialUser < 0 || !(iBackup < iMove && iMove < iTrialUser && iTrialUser < iTrialRun && iTrialRun < iTrialDrop && iTrialDrop < iWipe && iWipe < iCreate && iCreate < iRun && iRun < iDrop) {
		t.Fatalf("sıra yanlış: yedek=%d taşı=%d deneme=%d/%d/%d sil=%d kullanıcı=%d çalıştır=%d kaldır=%d\n%s", iBackup, iMove, iTrialUser, iTrialRun, iTrialDrop, iWipe, iCreate, iRun, iDrop, joined)
	}
	if !strings.Contains(h.allSQL(), "GRANT ALL PRIVILEGES ON `"+id+"`.* TO 'bkimp_") || strings.Contains(h.allSQL(), "ON *.*") {
		t.Fatalf("geçici kullanıcı yalnız hedef veritabanına yetkili olmalı: %s", h.allSQL())
	}
	run := h.fakeHost.cmds[iRun]
	if !strings.Contains(run, "--defaults-extra-file=") || !strings.Contains(run, "gzip -dc") || !strings.HasSuffix(run, " "+id+" gz "+id) || !strings.Contains(run, "/var/tmp/bektos-dbimp.Ab12Cd/dump.sql.gz") {
		t.Fatalf("çalıştırma: %s", run)
	}
	if strings.Contains(run, "-u root") || strings.Contains(run, "mysql -N") || !strings.Contains(run, "runuser -u \"$5\" -- mysql") {
		t.Fatal("döküm root ile çalışmamalı")
	}
	cnfPath := sqlTmpPrefix + "Ab12Cd/client.cnf"
	cnf := h.fakeHost.files[cnfPath]
	pw := regexp.MustCompile(`password="(\S+)"`).FindStringSubmatch(cnf)
	if pw == nil || h.fakeHost.modes[cnfPath] != 0o400 || !h.fakeHost.has("chown -h "+id+":"+id+" "+cnfPath) {
		t.Fatalf("kimlik dosyası: %q", cnf)
	}
	for _, c := range h.fakeHost.cmds {
		if strings.Contains(c, pw[1]) {
			t.Fatalf("parola komut satırında: %s", c)
		}
	}
	if !h.fakeHost.has("rm -rf -- /var/tmp/bektos-dbimp.Ab12Cd") {
		t.Fatal("geçici klasör silinmeli")
	}
	if len(res.Steps) < 3 || !strings.Contains(res.Steps[0], "güvenlik yedeği") || !strings.Contains(strings.Join(res.Steps, "|"), "2 mevcut tablo silindi") || !strings.Contains(strings.Join(res.Steps, "|"), "döküm yüklendi") {
		t.Fatalf("adımlar: %v", res.Steps)
	}
	if strings.Contains(strings.Join(res.Steps, "|"), "UYARI") {
		t.Fatal("tablo öneki uyuşuyorsa uyarı olmamalı")
	}
}

func TestDBToolsImportFailureStillCleansUp(t *testing.T) {
	l, h := newDBT(dbtDom)
	h.failBash = true
	res, err := dbtOp(l, sites.DBToolOp{Op: "import", File: "sql-7-d.sql"})
	if err == nil || !strings.Contains(err.Error(), "yüklenemedi") || !strings.Contains(err.Error(), "güvenlik yedeği") {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(h.allSQL(), "DROP USER IF EXISTS 'bkimp_") || !h.fakeHost.has("rm -rf -- /var/tmp/bektos-dbimp.Ab12Cd") {
		t.Fatal("geçici kullanıcı ve klasör hatada da silinmeli")
	}
	for _, a := range h.accts {
		if strings.HasPrefix(a, "bkimp_") {
			t.Fatal("geçici kullanıcı kaldı")
		}
	}
	if !h.fakeHost.has("cat -- ") && !strings.Contains(strings.Join(h.fakeHost.cmds, "\n"), "plain") {
		t.Fatalf("düz .sql kipi: %v", h.fakeHost.cmds)
	}
	_ = res
}

func TestDBToolsImportGuards(t *testing.T) {
	l, h := newDBT(dbtDom)
	// missing upload: nothing happens, in particular no backup
	h.noFile = true
	if _, err := dbtOp(l, sites.DBToolOp{Op: "import", File: "sql-7-d.sql"}); err == nil || h.fakeHost.has("tar ") {
		t.Fatalf("%v", err)
	}
	h.noFile = false
	// symlink: refused before anything runs
	h.linked = true
	h.resetLog()
	if _, err := dbtOp(l, sites.DBToolOp{Op: "import", File: "sql-7-d.sql"}); err == nil || h.fakeHost.has("bash -c") || h.fakeHost.has("tar ") {
		t.Fatalf("%v", err)
	}
	h.linked = false
	for _, bad := range []string{"", "d.sql", "sql-7-../x.sql", "sql-7-d.tar.gz", "sql-x-d.sql", "../sql-7-d.sql", "sql-7-d.sql;rm", "sql-7-/etc/passwd.sql"} {
		if _, err := dbtOp(l, sites.DBToolOp{Op: "import", File: bad}); err == nil {
			t.Errorf("kabul edildi: %q", bad)
		}
	}
	// a failed safety backup keeps the upload and changes nothing
	h.resetLog()
	h.fakeHost.failOn = "tar "
	if _, err := dbtOp(l, sites.DBToolOp{Op: "import", File: "sql-7-d.sql", Wipe: true}); err == nil || h.fakeHost.has("mv --") || strings.Contains(h.allSQL(), "DROP TABLE") {
		t.Fatalf("yedeksiz içe aktarma yapılmamalı: %v", err)
	}
}

func TestDBToolsImportPrefixWarning(t *testing.T) {
	l, h := newDBT(dbtDom)
	h.optionsN = "0"
	res, err := dbtOp(l, sites.DBToolOp{Op: "import", File: "sql-7-d.sql"})
	if err != nil || !strings.Contains(strings.Join(res.Steps, "|"), "UYARI") || !strings.Contains(strings.Join(res.Steps, "|"), "wp_options") {
		t.Fatalf("%v %v", res.Steps, err)
	}
	// an additional database has no wp prefix to check
	h.extraDBs = []string{ident(dbtDom) + "_shop"}
	res, err = dbtOp(l, sites.DBToolOp{Op: "import", DB: "shop", File: "sql-7-d.sql"})
	if err != nil || strings.Contains(strings.Join(res.Steps, "|"), "UYARI") {
		t.Fatalf("%v %v", res.Steps, err)
	}
	if !strings.Contains(h.allSQL(), "ON `"+ident(dbtDom)+"_shop`.*") {
		t.Fatal("ek veritabanına yüklenmeli")
	}
}

func TestDBDumpOpenStreamsAndCleansUp(t *testing.T) {
	l, h := newDBT(dbtDom)
	id := ident(dbtDom)
	h.extraDBs = []string{id + "_shop"}
	var opened string
	old := openArchive
	defer func() { openArchive = old }()
	openArchive = func(p string) (io.ReadCloser, error) { opened = p; return io.NopCloser(strings.NewReader("GZ")), nil }
	rc, size, err := l.DBDumpOpen(dtDomain(), "shop")
	if err != nil || size != 2048 || opened != "/var/tmp/bektos-dbdump.Ab12Cd/dump.sql.gz" {
		t.Fatalf("%v %d %q", err, size, opened)
	}
	var script string
	for _, c := range h.fakeHost.cmds {
		if strings.HasPrefix(c, "bash -c") {
			script = c
		}
	}
	if !strings.Contains(script, "mysqldump --single-transaction --quick") || !strings.Contains(script, "pipefail") || !strings.HasSuffix(script, " _ "+id+"_shop /var/tmp/bektos-dbdump.Ab12Cd/dump.sql.gz") {
		t.Fatalf("komut: %s", script)
	}
	if h.fakeHost.has("rm -rf -- /var/tmp/bektos-dbdump") {
		t.Fatal("akış bitmeden silinmemeli")
	}
	_ = rc.Close()
	if !h.fakeHost.has("rm -rf -- /var/tmp/bektos-dbdump.Ab12Cd") {
		t.Fatal("kapatınca geçici döküm silinmeli")
	}
	for _, bad := range []struct{ d, db string }{{"../x", "main"}, {dtDomain(), "yok"}, {dtDomain(), "A;B"}} {
		if _, _, err := l.DBDumpOpen(bad.d, bad.db); err == nil {
			t.Errorf("kabul edildi: %+v", bad)
		}
	}
	h.failBash = true
	h.resetLog()
	if _, _, err := l.DBDumpOpen(dtDomain(), "main"); err == nil || !h.fakeHost.has("rm -rf -- /var/tmp/bektos-dbdump.Ab12Cd") {
		t.Fatalf("başarısız dökümde temizlik: %v", err)
	}
}

func dtDomain() string { return dbtDom }

func TestNonLoopbackListener(t *testing.T) {
	for out, want := range map[string]bool{
		"":                                     false,
		"LISTEN 0 80 127.0.0.1:3306 0.0.0.0:*": false,
		"LISTEN 0 80 [::1]:3306 [::]:*":        false,
		"LISTEN 0 80 0.0.0.0:3306 0.0.0.0:*":   true,
		"LISTEN 0 80 *:3306 *:*":               true,
		"LISTEN 0 80 [::]:3306 [::]:*":         true,
		"LISTEN 0 80 10.0.0.5:3306 0.0.0.0:*":  true,
		"LISTEN 0 80 127.0.0.1:3306 0.0.0.0:*\nLISTEN 0 80 10.0.0.5:3306 0.0.0.0:*": true,
	} {
		if got := nonLoopbackListener(out); got != want {
			t.Errorf("%q: %v", out, got)
		}
	}
}

func TestDBRemoteAllowlist(t *testing.T) {
	l, h := newDBT(dbtDom)
	id := ident(dbtDom)
	// default: closed. Nothing can be added while the server only listens on loopback.
	h.listen = "LISTEN 0 80 127.0.0.1:3306 0.0.0.0:*"
	if _, err := dbtOp(l, sites.DBToolOp{Op: "remote_add", Address: "203.0.113.9"}); err == nil || !strings.Contains(err.Error(), "kapalı") || strings.Contains(h.allSQL(), "CREATE USER") {
		t.Fatalf("%v", err)
	}
	res, err := dbtOp(l, sites.DBToolOp{Op: "remote_list"})
	if err != nil || res.Remote == nil || res.Remote.Listening || len(res.Remote.Entries) != 0 || res.Remote.Max != sites.MaxRemoteEntries {
		t.Fatalf("%+v %v", res.Remote, err)
	}
	h.listen = "LISTEN 0 80 0.0.0.0:3306 0.0.0.0:*"
	res, err = dbtOp(l, sites.DBToolOp{Op: "remote_add", Address: "203.0.113.0/24"})
	if err != nil || len(res.Password) != 24 {
		t.Fatalf("%+v %v", res, err)
	}
	sql := h.allSQL()
	for _, want := range []string{"CREATE USER '" + id + "'@'203.0.113.0/255.255.255.0' IDENTIFIED BY", "GRANT ALL PRIVILEGES ON `" + id + "`.* TO '" + id + "'@'203.0.113.0/255.255.255.0'", "MAX_USER_CONNECTIONS 20"} {
		if !strings.Contains(sql, want) {
			t.Errorf("SQL'de yok: %s\n%s", want, sql)
		}
	}
	for _, c := range h.fakeHost.cmds {
		if strings.Contains(c, res.Password) {
			t.Fatal("parola komut satırında")
		}
	}
	if res.Remote == nil || len(res.Remote.Entries) != 1 || res.Remote.Entries[0].Address != "203.0.113.0/24" || res.Remote.Entries[0].DB != "main" || !res.Remote.Entries[0].Managed {
		t.Fatalf("%+v", res.Remote)
	}
	if _, err = dbtOp(l, sites.DBToolOp{Op: "remote_add", Address: "203.0.113.0/24"}); err == nil {
		t.Fatal("aynı adres ikinci kez eklenmemeli")
	}
	// an additional database gets its own account; the entry names the right database
	h.extraDBs = []string{id + "_shop"}
	res, err = dbtOp(l, sites.DBToolOp{Op: "remote_add", DB: "shop", Address: "198.51.100.7"})
	if err != nil || len(res.Remote.Entries) != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	if !strings.Contains(h.allSQL(), "CREATE USER '"+id+"_shop'@'198.51.100.7'") || !strings.Contains(h.allSQL(), "ON `"+id+"_shop`.*") {
		t.Fatal("ek veritabanı hesabı")
	}
	// removal by the address as shown; the account is dropped and live sessions are killed first
	h.resetLog()
	res, err = dbtOp(l, sites.DBToolOp{Op: "remote_del", Address: "203.0.113.0/24"})
	if err != nil || len(res.Remote.Entries) != 1 || res.Remote.Entries[0].DB != "shop" {
		t.Fatalf("%+v %v", res, err)
	}
	if k, d := strings.Index(h.allSQL(), "KILL CONNECTION 4242"), strings.Index(h.allSQL(), "DROP USER IF EXISTS '"+id+"'@'203.0.113.0/255.255.255.0'"); k < 0 || d < 0 || k > d {
		t.Fatalf("KILL sonra DROP olmalı: %s", h.allSQL())
	}
	if !strings.Contains(h.allSQL(), "host NOT LIKE 'localhost%' AND host NOT LIKE '127.0.0.1:%'") {
		t.Fatalf("yerel oturumlar (WordPress) öldürülmemeli: %s", h.allSQL())
	}
	if strings.Contains(h.allSQL(), "KILL USER") || strings.Contains(h.allSQL(), "KILL CONNECTION 1;") {
		t.Fatalf("yalnız uzak oturumlar öldürülmeli: %s", h.allSQL())
	}
	if _, err = dbtOp(l, sites.DBToolOp{Op: "remote_del", Address: "203.0.113.0/24"}); err == nil {
		t.Fatal("olmayan girdi")
	}
	// the main database's entry cannot be removed through the extra database's selector or the reverse
	if _, err = dbtOp(l, sites.DBToolOp{Op: "remote_del", DB: "main", Address: "198.51.100.7"}); err == nil {
		t.Fatal("yanlış veritabanı seçicisiyle silinmemeli")
	}
}

func TestDBRemoteAddressRules(t *testing.T) {
	l, h := newDBT(dbtDom)
	h.listen = "LISTEN 0 80 0.0.0.0:3306 0.0.0.0:*"
	for _, bad := range []string{"", "%", "0.0.0.0", "0.0.0.0/0", "10.0.0.0/8", "203.0.113.0/16", "127.0.0.1", "::1", "::", "224.0.0.1", "fe80::1", "example.com", "203.0.113.9; DROP", "203.0.113.%", "203.0.113.9' OR '1", "300.1.1.1", "2001:db8::/32", " "} {
		if _, err := dbtOp(l, sites.DBToolOp{Op: "remote_add", Address: bad}); err == nil {
			t.Errorf("kabul edildi: %q", bad)
		}
	}
	if strings.Contains(h.allSQL(), "CREATE USER") {
		t.Fatal("geçersiz adresle hesap açılmamalı")
	}
	// the limit
	for i := 0; i < sites.MaxRemoteEntries; i++ {
		if _, err := dbtOp(l, sites.DBToolOp{Op: "remote_add", Address: fmt.Sprintf("203.0.113.%d", i+1)}); err != nil {
			t.Fatalf("%d: %v", i, err)
		}
	}
	if _, err := dbtOp(l, sites.DBToolOp{Op: "remote_add", Address: "198.51.100.1"}); err == nil {
		t.Fatal("sınır aşılmamalı")
	}
	// a failing CREATE USER leaves nothing behind and never shows the password
	l2, h2 := newDBT(dbtDom)
	h2.listen = "LISTEN 0 80 0.0.0.0:3306 0.0.0.0:*"
	h2.failMysql = "IDENTIFIED BY"
	if _, err := l2.DBTools(dbtDom, sites.DBToolOp{Op: "remote_add", Address: "203.0.113.9"}); err == nil || !strings.Contains(h2.allSQL(), "DROP USER IF EXISTS") || len(h2.accts) != 0 {
		t.Fatalf("%v", err)
	}
}

func TestDBRemoteServerSwitch(t *testing.T) {
	l, h := newDBT(dbtDom)
	h.listen = "LISTEN 0 80 127.0.0.1:3306 0.0.0.0:*"
	st, err := l.DBRemote(sites.DBRemoteOp{Op: "get"})
	if err != nil || st.Listening || st.Managed || st.Accounts != 0 {
		t.Fatalf("%+v %v", st, err)
	}
	st, err = l.DBRemote(sites.DBRemoteOp{Op: "enable"})
	if err != nil || !st.Listening || !st.Managed {
		t.Fatalf("%+v %v", st, err)
	}
	if c := h.fakeHost.files[dbRemoteCnf]; !strings.Contains(c, "[mysqld]") || !strings.Contains(c, "bind-address = 0.0.0.0") || h.fakeHost.modes[dbRemoteCnf] != 0o644 {
		t.Fatalf("cnf: %q", c)
	}
	if !h.fakeHost.has("systemctl restart mariadb") {
		t.Fatal("yeniden başlatılmadı")
	}
	if _, err = l.DBRemote(sites.DBRemoteOp{Op: "enable"}); err == nil {
		t.Fatal("zaten açıkken yeniden açılmamalı")
	}
	// disable refuses while remote accounts exist, unless told to drop them
	h.accts = []string{ident(dbtDom) + "\t203.0.113.9", ident("diger.com") + "_ab\t198.51.100.1"}
	if _, err = l.DBRemote(sites.DBRemoteOp{Op: "disable"}); err == nil || !strings.Contains(err.Error(), "2 uzak erişim hesabı") {
		t.Fatalf("%v", err)
	}
	if len(h.accts) != 2 {
		t.Fatal("hesaplar silinmemeliydi")
	}
	h.fakeHost.files = map[string]string{dbRemoteCnf: h.fakeHost.files[dbRemoteCnf]}
	st, err = l.DBRemote(sites.DBRemoteOp{Op: "disable", DropEntries: true})
	if err != nil || st.Listening || len(h.accts) != 0 || st.Accounts != 0 {
		t.Fatalf("%+v %v %v", st, err, h.accts)
	}
	removed := false
	for _, r := range h.fakeHost.removed {
		removed = removed || r == dbRemoteCnf
	}
	if !removed {
		t.Fatal("yapılandırma dosyası silinmedi")
	}
	delete(h.fakeHost.files, dbRemoteCnf)
	// a restart failure rolls the config back
	l3, h3 := newDBT(dbtDom)
	h3.listen = "LISTEN 0 80 127.0.0.1:3306 0.0.0.0:*"
	h3.restartErr = errors.New("Job for mariadb.service failed")
	if _, err = l3.DBRemote(sites.DBRemoteOp{Op: "enable"}); err == nil || !strings.Contains(err.Error(), "geri alındı") {
		t.Fatalf("%v", err)
	}
	gone := false
	for _, r := range h3.fakeHost.removed {
		gone = gone || r == dbRemoteCnf
	}
	if !gone {
		t.Fatal("başarısız açılışta yapılandırma geri alınmalı")
	}
	if _, err = l.DBRemote(sites.DBRemoteOp{Op: "sql"}); err == nil {
		t.Fatal("bilinmeyen işlem")
	}
}

// Deleting an additional database (or the whole site) takes its remote accounts with it.
func TestDeletingDatabaseDropsRemoteAccounts(t *testing.T) {
	l, h := newDBT(dbtDom)
	id := ident(dbtDom)
	h.extraDBs = []string{id + "_shop"}
	h.listen = "LISTEN 0 80 0.0.0.0:3306 0.0.0.0:*"
	h.accts = []string{id + "_shop\t203.0.113.9", id + "\t198.51.100.1"}
	if _, err := l.ExtraDB(dbtDom, sites.ExtraDBOp{Op: "delete", Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(h.accts, "|"), "_shop") || len(h.accts) != 1 {
		t.Fatalf("ek veritabanının uzak hesabı silinmeli, ana kalmalı: %v", h.accts)
	}
	if err := l.dropDB(context.Background(), id); err != nil || len(h.accts) != 0 {
		t.Fatalf("site silinince uzak hesaplar da gitmeli: %v %v", err, h.accts)
	}
}

// Changing the connection cap reaches the remote accounts too: they must not be a way around it.
func TestConnectionLimitCoversRemoteAccounts(t *testing.T) {
	l, h := newDBT(dbtDom)
	id := ident(dbtDom)
	h.accts = []string{id + "\t203.0.113.9", id + "_shop\t198.51.100.1", ident("diger.com") + "\t192.0.2.5"}
	h.extraDBs = []string{id + "_shop"}
	if _, err := l.Ext(sites.ExtOp{Op: "limits.set", Domain: dbtDom, Num: map[string]int{"db_connections": 7}}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ALTER USER '" + id + "'@'203.0.113.9' WITH MAX_USER_CONNECTIONS 7", "ALTER USER '" + id + "_shop'@'198.51.100.1' WITH MAX_USER_CONNECTIONS 7"} {
		if !strings.Contains(h.allSQL(), want) {
			t.Errorf("eksik: %s", want)
		}
	}
	if strings.Contains(h.allSQL(), "'"+ident("diger.com")+"'@'192.0.2.5'") {
		t.Fatal("başka sitenin hesabına dokunulmamalı")
	}
}

// wipe=true used to drop every table before the dump had been looked at; a failing load left the site empty.
func wipeImport(t *testing.T, h *dbtHost, l *Linux) (sites.DBToolResult, error) {
	t.Helper()
	h.tables = "wp_posts\tInnoDB\t1\t1\t1\t0\tx\nwp_options\tInnoDB\t1\t1\t1\t0\tx"
	return dbtOp(l, sites.DBToolOp{Op: "import", File: "sql-7-d.sql.gz", Wipe: true})
}

func lastIdxOf(h *dbtHost, sub string) int {
	n := -1
	for i := range h.fakeHost.cmds {
		if strings.Contains(h.fakeHost.cmds[i]+" "+h.fakeHost.stdins[i], sub) {
			n = i
		}
	}
	return n
}

func firstIdx(h *dbtHost, sub string) int {
	for i := range h.fakeHost.cmds {
		if strings.Contains(h.fakeHost.cmds[i]+" "+h.fakeHost.stdins[i], sub) {
			return i
		}
	}
	return -1
}

func TestDBToolsImportWipeRejectsCorruptDumpBeforeDrop(t *testing.T) {
	l, h := newDBT(dbtDom)
	h.fakeHost.failOn = "gzip -t"
	_, err := wipeImport(t, h, l)
	if err == nil || !strings.Contains(err.Error(), "hiçbir şey değiştirilmedi") {
		t.Fatalf("%v", err)
	}
	if strings.Contains(h.allSQL(), "DROP TABLE") || h.fakeHost.has("bash -c") || h.fakeHost.has("before.sql") {
		t.Fatalf("bozuk döküm için tablo silinmemeli: %v", h.fakeHost.cmds)
	}
	// an empty plain dump is refused too
	l, h = newDBT(dbtDom)
	h.fakeHost.failOn = "test -s"
	h.tables = "wp_posts\tInnoDB\t1\t1\t1\t0\tx"
	if _, err := dbtOp(l, sites.DBToolOp{Op: "import", File: "sql-7-d.sql", Wipe: true}); err == nil || strings.Contains(h.allSQL(), "DROP TABLE") {
		t.Fatalf("boş döküm: %v", err)
	}
}

func TestDBToolsImportWipeRestoresWhenLoadFails(t *testing.T) {
	l, h := newDBT(dbtDom)
	h.bashOK, h.failBashN = 1, 1 // the trial load works, the real dump load fails, the restore of the old dump works
	_, err := wipeImport(t, h, l)
	if err == nil || !strings.Contains(err.Error(), "döküm yüklenemedi") || !strings.Contains(err.Error(), "içe aktarmadan önceki haline döndürüldü") {
		t.Fatalf("%v", err)
	}
	dumpAt, dropAt := firstIdx(h, "--result-file=/var/tmp/bektos-dbimp.Ab12Cd/before.sql"), firstIdx(h, "DROP TABLE IF EXISTS")
	if dumpAt < 0 || dropAt < 0 || dumpAt > dropAt {
		t.Fatalf("silmeden önce mevcut durum dökülmeli: döküm=%d silme=%d", dumpAt, dropAt)
	}
	loads := 0
	last := ""
	for _, c := range h.fakeHost.cmds {
		if strings.HasPrefix(c, "bash -c") {
			loads++
			last = c
		}
	}
	if loads != 3 || !strings.Contains(last, "/var/tmp/bektos-dbimp.Ab12Cd/before.sql") || !strings.HasSuffix(last, " plain "+ident(dbtDom)) {
		t.Fatalf("eski döküm geri yüklenmeli (yükleme=%d): %s", loads, last)
	}
}

func TestDBToolsImportWipeReportsFailedRestore(t *testing.T) {
	l, h := newDBT(dbtDom)
	h.bashOK, h.failBash = 1, true // the trial load works; the real load and the restore both fail
	_, err := wipeImport(t, h, l)
	if err == nil || !strings.Contains(err.Error(), "döndürülemedi") || !strings.Contains(err.Error(), "güvenlik yedeği") {
		t.Fatalf("geri yükleme başarısızsa açıkça söylenmeli: %v", err)
	}
}

func TestDBToolsImportWipeNoSnapshotNoDrop(t *testing.T) {
	l, h := newDBT(dbtDom)
	h.fakeHost.failOn = "before.sql"
	_, err := wipeImport(t, h, l)
	loads := 0
	for _, c := range h.fakeHost.cmds {
		if strings.HasPrefix(c, "bash -c") {
			loads++
		}
	}
	if err == nil || strings.Contains(h.allSQL(), "DROP TABLE") || loads != 1 { // only the trial ran
		t.Fatalf("döküm alınamazsa tablo silinmemeli: %v (yükleme=%d)", err, loads)
	}
}

func TestDBToolsImportWipeLoadWithoutTablesRestores(t *testing.T) {
	l, h := newDBT(dbtDom)
	h.emptyAfterDrop = true // the "successful" load created nothing
	_, err := wipeImport(t, h, l)
	if err == nil || !strings.Contains(err.Error(), "hiç tablo oluşturmadı") || !strings.Contains(err.Error(), "döndürüldü") {
		t.Fatalf("%v", err)
	}
	if !h.fakeHost.has("before.sql") {
		t.Fatal("eski döküm yeniden yüklenmeli")
	}
}

var trialDBRe = regexp.MustCompile("bektos_chk_[0-9a-f]{12}")

func countBash(h *dbtHost) (n int) {
	for _, c := range h.fakeHost.cmds {
		if strings.HasPrefix(c, "bash -c") {
			n++
		}
	}
	return n
}

// A dump that is readable (gzip ok, not empty) can still stop with a syntax error half way. With wipe=true the tables were
// already gone by then; now the dump has to load completely into a scratch database before the first table is dropped.
func TestDBToolsImportWipeTrialLoadFailureChangesNothing(t *testing.T) {
	l, h := newDBT(dbtDom)
	id := ident(dbtDom)
	h.failBashN = 1 // the first load, the trial, stops on a syntax error
	_, err := wipeImport(t, h, l)
	if err == nil || !strings.Contains(err.Error(), "deneme yüklemesinde başarısız") || !strings.Contains(err.Error(), "hiçbir şey değiştirilmedi") {
		t.Fatalf("%v", err)
	}
	if strings.Contains(h.allSQL(), "DROP TABLE") || h.fakeHost.has("before.sql") || countBash(h) != 1 {
		t.Fatalf("deneme başarısızsa tenant veritabanına dokunulmamalı: %v", h.fakeHost.cmds)
	}
	name := trialDBRe.FindString(h.allSQL())
	if name == "" || !strings.Contains(h.allSQL(), "CREATE DATABASE `"+name+"`") || !strings.Contains(h.allSQL(), "DROP DATABASE IF EXISTS `"+name+"`") {
		t.Fatalf("deneme veritabanı oluşturulup silinmeli: %s", h.allSQL())
	}
	// the throw-away login only has rights on the scratch database; the tenant's database is not named by any grant
	if !strings.Contains(h.allSQL(), "GRANT ALL PRIVILEGES ON `"+name+"`.* TO 'bkimp_") || strings.Contains(h.allSQL(), "ON `"+id+"`.*") {
		t.Fatalf("yetki yalnız deneme veritabanında olmalı: %s", h.allSQL())
	}
	run := ""
	for _, c := range h.fakeHost.cmds {
		if strings.HasPrefix(c, "bash -c") {
			run = c
		}
	}
	if strings.Contains(run, " --force") || !strings.Contains(run, " "+name+" gz "+id) {
		t.Fatalf("deneme --force olmadan, deneme veritabanına yüklemeli: %s", run)
	}
	if !strings.Contains(h.allSQL(), "DROP USER IF EXISTS 'bkimp_") {
		t.Fatal("geçici kullanıcı silinmeli")
	}
}

func TestDBToolsImportWipeTrialDatabaseDroppedAfterSuccessToo(t *testing.T) {
	l, h := newDBT(dbtDom)
	res, err := wipeImport(t, h, l)
	if err != nil {
		t.Fatal(err)
	}
	name := trialDBRe.FindString(h.allSQL())
	create, drop, wipe := firstIdx(h, "CREATE DATABASE `"+name+"`"), firstIdx(h, "DROP DATABASE IF EXISTS `"+name+"`"), firstIdx(h, "DROP TABLE IF EXISTS")
	if name == "" || !(create >= 0 && create < drop && drop < wipe) {
		t.Fatalf("deneme veritabanı silmeden önce kaldırılmalı: oluştur=%d kaldır=%d sil=%d", create, drop, wipe)
	}
	if countBash(h) != 2 {
		t.Fatalf("deneme + gerçek yükleme beklenir: %d", countBash(h))
	}
	if !strings.Contains(strings.Join(res.Steps, "|"), "deneme") {
		t.Fatalf("adımlar: %v", res.Steps)
	}
}

func TestDBToolsImportWipeTrialDatabaseCleanupFailureWarns(t *testing.T) {
	l, h := newDBT(dbtDom)
	h.failMysql = "DROP DATABASE IF EXISTS"
	res, err := wipeImport(t, h, l)
	if err != nil {
		t.Fatalf("temizlik hatası içe aktarmayı durdurmamalı: %v", err)
	}
	if !strings.Contains(strings.Join(res.Steps, "|"), "UYARI: deneme veritabanı silinemedi") {
		t.Fatalf("uyarı adımı: %v", res.Steps)
	}
}

func TestDBToolsImportWithoutWipeHasNoTrial(t *testing.T) {
	l, h := newDBT(dbtDom)
	if _, err := dbtOp(l, sites.DBToolOp{Op: "import", File: "sql-7-d.sql.gz"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(h.allSQL(), "bektos_chk_") || countBash(h) != 1 {
		t.Fatalf("wipe olmadan deneme yapılmamalı: %v", h.fakeHost.cmds)
	}
}

// The trial database is dropped on a context that outlives the one of an import that timed out or was cancelled.
// The host behaves like OSHost: nothing runs on a cancelled context. (With a host that ignores its context this test
// could not tell the cleanup on the import's context from the cleanup on a surviving one.)
func TestDBToolsTrialLoadCleansUpOnCancelledContext(t *testing.T) {
	l, h := newDBT(dbtDom)
	h.ctxAware = true
	ctx, cancel := context.WithCancel(context.Background())
	// the import is cancelled while the scratch database's dump is loading
	h.onBash = cancel
	var steps []string
	err := l.trialLoad(ctx, ident(dbtDom), ident(dbtDom), "/var/tmp/x/dump.sql", false, func(m string) { steps = append(steps, m) })
	if err == nil {
		t.Fatal("iptal edilen yükleme başarısız olmalı")
	}
	name := trialDBRe.FindString(h.allSQL())
	if name == "" || !strings.Contains(h.allSQL(), "CREATE DATABASE `"+name+"`") {
		t.Fatalf("deneme veritabanı oluşturulmamış: %s", h.allSQL())
	}
	if !strings.Contains(h.allSQL(), "DROP DATABASE IF EXISTS `"+name+"`") {
		t.Fatalf("iptal edilmiş bağlamda da silinmeli: %s", h.allSQL())
	}
	if len(steps) != 0 {
		t.Fatalf("silme başarılı, uyarı olmamalı: %v", steps)
	}
}

// The trial load is told the tenant's database name (so its USE / CREATE DATABASE statements can be pointed at the
// scratch database); the real load is not.
func TestDBToolsImportWipeTrialLoadGetsTenantNameRealLoadDoesNot(t *testing.T) {
	l, h := newDBT(dbtDom)
	id := ident(dbtDom)
	if _, err := wipeImport(t, h, l); err != nil {
		t.Fatal(err)
	}
	var loads []string
	for _, c := range h.fakeHost.cmds {
		if strings.HasPrefix(c, "bash -c") {
			loads = append(loads, c)
		}
	}
	if len(loads) != 2 {
		t.Fatalf("deneme + gerçek yükleme beklenir: %v", loads)
	}
	if !strings.HasSuffix(loads[0], " "+id+" "+id) || strings.HasSuffix(loads[1], " "+id+" "+id) || !strings.HasSuffix(loads[1], " "+id) {
		t.Fatalf("deneme kiracı veritabanı adını almalı, gerçek yükleme almamalı:\n%s\n%s", loads[0], loads[1])
	}
}
