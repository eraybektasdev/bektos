package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// WordPress Toolkit genişletmeleri: wordpress.org'da eklenti/tema arama ve kurma, WordPress kullanıcı yönetimi,
// serialize güvenli arama-değiştirme, güncelleme politikası çalıştırma. Her şey sitenin kendi kullanıcısıyla wp-cli
// üzerinden çalışır; slug, rol, kullanıcı numarası ve metinler burada yeniden doğrulanır, çıktı yalnız ayrıştırılır
// (serbest komut ya da SQL yoktur). Eklenti/tema yalnızca wordpress.org'dan, ad (slug) ile kurulur: adres ya da zip yolu geçmez.

var (
	tagRe       = regexp.MustCompile(`<[^>]*>`)
	replCountRe = regexp.MustCompile(`(\d+) replacement`)
)

// wpkitLimit bounds one mutating WordPress Toolkit action (and each wp-cli command in it) while it holds the site lock.
const wpkitLimit = 20 * time.Minute

// WPKit runs one typed WordPress Toolkit action on a WordPress site.
func (l *Linux) WPKit(domain string, op sites.WPKitOp) (res sites.WPKitResult, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return res, err
	}
	if err = sites.ValidateWPKitOp(op, domain); err != nil {
		return res, err
	}
	mutating := op.Op == "install" || op.Op == "user_password" || op.Op == "user_role" || op.Op == "policy_run" || (op.Op == "replace" && !op.DryRun)
	if mutating { // reads (search, users, a dry run) stay available while another long job holds the lock
		// wp-cli loads wp-config.php and mu-plugins, which the site owner can write: only THIS site's lock is held (no
		// agent-wide lock), so a hang there stalls this site alone (sitelock.go)
		defer l.lockSiteWP(domain)()
	}
	ctx := context.Background()
	if mutating {
		// The whole action gets one ceiling (each command inside it too, a bit above the default 10 minutes for a big
		// search-replace); the 3 hour ceiling is for agent-controlled work only.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(limitCtx(ctx, wpkitLimit), wpkitLimit)
		defer cancel()
	}
	if op.Op == "search" { // a slow or unreachable wordpress.org must not hold the request for minutes
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
	}
	id := ident(domain)
	home := sitesRoot + "/" + domain
	public := home + "/public"
	if _, e := l.H.Run(ctx, "", "test", "-d", home); e != nil {
		return res, fmt.Errorf("site bulunamadı")
	}
	if k, e := l.siteKind(ctx, home); e != nil || k != "wordpress" {
		return res, fmt.Errorf("bu işlem yalnızca WordPress siteleri için")
	}
	if mutating {
		if err = l.guardSuspended(ctx, domain); err != nil {
			return res, err
		}
	}
	// wp: plugins and themes are never loaded (a compromised one cannot interfere), stdin carries secrets.
	wp := func(stdin string, args ...string) (string, error) {
		a := []string{"-u", id, "--", "env", "HOME=" + home, "wp", "--path=" + public, "--skip-plugins", "--skip-themes", "--no-color"}
		return l.H.Run(ctx, stdin, "runuser", append(a, args...)...)
	}
	// full: the same, but WITH every plugin and theme loaded: only for the "does the site still load" checks.
	full := func(args ...string) (string, error) {
		a := []string{"-u", id, "--", "env", "HOME=" + home, "wp", "--path=" + public, "--no-color"}
		return l.H.Run(ctx, "", "runuser", append(a, args...)...)
	}
	switch op.Op {
	case "search":
		return l.wpSearch(ctx, wp, op)
	case "install":
		return l.wpInstall(ctx, domain, wp, full, op)
	case "users":
		return l.wpUsers(wp)
	case "user_password":
		return l.wpUserPassword(wp, op.UserID)
	case "user_role":
		return l.wpUserRole(wp, op.UserID, op.Role)
	case "replace":
		return l.wpReplace(ctx, domain, wp, full, op)
	case "policy_run":
		return l.wpPolicyRun(ctx, domain, wp, op)
	}
	return res, fmt.Errorf("bilinmeyen işlem")
}

