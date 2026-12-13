package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// wpkHost fakes wp-cli: the first rule whose text occurs in the command line decides its output and error.
type wpkRule struct {
	sub, out string
	err      bool
}

type wpkHost struct {
	*bkHost
	rules []wpkRule
}

func newWPK(rules ...wpkRule) (*Linux, *wpkHost) {
	h := &wpkHost{bkHost: &bkHost{fakeHost: newFake(), wp: true, archives: "20200101000000.tar.gz", listing: "db.sql\npublic/wp-config.php"}, rules: rules}
	return &Linux{H: h}, h
}

func (h *wpkHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	out, err := h.bkHost.Run(ctx, stdin, name, args...)
	c := name + " " + strings.Join(args, " ")
	for _, r := range h.rules {
		if strings.Contains(c, r.sub) {
			if r.err {
				return r.out, errNo
			}
			return r.out, nil
		}
	}
	return out, err
}

func (h *wpkHost) count(sub string) int {
	n := 0
	for _, c := range h.cmds {
		if strings.Contains(c, sub) {
			n++
		}
	}
	return n
}

const searchJSON = `[{"name":"Contact &#8211; Form","slug":"contact-form-7","version":"6.0","rating":80,"num_ratings":2190,"active_installs":10000000,"short_description":"A <b>simple</b> form &amp; more.","author":"<a href=\"https://profiles.wordpress.org/x/\">Rock Lobster</a>"},{"name":"Evil","slug":"../../etc/passwd","version":"1","rating":1,"num_ratings":1},{"name":"Installed One","slug":"akismet","version":"5.0","rating":90,"num_ratings":10,"active_installs":"5000000"}]`

func TestWPKitSearchCleansAndMarksInstalled(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "plugin search", out: "Warning: something\n" + searchJSON},
		wpkRule{sub: "plugin list", out: `[{"name":"akismet","status":"active","version":"5.0","update":"none"}]`})
	res, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "search", Kind: "plugin", Query: "contact form", Page: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("slug olmayan sonuç elenmeli: %+v", res.Items)
	}
	a := res.Items[0]
	if a.Slug != "contact-form-7" || a.Name != "Contact – Form" || a.Description != "A simple form & more." || a.Author != "Rock Lobster" || a.Installs != 10000000 || a.Installed {
		t.Fatalf("%+v", a)
	}
	if b := res.Items[1]; !b.Installed || b.Status != "active" || b.Installs != 5000000 {
		t.Fatalf("%+v", b)
	}
	// the query is ONE argument, the page and size are explicit, and nothing is installed or written
	if !h.has("plugin search contact form --per-page=12 --page=2 --format=json") || h.has("plugin install") || h.has("mysqldump") {
		t.Fatalf("%v", h.cmds)
	}
	if h.has("env HOME=/srv/sites/ornek.com wp --path=/srv/sites/ornek.com/public --skip-plugins --skip-themes --no-color plugin search") == false {
		t.Fatal("eklenti/tema kodu yüklenmemeli ve site kullanıcısı olarak çalışmalı")
	}
}

func TestWPKitSearchFailureAndValidation(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "theme search", out: "Error: Could not resolve host: api.wordpress.org", err: true})
	if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "search", Kind: "theme", Query: "twenty"}); err == nil || !strings.Contains(err.Error(), "Could not resolve host") {
		t.Fatalf("%v", err)
	}
	n := len(h.cmds)
	for _, op := range []sites.WPKitOp{
		{Op: "search", Kind: "core", Query: "abc"}, {Op: "search", Kind: "plugin", Query: "a"}, {Op: "search", Kind: "plugin", Query: "--format=table"},
		{Op: "search", Kind: "plugin", Query: "abc\ndef"}, {Op: "search", Kind: "plugin", Query: strings.Repeat("x", 101)}, {Op: "search", Kind: "plugin", Query: "abc", Page: 99},
		{Op: "search", Kind: "plugin", Query: "   "}, {Op: "evil"},
	} {
		if _, err := l.WPKit("ornek.com", op); err == nil {
			t.Errorf("kabul edildi: %+v", op)
		}
	}
	if _, err := l.WPKit("../x", sites.WPKitOp{Op: "users"}); err == nil {
		t.Error("geçersiz alan adı")
	}
	if len(h.cmds) != n {
		t.Fatalf("geçersiz istek komuta ulaştı: %v", h.cmds[n:])
	}
	app := &Linux{H: &bkHost{fakeHost: newFake(), app: true}}
	if _, err := app.WPKit("ornek.com", sites.WPKitOp{Op: "users"}); err == nil {
		t.Error("uygulama sitesi kabul edildi")
	}
}

