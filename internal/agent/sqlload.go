package agent

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// Loading an SQL dump that came from outside the agent (an upload, an imported archive, a backup archive, a clone
// source) is the one place where tenant-written bytes reach the mysql command-line client. That client does not only
// send SQL: it also obeys its own commands in the input (`\! cmd` / `system cmd` runs a shell command, `\. file` /
// `source file` reads a local file, `tee`, `pager`, ...). Run as root those would be root commands, and loaded with the
// root socket login the SQL itself could GRANT, CREATE USER or DROP another site's database.
//
// loadDump therefore never runs the client as root and never with the root login:
//   - the client runs as the site's own unprivileged OS user (runuser), so a client command can do no more than the
//     tenant's own PHP code already can;
//   - it logs in with a MariaDB account that only has rights on that one database (the site's own user or a
//     throw-away one from withTmpLogin);
//   - the dump is read by root from a root-only place and handed to the client on stdin; a dump path that is a
//     symlink or not a regular file is refused (else root would feed e.g. /etc/shadow into an error message);
//   - when the installed client knows --sandbox (MariaDB 10.5.25/10.6.18/10.11.8/11.x and later) it is added too,
//     which turns the client commands off entirely. Older clients still get the two guards above.
//
// ASSUMPTION (not verifiable without a real server): MariaDB's client prints "--sandbox" in `mysql --help` when it
// supports the option, and reads --defaults-extra-file as the unprivileged user.

// sqlLogin is the MariaDB account a dump is loaded with.
type sqlLogin struct{ user, pass string }

const sqlTmpPrefix = "/var/tmp/bektos-sql."