// wpErrLine picks the line worth showing from wp-cli output: the "Error:" line, else the first line, else the error.
func wpErrLine(out string, e error) string {
	first := ""
	for _, ln := range strings.Split(out, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "Error:") {
			return strings.TrimSpace(strings.TrimPrefix(t, "Error:"))
		}
		if first == "" {
			first = t
		}
	}
	if first != "" {
		return first
	}
	if e != nil {
		return e.Error()
	}
	return "beklenen yanıt gelmedi"
}

func wpFail(msg, out string, e error) error {
	return fmt.Errorf("%s: %s", msg, shortErr(errors.New(wpErrLine(out, e))))
}

func cleanText(s string, max int) string {
	s = html.UnescapeString(tagRe.ReplaceAllString(s, ""))
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > max {
		s = string(r[:max]) + "…"
	}
	return s
}

func asInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	}
	return 0
}

func asStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

// ---- eklenti / tema arama ----

func (l *Linux) wpSearch(ctx context.Context, wp func(string, ...string) (string, error), op sites.WPKitOp) (res sites.WPKitResult, err error) {
	page := op.Page
	if page < 1 {
		page = 1
	}
	fields := "name,slug,version,rating,num_ratings,homepage"
	if op.Kind == "plugin" {
		fields = "name,slug,version,rating,num_ratings,active_installs,short_description,author"
	}
	out, e := wp("", op.Kind, "search", strings.TrimSpace(op.Query), "--per-page="+strconv.Itoa(sites.WPSearchPerPage), "--page="+strconv.Itoa(page), "--format=json", "--fields="+fields)
	if ctx.Err() != nil {
		return res, fmt.Errorf("wordpress.org yanıt vermedi")
	}
	if e != nil {
		return res, wpFail("wordpress.org'da arama yapılamadı", out, e)
	}
	var rows []map[string]any
	if json.Unmarshal([]byte(extractJSON(out)), &rows) != nil {
		rows = nil
	}
	have := map[string]string{}
	for _, it := range l.wpListWith(wp, op.Kind) {
		have[it.Slug] = it.Status
	}
	res.Items = make([]sites.WPFound, 0, len(rows))
	for _, r := range rows {
		slug := asStr(r["slug"])
		if !sites.ValidWPOrgSlug(slug) {
			continue // never offer something that could not be installed by name
		}
		f := sites.WPFound{Slug: slug, Name: cleanText(asStr(r["name"]), 120), Version: cleanText(asStr(r["version"]), 30),
			Rating: asInt(r["rating"]), NumRatings: asInt(r["num_ratings"]), Installs: asInt(r["active_installs"]),
			Description: cleanText(asStr(r["short_description"]), 300), Author: cleanText(asStr(r["author"]), 80),
			Homepage: cleanText(asStr(r["homepage"]), 200)}
		if !strings.HasPrefix(f.Homepage, "https://") {
			f.Homepage = ""
		}
		if st, ok := have[slug]; ok {
			f.Installed, f.Status = true, st
		}
		res.Items = append(res.Items, f)
	}
	res.HasMore = len(rows) >= sites.WPSearchPerPage
	return res, nil
}

func (l *Linux) wpListWith(wp func(string, ...string) (string, error), kind string) []sites.WPItem {
	return l.wpList(func(args ...string) (string, error) { return wp("", args...) }, kind)
}

// ---- kurma ----

