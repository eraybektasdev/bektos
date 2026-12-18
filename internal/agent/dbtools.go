package agent

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// Veritabanı araçları: tablo bakımı, SQL dökümü indirme/yükleme, yetki matrisi, uzaktan erişim izin listesi.
// Serbest SQL çalıştırılmaz: her ifade burada sabit şablonlardan, doğrulanmış adlarla kurulur. Yüklenen döküm
// ASLA root olarak çalıştırılmaz: yalnızca hedef veritabanına yetkili, tek kullanımlık bir MariaDB kullanıcısıyla.

// dbRemoteCnf: panelin yazdığı bind-address ayarı. RHEL ailesinde yapılandırma /etc/my.cnf.d altındadır
// (install.sh orada 98-bektos-local.cnf ile 127.0.0.1'e sabitler; bu dosya sonra okunduğu için kazanır).
var dbRemoteCnf = func() string {
	if rhelFamily {
		return "/etc/my.cnf.d/99-bektos-remote.cnf"
	}
	return "/etc/mysql/mariadb.conf.d/99-bektos-remote.cnf"
}()

const (
	dumpTmpDir = "/var/tmp/bektos-dbdump."
	impTmpDir  = "/var/tmp/bektos-dbimp."
	maintChunk = 40
)

var (
	hostSafeRe = regexp.MustCompile(`^[A-Za-z0-9:.%/_-]{1,255}$`)
	siteUserRe = regexp.MustCompile(`^w[0-9a-f]{11}(_[a-z][a-z0-9]{0,15})?$`)
	granteeRe  = regexp.MustCompile(`^'([^']*)'@'([^']*)'$`)
)

// schemaAllPrivs: what GRANT ALL ON db.* shows up as in information_schema.SCHEMA_PRIVILEGES.
var schemaAllPrivs = []string{"SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "REFERENCES", "INDEX", "ALTER",
	"CREATE TEMPORARY TABLES", "LOCK TABLES", "EXECUTE", "CREATE VIEW", "SHOW VIEW", "CREATE ROUTINE", "ALTER ROUTINE", "EVENT", "TRIGGER"}

func isLocalHost(h string) bool { return h == "localhost" || h == "127.0.0.1" || h == "::1" }

// resolveDBSel maps the selector to the full database name; an additional database must exist.
func resolveDBSel(id, sel string, extras []sites.ExtraDBInfo) (full, key string, err error) {
	key, err = sites.NormDBSel(sel)
	if err != nil {
		return "", "", err
	}
	if key == "main" {
		return id, key, nil
	}
	full = id + "_" + key
	for _, d := range extras {
		if d.DB == full {
			return full, key, nil
		}
	}
	return "", "", fmt.Errorf("veritabanı bulunamadı")
}

func dbKeyOf(id, user string) (string, bool) {
	if user == id {
		return "main", true
	}
	if extraFullOK(id, user) {
		return strings.TrimPrefix(user, id+"_"), true
	}
	return "", false
}

// DBTools runs one typed database-tools action on a WordPress site.
func (l *Linux) DBTools(domain string, op sites.DBToolOp) (res sites.DBToolResult, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return res, err
	}
	if err = sites.ValidateDBToolOp(op); err != nil {
		return res, err
	}
	defer l.lockSite(domain)()
	ctx := context.Background()
	if op.Op == "import" || (op.Op == "maintain" && (op.Action == "optimize" || op.Action == "repair")) {
		ctx = longCtx(ctx)
	}
	id := ident(domain)
	home := sitesRoot + "/" + domain
	if _, e := l.H.Run(ctx, "", "test", "-d", home); e != nil {
		return res, fmt.Errorf("site bulunamadı")
	}
	if k, e := l.siteKind(ctx, home); e != nil || k != "wordpress" {
		return res, fmt.Errorf("veritabanı araçları yalnızca WordPress siteleri için")
	}
	extras, err := l.listExtraDBs(ctx, id)
	if err != nil {
		return res, err
	}
	switch op.Op {
	case "privileges":
		m, e := l.dbPrivileges(ctx, id, extras)
		res.Matrix = m
		return res, e
	case "remote_list":
		ri, e := l.dbRemoteInfo(ctx, id)
		res.Remote = ri
		return res, e
	}
	full, key, err := resolveDBSel(id, op.DB, extras)
	if err != nil {
		return res, err
	}
	res.DB = full
	switch op.Op {
	case "tables":
		res.Tables, err = l.dbTables(ctx, full)
		return res, err
	case "maintain":
		return res, l.dbMaintain(ctx, domain, full, op, &res)
	case "import":
		return res, l.dbImport(ctx, domain, id, full, key, op, &res)
	case "remote_add":
		return res, l.dbRemoteAdd(ctx, id, full, key, op.Address, &res)
	case "remote_del":
		return res, l.dbRemoteDel(ctx, id, full, key, op.Address, &res)
	}
	return res, fmt.Errorf("bilinmeyen işlem")
}

func (l *Linux) sqlRows(ctx context.Context, q string) ([][]string, error) {
	out, err := l.H.Run(ctx, q, "mysql", "-N", "-B")
	if err != nil {
		return nil, err
	}
	var rows [][]string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		rows = append(rows, strings.Split(line, "\t"))
	}
	return rows, nil
}

