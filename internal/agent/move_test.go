package agent

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// mvHost is a small virtual server: a file map for cat/test/ls/WriteFile/Remove, canned answers for the rest, and a
// record of every command, so the tests can check what happened and in which order.
type mvHost struct {
	files   map[string]string
	dirs    map[string]bool
	modes   map[string]os.FileMode
	cmds    []string
	stdins  []string
	users   map[string]bool
	failOn  string
	listing string // tar -tzf
	extras  bool   // the old site has an additional database
	sizeKB  string
	freeKB  string
	siteurl string
}

const (
	mvOld = "eski.example.com"
	mvNew = "yeni.example.org"
)

func newMV(kind string) *mvHost {
	h := &mvHost{files: map[string]string{}, dirs: map[string]bool{}, modes: map[string]os.FileMode{}, users: map[string]bool{},
		sizeKB: "1000", freeKB: "50000000", siteurl: "https://" + mvOld}
	home := sitesRoot + "/" + mvOld
	h.dirs[home], h.dirs[home+"/public"] = true, true
	oid := ident(mvOld)
	switch kind {
	case "wordpress":
		h.files[home+"/public/wp-config.php"] = wpConfigPrefix(oid, "oldpw", "define('AUTH_KEY','x');", "wp_") + "define('WP_MEMORY_LIMIT','512M');\n"
		h.files[caddyDir+"/"+mvOld+".caddy"] = caddyConf(mvOld, home+"/public", "/run/php/"+oid+".sock") + "\n# kural: https://" + mvOld + "/x ve myeski.example.com.tr ile www." + mvOld + "\n"
		h.files["/etc/php/8.3/fpm/pool.d/"+oid+".conf"] = poolConf(oid, home, "/run/php/"+oid+".sock") + "pm.max_children = 3\n"
		h.dirs["/etc/php/8.3"] = true
		h.listing = "db.sql\npublic/wp-config.php\npublic/index.php"
	case "static":
		h.files[home+"/.bektos-static"] = "static\n"
		h.files[caddyDir+"/"+mvOld+".caddy"] = staticCaddyConf(mvOld, home+"/public")
		h.listing = "public/index.html"
	case "app":
		h.dirs[home+"/releases"] = true
		h.files[caddyDir+"/"+mvOld+".caddy"] = "x"
	}
	h.users[oid] = true
	return h
}