func TestWPKitInstallOnlyByWordPressOrgSlug(t *testing.T) {
	l, h := newWPK()
	for _, slug := range []string{"https://evil.example/x.zip", "x.zip", "../x", "--force", "a b", "A-Upper", "x;rm", "/tmp/p", "", "a:b", "-dash"} {
		if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "install", Kind: "plugin", Slug: slug}); err == nil {
			t.Errorf("slug kabul edildi: %q", slug)
		}
	}
	for _, v := range []string{"--force", "1.0; rm", "../1", "-1"} {
		if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "install", Kind: "plugin", Slug: "akismet", Version: v}); err == nil {
			t.Errorf("sürüm kabul edildi: %q", v)
		}
	}
	if h.has("install") {
		t.Fatalf("geçersiz istek wp-cli'ye ulaştı: %v", h.cmds)
	}
}

func TestWPKitInstallAndActivate(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "plugin list", out: `[{"name":"akismet","status":"active"}]`})
	res, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "install", Kind: "plugin", Slug: "hello-dolly", Version: "1.7.2", Activate: true})
	if err != nil {
		t.Fatal(err)
	}
	i, c, a := idx(h.fakeHost, "plugin install hello-dolly --version=1.7.2"), idx(h.fakeHost, "plugin is-installed hello-dolly"), idx(h.fakeHost, "plugin activate hello-dolly")
	if i < 0 || c < i || a < c {
		t.Fatalf("sıra yanlış %d %d %d: %v", i, c, a, h.cmds)
	}
	if h.has("--force") || h.has("plugin delete") || len(res.Steps) != 2 {
		t.Fatalf("%v %v", h.cmds, res.Steps)
	}
	// installed but not activated
	l2, h2 := newWPK()
	if _, err := l2.WPKit("ornek.com", sites.WPKitOp{Op: "install", Kind: "theme", Slug: "twentytwentyfive"}); err != nil || h2.has("activate") {
		t.Fatalf("%v %v", err, h2.cmds)
	}
}

func TestWPKitInstallAlreadyInstalledAndMissing(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "plugin list", out: `[{"name":"akismet","status":"inactive"}]`})
	if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "install", Kind: "plugin", Slug: "akismet"}); err == nil || !strings.Contains(err.Error(), "zaten kurulu") {
		t.Fatalf("%v", err)
	}
	if h.has("plugin install") {
		t.Fatal("kurulu eklenti yeniden indirilmemeli")
	}
	l, _ = newWPK(wpkRule{sub: "plugin install", out: "Warning: x\nError: Couldn't find the plugin 'yok'.", err: true})
	if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "install", Kind: "plugin", Slug: "yok"}); err == nil || !strings.Contains(err.Error(), "bulunamadı") || !strings.Contains(err.Error(), "Couldn't find") {
		t.Fatalf("%v", err)
	}
}

