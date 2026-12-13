package agent

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// unitHost is a memHost that can also list /etc/systemd/system from its files.
type unitHost struct{ *memHost }

func (h unitHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "ls" && len(args) == 2 && args[1] == "/etc/systemd/system" {
		h.cmds = append(h.cmds, name+" "+strings.Join(args, " "))
		var out []string
		for p := range h.files {
			if rest, ok := strings.CutPrefix(p, "/etc/systemd/system/"); ok && !strings.Contains(rest, "/") {
				out = append(out, rest)
			}
		}
		sort.Strings(out)
		return strings.Join(out, "\n"), nil
	}
	return h.memHost.Run(ctx, stdin, name, args...)
}

const staticVhost = "ornek.com {\n\troot * /srv/sites/ornek.com/public\n\tfile_server\n}\n"

func staticSiteHost() (*Linux, unitHost) {
	h := unitHost{newMem(map[string]string{
		"/srv/sites/ornek.com/.bektos-static": "static\n",
		"/etc/caddy/sites/ornek.com.caddy":    staticVhost,
	})}
	return &Linux{H: h}, h
}

// A static site's tenant plants public/wp-config.php: the kind stays static and the admin can still suspend it.
func TestSiteKindStaticIgnoresForgedWPConfig(t *testing.T) {
	l, h := staticSiteHost()
	h.files["/srv/sites/ornek.com/public/wp-config.php"] = "tenant"
	k, err := l.siteKind(context.Background(), "/srv/sites/ornek.com")
	if err != nil || k != "static" {
		t.Fatalf("kind=%q err=%v: a tenant file turned a static site into something else", k, err)
	}
	if _, err := l.Ext(suspendOp("suspend.on")); err != nil {
		t.Fatalf("suspension of a static site blocked by a forged wp-config.php: %v", err)
	}
	if !l.isSuspended(context.Background(), "ornek.com") {
		t.Fatal("site not suspended")
	}
}

// The kind is stored root-side, so the tenant removing or adding files afterwards changes nothing.
func TestSiteKindWordPressStaysAfterConfigDeleted(t *testing.T) {
	l, h := wpSite()
	uh := unitHost{h}
	l.H = uh
	home := "/srv/sites/ornek.com"
	if k, err := l.siteKind(context.Background(), home); err != nil || k != "wordpress" {
		t.Fatalf("kind=%q err=%v", k, err)
	}
	if strings.TrimSpace(h.files[siteKindPath("ornek.com")]) != "wordpress" {
		t.Fatalf("kind not saved: %q", h.files[siteKindPath("ornek.com")])
	}
	delete(h.files, home+"/public/wp-config.php")
	h.files[home+"/.bektos-static"] = "static\n"
	if k, err := l.siteKind(context.Background(), home); err != nil || k != "wordpress" {
		t.Fatalf("kind=%q err=%v: tenant file changes altered the kind", k, err)
	}
	if _, err := l.Ext(suspendOp("suspend.on")); err != nil {
		t.Fatalf("suspension failed: %v", err)
	}
}

// Even before anything is saved: a PHP pool (root-owned) means the tenant cannot make the site static or an app.
func TestSiteKindPHPPoolBeatsTenantMarkers(t *testing.T) {
	l, h := wpSite()
	l.H = unitHost{h}
	home := "/srv/sites/ornek.com"
	delete(h.files, home+"/public/wp-config.php")
	h.files[home+"/.bektos-static"] = "static\n"
	h.files[home+"/releases/1/x"] = "x"
	if k, err := l.siteKind(context.Background(), home); err == nil {
		t.Fatalf("kind=%q: the tenant's markers decided the kind of a PHP site", k)
	}
}

// An app (root-owned systemd unit) cannot be turned into a WordPress site by a planted wp-config.php.
func TestSiteKindAppIgnoresForgedWPConfig(t *testing.T) {
	id := ident("ornek.com")
	h := unitHost{newMem(map[string]string{
		"/srv/sites/ornek.com/releases/1/app.js":    "x",
		"/srv/sites/ornek.com/public/wp-config.php": "tenant",
		"/etc/systemd/system/" + unitName(id):       "[Service]",
		"/etc/caddy/sites/ornek.com.caddy":          "ornek.com {\n\treverse_proxy 127.0.0.1:3000\n}\n",
	})}
	l := &Linux{H: h}
	if k, err := l.siteKind(context.Background(), "/srv/sites/ornek.com"); err != nil || k != "app" {
		t.Fatalf("kind=%q err=%v", k, err)
	}
}

// The root-owned state file is authoritative.
func TestSiteKindStateFileWins(t *testing.T) {
	l, h := staticSiteHost()
	h.files["/srv/sites/ornek.com/public/wp-config.php"] = "tenant"
	h.files[siteKindPath("ornek.com")] = "static\n"
	h.files["/etc/caddy/sites/ornek.com.caddy"] = "garbage"
	if k, err := l.siteKind(context.Background(), "/srv/sites/ornek.com"); err != nil || k != "static" {
		t.Fatalf("kind=%q err=%v", k, err)
	}
}

// Provisioning records the kind; deleting the site removes it (a new site with the same name must not inherit it).
func TestSiteKindRecordedAndForgotten(t *testing.T) {
	h := newFake()
	l := &Linux{H: h}
	if _, err := l.provisionStatic(sites.Request{Domain: "ornek.com", Kind: "static"}); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(h.files[siteKindPath("ornek.com")]) != "static" || h.modes[siteKindPath("ornek.com")] != 0o600 {
		t.Fatalf("kind not recorded: %q", h.files[siteKindPath("ornek.com")])
	}
	if err := l.Deprovision("ornek.com"); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range h.removed {
		if r == siteKindPath("ornek.com") {
			found = true
		}
	}
	if !found {
		t.Fatal("state file not removed on deprovision")
	}
}