// dbTables lists the base tables (views are skipped: there is nothing to maintain on them).
func (l *Linux) dbTables(ctx context.Context, full string) ([]sites.DBTableInfo, error) {
	if !siteUserRe.MatchString(full) { // the main database (w<11 hex>) or an additional one (w<11 hex>_<suffix>)
		return nil, fmt.Errorf("geçersiz veritabanı adı")
	}
	q := fmt.Sprintf("SELECT table_name, IFNULL(engine,''), IFNULL(table_rows,0), IFNULL(data_length,0) DIV 1024, IFNULL(index_length,0) DIV 1024, "+
		"IFNULL(data_free,0) DIV 1024, IFNULL(table_collation,'') FROM information_schema.tables WHERE table_schema='%s' AND table_type='BASE TABLE' ORDER BY table_name;\n", full)
	rows, err := l.sqlRows(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("tablolar okunamadı: %s", shortErr(err))
	}
	out := []sites.DBTableInfo{}
	for _, f := range rows {
		if len(f) < 7 || !sites.ValidTableName(f[0]) {
			continue // odd names never enter the list (and so never reach a statement)
		}
		n := func(s string) int64 { v, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64); return v }
		out = append(out, sites.DBTableInfo{Name: f[0], Engine: f[1], Rows: n(f[2]), DataKB: n(f[3]), IndexKB: n(f[4]), FreeKB: n(f[5]), Collation: f[6]})
	}
	return out, nil
}

var sevRank = map[string]int{"status": 0, "info": 1, "note": 1, "warning": 2, "error": 3}

// dbMaintain runs CHECK / ANALYZE / OPTIMIZE / REPAIR TABLE on live-validated table names. REPAIR takes a backup first.
func (l *Linux) dbMaintain(ctx context.Context, domain, full string, op sites.DBToolOp, res *sites.DBToolResult) error {
	tabs, err := l.dbTables(ctx, full)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, t := range tabs {
		have[t.Name] = true
	}
	var names []string
	if len(op.Tables) == 0 {
		for _, t := range tabs {
			names = append(names, t.Name)
		}
	} else {
		seen := map[string]bool{}
		for _, t := range op.Tables {
			if !have[t] {
				return fmt.Errorf("tablo bulunamadı: %s", t)
			}
			if !seen[t] {
				seen[t] = true
				names = append(names, t)
			}
		}
	}
	if len(names) == 0 {
		return fmt.Errorf("bakım yapılacak tablo yok")
	}
	if op.Action == "repair" {
		pre, e := l.backupLocked(ctx, domain, false)
		if e != nil {
			return fmt.Errorf("onarımdan önce yedek alınamadı, hiçbir şey değiştirilmedi: %w", e)
		}
		res.Steps = append(res.Steps, "güvenlik yedeği alındı ("+pre.Name+")")
	}
	verb := strings.ToUpper(op.Action)
	order := []string{}
	agg := map[string]*sites.DBTableResult{}
	rank := map[string]int{}
	msgs := map[string][]string{}
	for i := 0; i < len(names); i += maintChunk {
		j := i + maintChunk
		if j > len(names) {
			j = len(names)
		}
		var refs []string
		for _, n := range names[i:j] {
			refs = append(refs, "`"+full+"`.`"+n+"`")
		}
		rows, e := l.sqlRows(ctx, verb+" TABLE "+strings.Join(refs, ", ")+";\n")
		if e != nil {
			return fmt.Errorf("%s başarısız: %s", strings.ToLower(verb), shortErr(e))
		}
		for _, f := range rows {
			if len(f) < 4 {
				continue
			}
			tn := strings.TrimPrefix(f[0], full+".")
			if !have[tn] {
				continue
			}
			r := agg[tn]
			if r == nil {
				r = &sites.DBTableResult{Table: tn, Status: "ok"}
				agg[tn] = r
				order = append(order, tn)
			}
			t := strings.ToLower(f[2])
			if sevRank[t] > rank[tn] {
				rank[tn] = sevRank[t]
			}
			switch t {
			case "error":
				r.Status = "error"
			case "warning":
				if r.Status != "error" {
					r.Status = "warning"
				}
			}
			if txt := strings.TrimSpace(f[3]); txt != "" && !strings.EqualFold(txt, "OK") && !strings.EqualFold(txt, "Table is already up to date") {
				msgs[tn] = append(msgs[tn], txt)
			}
		}
	}
	bad := 0
	for _, tn := range order {
		r := agg[tn]
		r.Message = "Tamam"
		if m := msgs[tn]; len(m) > 0 {
			r.Message = clipRunes(strings.Join(m, "; "), 240)
		}
		if r.Status != "ok" {
			bad++
		}
		res.Results = append(res.Results, *r)
	}
	res.Steps = append(res.Steps, fmt.Sprintf("%d tabloda %s çalıştırıldı, %d sorun bildirildi", len(order), strings.ToLower(verb), bad))
	return nil
}

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// ---- yetki matrisi (salt okunur) ----