func TestWPKitInstallActivationBreaksSiteRollsBack(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "--no-color eval", out: "PHP Fatal error", err: true}) // the full load fails
	_, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "install", Kind: "plugin", Slug: "bozuk", Activate: true})
	if err == nil || !strings.Contains(err.Error(), "geri alındı") {
		t.Fatalf("%v", err)
	}
	dea, del := idx(h.fakeHost, "plugin deactivate bozuk"), idx(h.fakeHost, "plugin delete bozuk")
	if dea < 0 || del < dea {
		t.Fatalf("geri alma sırası: %v", h.cmds)
	}
	// a theme: the previous theme comes back, then the new one is deleted
	l, h = newWPK(wpkRule{sub: "theme list --status=active", out: "eski-tema"}, wpkRule{sub: "--no-color eval", err: true})
	if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "install", Kind: "theme", Slug: "yeni-tema", Activate: true}); err == nil {
		t.Fatal("hata beklenirdi")
	}
	back, del := idx(h.fakeHost, "theme activate eski-tema"), idx(h.fakeHost, "theme delete yeni-tema")
	if back < 0 || del < back {
		t.Fatalf("%v", h.cmds)
	}
}

func TestWPKitSuspendedSiteRefusesChangesButReads(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "cat -- " + suspendPath("ornek.com", "json"), out: `{"since":"2026-01-01"}`},
		wpkRule{sub: "user list --format=json", out: `[{"ID":1,"user_login":"admin","user_email":"a@x.com","display_name":"Admin","roles":"administrator","user_registered":"2020-01-01 00:00:00"}]`})
	for _, op := range []sites.WPKitOp{{Op: "install", Kind: "plugin", Slug: "akismet"}, {Op: "user_password", UserID: 1}, {Op: "user_role", UserID: 1, Role: "editor"},
		{Op: "replace", Pairs: []sites.WPReplacePair{{Search: "http://a.test", Replace: "https://b.test"}}}, {Op: "policy_run", Core: "minor"}} {
		if _, err := l.WPKit("ornek.com", op); err == nil {
			t.Errorf("askıdaki sitede kabul edildi: %+v", op)
		}
	}
	if h.has("plugin install") || h.has("mysqldump") || h.has("set-role") {
		t.Fatalf("askıdaki siteye dokunuldu: %v", h.cmds)
	}
	if res, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "users"}); err != nil || len(res.Users) != 1 {
		t.Fatalf("okuma çalışmalı: %v %+v", err, res)
	}
	if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "replace", DryRun: true, Pairs: []sites.WPReplacePair{{Search: "http://a.test", Replace: "https://b.test"}}}); err != nil {
		t.Fatalf("önizleme çalışmalı: %v", err)
	}
}

func TestWPKitUsersList(t *testing.T) {
	l, h := newWPK(
		wpkRule{sub: "user list --format=json", out: `[{"ID":1,"user_login":"admin","user_email":"a@x.com","display_name":"Admin <b>x</b>","roles":"administrator","user_registered":"2020-01-01 00:00:00"},{"ID":7,"user_login":"ed","user_email":"e@x.com","display_name":"Ed","roles":"editor, shop_manager","user_registered":"2021-02-02 00:00:00"}]`},
		wpkRule{sub: "user list --format=count", out: "250"},
		wpkRule{sub: "role list --field=role", out: "administrator\neditor\nshop_manager\nbad role!\n"})
	res, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "users"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Users) != 2 || res.Total != 250 || res.Users[0].Name != "Admin x" || strings.Join(res.Users[1].Roles, ",") != "editor,shop_manager" {
		t.Fatalf("%+v", res)
	}
	if strings.Join(res.Roles, ",") != "administrator,editor,shop_manager" {
		t.Fatalf("roller: %v", res.Roles)
	}
	if !h.has("--number=200") || h.has("user_pass") || h.has("user get") {
		t.Fatalf("liste parola hash'i okumamalı: %v", h.cmds)
	}
}