func (l *Linux) wpInstall(ctx context.Context, domain string, wp func(string, ...string) (string, error), full func(...string) (string, error), op sites.WPKitOp) (res sites.WPKitResult, err error) {
	for _, it := range l.wpListWith(wp, op.Kind) {
		if it.Slug == op.Slug {
			return res, fmt.Errorf("%s zaten kurulu (durum: %s)", op.Slug, it.Status)
		}
	}
	noun := map[string]string{"plugin": "eklenti", "theme": "tema"}[op.Kind]
	prevTheme := ""
	if op.Kind == "theme" && op.Activate {
		out, _ := wp("", "theme", "list", "--status=active", "--field=name")
		prevTheme = strings.TrimSpace(lastLine(out))
	}
	before := l.httpCode(ctx, domain)
	args := []string{op.Kind, "install", op.Slug}
	if op.Version != "" {
		args = append(args, "--version="+op.Version)
	}
	if out, e := wp("", args...); e != nil {
		return res, wpFail(noun+" kurulamadı (wordpress.org'da bulunamadı ya da indirilemedi)", out, e)
	}
	if _, e := wp("", op.Kind, "is-installed", op.Slug); e != nil {
		return res, fmt.Errorf("%s kurulumu doğrulanamadı", noun)
	}
	res.Steps = append(res.Steps, noun+" "+op.Slug+" wordpress.org'dan kuruldu")
	if !op.Activate {
		return res, nil
	}
	rollback := func() {
		if op.Kind == "plugin" {
			_, _ = wp("", "plugin", "deactivate", op.Slug)
		} else if prevTheme != "" && prevTheme != op.Slug {
			_, _ = wp("", "theme", "activate", prevTheme)
		}
		_, _ = wp("", op.Kind, "delete", op.Slug)
	}
	if out, e := wp("", op.Kind, "activate", op.Slug); e != nil {
		rollback()
		return res, wpFail(noun+" etkinleştirilemedi, kurulum geri alındı", out, e)
	}
	if out, e := full("eval", "echo 'bektos-ok';"); e != nil || !strings.Contains(out, "bektos-ok") {
		// the site cannot even load with it: take it out again
		rollback()
		return res, fmt.Errorf("%s etkinleştirmesi siteyi bozdu, kurulum geri alındı", noun)
	}
	if after := l.httpCode(ctx, domain); before > 0 && before < 500 && (after == 0 || after >= 500) {
		rollback()
		return res, fmt.Errorf("etkinleştirme siteyi bozdu (HTTP %d), kurulum geri alındı", after)
	}
	res.Steps = append(res.Steps, noun+" etkinleştirildi, site sorunsuz yanıtlıyor")
	return res, nil
}

// ---- kullanıcılar ----

func (l *Linux) wpUsers(wp func(string, ...string) (string, error)) (res sites.WPKitResult, err error) {
	out, e := wp("", "user", "list", "--format=json", "--fields=ID,user_login,user_email,display_name,roles,user_registered",
		"--number="+strconv.Itoa(sites.MaxWPUsers), "--orderby=ID")
	if e != nil {
		return res, wpFail("kullanıcılar okunamadı", out, e)
	}
	var rows []map[string]any
	if json.Unmarshal([]byte(extractJSON(out)), &rows) != nil {
		rows = nil
	}
	res.Users = make([]sites.WPUser, 0, len(rows))
	for _, r := range rows {
		u := sites.WPUser{ID: asInt(r["ID"]), Login: cleanText(asStr(r["user_login"]), 60), Email: cleanText(asStr(r["user_email"]), 100),
			Name: cleanText(asStr(r["display_name"]), 100), Registered: cleanText(asStr(r["user_registered"]), 30), Roles: []string{}}
		switch rl := r["roles"].(type) {
		case string:
			for _, x := range strings.Split(rl, ",") {
				if x = strings.TrimSpace(x); x != "" {
					u.Roles = append(u.Roles, x)
				}
			}
		case []any:
			for _, x := range rl {
				if s := asStr(x); s != "" {
					u.Roles = append(u.Roles, s)
				}
			}
		}
		if u.ID > 0 {
			res.Users = append(res.Users, u)
		}
	}
	res.Total = len(res.Users)
	if cnt, e := wp("", "user", "list", "--format=count"); e == nil {
		if n, e2 := strconv.Atoi(strings.TrimSpace(lastLine(cnt))); e2 == nil {
			res.Total = n
		}
	}
	res.Roles = l.wpRoles(wp)
	return res, nil
}