func (l *Linux) dbPrivileges(ctx context.Context, id string, extras []sites.ExtraDBInfo) (*sites.DBPrivMatrix, error) {
	m := &sites.DBPrivMatrix{DBs: []sites.DBPrivDB{{Key: "main", Name: id}}, Users: []sites.DBPrivUser{}}
	byName := map[string]string{id: "main"}
	for _, d := range extras {
		m.DBs = append(m.DBs, sites.DBPrivDB{Key: d.Name, Name: d.DB})
		byName[d.DB] = d.Name
	}
	urows, err := l.sqlRows(ctx, fmt.Sprintf("SELECT User, Host, max_user_connections FROM mysql.user WHERE User='%[1]s' OR User LIKE '%[1]s\\_%%' ORDER BY User, Host;\n", id))
	if err != nil {
		return nil, fmt.Errorf("kullanıcılar okunamadı: %s", shortErr(err))
	}
	idx := map[string]int{} // "user@host" -> index in m.Users
	for _, f := range urows {
		if len(f) < 3 || !siteUserRe.MatchString(f[0]) || !hostSafeRe.MatchString(f[1]) {
			continue
		}
		if _, ok := dbKeyOf(id, f[0]); !ok {
			continue
		}
		n, _ := strconv.Atoi(strings.TrimSpace(f[2]))
		idx[f[0]+"@"+f[1]] = len(m.Users)
		m.Users = append(m.Users, sites.DBPrivUser{User: f[0], Host: f[1], Remote: !isLocalHost(f[1]), MaxConn: n, Grants: map[string]string{}})
	}
	like := fmt.Sprintf("'\\'%s%%'", id)
	srows, err := l.sqlRows(ctx, "SELECT GRANTEE, TABLE_SCHEMA, PRIVILEGE_TYPE FROM information_schema.SCHEMA_PRIVILEGES WHERE GRANTEE LIKE "+like+" ORDER BY GRANTEE, TABLE_SCHEMA, PRIVILEGE_TYPE;\n")
	if err != nil {
		return nil, fmt.Errorf("yetkiler okunamadı: %s", shortErr(err))
	}
	privs := map[int]map[string]map[string]bool{} // user index -> db key -> privilege set
	other := map[int]map[string]bool{}
	for _, f := range srows {
		if len(f) < 3 {
			continue
		}
		g := granteeRe.FindStringSubmatch(f[0])
		if g == nil {
			continue
		}
		i, ok := idx[g[1]+"@"+g[2]]
		if !ok {
			continue
		}
		schema := strings.ReplaceAll(strings.ReplaceAll(f[1], `\_`, "_"), `\%`, "%")
		key, mine := byName[schema]
		if !mine {
			if other[i] == nil {
				other[i] = map[string]bool{}
			}
			other[i][clipRunes(f[1], 64)] = true
			continue
		}
		p := strings.ToUpper(strings.TrimSpace(f[2]))
		if p == "GRANT OPTION" {
			m.Users[i].GrantOption = true
			continue
		}
		if privs[i] == nil {
			privs[i] = map[string]map[string]bool{}
		}
		if privs[i][key] == nil {
			privs[i][key] = map[string]bool{}
		}
		privs[i][key][p] = true
	}
	grows, err := l.sqlRows(ctx, "SELECT GRANTEE, PRIVILEGE_TYPE FROM information_schema.USER_PRIVILEGES WHERE GRANTEE LIKE "+like+" ORDER BY GRANTEE, PRIVILEGE_TYPE;\n")
	if err != nil {
		return nil, fmt.Errorf("genel yetkiler okunamadı: %s", shortErr(err))
	}
	for _, f := range grows {
		if len(f) < 2 {
			continue
		}
		if g := granteeRe.FindStringSubmatch(f[0]); g != nil {
			if i, ok := idx[g[1]+"@"+g[2]]; ok && !strings.EqualFold(strings.TrimSpace(f[1]), "USAGE") {
				m.Users[i].Global = append(m.Users[i].Global, strings.ToUpper(strings.TrimSpace(f[1])))
			}
		}
	}
	for i := range m.Users {
		u := &m.Users[i]
		for key, set := range privs[i] {
			var list []string
			for p := range set {
				list = append(list, p)
			}
			sort.Strings(list)
			if u.Privileges == nil {
				u.Privileges = map[string][]string{}
			}
			u.Privileges[key] = list
			all := true
			for _, p := range schemaAllPrivs {
				if !set[p] {
					all = false
					break
				}
			}
			if all {
				u.Grants[key] = "all"
			} else {
				u.Grants[key] = "custom"
			}
		}
		for s := range other[i] {
			u.OtherSchemas = append(u.OtherSchemas, s)
		}
		sort.Strings(u.OtherSchemas)
		own, _ := dbKeyOf(id, u.User)
		if _, ok := u.Grants[own]; !ok {
			u.Warnings = append(u.Warnings, "kendi veritabanında yetkisi yok")
		}
		for key := range u.Grants {
			if key != own {
				u.Warnings = append(u.Warnings, "başka bir veritabanına da yetkili: "+key)
			}
		}
		if len(u.OtherSchemas) > 0 {
			u.Warnings = append(u.Warnings, "sitenin dışındaki veritabanlarına yetkili")
		}
		if len(u.Global) > 0 {
			u.Warnings = append(u.Warnings, "sunucu genelinde yetkisi var")
		}
		if u.GrantOption {
			u.Warnings = append(u.Warnings, "yetkilerini başkasına devredebilir (GRANT OPTION)")
		}
		if u.Remote {
			u.Warnings = append(u.Warnings, "uzak adresten bağlanabilir")
		}
		sort.Strings(u.Warnings)
	}
	return m, nil
}

// ---- SQL dökümü: indirme ----

type dumpFile struct {
	io.ReadCloser
	l     *Linux
	stage string
}

// Close removes the temporary dump: a downloaded dump is never kept on the server.
func (d *dumpFile) Close() error {
	err := d.ReadCloser.Close()
	_, _ = d.l.H.Run(context.Background(), "", "rm", "-rf", "--", d.stage)
	return err
}