func TestWPKitPasswordReset(t *testing.T) {
	l, h := newWPK(
		wpkRule{sub: "user list --include=7", out: `[{"ID":7,"user_login":"ed","roles":"editor"}]`},
		wpkRule{sub: "--skip-themes --no-color eval", out: "bektos-pw-ok"})
	res, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "user_password", UserID: 7})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Password) != 20 || res.Login != "ed" {
		t.Fatalf("%+v", res)
	}
	// the password travels on stdin only: never in a command line, never in a step
	for _, c := range h.cmds {
		if strings.Contains(c, res.Password) {
			t.Fatalf("parola komut satırında: %s", c)
		}
	}
	if strings.Contains(strings.Join(res.Steps, "|"), res.Password) {
		t.Fatal("parola adımlarda")
	}
	found := false
	for i, c := range h.cmds {
		if strings.Contains(c, "eval") && strings.Contains(c, "wp_set_password") {
			found = found || strings.Contains(h.stdins[i], res.Password)
			if !strings.Contains(c, "destroy_all") || !strings.Contains(c, "wp_set_password($p, 7)") {
				t.Fatalf("oturumlar kapanmalı ve hedef kullanıcı sabit olmalı: %s", c)
			}
		}
	}
	if !found {
		t.Fatalf("parola stdin ile gitmeli: %v", h.stdins)
	}
	// two resets give two different passwords
	res2, _ := l.WPKit("ornek.com", sites.WPKitOp{Op: "user_password", UserID: 7})
	if res2.Password == res.Password {
		t.Fatal("parolalar rastgele olmalı")
	}
}

func TestWPKitPasswordResetFailuresDoNotLeak(t *testing.T) {
	l, _ := newWPK(wpkRule{sub: "user list --include=9", out: "[]"})
	if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "user_password", UserID: 9}); err == nil || !strings.Contains(err.Error(), "bulunamadı") {
		t.Fatalf("%v", err)
	}
	l, h := newWPK(wpkRule{sub: "user list --include=7", out: `[{"ID":7,"user_login":"ed","roles":"editor"}]`}, wpkRule{sub: "wp_set_password", out: "Error: boom", err: true})
	res, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "user_password", UserID: 7})
	if err == nil || res.Password != "" {
		t.Fatalf("%v %+v", err, res)
	}
	for i := range h.cmds {
		if p := strings.TrimSpace(h.stdins[i]); len(p) == 20 && strings.Contains(err.Error(), p) {
			t.Fatal("parola hata iletisinde")
		}
	}
	// wrong id forms never reach wp-cli
	for _, id := range []int{0, -3} {
		if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "user_password", UserID: id}); err == nil {
			t.Errorf("kimlik kabul edildi: %d", id)
		}
	}
}

func TestWPKitRole(t *testing.T) {
	roles := wpkRule{sub: "role list --field=role", out: "administrator\neditor\nsubscriber"}
	l, h := newWPK(roles, wpkRule{sub: "user list --include=7", out: `[{"ID":7,"user_login":"ed","roles":"subscriber"}]`})
	if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "user_role", UserID: 7, Role: "editor"}); err != nil {
		t.Fatal(err)
	}
	if !h.has("user set-role 7 editor") {
		t.Fatalf("%v", h.cmds)
	}
	for _, op := range []sites.WPKitOp{{Op: "user_role", UserID: 7, Role: "superadmin"}, {Op: "user_role", UserID: 7, Role: "Edit or"}, {Op: "user_role", UserID: 7, Role: "--x"}, {Op: "user_role", UserID: 7, Role: "subscriber"}} {
		if _, err := l.WPKit("ornek.com", op); err == nil {
			t.Errorf("kabul edildi: %+v", op)
		}
	}
	if h.count("set-role") != 1 {
		t.Fatalf("yalnızca geçerli istek rol değiştirmeli: %v", h.cmds)
	}
}

func TestWPKitLastAdministratorIsProtected(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "role list --field=role", out: "administrator\neditor"},
		wpkRule{sub: "user list --include=1", out: `[{"ID":1,"user_login":"admin","roles":"administrator"}]`},
		wpkRule{sub: "--role=administrator --format=count", out: "1"})
	if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "user_role", UserID: 1, Role: "editor"}); err == nil || !strings.Contains(err.Error(), "son yönetici") {
		t.Fatalf("%v", err)
	}
	if h.has("set-role") {
		t.Fatal("son yönetici düşürülmemeli")
	}
	l, h = newWPK(wpkRule{sub: "role list --field=role", out: "administrator\neditor"},
		wpkRule{sub: "user list --include=1", out: `[{"ID":1,"user_login":"admin","roles":"administrator"}]`},
		wpkRule{sub: "--role=administrator --format=count", out: "2"})
	if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "user_role", UserID: 1, Role: "editor"}); err != nil || !h.has("set-role 1 editor") {
		t.Fatalf("%v %v", err, h.cmds)
	}
}