func (l *Linux) wpRoles(wp func(string, ...string) (string, error)) []string {
	out, _ := wp("", "role", "list", "--field=role")
	roles := []string{}
	for _, ln := range strings.Split(out, "\n") {
		if t := strings.TrimSpace(ln); sites.ValidWPRole(t) {
			roles = append(roles, t)
		}
	}
	return roles
}

type wpUserRow struct {
	ID    int
	Login string
	Roles []string
}

// wpUserGet reads one account with "user list --include" (wp-cli's "user get" prints the ID and the roles as strings;
// the list form is the one wpUsers already parses, so both read the same shapes).
func (l *Linux) wpUserGet(wp func(string, ...string) (string, error), id int) (wpUserRow, error) {
	var u wpUserRow
	out, e := wp("", "user", "list", "--include="+strconv.Itoa(id), "--format=json", "--fields=ID,user_login,roles")
	var rows []map[string]any
	if e != nil || json.Unmarshal([]byte(extractJSON(out)), &rows) != nil || len(rows) != 1 {
		return u, fmt.Errorf("kullanıcı bulunamadı")
	}
	r := rows[0]
	u = wpUserRow{ID: asInt(r["ID"]), Login: asStr(r["user_login"])}
	switch rl := r["roles"].(type) {
	case string:
		for _, x := range strings.Split(rl, ",") {
			if x = strings.TrimSpace(x); x != "" {
				u.Roles = append(u.Roles, x)
			}
		}
	case []any:
		for _, x := range rl {
			if v := asStr(x); v != "" {
				u.Roles = append(u.Roles, v)
			}
		}
	}
	if u.ID != id || !wpLoginRe.MatchString(u.Login) {
		return wpUserRow{}, fmt.Errorf("kullanıcı bulunamadı")
	}
	return u, nil
}

// wpUserPassword sets a fresh random password (read from stdin, so it never shows up in a process list) and closes the
// user's open sessions. The wp-cli output is discarded: it must never carry the password back into an error message.
func (l *Linux) wpUserPassword(wp func(string, ...string) (string, error), id int) (res sites.WPKitResult, err error) {
	u, err := l.wpUserGet(wp, id)
	if err != nil {
		return res, err
	}
	pw, err := randPassword(20)
	if err != nil {
		return res, err
	}
	code := fmt.Sprintf(`$p = trim(stream_get_contents(STDIN)); if (strlen($p) < 12) { exit(3); } wp_set_password($p, %[1]d); WP_Session_Tokens::get_instance(%[1]d)->destroy_all(); echo 'bektos-pw-ok';`, id)
	out, e := wp(pw+"\n", "eval", code)
	if e != nil || !strings.Contains(out, "bektos-pw-ok") {
		return sites.WPKitResult{}, fmt.Errorf("parola değiştirilemedi")
	}
	res.Password, res.Login = pw, u.Login
	res.Steps = []string{"parola sıfırlandı (" + u.Login + "), açık oturumları kapatıldı; e-posta gönderilmedi"}
	return res, nil
}

func (l *Linux) wpUserRole(wp func(string, ...string) (string, error), id int, role string) (res sites.WPKitResult, err error) {
	known := false
	for _, r := range l.wpRoles(wp) {
		known = known || r == role
	}
	if !known {
		return res, fmt.Errorf("bu sitede %q diye bir rol yok", role)
	}
	u, err := l.wpUserGet(wp, id)
	if err != nil {
		return res, err
	}
	if len(u.Roles) == 1 && u.Roles[0] == role {
		return res, fmt.Errorf("kullanıcı zaten %s rolünde", role)
	}
	was := false
	for _, r := range u.Roles {
		was = was || r == "administrator"
	}
	if was && role != "administrator" {
		out, _ := wp("", "user", "list", "--role=administrator", "--format=count")
		if n, _ := strconv.Atoi(strings.TrimSpace(lastLine(out))); n <= 1 {
			return res, fmt.Errorf("bu sitenin son yöneticisi: rolü düşürülemez (önce başka bir yönetici atayın)")
		}
	}
	if out, e := wp("", "user", "set-role", strconv.Itoa(id), role); e != nil {
		return res, wpFail("rol değiştirilemedi", out, e)
	}
	res.Login = u.Login
	res.Steps = []string{u.Login + " kullanıcısının rolü " + role + " yapıldı"}
	return res, nil
}