// DBDumpOpen writes a gzip SQL dump of one database to a root-only temporary folder and opens it for streaming. The dump
// is made with mysqldump piped into gzip (no second uncompressed copy on disk). Closing the reader deletes it.
func (l *Linux) DBDumpOpen(domain, sel string) (io.ReadCloser, int64, error) {
	domain, err := sites.ValidateDomain(domain)
	if err != nil {
		return nil, 0, err
	}
	ctx := context.Background()
	id := ident(domain)
	home := sitesRoot + "/" + domain
	full, err := func() (string, error) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if _, e := l.H.Run(ctx, "", "test", "-d", home); e != nil {
			return "", fmt.Errorf("site bulunamadı")
		}
		if k, e := l.siteKind(ctx, home); e != nil || k != "wordpress" {
			return "", fmt.Errorf("veritabanı dökümü yalnızca WordPress siteleri için")
		}
		extras, e := l.listExtraDBs(ctx, id)
		if e != nil {
			return "", e
		}
		f, _, e := resolveDBSel(id, sel, extras)
		return f, e
	}()
	if err != nil {
		return nil, 0, err
	}
	stage := strings.TrimSpace(func() string { o, _ := l.H.Run(ctx, "", "mktemp", "-d", dumpTmpDir+"XXXXXX"); return o }())
	if !strings.HasPrefix(stage, dumpTmpDir) || strings.ContainsAny(stage, " \n\t") {
		return nil, 0, fmt.Errorf("geçici klasör oluşturulamadı")
	}
	cleanup := func() { _, _ = l.H.Run(ctx, "", "rm", "-rf", "--", stage) }
	_, _ = l.H.Run(ctx, "", "chmod", "0700", stage)
	file := stage + "/dump.sql.gz"
	const script = `set -o pipefail; umask 077; mysqldump --single-transaction --quick --skip-lock-tables --default-character-set=utf8mb4 "$1" | gzip -c > "$2"`
	if _, e := l.H.Run(longCtx(ctx), "", "bash", "-c", script, "_", full, file); e != nil {
		cleanup()
		return nil, 0, fmt.Errorf("döküm alınamadı: %s", shortErr(e))
	}
	out, err := l.H.Run(ctx, "", "stat", "-c", "%s", file)
	if err != nil {
		cleanup()
		return nil, 0, fmt.Errorf("döküm bulunamadı")
	}
	size, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if err != nil || size <= 0 {
		cleanup()
		return nil, 0, fmt.Errorf("döküm boş")
	}
	rc, err := openArchive(file)
	if err != nil {
		cleanup()
		return nil, 0, fmt.Errorf("döküm açılamadı")
	}
	return &dumpFile{ReadCloser: rc, l: l, stage: stage}, size, nil
}

// ---- SQL dökümü: yükleme ----

// dbImport loads an uploaded dump into one database. Order: checks, safety backup, (optional) wipe, then the dump runs as a
// throw-away MariaDB user that holds rights on this database only, so a dump can never touch another site's data or create
// accounts. A failed import leaves the safety backup to roll back to; the uploaded file is consumed either way once it ran.
func (l *Linux) dbImport(ctx context.Context, domain, id, full, key string, op sites.DBToolOp, res *sites.DBToolResult) (err error) {
	src := importDir + "/" + op.File
	if _, e := l.H.Run(ctx, "", "test", "-f", src); e != nil {
		return fmt.Errorf("yüklenen döküm bulunamadı; önce yükleyin")
	}
	if _, e := l.H.Run(ctx, "", "test", "-L", src); e == nil {
		return fmt.Errorf("geçersiz döküm dosyası")
	}
	add := func(m string) { res.Steps = append(res.Steps, m) }
	pre, e := l.backupLocked(ctx, domain, false)
	if e != nil {
		return fmt.Errorf("içe aktarmadan önce yedek alınamadı, hiçbir şey değiştirilmedi: %w", e)
	}
	add("güvenlik yedeği alındı (" + pre.Name + ")")

	stage := strings.TrimSpace(func() string { o, _ := l.H.Run(ctx, "", "mktemp", "-d", impTmpDir+"XXXXXX"); return o }())
	if !strings.HasPrefix(stage, impTmpDir) || strings.ContainsAny(stage, " \n\t") {
		return fmt.Errorf("geçici klasör oluşturulamadı")
	}
	defer func() { _, _ = l.H.Run(context.Background(), "", "rm", "-rf", "--", stage) }()
	_, _ = l.H.Run(ctx, "", "chmod", "0700", stage)
	gz := strings.HasSuffix(op.File, ".gz")
	dump := stage + "/dump.sql"
	if gz {
		dump += ".gz"
	}
	// mv renames a symlink instead of following it; the check below makes sure what we run is a plain file
	if _, e := l.H.Run(ctx, "", "mv", "--", src, dump); e != nil {
		return fmt.Errorf("döküm hazırlanamadı: %s", shortErr(e))
	}
	if _, e := l.H.Run(ctx, "", "test", "-f", dump); e != nil {
		return fmt.Errorf("geçersiz döküm dosyası")
	}
	if _, e := l.H.Run(ctx, "", "test", "-L", dump); e == nil {
		return fmt.Errorf("geçersiz döküm dosyası")
	}
	// A dump that is not even readable must never get as far as the wipe: a truncated upload (gzip) or an empty file
	// would otherwise leave the site with no tables at all.
	if gz {
		if _, e := l.H.Run(ctx, "", "gzip", "-t", "--", dump); e != nil {
			return fmt.Errorf("döküm dosyası bozuk veya eksik yüklenmiş (gzip denetimi başarısız), hiçbir şey değiştirilmedi: %s", shortErr(e))
		}
	} else if _, e := l.H.Run(ctx, "", "test", "-s", dump); e != nil {
		return fmt.Errorf("döküm dosyası boş, hiçbir şey değiştirilmedi")
	}
	// wipe: the tables are dropped only after a dump of the current state sits in root's stage folder; if the load fails
	// (or leaves no table behind) the database is put back from that dump, not left empty.
	var wiped bool
	before := stage + "/before.sql"
	if op.Wipe {
		// A readable file is not yet a loadable one: a syntax error half way through would stop the real load after the
		// tables were gone. So the dump is first loaded, the same way, into a scratch database (dropped again on every
		// exit); only a dump that loads completely there may replace the tenant's tables.
		if e := l.trialLoad(ctx, id, full, dump, gz, add); e != nil {
			return fmt.Errorf("döküm deneme yüklemesinde başarısız oldu, hiçbir şey değiştirilmedi (veritabanına dokunulmadı): %s", shortErr(e))
		}
		tabs, e := l.dbTables(ctx, full)
		if e != nil {
			return e
		}
		if len(tabs) > 0 {
			if _, e := l.H.Run(ctx, "", "mysqldump", "--single-transaction", "--quick", "--result-file="+before, full); e != nil {
				return fmt.Errorf("mevcut veritabanının dökümü alınamadı, hiçbir tablo silinmedi: %s", shortErr(e))
			}
			var refs []string
			for _, t := range tabs {
				refs = append(refs, "`"+full+"`.`"+t.Name+"`")
			}
			wiped = true
			if _, e := l.H.Run(ctx, "SET FOREIGN_KEY_CHECKS=0;\nDROP TABLE IF EXISTS "+strings.Join(refs, ", ")+";\n", "mysql"); e != nil {
				return l.importFailed(ctx, id, full, before, pre.Name, fmt.Errorf("mevcut tablolar silinemedi: %s", shortErr(e)), true)
			}
			add(fmt.Sprintf("%d mevcut tablo silindi", len(tabs)))
		}
	}
	// the dump runs as a throw-away MariaDB user with rights on this database only, through a client that runs as the
	// site user (never root): see loadDump
	e = l.withTmpLogin(ctx, full, func(login sqlLogin) error {
		return l.loadDump(ctx, id, login, full, dump, gz)
	})
	if e == nil && wiped {
		if now, te := l.dbTables(ctx, full); te == nil && len(now) == 0 {
			e = fmt.Errorf("döküm hiç tablo oluşturmadı")
		}
	}
	if e != nil {
		return l.importFailed(ctx, id, full, before, pre.Name, fmt.Errorf("döküm yüklenemedi: %s", shortErr(e)), wiped)
	}
	add("döküm yüklendi")
	if key == "main" {
		l.prefixCheck(ctx, domain, id, add)
	}
	return nil
}

