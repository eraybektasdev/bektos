package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

func extPlug(l *Linux, kind, act, slug string) (sites.ExtResult, error) {
	return l.Ext(sites.ExtOp{Op: "wp." + kind, Domain: "ornek.com", Str: map[string]string{"action": act, "slug": slug}})
}

// `wp plugin update` used to run bare: no backup, no load check, no rollback (the HTTP check in the handler only ran for
// "activate"), so an update that broke the site was reported as a green step.
func TestExtWPUpdateIsGuardedByBackupAndRestore(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "public eval echo", err: true})
	_, err := extPlug(l, "plugin", "update", "akismet")
	if err == nil || !strings.Contains(err.Error(), "geri yüklendi") {
		t.Fatalf("geri yükleme bekleniyordu: %v", err)
	}
	dump, upd, chk, restore := idx(h.fakeHost, "mysqldump"), idx(h.fakeHost, "plugin update akismet"), idx(h.fakeHost, "eval echo 'bektos-ok';"), idx(h.fakeHost, "tar --acls --no-same-owner -xzf")
	if dump < 0 || upd < dump || chk < upd || restore < chk {
		t.Fatalf("sıra yanlış yedek=%d güncelle=%d denetim=%d geri=%d\n%v", dump, upd, chk, restore, h.cmds)
	}
}

func TestExtWPThemeUpdateOnlyTouchesThatTheme(t *testing.T) {
	l, h := newWPK()
	if _, err := extPlug(l, "theme", "update", "astra"); err != nil {
		t.Fatal(err)
	}
	if !h.has("theme update astra") || h.has("plugin update") || h.has("theme update --all") {
		t.Fatalf("%v", h.cmds)
	}
}

// flipHTTP answers the first status probe with 200 and every later one with 500.
type flipHTTP struct {
	*wpkHost
	n int
}

func (f *flipHTTP) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "curl" && strings.Contains(strings.Join(args, " "), "http_code") {
		f.cmds = append(f.cmds, "curl http_code")
		f.n++
		if f.n == 1 {
			return "200", nil
		}
		return "500", nil
	}
	return f.wpkHost.Run(ctx, stdin, name, args...)
}

func TestExtWPThemeActivateBreaksSiteReactivatesPreviousTheme(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "theme list --status=active", out: "twentytwentyfour"}, wpkRule{sub: "public eval echo", err: true})
	_, err := extPlug(l, "theme", "activate", "broken-theme")
	if err == nil || !strings.Contains(err.Error(), "geri alındı") || strings.Contains(err.Error(), "ALINAMADI") {
		t.Fatalf("%v", err)
	}
	if h.has("theme deactivate") {
		t.Fatal("temalar devre dışı bırakılamaz: önceki tema etkinleştirilmeli")
	}
	on, back := idx(h.fakeHost, "theme activate broken-theme"), idx(h.fakeHost, "theme activate twentytwentyfour")
	if on < 0 || back < on {
		t.Fatalf("önceki tema geri etkinleştirilmeli: %v", h.cmds)
	}
}

func TestExtWPThemeActivateRollbackFailureIsReportedHonestly(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "theme list --status=active", out: "twentytwentyfour"}, wpkRule{sub: "theme activate twentytwentyfour", err: true}, wpkRule{sub: "public eval echo", err: true})
	_, err := extPlug(l, "theme", "activate", "broken-theme")
	if err == nil || !strings.Contains(err.Error(), "geri ALINAMADI") || strings.Contains(err.Error(), "geri alındı") {
		t.Fatalf("başarısız geri alma 'geri alındı' denmemeli: %v", err)
	}
	_ = h
	// previous theme unknown: also not claimed as rolled back
	l, _ = newWPK(wpkRule{sub: "public eval echo", err: true})
	if _, err := extPlug(l, "theme", "activate", "broken-theme"); err == nil || !strings.Contains(err.Error(), "geri ALINAMADI") {
		t.Fatalf("%v", err)
	}
}

func TestExtWPPluginActivateFatalErrorWith200IsCaughtByLoadCheck(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "public eval echo", err: true})
	_, err := extPlug(l, "plugin", "activate", "bad-plugin")
	if err == nil || !strings.Contains(err.Error(), "geri alındı") || !h.has("plugin deactivate bad-plugin") {
		t.Fatalf("HTTP 200 dönen hata sayfası da yüklenebilirlik denetimiyle yakalanmalı: %v %v", err, h.cmds)
	}
}

func TestExtWPPluginActivateHTTPErrorRollsBack(t *testing.T) {
	l0, h0 := newWPK()
	f := &flipHTTP{wpkHost: h0}
	l := &Linux{H: f}
	_ = l0
	_, err := extPlug(l, "plugin", "activate", "bad-plugin")
	if err == nil || !strings.Contains(err.Error(), "HTTP 500") || !h0.has("plugin deactivate bad-plugin") {
		t.Fatalf("%v %v", err, h0.cmds)
	}
}

func TestExtWPPluginActivateHealthyKeepsIt(t *testing.T) {
	l, h := newWPK()
	if _, err := extPlug(l, "plugin", "activate", "akismet"); err != nil || h.has("deactivate") {
		t.Fatalf("%v %v", err, h.cmds)
	}
}