const replTable = "Table\tColumn\tReplacements\tType\nwp_options\toption_value\t4\tPHP\nwp_posts\tpost_content\t2\tSQL\nSuccess: 6 replacements to be made.\n"

func TestWPKitReplaceDryRunTouchesNothing(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "search-replace", out: replTable})
	res, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "replace", DryRun: true, Precise: true, Pairs: []sites.WPReplacePair{{Search: "https://canli.com", Replace: "https://test.ornek.com"}}})
	if err != nil {
		t.Fatal(err)
	}
	r := res.Replace
	if r == nil || !r.DryRun || r.Total != 6 || len(r.Rows) != 2 || r.Rows[0].Type != "PHP" || r.Rows[0].Count != 4 {
		t.Fatalf("%+v", r)
	}
	if h.has("mysqldump") || h.has("cache flush") || !h.has("--dry-run") || !h.has("--precise") {
		t.Fatalf("önizleme yedek almamalı ve yazmamalı: %v", h.cmds)
	}
	for _, f := range []string{"--regex", "--all-tables ", "--export"} {
		if h.has(f) {
			t.Fatalf("%s kullanılmamalı", f)
		}
	}
	if !h.has("search-replace https://canli.com https://test.ornek.com --all-tables-with-prefix --skip-columns=guid --report-changed-only") {
		t.Fatalf("%v", h.cmds)
	}
}

func TestWPKitReplaceApplyBacksUpFirstAndChecksSite(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "search-replace", out: replTable})
	res, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "replace", Pairs: []sites.WPReplacePair{
		{Search: "https://canli.com", Replace: "https://test.ornek.com"}, {Search: "//canli.com", Replace: "//test.ornek.com"}}})
	if err != nil {
		t.Fatal(err)
	}
	dump, sr, flush, chk := idx(h.fakeHost, "mysqldump"), idx(h.fakeHost, "search-replace"), idx(h.fakeHost, "cache flush"), idx(h.fakeHost, "bektos-ok")
	if dump < 0 || sr < dump || flush < sr || chk < flush || h.count("search-replace") != 2 {
		t.Fatalf("sıra yanlış %d %d %d %d: %v", dump, sr, flush, chk, h.cmds)
	}
	if h.has("--dry-run") || res.Replace == nil || res.Replace.DryRun || res.Replace.Total != 12 {
		t.Fatalf("%+v", res.Replace)
	}
	if h.has("--skip-themes eval") {
		t.Fatal("sağlık denetimi eklenti ve temaları yüklemeli")
	}
}

func TestWPKitReplaceRollsBack(t *testing.T) {
	// the replace itself fails
	l, h := newWPK(wpkRule{sub: "search-replace", out: "Error: boom", err: true})
	_, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "replace", Pairs: []sites.WPReplacePair{{Search: "https://canli.com", Replace: "https://t.com"}}})
	if err == nil || !strings.Contains(err.Error(), "geri yüklendi") || !h.has("tar --acls --no-same-owner -xzf") {
		t.Fatalf("%v %v", err, h.cmds)
	}
	// the site does not load afterwards
	l, h = newWPK(wpkRule{sub: "search-replace", out: replTable}, wpkRule{sub: "--no-color eval", err: true})
	if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "replace", Pairs: []sites.WPReplacePair{{Search: "https://canli.com", Replace: "https://t.com"}}}); err == nil || !h.has("tar --acls --no-same-owner -xzf") {
		t.Fatalf("%v %v", err, h.cmds)
	}
	// no backup, nothing changed
	l, h = newWPK()
	h.failOn = "mysqldump"
	if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "replace", Pairs: []sites.WPReplacePair{{Search: "https://canli.com", Replace: "https://t.com"}}}); err == nil || h.has("search-replace") {
		t.Fatalf("yedeksiz değiştirme yapılmamalı: %v %v", err, h.cmds)
	}
}