// trialDBPrefix starts the name of the scratch database a dump is tried in before a wipe-import. Tenant databases are
// "w" + 11 hex characters (ident) or that name plus "_extra", so the prefix can never collide with one.
const trialDBPrefix = "bektos_chk_"

// trialLoad loads dump into a scratch database exactly as the real load would (same client, same throw-away login that
// has rights on that database only, no --force: the first error stops it) and drops the scratch database again whatever
// happens. It proves the dump runs to its end; it says nothing about the tenant's database, which it never touches.
// The one difference from the real load: the dump's USE / CREATE DATABASE / DROP DATABASE statements that name the
// tenant database (tenant) are pointed at the scratch database, because the scratch login has no rights on the tenant
// database and must not get any (see loadDumpAs); so a dump made with --databases that the real load accepts is not
// refused by the trial. A scratch database that cannot be dropped is reported as a warning step (it holds a copy of the
// dump's tables).
func (l *Linux) trialLoad(ctx context.Context, id, tenant, dump string, gz bool, add func(string)) (err error) {
	suffix, err := randHex(6)
	if err != nil {
		return err
	}
	name := trialDBPrefix + suffix
	defer func() {
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
		defer cancel()
		if _, e := l.H.Run(dctx, "DROP DATABASE IF EXISTS `"+name+"`;\n", "mysql"); e != nil {
			add("UYARI: deneme veritabanı silinemedi (" + shortErr(e) + "); elle silin: DROP DATABASE `" + name + "`")
		}
	}()
	if _, e := l.H.Run(ctx, "CREATE DATABASE `"+name+"` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_520_ci;\n", "mysql"); e != nil {
		return fmt.Errorf("deneme veritabanı oluşturulamadı: %w", e)
	}
	if err = l.withTmpLogin(ctx, name, func(login sqlLogin) error {
		return l.loadDumpAs(ctx, id, login, name, dump, gz, tenant)
	}); err != nil {
		return err
	}
	add("döküm geçici bir veritabanına eksiksiz yüklenebildi (deneme); asıl yükleme şimdi yapılacak")
	return nil
}

// importFailed turns a failed import into the error returned to the caller. When the tables had been dropped it first
// puts the database back from the dump taken just before (on a context that survives the one that may have timed out);
// the message says whether that worked.
func (l *Linux) importFailed(ctx context.Context, id, full, before, safety string, cause error, wiped bool) error {
	if !wiped {
		return fmt.Errorf("%w (güvenlik yedeği %s ile dönebilirsiniz)", cause, safety)
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Minute)
	defer cancel()
	if e := l.restoreWiped(rctx, id, full, before); e != nil {
		return fmt.Errorf("%w; veritabanı önceki haline döndürülemedi (%s), güvenlik yedeği %s ile elle dönün", cause, shortErr(e), safety)
	}
	return fmt.Errorf("%w; veritabanı içe aktarmadan önceki haline döndürüldü (güvenlik yedeği: %s)", cause, safety)
}

