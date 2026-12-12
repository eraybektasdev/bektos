package agent

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

// extraNameRe is checked a second time here: the agent never trusts its caller with anything that reaches SQL.
var extraNameRe = regexp.MustCompile(`^[a-z][a-z0-9]{0,15}$`)

// extraDBName is the full database (and user) name: the site's own prefix plus the chosen suffix.
// The main database name contains no "_", so it can never match this pattern.
func extraDBName(domain, suffix string) string { return ident(domain) + "_" + suffix }

// extraFullOK reports whether full is "<id>_<suffix>" with a valid suffix.
func extraFullOK(id, full string) bool {
	return strings.HasPrefix(full, id+"_") && extraNameRe.MatchString(strings.TrimPrefix(full, id+"_"))
}

// listExtraDBs reads the additional databases of a site from MariaDB itself (the source of truth).
// Caller holds l.mu.
func (l *Linux) listExtraDBs(ctx context.Context, id string) ([]sites.ExtraDBInfo, error) {
	q := fmt.Sprintf("SELECT s.SCHEMA_NAME, COALESCE(SUM(t.data_length+t.index_length),0) DIV 1024, COUNT(t.TABLE_NAME) "+
		"FROM information_schema.SCHEMATA s LEFT JOIN information_schema.TABLES t ON t.TABLE_SCHEMA = s.SCHEMA_NAME "+
		"WHERE s.SCHEMA_NAME LIKE '%s\\_%%' GROUP BY s.SCHEMA_NAME ORDER BY s.SCHEMA_NAME;\n", id)
	out, err := l.H.Run(ctx, q, "mysql", "-N", "-B")
	if err != nil {
		return nil, fmt.Errorf("veritabanı listesi okunamadı: %s", shortErr(err))
	}
	var res []sites.ExtraDBInfo
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimSpace(line), "\t")
		if len(f) < 3 || !extraFullOK(id, f[0]) { // unexpected names never enter the list
			continue
		}
		kb, _ := strconv.ParseInt(f[1], 10, 64)
		tb, _ := strconv.Atoi(f[2])
		res = append(res, sites.ExtraDBInfo{Name: strings.TrimPrefix(f[0], id+"_"), DB: f[0], User: f[0], SizeKB: kb, Tables: tb})
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Name < res[j].Name })
	return res, nil
}

// dropExtraDB drops one additional database and its user. It refuses anything that is not "<id>_<suffix>",
// so the main database (or another site's) can never be reached through it.
func (l *Linux) dropExtraDB(ctx context.Context, id, full string) error {
	if !extraFullOK(id, full) {
		return fmt.Errorf("geçersiz veritabanı adı")
	}
	l.dropRemoteUsers(ctx, full) // accounts allowed from other addresses go with it
	_, err := l.H.Run(ctx, fmt.Sprintf("DROP DATABASE IF EXISTS `%[1]s`;\nDROP USER IF EXISTS '%[1]s'@'localhost';\nFLUSH PRIVILEGES;\n", full), "mysql")
	return err
}

// dropExtraDBs removes every additional database of a site (site deletion); the hex prefix is unique to the site.
func (l *Linux) dropExtraDBs(ctx context.Context, id string) error {
	dbs, err := l.listExtraDBs(ctx, id)
	if err != nil {
		return err
	}
	var first error
	for _, d := range dbs {
		if e := l.dropExtraDB(ctx, id, d.DB); e != nil && first == nil {
			first = e
		}
	}
	return first
}

// mainConnLimit is the main user's MAX_USER_CONNECTIONS (the extra users get the same), 20 if unset.
func (l *Linux) mainConnLimit(ctx context.Context, id string) int {
	q := fmt.Sprintf("SELECT max_user_connections FROM mysql.user WHERE User='%s' AND Host='localhost';\n", id)
	if o, e := l.H.Run(ctx, q, "mysql", "-N"); e == nil {
		if n, _ := strconv.Atoi(strings.TrimSpace(o)); n > 0 {
			return n
		}
	}
	return 20
}

// redact keeps the generated password out of error messages (mysql may echo the failing statement).
func redact(e error, pw string) error {
	if e == nil || pw == "" {
		return e
	}
	return fmt.Errorf("%s", strings.ReplaceAll(shortErr(e), pw, "***"))
}