func (h *mvHost) kids(dir string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if strings.HasPrefix(p, dir+"/") {
			n := strings.SplitN(p[len(dir)+1:], "/", 2)[0]
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	for p := range h.files {
		add(p)
	}
	for p := range h.dirs {
		add(p)
	}
	return out
}

func (h *mvHost) Run(_ context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	h.cmds = append(h.cmds, c)
	h.stdins = append(h.stdins, stdin)
	if h.failOn != "" && (strings.Contains(c, h.failOn) || strings.Contains(stdin, h.failOn)) {
		return "", errors.New("boom")
	}
	last := ""
	if len(args) > 0 {
		last = args[len(args)-1]
	}
	if name == "runuser" && len(args) == 6 && args[2] == "--" && args[3] == "cat" { // reads inside a site tree run as that site's user
		name = "cat"
	}
	switch name {
	case "cat":
		if v, ok := h.files[last]; ok {
			return strings.TrimSpace(v), nil
		}
		return "", errors.New("no such file")
	case "test":
		switch args[0] {
		case "-f":
			if _, ok := h.files[last]; ok || strings.HasPrefix(last, backupRoot+"/") {
				return "", nil
			}
		case "-d":
			if h.dirs[last] || len(h.kids(last)) > 0 {
				return "", nil
			}
		case "-e":
			if _, ok := h.files[last]; ok || h.dirs[last] || len(h.kids(last)) > 0 {
				return "", nil
			}
		}
		return "", errNo
	case "ls":
		if last == "/etc/php" {
			return "8.3", nil
		}
		return strings.Join(h.kids(last), "\n"), nil
	case "php":
		return "8.3", nil
	case "mktemp": // like the real tool: the template with its X run filled in
		return strings.Replace(last, "XXXXXX", "Ab12Cd", 1), nil
	case "id":
		if h.users[last] {
			return "uid=1", nil
		}
		return "", errNo
	case "install":
		if len(args) > 0 && args[0] == "-d" {
			h.dirs[last] = true
		}
	case "useradd":
		h.users[last] = true
	case "userdel":
		delete(h.users, last)
	case "du":
		return h.sizeKB + "\t" + last, nil
	case "df":
		return "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/x 100000000 1 " + h.freeKB + " 1% /", nil
	case "stat":
		return "2048", nil
	case "tar":
		if strings.Contains(c, "-tzf") {
			return h.listing, nil
		}
	case "mysql":
		if h.extras && strings.Contains(stdin, "information_schema.SCHEMATA") {
			return ident(mvOld) + "_shop\t10\t2", nil
		}
		if strings.Contains(stdin, "max_user_connections") {
			return "15", nil
		}
	case "grep": // the managed host files: first line "# bektOS host ..."
		var out []string
		for p, v := range h.files {
			if strings.HasPrefix(p, caddyDir+"/") && strings.HasPrefix(v, "# bektOS host ") {
				out = append(out, p+":"+strings.SplitN(v, "\n", 2)[0])
			}
		}
		return strings.Join(out, "\n"), nil
	case "curl":
		return "define('AUTH_KEY','x');", nil
	case "runuser":
		if strings.Contains(c, "option get siteurl") {
			return h.siteurl, nil
		}
	}
	return "", nil
}

func (h *mvHost) WriteFile(p string, d []byte, m os.FileMode) error {
	if h.failOn != "" && strings.Contains(p, h.failOn) {
		return errors.New("boom")
	}
	h.files[p] = string(d)
	h.modes[p] = m
	return nil
}

func (h *mvHost) Remove(p string) error {
	delete(h.files, p)
	h.cmds = append(h.cmds, "remove "+p)
	h.stdins = append(h.stdins, "")
	return nil
}

func (h *mvHost) has(sub string) bool { return h.at(sub) >= 0 }

func (h *mvHost) at(sub string) int {
	for i, c := range h.cmds {
		if strings.Contains(c, sub) {
			return i
		}
	}
	return -1
}

func mv(h *mvHost, domain string, op sites.MoveOp) (sites.MoveResult, error) {
	return (&Linux{H: h}).Move(domain, op)
}

func TestReplaceDomainBoundaries(t *testing.T) {
	in := "https://eski.com/x www.eski.com myeski.com eski.com.tr blog.eski.com /srv/sites/eski.com/public eski.com"
	got := sites.ReplaceDomain(in, "eski.com", "yeni.org")
	want := "https://yeni.org/x www.yeni.org myeski.com eski.com.tr blog.eski.com /srv/sites/yeni.org/public yeni.org"
	if got != want {
		t.Fatalf("\n got %q\nwant %q", got, want)
	}
}

func TestCarryWPConfig(t *testing.T) {
	old := wpConfigPrefix(ident("a.com"), "oldpw", "define('AUTH_KEY','keep');", "xy_") + "define('WP_MEMORY_LIMIT','512M');\ndefine('WP_HOME','https://a.com');\n"
	got, ok := carryWPConfig(old, "a.com", "b.org", "wnewid", "newpw")
	if !ok {
		t.Fatal("expected ok")
	}
	for _, w := range []string{"'DB_NAME', 'wnewid'", "'DB_USER', 'wnewid'", "'DB_PASSWORD', 'newpw'", "WP_MEMORY_LIMIT", "AUTH_KEY','keep'", "$table_prefix = 'xy_'", "'WP_HOME','https://b.org'"} {
		if !strings.Contains(got, w) {
			t.Fatalf("%q missing:\n%s", w, got)
		}
	}
	if strings.Contains(got, "oldpw") || strings.Contains(got, ident("a.com")) {
		t.Fatalf("old database login survived:\n%s", got)
	}
	if _, ok := carryWPConfig("<?php // no defines", "a.com", "b.org", "u", "p"); ok {
		t.Fatal("a config without the usual defines must not be rewritten")
	}
}

func TestMovePreflight(t *testing.T) {
	h := newMV("wordpress")
	res, err := mv(h, mvOld, sites.MoveOp{Op: "preflight", To: mvNew})
	if err != nil {
		t.Fatal(err)
	}
	if res.Kind != "wordpress" || len(res.Blockers) != 0 || res.SizeKB != 1000 || res.FreeKB != 50000000 || len(res.Carried) == 0 || len(res.Warnings) == 0 {
		t.Fatalf("%+v", res)
	}
	if h.has("backup") || h.has("tar -c") || h.has("useradd") {
		t.Fatalf("preflight must not change anything: %v", h.cmds)
	}
}

func TestMovePreflightBlockers(t *testing.T) {
	cases := map[string]func(h *mvHost){
		"ek veritabanı":     func(h *mvHost) { h.extras = true },
		"SFTP erişimi açık": func(h *mvHost) { h.files[sftpState+"/"+mvOld] = "x" },
		"ek SFTP hesabı": func(h *mvHost) {
			h.files[sftpxState+"/"+mvOld+".json"] = `{"accounts":[{"name":"tasarimci","dir":"public"}]}`
		},
		"site askıda": func(h *mvHost) { h.files[suspendPath(mvOld, "json")] = `{"kind":"wordpress"}` },
		"ek adresleri var": func(h *mvHost) {
			h.files[caddyDir+"/blog."+mvOld+".caddy"] = sites.HostMarker(sites.HostEntry{Host: "blog." + mvOld, Kind: sites.HostSubdomain, Root: "blog"}, mvOld) + "\nblog { }\n"
		},
		"diskte yeterli":     func(h *mvHost) { h.freeKB = "1000" },
		"zaten kullanılıyor": func(h *mvHost) { h.dirs[sitesRoot+"/"+mvNew] = true },
		"sistem kullanıcısı": func(h *mvHost) { h.users[ident(mvNew)] = true },
	}
	for want, setup := range cases {
		h := newMV("wordpress")
		setup(h)
		res, err := mv(h, mvOld, sites.MoveOp{Op: "preflight", To: mvNew})
		if err != nil {
			t.Fatalf("%s: %v", want, err)
		}
		found := false
		for _, b := range res.Blockers {
			if strings.Contains(b, want) {
				found = true
			}
		}
		if !found {
			t.Fatalf("%q not among blockers %v", want, res.Blockers)
		}
	}
	// apps are not supported
	res, _ := mv(newMV("app"), mvOld, sites.MoveOp{Op: "preflight", To: mvNew})
	if res.Kind != "app" || len(res.Blockers) == 0 || !strings.Contains(res.Blockers[0], "Node/Next.js") {
		t.Fatalf("%+v", res)
	}
}

func TestMoveRenameWordPress(t *testing.T) {
	h := newMV("wordpress")
	h.files[cronState+"/"+mvOld+".json"] = `[{"id":"wpcron","schedule":"*/5 * * * *","command":"wp cron event run --due-now --path=` + sitesRoot + "/" + mvOld + `/public"}]`
	h.files[caddyDir+"/_redir-alias.example.net.caddy"] = redirVhost("alias.example.net", mvOld)
	h.dirs[pageDir(mvOld)] = true
	res, err := mv(h, mvOld, sites.MoveOp{Op: "rename", To: mvNew, RedirectOld: true})
	if err != nil {
		t.Fatalf("%v\n%v", err, h.cmds)
	}
	oid, nid := ident(mvOld), ident(mvNew)
	// order: safety backup → new site → carried rules → verification → old site removed
	order := []string{"tar --acls -czf", "useradd --create-home --home-dir " + sitesRoot + "/" + mvNew, "--defaults-extra-file", "search-replace https://" + mvOld + " https://" + mvNew,
		"core is-installed", "userdel --remove " + oid}
	last := -1
	for _, o := range order {
		i := -1
		for k, c := range h.cmds {
			if (strings.Contains(c, o) || strings.Contains(h.stdins[k], o)) && k > last {
				i = k
				break
			}
		}
		if i < 0 {
			t.Fatalf("step %q missing or out of order after %d: %v", o, last, h.cmds)
		}
		last = i
	}
	if res.Backup == "" || !strings.HasPrefix(res.Backup, "20") || !h.has(backupRoot+"/"+mvOld+"/") {
		t.Fatalf("safety backup: %+v", res)
	}
	conf := h.files[caddyDir+"/"+mvNew+".caddy"]
	if !strings.Contains(conf, "https://"+mvNew+"/x") || !strings.Contains(conf, "www."+mvNew) || !strings.Contains(conf, "myeski.example.com.tr") ||
		strings.Contains(conf, "https://"+mvOld) || !strings.Contains(conf, "/run/php/"+nid+".sock") || strings.Contains(conf, oid) {
		t.Fatalf("vhost not carried:\n%s", conf)
	}
	pool := h.files["/etc/php/8.3/fpm/pool.d/"+nid+".conf"]
	if !strings.Contains(pool, "["+nid+"]") || !strings.Contains(pool, "pm.max_children = 3") || strings.Contains(pool, oid) || !strings.Contains(pool, sitesRoot+"/"+mvNew) {
		t.Fatalf("pool not carried:\n%s", pool)
	}
	cfg := h.files[sitesRoot+"/"+mvNew+"/public/wp-config.php"]
	if !strings.Contains(cfg, "WP_MEMORY_LIMIT") || !strings.Contains(cfg, "'DB_NAME', '"+nid+"'") || strings.Contains(cfg, "oldpw") || strings.Contains(cfg, oid) || h.modes[sitesRoot+"/"+mvNew+"/public/wp-config.php"] != 0o640 {
		t.Fatalf("wp-config:\n%s", cfg)
	}
	if !h.has("runuser -u " + ident(mvNew) + " -- setfacl -P -x u:caddy " + sitesRoot + "/" + mvNew + "/public/wp-config.php") {
		t.Fatal("wp-config must stay hidden from the web server")
	}
	// both trees are tenant-controlled: their configs are read as the owning site user, never by a root `cat`
	for _, home := range []string{sitesRoot + "/" + mvOld, sitesRoot + "/" + mvNew} {
		for _, c := range h.cmds {
			if c == "cat -- "+home+"/public/wp-config.php" {
				t.Fatalf("root cat of a tenant config: %s", c)
			}
		}
	}
	if !h.has("runuser -u "+oid+" -- cat -- "+sitesRoot+"/"+mvOld+"/public/wp-config.php") || !h.has("runuser -u "+nid+" -- cat -- "+sitesRoot+"/"+mvNew+"/public/wp-config.php") {
		t.Fatalf("configs must be read as their site users: %v", h.cmds)
	}
	for _, c := range h.cmds {
		if strings.HasPrefix(c, "chown "+nid+":"+nid+" "+sitesRoot+"/"+mvNew+"/public/wp-config.php") {
			t.Fatalf("chown that follows links: %s", c)
		}
	}
	carried := false
	for _, in := range h.stdins {
		if strings.Contains(in, "ALTER USER") && strings.Contains(in, "MAX_USER_CONNECTIONS 15") {
			carried = true
		}
	}
	if !carried {
		t.Fatal("connection limit not carried")
	}
	cron := h.files[cronDir+"/bektos-"+nid]
	scr := h.files["/etc/bektos-cron/"+nid+"-wpcron.sh"]
	if !strings.Contains(cron, "-p User="+nid+" ") || !strings.Contains(cron, "-p ReadWritePaths="+sitesRoot+"/"+mvNew+" ") || strings.Contains(cron, mvOld) ||
		!strings.Contains(scr, "cd "+sitesRoot+"/"+mvNew+"/public ") || !strings.Contains(scr, "--path="+sitesRoot+"/"+mvNew+"/public") || strings.Contains(scr, mvOld) {
		t.Fatalf("cron not carried:\n%s\n%s", cron, scr)
	}
	if !strings.Contains(h.files[cronState+"/"+mvNew+".json"], sitesRoot+"/"+mvNew) {
		t.Fatal("cron state not carried")
	}
	if !h.has("cp -a " + pageDir(mvOld) + " " + pageDir(mvNew)) {
		t.Fatal("error pages not carried")
	}
	if al := h.files[caddyDir+"/_redir-alias.example.net.caddy"]; !strings.Contains(al, redirMarker+mvNew+"\n") || !strings.Contains(al, "https://"+mvNew+"{uri}") {
		t.Fatalf("alias not re-pointed:\n%s", al)
	}
	if r := h.files[caddyDir+"/_redir-"+mvOld+".caddy"]; !strings.Contains(r, "redir https://"+mvNew+"{uri} permanent") || !strings.Contains(r, "www."+mvOld) {
		t.Fatalf("old-address redirect:\n%s", r)
	}
	if res.Credentials["login_url"] != "https://"+mvNew+"/wp-admin/" {
		t.Fatalf("%+v", res.Credentials)
	}
	// the old site's vhost and database are gone, and a database password never shows up on a command line
	if !h.has("remove " + caddyDir + "/" + mvOld + ".caddy") {
		t.Fatal("old vhost not removed")
	}
	if !strings.Contains(strings.Join(h.stdins, "\n"), "DROP DATABASE IF EXISTS `"+oid+"`") {
		t.Fatal("old database not dropped")
	}
}

func TestMoveRenameRollsBack(t *testing.T) {
	for _, fail := range []string{"core is-installed", "php-fpm8.3 -t", "cp -a /etc/caddy/pages", "search-replace", "--defaults-extra-file", "cp -a " + backupRoot + "/.clone-"} {
		h := newMV("wordpress")
		h.dirs[pageDir(mvOld)] = true
		h.failOn = fail
		_, err := mv(h, mvOld, sites.MoveOp{Op: "rename", To: mvNew})
		if err == nil {
			t.Fatalf("%s: expected an error", fail)
		}
		oid := ident(mvOld)
		if h.has("userdel --remove "+oid) || strings.Contains(strings.Join(h.stdins, "\n"), "DROP DATABASE IF EXISTS `"+oid+"`") {
			t.Fatalf("%s: the old site must stay untouched: %v", fail, h.cmds)
		}
		if _, ok := h.files[caddyDir+"/"+mvOld+".caddy"]; !ok {
			t.Fatalf("%s: old vhost lost", fail)
		}
		if h.users[ident(mvNew)] {
			t.Fatalf("%s: the half-built new site must be removed", fail)
		}
		if _, ok := h.files[caddyDir+"/"+mvNew+".caddy"]; ok {
			t.Fatalf("%s: new vhost left behind", fail)
		}
		if !strings.Contains(err.Error(), "eski site olduğu gibi duruyor") {
			t.Fatalf("%s: unclear error: %v", fail, err)
		}
	}
}

func TestMoveRenameStopsOnBlockerAndKeepsEverything(t *testing.T) {
	h := newMV("wordpress")
	h.extras = true
	res, err := mv(h, mvOld, sites.MoveOp{Op: "rename", To: mvNew})
	if err == nil || len(res.Blockers) == 0 {
		t.Fatalf("expected a blocked rename: %v %+v", err, res)
	}
	if h.has("tar --acls") || h.has("useradd") || h.has("userdel") {
		t.Fatalf("a blocked rename must not do anything: %v", h.cmds)
	}
}

func TestMoveRenameStatic(t *testing.T) {
	h := newMV("static")
	res, err := mv(h, mvOld, sites.MoveOp{Op: "rename", To: mvNew})
	if err != nil {
		t.Fatalf("%v\n%v", err, h.cmds)
	}
	nid := ident(mvNew)
	conf := h.files[caddyDir+"/"+mvNew+".caddy"]
	if !strings.Contains(conf, sitesRoot+"/"+mvNew+"/public") || strings.Contains(conf, mvOld) {
		t.Fatalf("vhost:\n%s", conf)
	}
	if h.files[sitesRoot+"/"+mvNew+"/.bektos-static"] == "" || !h.has("cp -a "+backupRoot+"/.move-"+nid+"/public/. "+sitesRoot+"/"+mvNew+"/public/") {
		t.Fatalf("static site not built: %v", h.cmds)
	}
	cut := h.at("ls -1 /etc/php") // the old site's own teardown may issue generic DROPs
	if cut < 0 {
		cut = len(h.cmds)
	}
	early := strings.Join(h.cmds[:cut], "\n")
	if strings.Contains(early, "mysql") || h.has("wp ") || h.has("php-fpm") {
		t.Fatalf("a static rename touches no database or PHP: %v", h.cmds)
	}
	if h.has("find " + sitesRoot + "/" + mvNew + "/public ! -type f") {
		t.Fatal("own links must be kept on a rename (only imports drop them)")
	}
	if !h.has("userdel --remove "+ident(mvOld)) || res.Backup == "" {
		t.Fatalf("old site not removed or no safety backup: %+v", res)
	}
	// failure: the new site goes, the old stays
	h2 := newMV("static")
	h2.failOn = "caddy validate"
	if _, err := mv(h2, mvOld, sites.MoveOp{Op: "rename", To: mvNew}); err == nil {
		t.Fatal("expected failure")
	}
	if h2.has("userdel --remove "+ident(mvOld)) || h2.users[ident(mvNew)] {
		t.Fatalf("rollback wrong: %v", h2.cmds)
	}
}

func TestMoveRenameRejectsBadInput(t *testing.T) {
	h := newMV("wordpress")
	for _, op := range []sites.MoveOp{
		{Op: "rename", To: "../etc"}, {Op: "rename", To: ""}, {Op: "rename", To: mvOld}, {Op: "rename", To: "www." + mvOld},
		{Op: "rename", To: "a b.com"}, {Op: "nope", To: mvNew}, {Op: "rename", To: mvOld + ".tr"},
	} {
		if _, err := mv(h, mvOld, op); err == nil {
			t.Fatalf("%+v must be rejected", op)
		}
	}
	if h.has("tar --acls") || h.has("useradd") || h.has("userdel") || h.has("install ") {
		t.Fatalf("nothing may change for invalid input: %v", h.cmds)
	}
	if _, err := mv(h, "../x", sites.MoveOp{Op: "rename", To: mvNew}); err == nil {
		t.Fatal("bad source domain accepted")
	}
}

func TestMoveInspect(t *testing.T) {
	h := newMV("wordpress")
	h.listing = "db.sql\nextra-shop.sql\npublic/wp-config.php"
	res, err := mv(h, "", sites.MoveOp{Op: "inspect", From: "kaynak.example.net", Archive: "20240101000000.tar.gz", To: mvNew})
	if err != nil {
		t.Fatal(err)
	}
	if res.Kind != "wordpress" || len(res.Blockers) != 0 || len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "extra") {
		t.Fatalf("%+v", res)
	}
	for listing, want := range map[string]string{
		"public/wp-config.php\npublic/index.php": "yalnız dosyaları",
		"db.sql":                                 "wp-config.php yok",
		"releases/1/app.js\n.env":                "Node/Next.js",
		"notes.txt":                              "tanınan bir site yok",
	} {
		h.listing = listing
		res, err := mv(h, "", sites.MoveOp{Op: "inspect", From: "kaynak.example.net", Archive: "20240101000000.tar.gz"})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Blockers) == 0 || !strings.Contains(strings.Join(res.Blockers, " "), want) {
			t.Fatalf("listing %q: want blocker %q, got %v", listing, want, res.Blockers)
		}
	}
	if _, err := mv(h, "", sites.MoveOp{Op: "inspect", From: "kaynak.example.net", Archive: "../../etc/passwd"}); err == nil {
		t.Fatal("archive name must be validated")
	}
}