// restoreWiped drops whatever the failed load left in full and loads the pre-import dump again.
func (l *Linux) restoreWiped(ctx context.Context, id, full, before string) error {
	tabs, err := l.dbTables(ctx, full)
	if err != nil {
		return err
	}
	if len(tabs) > 0 {
		var refs []string
		for _, t := range tabs {
			refs = append(refs, "`"+full+"`.`"+t.Name+"`")
		}
		if _, e := l.H.Run(ctx, "SET FOREIGN_KEY_CHECKS=0;\nDROP TABLE IF EXISTS "+strings.Join(refs, ", ")+";\n", "mysql"); e != nil {
			return e
		}
	}
	return l.withTmpLogin(ctx, full, func(login sqlLogin) error {
		return l.loadDump(ctx, id, login, full, before, false)
	})
}

// prefixCheck warns when the loaded dump's tables do not use the table prefix wp-config.php expects (the site would show
// the installation screen). It only reads.
func (l *Linux) prefixCheck(ctx context.Context, domain, id string, add func(string)) {
	out, err := l.H.Run(ctx, "", "runuser", "-u", id, "--", "wp", "--path="+sitesRoot+"/"+domain+"/public", "--skip-plugins", "--skip-themes", "db", "prefix")
	pfx := lastLine(out)
	if err != nil || !prefixRe.MatchString(pfx) {
		return
	}
	rows, err := l.sqlRows(ctx, fmt.Sprintf("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='%s' AND table_name='%soptions';\n", id, pfx))
	if err == nil && len(rows) == 1 && len(rows[0]) == 1 && strings.TrimSpace(rows[0][0]) == "0" {
		add("UYARI: yüklenen dökümde '" + pfx + "options' tablosu yok; tablo öneki wp-config.php ile uyuşmuyor, site çalışmayabilir (güvenlik yedeğinden dönebilirsiniz)")
	}
}

// ---- uzaktan erişim ----

// nonLoopbackListener reads `ss -H -ltn sport = :3306` output: true when anything listens beyond loopback.
func nonLoopbackListener(out string) bool {
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		a := f[3]
		i := strings.LastIndex(a, ":")
		if i < 0 {
			continue
		}
		host := strings.Trim(a[:i], "[]")
		if j := strings.Index(host, "%"); j >= 0 {
			host = host[:j]
		}
		if host == "127.0.0.1" || host == "::1" || strings.HasPrefix(host, "127.") {
			continue
		}
		return true
	}
	return false
}

func (l *Linux) listening(ctx context.Context) bool {
	out, err := l.H.Run(ctx, "", "ss", "-H", "-ltn", "sport", "=", ":3306")
	return err == nil && nonLoopbackListener(out)
}

func (l *Linux) fwNote(ctx context.Context) string {
	cfg := l.fwLoad(ctx)
	if !cfg.DefaultDeny {
		return ""
	}
	for _, p := range cfg.Ports {
		if p == 3306 {
			return ""
		}
	}
	return "Güvenlik duvarı sıkı kipte ve 3306 portu açık değil: uzak bağlantılar ağ katmanında düşürülür. Güvenlik duvarı sayfasından 3306'yı açın (port tüm adreslere açılır; asıl sınırlama MariaDB hesaplarının adresidir)."
}

type remoteAcct struct{ user, host string }

// remoteAccounts reads the non-local accounts of one site (user = id or id_suffix) from MariaDB, the source of truth.
func (l *Linux) remoteAccounts(ctx context.Context, id string) ([]remoteAcct, error) {
	rows, err := l.sqlRows(ctx, fmt.Sprintf("SELECT User, Host FROM mysql.user WHERE (User='%[1]s' OR User LIKE '%[1]s\\_%%') AND Host NOT IN ('localhost','127.0.0.1','::1') ORDER BY User, Host;\n", id))
	if err != nil {
		return nil, fmt.Errorf("hesaplar okunamadı: %s", shortErr(err))
	}
	var out []remoteAcct
	for _, f := range rows {
		if len(f) < 2 || !siteUserRe.MatchString(f[0]) || !hostSafeRe.MatchString(f[1]) {
			continue
		}
		if _, ok := dbKeyOf(id, f[0]); ok {
			out = append(out, remoteAcct{f[0], f[1]})
		}
	}
	return out, nil
}

func (l *Linux) dbRemoteInfo(ctx context.Context, id string) (*sites.DBRemoteInfo, error) {
	accts, err := l.remoteAccounts(ctx, id)
	if err != nil {
		return nil, err
	}
	ri := &sites.DBRemoteInfo{Listening: l.listening(ctx), Entries: []sites.DBRemoteEntry{}, Max: sites.MaxRemoteEntries}
	for _, a := range accts {
		key, _ := dbKeyOf(id, a.user)
		_, merr := sites.NormRemoteAddr(sites.RemoteHostDisplay(a.host))
		ri.Entries = append(ri.Entries, sites.DBRemoteEntry{DB: key, User: a.user, Host: a.host, Address: sites.RemoteHostDisplay(a.host), Managed: merr == nil})
	}
	if ri.Listening || len(ri.Entries) > 0 {
		ri.Firewall = l.fwNote(ctx)
	}
	return ri, nil
}

