package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// xdbHost fakes MariaDB: it keeps the database set by interpreting the (typed, fixed-template) SQL it receives.
type xdbHost struct {
	*fakeHost
	dbs     map[string]bool
	wpLess  bool
	failSQL string
}

func newXDBHost(domain string) (*Linux, *xdbHost) {
	h := &xdbHost{fakeHost: newFake(), dbs: map[string]bool{ident(domain): true}}
	return &Linux{H: h}, h
}

func (h *xdbHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "test" && len(args) == 2 && strings.HasSuffix(args[1], "/public/wp-config.php") && h.wpLess {
		h.fakeHost.cmds = append(h.fakeHost.cmds, name+" "+strings.Join(args, " "))
		return "", errNo
	}
	if name == "ls" && len(args) == 2 && args[1] == "/etc/php" {
		return "8.3", nil
	}
	if name == "mysql" {
		h.fakeHost.cmds = append(h.fakeHost.cmds, name+" "+strings.Join(args, " "))
		h.fakeHost.stdins = append(h.fakeHost.stdins, stdin)
		if h.failSQL != "" && strings.Contains(stdin, h.failSQL) {
			return "", errString("ERROR 1064 near 'IDENTIFIED BY \\'x\\''")
		}
		if strings.Contains(stdin, "information_schema.SCHEMATA") {
			var out []string
			for d := range h.dbs {
				if strings.Contains(d, "_") {
					out = append(out, d+"\t12\t3")
				}
			}
			return strings.Join(out, "\n"), nil
		}
		for _, line := range strings.Split(stdin, "\n") {
			switch {
			case strings.HasPrefix(line, "CREATE DATABASE `"):
				h.dbs[strings.Split(line, "`")[1]] = true
			case strings.HasPrefix(line, "DROP DATABASE IF EXISTS `"):
				delete(h.dbs, strings.Split(line, "`")[1])
			}
		}
		return "", nil
	}
	return h.fakeHost.Run(ctx, stdin, name, args...)
}

func xAllSQL(h *xdbHost) string { return strings.Join(h.fakeHost.stdins, "\n") }