func TestMoveImportWordPress(t *testing.T) {
	h := &mvHost{files: map[string]string{}, dirs: map[string]bool{}, modes: map[string]os.FileMode{}, users: map[string]bool{},
		sizeKB: "1", freeKB: "1", listing: "db.sql\npublic/wp-config.php\n$table_prefix = 'x'", siteurl: "https://kaynak.example.net/"}
	h.listing = "db.sql\npublic/wp-config.php"
	h.files[backupRoot+"/kaynak.example.net/20240101000000.tar.gz"] = "x"
	h.files[backupRoot+"/.move-never"] = "x"
	res, err := mv(h, "", sites.MoveOp{Op: "import", From: "kaynak.example.net", Archive: "20240101000000.tar.gz", To: mvNew})
	if err != nil {
		t.Fatalf("%v\n%v", err, h.cmds)
	}
	nid := ident(mvNew)
	if res.Kind != "wordpress" || res.Credentials["login_url"] != "https://"+mvNew+"/wp-admin/" {
		t.Fatalf("%+v", res)
	}
	if !h.has("search-replace https://kaynak.example.net https://"+mvNew) || !h.has("search-replace //kaynak.example.net //"+mvNew) {
		t.Fatalf("the archive's own address must be replaced: %v", h.cmds)
	}
	if h.has("mysqldump") {
		t.Fatal("an import never dumps a local database")
	}
	if !h.has("find " + sitesRoot + "/" + mvNew + "/public ! -type f ! -type d") {
		t.Fatal("links and special files of a foreign archive must be looked for")
	}
	cfg := h.files[sitesRoot+"/"+mvNew+"/public/wp-config.php"]
	if !strings.Contains(cfg, "'DB_NAME', '"+nid+"'") {
		t.Fatalf("wp-config must carry this server's own database login:\n%s", cfg)
	}
	// failure takes the half-built site out
	h2 := &mvHost{files: map[string]string{backupRoot + "/kaynak.example.net/20240101000000.tar.gz": "x"}, dirs: map[string]bool{}, modes: map[string]os.FileMode{}, users: map[string]bool{},
		listing: "db.sql\npublic/wp-config.php", siteurl: "https://kaynak.example.net", failOn: "--defaults-extra-file"}
	if _, err := mv(h2, "", sites.MoveOp{Op: "import", From: "kaynak.example.net", Archive: "20240101000000.tar.gz", To: mvNew}); err == nil {
		t.Fatal("expected failure")
	}
	if h2.users[nid] || !h2.has("userdel --remove "+nid) {
		t.Fatalf("half-built site left behind: %v", h2.cmds)
	}
}