func (l *Linux) dbRemoteAdd(ctx context.Context, id, full, key, addr string, res *sites.DBToolResult) error {
	ra, err := sites.NormRemoteAddr(addr)
	if err != nil {
		return err
	}
	if !l.listening(ctx) {
		return fmt.Errorf("uzaktan erişim sunucuda kapalı: önce yönetici Ayarlar'dan MariaDB uzaktan erişimini açmalı")
	}
	accts, err := l.remoteAccounts(ctx, id)
	if err != nil {
		return err
	}
	if len(accts) >= sites.MaxRemoteEntries {
		return fmt.Errorf("bir site için en çok %d uzak erişim girdisi olabilir", sites.MaxRemoteEntries)
	}
	for _, a := range accts {
		if a.user == full && a.host == ra.Host {
			return fmt.Errorf("bu adres için zaten bir hesap var")
		}
	}
	pw, err := randPassword(24)
	if err != nil {
		return err
	}
	n := l.mainConnLimit(ctx, id)
	sql := fmt.Sprintf("CREATE USER '%[1]s'@'%[2]s' IDENTIFIED BY '%[3]s';\nGRANT ALL PRIVILEGES ON `%[1]s`.* TO '%[1]s'@'%[2]s';\n"+
		"ALTER USER '%[1]s'@'%[2]s' WITH MAX_USER_CONNECTIONS %[4]d;\nFLUSH PRIVILEGES;\n", full, ra.Host, pw, n)
	if _, e := l.H.Run(ctx, sql, "mysql"); e != nil {
		_, _ = l.H.Run(ctx, fmt.Sprintf("DROP USER IF EXISTS '%s'@'%s';\n", full, ra.Host), "mysql") // never leave a half-made account
		return fmt.Errorf("hesap oluşturulamadı: %w", redact(e, pw))
	}
	res.Password = pw
	res.Steps = append(res.Steps, fmt.Sprintf("%s adresi için hesap oluşturuldu (kullanıcı: %s)", ra.Display, full))
	ri, e := l.dbRemoteInfo(ctx, id)
	if e == nil {
		res.Remote = ri
	}
	return nil
}

func (l *Linux) dbRemoteDel(ctx context.Context, id, full, key, addr string, res *sites.DBToolResult) error {
	addr = strings.TrimSpace(addr)
	accts, err := l.remoteAccounts(ctx, id)
	if err != nil {
		return err
	}
	var hit *remoteAcct
	for i, a := range accts {
		if a.user != full {
			continue
		}
		if a.host == addr || sites.RemoteHostDisplay(a.host) == addr {
			hit = &accts[i]
		} else if ra, e := sites.NormRemoteAddr(addr); e == nil && ra.Host == a.host {
			hit = &accts[i]
		}
	}
	if hit == nil {
		return fmt.Errorf("bu veritabanı için böyle bir uzak erişim girdisi yok")
	}
	// cut the account's live remote sessions first, then remove the account
	l.killRemote(ctx, hit.user)
	if _, e := l.H.Run(ctx, fmt.Sprintf("DROP USER IF EXISTS '%s'@'%s';\nFLUSH PRIVILEGES;\n", hit.user, hit.host), "mysql"); e != nil {
		return fmt.Errorf("hesap silinemedi: %s", shortErr(e))
	}
	res.Steps = append(res.Steps, sites.RemoteHostDisplay(hit.host)+" için hesap silindi")
	if ri, e := l.dbRemoteInfo(ctx, id); e == nil {
		res.Remote = ri
	}
	return nil
}

// killRemote ends the live non-local sessions of one panel-made MariaDB user (best effort). KILL USER 'u'@'host' cannot be used:
// MariaDB matches it against the resolved host NAME of the session, not the address the account was made for. A user belongs to
// one database, so this also drops sessions from the user's other allowed addresses; clients reconnect and are checked again.
func (l *Linux) killRemote(ctx context.Context, user string) {
	if !siteUserRe.MatchString(user) {
		return
	}
	rows, err := l.sqlRows(ctx, fmt.Sprintf("SELECT id FROM information_schema.processlist WHERE user='%s' AND host NOT LIKE 'localhost%%' AND host NOT LIKE '127.0.0.1:%%' AND host NOT LIKE '::1:%%';\n", user))
	if err != nil {
		return
	}
	for _, f := range rows {
		if id, e := strconv.ParseInt(strings.TrimSpace(f[0]), 10, 64); e == nil && id > 0 {
			_, _ = l.H.Run(ctx, fmt.Sprintf("KILL CONNECTION %d;\n", id), "mysql")
		}
	}
}

// dropRemoteUsers removes every non-local account of a MariaDB user (site or additional database deletion). Best effort.
func (l *Linux) dropRemoteUsers(ctx context.Context, user string) {
	if !siteUserRe.MatchString(user) {
		return
	}
	rows, err := l.sqlRows(ctx, fmt.Sprintf("SELECT Host FROM mysql.user WHERE User='%s' AND Host NOT IN ('localhost','127.0.0.1','::1');\n", user))
	if err != nil {
		return
	}
	for _, f := range rows {
		if len(f) >= 1 && hostSafeRe.MatchString(f[0]) {
			_, _ = l.H.Run(ctx, fmt.Sprintf("DROP USER IF EXISTS '%s'@'%s';\n", user, f[0]), "mysql")
		}
	}
	if len(rows) > 0 {
		l.killRemote(ctx, user)
	}
}

