package api

import (
	"os"
	"strings"
	"testing"
)

// WordPress Toolkit ekranı: kayıt defterinde kayıtlı, yazma işlemleri izleyiciye/askıdaki siteye kapalı, tehlikeli işlemler
// alan adı onayı ister, arama-değiştirme önizlemesiz uygulanamaz, parola yalnızca bir kez gösterilir, çeviriler tam.
func TestWPToolkitScreenGuards(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Skip("web kaynağı yok")
		}
		return string(b)
	}
	has := func(name, src string, wants ...string) {
		t.Helper()
		for _, w := range wants {
			if !strings.Contains(src, w) {
				t.Errorf("%s: %q eksik", name, w)
			}
		}
	}
	scr := read("../../web/app/screens/wp_toolkit.js")
	has("wp_toolkit.js", scr, `export const openWpToolkitFor`, `me.role !== "viewer"`, `site?.status === "suspended"`, `const ro = !canWrite || susp`,
		`s.kind === "wordpress"`, `base + "/update-policy"`, `"/wp/update-policy"`, `base + "/search?type="`, `base + "/install"`, `base + "/users"`,
		`/password"`, `/role"`, `base + "/searchreplace"`, `dry_run: true`, `prev.key !== pairKey`, `confirm_domain: typed`, `withDomainConfirm`,
		`{ confirm }`, `expect: "major"`, `SLUG_RE`, `my = ++gen.current`, `gen.current === my`, `setCred(null)`, `confirmDialog(`, `promptDialog(`)
	for _, l := range strings.Split(scr, "\n") {
		if strings.Contains(l, " confirm(") || strings.Contains(l, " prompt(") || strings.Contains(l, "window.confirm") {
			t.Errorf("yerel pencere: %s", l)
		}
	}
	// parola yalnızca bir durumda tutulur ve günlüğe/depoya yazılmaz
	for _, bad := range []string{"localStorage", "sessionStorage", "console.log"} {
		if strings.Contains(scr, bad) {
			t.Errorf("wp_toolkit.js %s kullanıyor", bad)
		}
	}
	idx := read("../../web/app/screens/index.js")
	has("index.js", idx, `import WpToolkit from "./wp_toolkit"`, `wp_toolkit: {`, `Component: WpToolkit`, `icon: I.Layers`)
	has("icons.tsx", read("../../web/components/ingot/shell/icons.tsx"), `export const Layers = `)
	has("sitepage.js", read("../../web/app/sitepage.js"), `openWpToolkitFor(site.id); h.goto("wp_toolkit")`)
	has("notifications.js", read("../../web/app/screens/notifications.js"), `"wp_update"`)
	en := read("../../web/app/en.json")
	has("en.json", en, `"Eklenti ve tema kur": "Install plugins and themes"`, `"Arama-değiştirme": "Search-replace"`, `"Güncelleme politikası": "Update policy"`,
		`"WordPress kullanıcıları": "WordPress users"`, `"WordPress güncellemesi": "WordPress update"`, `"Politikayı kaydet": "Save policy"`)
}