func TestExtraDBCreateListResetDelete(t *testing.T) {
	l, h := newXDBHost("ornek.com")
	id := ident("ornek.com")
	res, err := l.ExtraDB("ornek.com", sites.ExtraDBOp{Op: "create", Name: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Password) != 24 || strings.ContainsAny(res.Password, "'\"\\`$ ") {
		t.Fatalf("parola: %q", res.Password)
	}
	sql := xAllSQL(h)
	for _, want := range []string{"CREATE DATABASE `" + id + "_shop`", "CREATE USER '" + id + "_shop'@'localhost'", "GRANT ALL PRIVILEGES ON `" + id + "_shop`.*", "MAX_USER_CONNECTIONS 20"} {
		if !strings.Contains(sql, want) {
			t.Errorf("SQL'de yok: %s", want)
		}
	}
	if strings.Contains(sql, "ON `"+id+"`.*") {
		t.Error("ana veritabanına yetki verilmemeli")
	}
	for _, c := range h.cmds {
		if strings.Contains(c, res.Password) {
			t.Fatal("parola komut satırında")
		}
	}
	if res, err = l.ExtraDB("ornek.com", sites.ExtraDBOp{Op: "list"}); err != nil || res.Password != "" || len(res.DBs) != 1 || res.DBs[0].Name != "shop" {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err = l.ExtraDB("ornek.com", sites.ExtraDBOp{Op: "create", Name: "shop"}); err == nil {
		t.Fatal("aynı ad ikinci kez açılmamalı")
	}
	h.fakeHost.stdins = nil
	res, err = l.ExtraDB("ornek.com", sites.ExtraDBOp{Op: "reset_password", Name: "shop"})
	if err != nil || len(res.Password) != 24 {
		t.Fatal(err)
	}
	if s := xAllSQL(h); !strings.Contains(s, "ALTER USER '"+id+"_shop'@'localhost' IDENTIFIED BY") || strings.Contains(s, "DROP") {
		t.Fatalf("sıfırlama yalnızca ALTER USER olmalı: %s", s)
	}
	if _, err = l.ExtraDB("ornek.com", sites.ExtraDBOp{Op: "reset_password", Name: "yok"}); err == nil {
		t.Fatal("olmayan veritabanı")
	}
	if _, err = l.ExtraDB("ornek.com", sites.ExtraDBOp{Op: "delete", Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	if !h.dbs[id] || h.dbs[id+"_shop"] {
		t.Fatalf("yalnızca ek veritabanı silinmeli: %v", h.dbs)
	}
}

func TestExtraDBLimitAndNames(t *testing.T) {
	l, h := newXDBHost("ornek.com")
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		if _, err := l.ExtraDB("ornek.com", sites.ExtraDBOp{Op: "create", Name: n}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := l.ExtraDB("ornek.com", sites.ExtraDBOp{Op: "create", Name: "f"}); err == nil {
		t.Fatal("6. veritabanı reddedilmeli")
	}
	h.fakeHost.stdins = nil
	for _, bad := range []string{ident("ornek.com"), "", "../x", "a b", "A", "abcdefghijklmnopq", "a;b", "a`b", "a'b", "a_b", "1a", "main"} {
		for _, op := range []string{"create", "reset_password", "delete"} {
			if _, err := l.ExtraDB("ornek.com", sites.ExtraDBOp{Op: op, Name: bad}); err == nil {
				t.Errorf("%s %q kabul edildi", op, bad)
			}
		}
	}
	for _, s := range h.fakeHost.stdins {
		if strings.Contains(s, "DROP") || strings.Contains(s, "CREATE") || strings.Contains(s, "ALTER") {
			t.Fatalf("geçersiz ad SQL'e ulaştı: %s", s)
		}
	}
	if !h.dbs[ident("ornek.com")] {
		t.Fatal("ana veritabanı gitti")
	}
}

func TestExtraDBRollbackAndRedaction(t *testing.T) {
	l, h := newXDBHost("ornek.com")
	h.failSQL = "CREATE USER"
	_, err := l.ExtraDB("ornek.com", sites.ExtraDBOp{Op: "create", Name: "shop"})
	if err == nil {
		t.Fatal("hata beklenirdi")
	}
	if !strings.Contains(xAllSQL(h), "DROP DATABASE IF EXISTS `"+ident("ornek.com")+"_shop`") || !strings.Contains(xAllSQL(h), "DROP USER IF EXISTS") {
		t.Fatal("geri alma yok")
	}
}

func TestExtraDBGuards(t *testing.T) {
	l, h := newXDBHost("ornek.com")
	h.wpLess = true
	if _, err := l.ExtraDB("ornek.com", sites.ExtraDBOp{Op: "list"}); err == nil || !strings.Contains(err.Error(), "WordPress") {
		t.Fatalf("yalnızca WordPress: %v", err)
	}
	l, _ = newXDBHost("ornek.com")
	if _, err := l.ExtraDB("bad domain;", sites.ExtraDBOp{Op: "list"}); err == nil {
		t.Fatal("geçersiz alan adı")
	}
	if _, err := l.ExtraDB("ornek.com", sites.ExtraDBOp{Op: "drop"}); err == nil {
		t.Fatal("bilinmeyen işlem")
	}
	// the prefix guard: nothing but "<id>_<suffix>" can be dropped
	l, h = newXDBHost("ornek.com")
	for _, bad := range []string{ident("ornek.com"), "mysql", ident("baska.com") + "_x", ident("ornek.com") + "_A"} {
		if err := l.dropExtraDB(context.Background(), ident("ornek.com"), bad); err == nil {
			t.Errorf("%s silinebildi", bad)
		}
	}
	for _, c := range h.cmds {
		if strings.HasPrefix(c, "mysql") {
			t.Fatal("mysql çağrılmamalıydı")
		}
	}
}

func TestDeprovisionDropsExtraDBs(t *testing.T) {
	l, h := newXDBHost("ornek.com")
	if _, err := l.ExtraDB("ornek.com", sites.ExtraDBOp{Op: "create", Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	if err := l.Deprovision("ornek.com"); err != nil {
		t.Fatal(err)
	}
	if len(h.dbs) != 0 {
		t.Fatalf("veritabanları kaldı: %v", h.dbs)
	}
}

func TestBackupIncludesExtraDBs(t *testing.T) {
	l, h := newXDBHost("ornek.com")
	if _, err := l.ExtraDB("ornek.com", sites.ExtraDBOp{Op: "create", Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	h.fakeHost.cmds = nil
	_, _ = l.Backup("ornek.com")
	if !h.has("mysqldump --single-transaction --quick --result-file=") || !h.has(ident("ornek.com")+"_shop") || !h.has("db.sql extra-shop.sql") {
		t.Fatalf("ek veritabanı yedeğe girmedi: %v", h.cmds)
	}
}

func TestRestoreExtraSkipsBadNames(t *testing.T) {
	l, h := newXDBHost("ornek.com")
	if _, err := l.ExtraDB("ornek.com", sites.ExtraDBOp{Op: "create", Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	var steps []string
	listing := "db.sql\nextra-shop.sql\nextra-gone.sql\nextra-a;rm.sql\nextra-../x.sql\npublic/wp-config.php"
	l.restoreExtraDBs(context.Background(), ident("ornek.com"), "/stage", listing, func(m string) { steps = append(steps, m) })
	all := strings.Join(steps, "|")
	if !strings.Contains(all, "shop geri yüklendi") || !strings.Contains(all, "gone atlandı") {
		t.Fatal(all)
	}
	for _, s := range h.fakeHost.stdins {
		if strings.Contains(s, "a;rm") || strings.Contains(s, "..") {
			t.Fatalf("zararlı ad komuta girdi: %s", s)
		}
	}
	steps = nil
	l.restoreExtraDBs(context.Background(), ident("ornek.com"), "/stage", "db.sql\npublic/wp-config.php", func(m string) { steps = append(steps, m) })
	if len(steps) != 0 {
		t.Fatal("eski arşivde ek adım olmamalı")
	}
}

func TestLimitsCoverExtraUsers(t *testing.T) {
	l, h := newXDBHost("ornek.com")
	if _, err := l.ExtraDB("ornek.com", sites.ExtraDBOp{Op: "create", Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	h.fakeHost.stdins = nil
	if _, err := l.extLimits(sites.ExtOp{Domain: "ornek.com", Op: "limits.set", Num: map[string]int{"db_connections": 7}}); err != nil {
		t.Fatal(err)
	}
	if s := xAllSQL(h); !strings.Contains(s, "ALTER USER '"+ident("ornek.com")+"_shop'@'localhost' WITH MAX_USER_CONNECTIONS 7") || !strings.Contains(s, "ALTER USER '"+ident("ornek.com")+"'@'localhost' WITH MAX_USER_CONNECTIONS 7") {
		t.Fatalf("ek kullanıcıya sınır uygulanmadı: %s", s)
	}
}