func TestMoveImportSameDomainAndRefusals(t *testing.T) {
	h := newMV("wordpress")
	h.listing = "db.sql\npublic/wp-config.php"
	h.siteurl = "https://" + mvNew
	h.files[backupRoot+"/"+mvNew+"/20240101000000.tar.gz"] = "x"
	// the same address on a new server: nothing to replace
	if _, err := mv(h, "", sites.MoveOp{Op: "import", From: mvNew, Archive: "20240101000000.tar.gz", To: mvNew}); err != nil {
		t.Fatalf("%v\n%v", err, h.cmds)
	}
	if h.has("search-replace") {
		t.Fatal("same address: no search-replace")
	}
	// an address already used here is refused before anything is created
	h = newMV("wordpress")
	h.users[ident(mvNew)] = true
	if res, err := mv(h, "", sites.MoveOp{Op: "import", From: mvNew, Archive: "20240101000000.tar.gz", To: mvNew}); err == nil || len(res.Blockers) == 0 || h.has("useradd") {
		t.Fatalf("expected refusal: %v %+v", err, res)
	}
	// prefix hazard: the archive's own address is a prefix of the new one
	h = newMV("wordpress")
	h.listing = "db.sql\npublic/wp-config.php"
	h.siteurl = "https://kaynak.com"
	if _, err := mv(h, "", sites.MoveOp{Op: "import", From: "baska.example.net", Archive: "20240101000000.tar.gz", To: "kaynak.com.tr"}); err == nil || !h.has("userdel --remove "+ident("kaynak.com.tr")) {
		t.Fatalf("a rewrite that eats its own output must be refused and undone: %v %v", err, h.cmds)
	}
}

func TestMoveImportStatic(t *testing.T) {
	h := newMV("static")
	h.listing = "public/index.html\npublic/a/b.css"
	h.files[backupRoot+"/kaynak.example.net/20240101000000.tar.gz"] = "x"
	res, err := mv(h, "", sites.MoveOp{Op: "import", From: "kaynak.example.net", Archive: "20240101000000.tar.gz", To: mvNew})
	if err != nil {
		t.Fatalf("%v\n%v", err, h.cmds)
	}
	if res.Kind != "static" || !h.has("tar --no-same-owner -xzf") || !h.has("find "+sitesRoot+"/"+mvNew+"/public ! -type f ! -type d") {
		t.Fatalf("foreign archive must be unpacked without its owners and stripped of links: %v", h.cmds)
	}
	if !strings.Contains(h.files[caddyDir+"/"+mvNew+".caddy"], sitesRoot+"/"+mvNew+"/public") {
		t.Fatal("vhost missing")
	}
}