// ExtraDB manages additional MariaDB databases of a WordPress site. Each has a same-named user limited to it,
// reachable only from localhost. Names are prefix+suffix; the password is generated here, returned once and stored nowhere.
func (l *Linux) ExtraDB(domain string, op sites.ExtraDBOp) (res sites.ExtraDBResult, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return res, err
	}
	defer l.lockSite(domain)()
	ctx := context.Background()
	id := ident(domain)
	home := sitesRoot + "/" + domain
	res.Max = sites.MaxExtraDBs
	res.Prefix = id + "_"
	if _, e := l.H.Run(ctx, "", "test", "-d", home); e != nil {
		return res, fmt.Errorf("site bulunamadı")
	}
	if k, e := l.siteKind(ctx, home); e != nil || k != "wordpress" {
		return res, fmt.Errorf("ek veritabanı yalnızca WordPress siteleri için")
	}
	switch op.Op {
	case "list", "create", "reset_password", "delete":
	default:
		return res, fmt.Errorf("bilinmeyen işlem")
	}
	dbs, err := l.listExtraDBs(ctx, id)
	if err != nil {
		return res, err
	}
	if op.Op == "list" {
		res.DBs = dbs
		return res, nil
	}
	name, err := sites.ValidateExtraDBName(op.Name)
	if err != nil || !extraNameRe.MatchString(name) {
		return res, fmt.Errorf("geçersiz veritabanı adı")
	}
	full := extraDBName(domain, name)
	var found *sites.ExtraDBInfo
	for i := range dbs {
		if dbs[i].DB == full {
			found = &dbs[i]
		}
	}

	switch op.Op {
	case "create":
		if found != nil {
			return res, fmt.Errorf("bu ad kullanılıyor")
		}
		if len(dbs) >= sites.MaxExtraDBs {
			return res, fmt.Errorf("bir site için en çok %d ek veritabanı açılabilir", sites.MaxExtraDBs)
		}
		pw, e := randPassword(24)
		if e != nil {
			return res, e
		}
		n := l.mainConnLimit(ctx, id)
		sql := fmt.Sprintf("CREATE DATABASE `%[1]s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_520_ci;\n"+
			"CREATE USER '%[1]s'@'localhost' IDENTIFIED BY '%[2]s';\n"+
			"GRANT ALL PRIVILEGES ON `%[1]s`.* TO '%[1]s'@'localhost';\n"+
			"ALTER USER '%[1]s'@'localhost' WITH MAX_USER_CONNECTIONS %[3]d;\nFLUSH PRIVILEGES;\n", full, pw, n)
		if _, e := l.H.Run(ctx, sql, "mysql"); e != nil {
			_ = l.dropExtraDB(ctx, id, full) // never leave a half-created database or user
			return res, fmt.Errorf("veritabanı oluşturulamadı: %w", redact(e, pw))
		}
		res.Password = pw
		res.Created = &sites.ExtraDBInfo{Name: name, DB: full, User: full}
		res.Steps = append(res.Steps, "veritabanı ve kullanıcı oluşturuldu")
		dbs = append(dbs, *res.Created)
	case "reset_password":
		if found == nil {
			return res, fmt.Errorf("veritabanı bulunamadı")
		}
		pw, e := randPassword(24)
		if e != nil {
			return res, e
		}
		if _, e := l.H.Run(ctx, fmt.Sprintf("ALTER USER '%[1]s'@'localhost' IDENTIFIED BY '%[2]s';\nFLUSH PRIVILEGES;\n", full, pw), "mysql"); e != nil {
			return res, fmt.Errorf("parola sıfırlanamadı: %w", redact(e, pw))
		}
		res.Password = pw
		res.Steps = append(res.Steps, "parola sıfırlandı")
	case "delete":
		if found == nil {
			return res, fmt.Errorf("veritabanı bulunamadı")
		}
		if err = l.dropExtraDB(ctx, id, full); err != nil {
			return res, fmt.Errorf("veritabanı silinemedi: %s", shortErr(err))
		}
		res.Steps = append(res.Steps, "veritabanı ve kullanıcı silindi")
		var rest []sites.ExtraDBInfo
		for _, d := range dbs {
			if d.DB != full {
				rest = append(rest, d)
			}
		}
		dbs = rest
	}
	res.DBs = dbs
	return res, nil
}