func TestWPKitReplaceValidation(t *testing.T) {
	l, h := newWPK()
	p := func(a, b string) []sites.WPReplacePair { return []sites.WPReplacePair{{Search: a, Replace: b}} }
	for name, pairs := range map[string][]sites.WPReplacePair{
		"boş": nil, "kısa": p("ab", "xyz"), "yalnız boşluk": p("    ", "x"), "tire": p("--regex", "x"), "yeni tire": p("https://a.com", "--dry-run"),
		"kontrol": p("https://a\n.com", "x"), "aynı": p("https://a.com", "https://a.com"), "uzun": p(strings.Repeat("a", 501), "x"),
		"kendi adresi": p("https://ornek.com", "https://baska.com"), "kendi adresi büyük harf": p("HTTP://ORNEK.com/x", ""), "tekrar": append(p("https://a.com", "x"), p("https://a.com", "y")...),
		"çok çift": []sites.WPReplacePair{{Search: "aaaa", Replace: "b"}, {Search: "bbbb", Replace: "c"}, {Search: "cccc", Replace: "d"}, {Search: "dddd", Replace: "e"}, {Search: "eeee", Replace: "f"}, {Search: "ffff", Replace: "g"}},
	} {
		for _, dry := range []bool{true, false} {
			if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "replace", DryRun: dry, Pairs: pairs}); err == nil {
				t.Errorf("%s (dry=%v) kabul edildi", name, dry)
			}
		}
	}
	if h.has("search-replace") || h.has("mysqldump") {
		t.Fatalf("geçersiz istek ulaştı: %v", h.cmds)
	}
	// a staging copy: the live address is replaced by the site's own: fine
	if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "replace", DryRun: true, Pairs: p("https://canli.com", "https://ornek.com")}); err != nil {
		t.Fatalf("%v", err)
	}
	// replacing with an empty text is allowed (removing a string)
	if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "replace", DryRun: true, Pairs: p("https://eski-cdn.com", "")}); err != nil {
		t.Fatalf("%v", err)
	}
}

const coreJSON = `[{"version":"6.7.2","update_type":"minor"}]`

func TestWPKitPolicyRunNothingPending(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "core check-update", out: "[]"}, wpkRule{sub: "plugin list", out: `[{"name":"a","status":"active","version":"1","update":"none"}]`},
		wpkRule{sub: "theme list", out: `[{"name":"t","status":"active","version":"1","update":"none"}]`})
	res, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "policy_run", Core: "minor", Plugins: true, Themes: true})
	if err != nil || !res.Nothing {
		t.Fatalf("%v %+v", err, res)
	}
	if h.has("mysqldump") || h.has("update") && !h.has("check-update") || h.has("core update") || h.has("plugin update") {
		t.Fatalf("güncelleme yokken yedek alınmamalı, hiçbir şey değişmemeli: %v", h.cmds)
	}
	if !h.has("core check-update --minor --format=json") {
		t.Fatalf("küçük sürüm sorgusu: %v", h.cmds)
	}
}

func TestWPKitPolicyRunMinorCoreOnly(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "core check-update", out: coreJSON}, wpkRule{sub: "plugin list", out: `[{"name":"a","status":"active","version":"1","update":"available","update_version":"2"}]`})
	res, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "policy_run", Core: "minor"}) // plugins not in the policy
	if err != nil || res.Nothing {
		t.Fatalf("%v %+v", err, res)
	}
	dump, core, chk := idx(h.fakeHost, "mysqldump"), idx(h.fakeHost, "core update --minor"), idx(h.fakeHost, "bektos-ok")
	if dump < 0 || core < dump || chk < core {
		t.Fatalf("sıra yanlış: %v", h.cmds)
	}
	if h.has("plugin update") || h.has("theme update") || h.has("plugin list") {
		t.Fatalf("politikada olmayan şeye dokunulmamalı: %v", h.cmds)
	}
	if !strings.Contains(strings.Join(res.Steps, "|"), "6.7.2") || !strings.Contains(strings.Join(res.Steps, "|"), "yalnız küçük sürüm") {
		t.Fatalf("%v", res.Steps)
	}
}