// ---- arama-değiştirme ----

// parseReplace reads wp-cli's table report (tab separated when not on a terminal): Table, Column, Replacements, Type.
func parseReplace(out string, dry bool) *sites.WPReplaceReport {
	rep := &sites.WPReplaceReport{DryRun: dry, Rows: []sites.WPReplaceRow{}}
	for _, ln := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimRight(ln, "\r"), "\t")
		if len(f) != 4 || f[0] == "Table" {
			continue
		}
		n, e := strconv.Atoi(strings.TrimSpace(f[2]))
		if e != nil || n < 1 {
			continue
		}
		rep.Total += n
		if len(rep.Rows) >= 200 {
			rep.Truncated = true
			continue
		}
		rep.Rows = append(rep.Rows, sites.WPReplaceRow{Table: cleanText(f[0], 80), Column: cleanText(f[1], 80), Count: n, Type: cleanText(f[3], 8)})
	}
	return rep
}

// replaceOnce runs one pair. Plain text only (no --regex); guid columns stay as they are (WordPress documents that a
// post's guid must never change); serialized values are unserialized, rewritten and serialized again by wp-cli.
func replaceArgs(p sites.WPReplacePair, dry, precise bool) []string {
	a := []string{"search-replace", p.Search, p.Replace, "--all-tables-with-prefix", "--skip-columns=guid", "--report-changed-only"}
	if precise {
		a = append(a, "--precise")
	}
	if dry {
		a = append(a, "--dry-run")
	}
	return a
}

func (l *Linux) wpReplace(ctx context.Context, domain string, wp func(string, ...string) (string, error), full func(...string) (string, error), op sites.WPKitOp) (res sites.WPKitResult, err error) {
	if op.DryRun {
		total := &sites.WPReplaceReport{DryRun: true, Rows: []sites.WPReplaceRow{}}
		for _, p := range op.Pairs {
			out, e := wp("", replaceArgs(p, true, op.Precise)...)
			if e != nil {
				return res, wpFail("arama-değiştirme önizlemesi yapılamadı", out, e)
			}
			r := parseReplace(out, true)
			total.Total += r.Total
			total.Truncated = total.Truncated || r.Truncated
			for _, row := range r.Rows {
				if len(total.Rows) < 200 {
					total.Rows = append(total.Rows, row)
				} else {
					total.Truncated = true
				}
			}
		}
		res.Replace = total
		res.Steps = []string{fmt.Sprintf("önizleme: %d yerde değişiklik yapılacak (veritabanına dokunulmadı)", total.Total)}
		return res, nil
	}
	before := l.httpCode(ctx, domain) // measured while the site still answers normally (maintenance mode answers 503)
	// maintenance mode from before the backup: writes arriving until a possible restore would be erased by it
	release, held := l.holdMaintenance(ctx, domain, func(m string) { res.Steps = append(res.Steps, m) })
	defer release()
	pre, err := l.backupLocked(ctx, domain, false)
	if err != nil {
		return res, fmt.Errorf("değiştirmeden önce yedek alınamadı, hiçbir şey değiştirilmedi: %w", err)
	}
	res.Steps = append(res.Steps, "güvenlik yedeği alındı ("+pre.Name+")")
	total := &sites.WPReplaceReport{Rows: []sites.WPReplaceRow{}}
	var failed error
	for _, p := range op.Pairs {
		out, e := wp("", replaceArgs(p, false, op.Precise)...)
		if e != nil {
			failed = wpFail("arama-değiştirme başarısız", out, e)
			break
		}
		r := parseReplace(out, false)
		total.Total += r.Total
		total.Truncated = total.Truncated || r.Truncated
		for _, row := range r.Rows {
			if len(total.Rows) < 200 {
				total.Rows = append(total.Rows, row)
			} else {
				total.Truncated = true
			}
		}
		if m := replCountRe.FindStringSubmatch(out); m != nil && r.Total == 0 {
			total.Total, _ = strconv.Atoi(m[1])
		}
	}
	if failed == nil {
		_, _ = wp("", "cache", "flush")
		if out, e := full("eval", "echo 'bektos-ok';"); e != nil || !strings.Contains(out, "bektos-ok") {
			failed = fmt.Errorf("değiştirme sonrası site yüklenemedi (%s)", shortErr(e))
		} else if after := func() int { release(); return l.httpCode(ctx, domain) }(); before > 0 && before < 500 && (after == 0 || after >= 500) {
			failed = fmt.Errorf("değiştirme sonrası site yanıt vermiyor (HTTP %d)", after)
		}
	}
	if failed != nil {
		rb, e := l.restoreLocked(ctx, domain, pre.Name, false)
		if held {
			// release already ran before the HTTP check, so the deferred one does nothing; the archive was taken in
			// maintenance mode and the restore just brought its .maintenance file back
			l.maintOff(ctx, domain)
		}
		if e != nil {
			return sites.WPKitResult{Steps: res.Steps}, fmt.Errorf("%v. Önceki duruma DÖNÜLEMEDİ (%v); yedek: %s", failed, e, pre.Name)
		}
		res.Steps = append(res.Steps, rb.Steps...)
		return sites.WPKitResult{Steps: res.Steps}, fmt.Errorf("%v. Site değiştirmeden önceki haline geri yüklendi", failed)
	}
	l.pruneBackups(ctx, backupRoot+"/"+domain)
	res.Replace = total
	res.Steps = append(res.Steps, fmt.Sprintf("%d yerde değiştirildi; site sorunsuz yanıtlıyor", total.Total))
	return res, nil
}