// DBRemote is the server-wide switch: MariaDB listens only on loopback unless the admin turns it on. Turning it on writes one
// config file and restarts MariaDB (a few seconds in which every site's database is unreachable); a failed restart is rolled back.
func (l *Linux) DBRemote(op sites.DBRemoteOp) (st sites.DBRemoteStatus, err error) {
	switch op.Op {
	case "get", "enable", "disable":
	default:
		return st, fmt.Errorf("bilinmeyen işlem")
	}
	if op.Op != "get" { // enabling/disabling restarts MariaDB: not while a wp-cli action runs on any site
		defer l.lockServices()()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	ctx := context.Background()
	status := func() sites.DBRemoteStatus {
		s := sites.DBRemoteStatus{Listening: l.listening(ctx), Steps: st.Steps}
		_, e := l.H.Run(ctx, "", "test", "-f", dbRemoteCnf)
		s.Managed = e == nil
		if n, e := l.allRemoteAccounts(ctx); e == nil {
			s.Accounts = len(n)
		}
		if s.Listening || s.Accounts > 0 {
			s.Firewall = l.fwNote(ctx)
		}
		return s
	}
	add := func(m string) { st.Steps = append(st.Steps, m) }
	restart := func() error {
		if _, e := l.H.Run(ctx, "", "systemctl", "restart", "mariadb"); e != nil {
			return e
		}
		for i := 0; i < 20; i++ { // wait until the server answers again
			if _, e := l.H.Run(ctx, "SELECT 1;\n", "mysql", "-N"); e == nil {
				return nil
			}
			_, _ = l.H.Run(ctx, "", "sleep", "1")
		}
		return fmt.Errorf("MariaDB yeniden başlatıldıktan sonra yanıt vermedi")
	}
	switch op.Op {
	case "get":
		return status(), nil
	case "enable":
		if l.listening(ctx) {
			return status(), fmt.Errorf("MariaDB zaten ağdan bağlantı kabul ediyor")
		}
		if e := l.H.WriteFile(dbRemoteCnf, []byte("# Yönetici: bektOS (elle düzenlemeyin)\n[mysqld]\nbind-address = 0.0.0.0\n"), 0o644); e != nil {
			return status(), fmt.Errorf("yapılandırma yazılamadı: %s", shortErr(e))
		}
		add("MariaDB yapılandırması yazıldı")
		if e := restart(); e != nil {
			_ = l.H.Remove(dbRemoteCnf)
			_ = restart() // back to the old state
			return status(), fmt.Errorf("MariaDB yeniden başlatılamadı, değişiklik geri alındı: %s", shortErr(e))
		}
		add("MariaDB yeniden başlatıldı")
		if !l.listening(ctx) {
			_ = l.H.Remove(dbRemoteCnf)
			_ = restart()
			return status(), fmt.Errorf("MariaDB ağdan dinlemeye başlamadı (başka bir yapılandırma bind-address ya da skip-networking ayarlıyor olabilir); değişiklik geri alındı")
		}
		add("3306 portu ağdan dinleniyor; hesap adresleri site bazında izin listesiyle sınırlanır")
		return status(), nil
	default: // disable
		accts, e := l.allRemoteAccounts(ctx)
		if e != nil {
			return status(), e
		}
		if len(accts) > 0 && !op.DropEntries {
			return status(), fmt.Errorf("%d uzak erişim hesabı var: önce siteler bazında kaldırın ya da hepsiyle birlikte kapatmayı seçin", len(accts))
		}
		for _, a := range accts {
			l.killRemote(ctx, a.user)
			if _, e := l.H.Run(ctx, fmt.Sprintf("DROP USER IF EXISTS '%s'@'%s';\n", a.user, a.host), "mysql"); e != nil {
				return status(), fmt.Errorf("hesap silinemedi: %s", shortErr(e))
			}
		}
		if len(accts) > 0 {
			_, _ = l.H.Run(ctx, "FLUSH PRIVILEGES;\n", "mysql")
			add(fmt.Sprintf("%d uzak erişim hesabı silindi", len(accts)))
		}
		if _, e := l.H.Run(ctx, "", "test", "-f", dbRemoteCnf); e != nil {
			if l.listening(ctx) {
				return status(), fmt.Errorf("ağ dinlemesi panelin yapılandırma dosyasından gelmiyor; MariaDB yapılandırmasındaki (/etc/mysql ya da /etc/my.cnf.d) bind-address ayarını elle kapatın")
			}
			return status(), nil
		}
		if e := l.H.Remove(dbRemoteCnf); e != nil {
			return status(), fmt.Errorf("yapılandırma silinemedi: %s", shortErr(e))
		}
		add("MariaDB yapılandırması kaldırıldı")
		if e := restart(); e != nil {
			return status(), fmt.Errorf("MariaDB yeniden başlatılamadı: %s", shortErr(e))
		}
		add("MariaDB yeniden başlatıldı, yalnızca yerel bağlantı kabul ediyor")
		return status(), nil
	}
}

// allRemoteAccounts lists the non-local accounts of every panel-made site user (names like w<11 hex>[_suffix]).
func (l *Linux) allRemoteAccounts(ctx context.Context) ([]remoteAcct, error) {
	rows, err := l.sqlRows(ctx, "SELECT User, Host FROM mysql.user WHERE User REGEXP '^w[0-9a-f]{11}(_[a-z][a-z0-9]{0,15})?$' AND Host NOT IN ('localhost','127.0.0.1','::1') ORDER BY User, Host;\n")
	if err != nil {
		return nil, fmt.Errorf("hesaplar okunamadı: %s", shortErr(err))
	}
	var out []remoteAcct
	for _, f := range rows {
		if len(f) >= 2 && siteUserRe.MatchString(f[0]) && hostSafeRe.MatchString(f[1]) {
			out = append(out, remoteAcct{f[0], f[1]})
		}
	}
	return out, nil
}