func TestWPKitPolicyRunAllModeAndPlugins(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "core check-update", out: `[{"version":"7.0"}]`}, wpkRule{sub: "plugin list", out: `[{"name":"a","version":"1","status":"active","update":"available","update_version":"2"}]`},
		wpkRule{sub: "theme list", out: `[{"name":"t","version":"1","status":"active","update":"none"}]`})
	if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "policy_run", Core: "all", Plugins: true, Themes: true}); err != nil {
		t.Fatal(err)
	}
	if h.has("check-update --minor") || !h.has("skip-themes core update") || h.has("core update --minor") || !h.has("plugin update --all") || h.has("theme update") {
		t.Fatalf("%v", h.cmds)
	}
}

func TestWPKitPolicyRunRollsBack(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "core check-update", out: coreJSON}, wpkRule{sub: "core update --minor", out: "Error: download failed", err: true})
	_, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "policy_run", Core: "minor"})
	if err == nil || !strings.Contains(err.Error(), "geri yüklendi") || !h.has("tar --acls --no-same-owner -xzf") {
		t.Fatalf("%v %v", err, h.cmds)
	}
}

func TestWPKitPolicyRunValidation(t *testing.T) {
	l, h := newWPK()
	for _, op := range []sites.WPKitOp{{Op: "policy_run"}, {Op: "policy_run", Core: "off"}, {Op: "policy_run", Core: "major", Plugins: true}, {Op: "policy_run", Core: "minor; rm"}} {
		if _, err := l.WPKit("ornek.com", op); err == nil {
			t.Errorf("kabul edildi: %+v", op)
		}
	}
	if len(h.cmds) != 0 {
		t.Fatalf("geçersiz istek komuta ulaştı: %v", h.cmds)
	}
}

// ctxSpy records the time ceiling every command was started with.
type ctxSpy struct {
	*wpkHost
	limits   []time.Duration
	deadline []time.Time
}

func (c *ctxSpy) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	d, _ := ctx.Value(longRunKey{}).(time.Duration)
	c.limits = append(c.limits, d)
	dl, _ := ctx.Deadline()
	c.deadline = append(c.deadline, dl)
	return c.wpkHost.Run(ctx, stdin, name, args...)
}

// wp-cli runs the site's own wp-config.php/mu-plugins, so a tenant could hang it: while the agent lock is held the
// ceiling must be minutes, never the 3 hours reserved for agent-controlled work.
func TestWPKitMutatingHasShortCeiling(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "plugin install", out: "Success"})
	spy := &ctxSpy{wpkHost: h}
	l.H = spy
	for _, op := range []sites.WPKitOp{{Op: "install", Kind: "plugin", Slug: "hello-dolly"}, {Op: "user_role", UserID: 1, Role: "editor"},
		{Op: "replace", Pairs: []sites.WPReplacePair{{Search: "http://a.test", Replace: "https://b.test"}}}, {Op: "policy_run", Core: "minor"}} {
		spy.limits, spy.deadline = nil, nil
		_, _ = l.WPKit("ornek.com", op)
		if len(spy.limits) == 0 {
			t.Fatalf("%s: komut çalışmadı", op.Op)
		}
		for i, d := range spy.limits {
			if d > 30*time.Minute {
				t.Errorf("%s: komut tavanı %v (3 saatlik uzun tavan kilit tutarken kullanılmamalı)", op.Op, d)
			}
			if time.Until(spy.deadline[i]) > 30*time.Minute || spy.deadline[i].IsZero() {
				t.Errorf("%s: eylemin toplam süre sınırı yok ya da çok uzun", op.Op)
			}
		}
	}
}