// ci turns a keyword into a case-insensitive sed/ERE bracket form ("USE" -> "[Uu][Ss][Ee]"): BSD sed has no /I flag,
// and the script is tested with the shell of the machine the tests run on.
func ci(w string) string {
	var b strings.Builder
	for _, r := range w {
		if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' {
			b.WriteString("[" + strings.ToUpper(string(r)) + strings.ToLower(string(r)) + "]")
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// trialSedAddr selects the lines a trial load rewrites: `USE x`, `CREATE DATABASE x`, `DROP DATABASE x` (also the
// `/*!40000 DROP DATABASE ... */` and `CREATE DATABASE /*!32312 IF NOT EXISTS*/ x` forms mysqldump writes), nothing else.
var trialSedAddr = `^[[:space:]]*(` + ci("USE") + `[[:space:]]|` +
	ci("CREATE") + `[[:space:]]+(` + ci("DATABASE") + `|` + ci("SCHEMA") + `)[[:space:]]|` +
	ci("DROP") + `[[:space:]]+(` + ci("DATABASE") + `|` + ci("SCHEMA") + `)[[:space:]]|` +
	`\/\*![0-9]+[[:space:]]+(` + ci("DROP") + `|` + ci("CREATE") + `)[[:space:]]+(` + ci("DATABASE") + `|` + ci("SCHEMA") + `)[[:space:]])`

// loadDumpScript: $1 dump (root-only), $2 login file, $3 database, $4 plain|gz, $5 OS user to run the client as,
// $6 (optional, trial loads only) the name of the tenant database: database statements in the dump that name it are
// pointed at $3 instead (see loadDumpAs). The name is an agent-made identifier (dbIdentRe), so it needs no escaping.
var loadDumpScript = `set -o pipefail
if [ -L "$1" ] || [ ! -f "$1" ]; then echo "döküm düz bir dosya değil" >&2; exit 1; fi
sb=
case "$(mysql --help 2>/dev/null)" in *--sandbox*) sb=--sandbox ;; esac
if [ "$4" = gz ]; then gzip -dc -- "$1"; else cat -- "$1"; fi | {
  if [ -n "$6" ]; then
    LC_ALL=C sed -E "/` + trialSedAddr + `/ s/(^|[^A-Za-z0-9_\$])$6([^A-Za-z0-9_\$]|\$)/\1$3\2/g"
  else cat; fi
} | runuser -u "$5" -- mysql --defaults-extra-file="$2" $sb --max-allowed-packet=256M --default-character-set=utf8mb4 "$3"`

// cnfValueOK reports whether v can sit inside a double-quoted option-file value without escaping (no quote, no
// backslash, no control character or newline that would start a new option line).
func cnfValueOK(v string) bool {
	if v == "" || len(v) > 200 {
		return false
	}
	for i := 0; i < len(v); i++ {
		if c := v[i]; c < 0x20 || c > 0x7e || c == '"' || c == '\\' {
			return false
		}
	}
	return true
}

// loadDump loads dump into db as described above. osUser must exist; db and osUser are agent-made identifiers.
func (l *Linux) loadDump(ctx context.Context, osUser string, login sqlLogin, db, dump string, gz bool) error {
	return l.loadDumpAs(ctx, osUser, login, db, dump, gz, "")
}

// dbIdentRe is the shape of every database name the agent makes (and of the scratch ones): safe inside the sed
// expression of loadDumpScript.
var dbIdentRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// loadDumpAs is loadDump; when tenantDB is not empty it is a TRIAL load into db (a scratch database): the dump's
// `USE`, `CREATE DATABASE` and `DROP DATABASE` statements that name tenantDB (a dump taken with --databases, or with
// phpMyAdmin's "add CREATE DATABASE") are rewritten to name db. The scratch login has no rights on the tenant database
// (it must never be able to write there), so without the rewrite such a dump, which the real load accepts, would fail
// with ERROR 1044 in the trial and a wipe-import of it would be refused although it works.
func (l *Linux) loadDumpAs(ctx context.Context, osUser string, login sqlLogin, db, dump string, gz bool, tenantDB string) error {
	if tenantDB != "" && (!dbIdentRe.MatchString(tenantDB) || !dbIdentRe.MatchString(db)) {
		return fmt.Errorf("veritabanı adı geçersiz")
	}
	if !cnfValueOK(login.user) || !cnfValueOK(login.pass) {
		return fmt.Errorf("veritabanı giriş bilgisi geçersiz")
	}
	dir := strings.TrimSpace(func() string { o, _ := l.H.Run(ctx, "", "mktemp", "-d", sqlTmpPrefix+"XXXXXX"); return o }())
	if !strings.HasPrefix(dir, sqlTmpPrefix) || strings.ContainsAny(dir, " \n\t") {
		return fmt.Errorf("geçici klasör oluşturulamadı")
	}
	defer func() { _, _ = l.H.Run(context.Background(), "", "rm", "-rf", "--", dir) }()
	// the unprivileged client has to open its login file: the folder (root's, random name, nothing else in it) can be
	// passed through, the file itself is readable by that user only
	if _, e := l.H.Run(ctx, "", "chmod", "0711", dir); e != nil {
		return e
	}
	cnf := dir + "/client.cnf"
	if e := l.H.WriteFile(cnf, []byte("[client]\nuser=\""+login.user+"\"\npassword=\""+login.pass+"\"\nhost=localhost\n"), 0o400); e != nil {
		return fmt.Errorf("geçici kimlik dosyası yazılamadı")
	}
	if _, e := l.H.Run(ctx, "", "chown", "-h", osUser+":"+osUser, cnf); e != nil {
		return e
	}
	mode := "plain"
	if gz {
		mode = "gz"
	}
	args := []string{"-c", loadDumpScript, "_", dump, cnf, db, mode, osUser}
	if tenantDB != "" {
		args = append(args, tenantDB)
	}
	if _, e := l.H.Run(ctx, "", "bash", args...); e != nil {
		return redact(e, login.pass)
	}
	return nil
}

// withTmpLogin creates a throw-away MariaDB account that holds rights on db only, runs f with it and drops it again
// (also when f fails). Used where the database's own password is not known to the agent.
func (l *Linux) withTmpLogin(ctx context.Context, db string, f func(sqlLogin) error) error {
	suffix, err := randHex(5)
	if err != nil {
		return err
	}
	pass, err := randPassword(24)
	if err != nil {
		return err
	}
	login := sqlLogin{user: "bkimp_" + suffix, pass: pass}
	defer func() {
		_, _ = l.H.Run(context.Background(), fmt.Sprintf("DROP USER IF EXISTS '%s'@'localhost';\nFLUSH PRIVILEGES;\n", login.user), "mysql")
	}()
	if _, e := l.H.Run(ctx, fmt.Sprintf("CREATE USER '%[1]s'@'localhost' IDENTIFIED BY '%[2]s';\nGRANT ALL PRIVILEGES ON `%[3]s`.* TO '%[1]s'@'localhost';\nFLUSH PRIVILEGES;\n", login.user, login.pass, db), "mysql"); e != nil {
		return fmt.Errorf("geçici kullanıcı oluşturulamadı: %w", redact(e, login.pass))
	}
	return f(login)
}

// siteLogin returns the site's own database login, read (as the site user, so a link cannot make root read another
// file) from its wp-config.php. ok is false when the password is missing or cannot go into an option file safely.
func (l *Linux) siteLogin(ctx context.Context, id, wpConfig string) (sqlLogin, bool) {
	out, err := l.H.Run(ctx, "", "runuser", "-u", id, "--", "cat", "--", wpConfig)
	if err != nil {
		return sqlLogin{}, false
	}
	m := wpDefineRe("DB_PASSWORD").FindStringSubmatch(out)
	if m == nil || !cnfValueOK(m[1]) {
		return sqlLogin{}, false
	}
	return sqlLogin{user: id, pass: m[1]}, true
}