// ---- güncelleme politikası ----

// wpPolicyRun updates what the policy covers, but only when something is pending: no backup is taken (and nothing is
// touched) on a day without updates.
func (l *Linux) wpPolicyRun(ctx context.Context, domain string, wp func(string, ...string) (string, error), op sites.WPKitOp) (res sites.WPKitResult, err error) {
	plan := wpPlan{}
	var pending []string
	if op.Core != "off" {
		args := []string{"core", "check-update", "--format=json"}
		if op.Core == "minor" {
			args = []string{"core", "check-update", "--minor", "--format=json"}
		}
		if out, e := wp("", args...); e == nil {
			var upd []struct {
				Version string `json:"version"`
			}
			if json.Unmarshal([]byte(extractJSON(out)), &upd) == nil && len(upd) > 0 && upd[0].Version != "" {
				plan.core = op.Core
				pending = append(pending, "çekirdek "+upd[0].Version)
			}
		} else {
			return res, wpFail("çekirdek güncellemesi sorgulanamadı", out, e)
		}
	}
	count := func(kind string) int {
		n := 0
		for _, it := range l.wpListWith(wp, kind) {
			if it.UpdateVersion != "" {
				n++
			}
		}
		return n
	}
	if op.Plugins {
		if n := count("plugin"); n > 0 {
			plan.plugins = true
			pending = append(pending, fmt.Sprintf("%d eklenti", n))
		}
	}
	if op.Themes {
		if n := count("theme"); n > 0 {
			plan.themes = true
			pending = append(pending, fmt.Sprintf("%d tema", n))
		}
	}
	if len(pending) == 0 {
		res.Nothing = true
		res.Steps = []string{"bekleyen güncelleme yok; yedek alınmadı, hiçbir şey değiştirilmedi"}
		return res, nil
	}
	r, e := l.wpUpdateLocked(ctx, domain, plan)
	res.Steps = append([]string{"bekleyen: " + strings.Join(pending, ", ")}, r.Steps...)
	return res, e
}
