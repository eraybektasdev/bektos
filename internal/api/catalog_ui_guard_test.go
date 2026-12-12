package api

import (
	"os"
	"strings"
	"testing"
)

// Uygulama kataloğu ekranı: kayıt defterinde kayıtlı, yalnızca yönetici kurar, istemci adres/özet göndermez,
// parola yalnız sonuç penceresinde görünür, çeviriler tam.
func TestAppCatalogScreenGuards(t *testing.T) {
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
	scr := read("../../web/app/screens/app_catalog.js")
	has("app_catalog.js", scr, `api("/catalog")`, `"/catalog/" + app.id + "/install"`, `const canInstall = me.role === "admin"`, `{canInstall ?`,
		`blocked(a)`, `a.fit.blockers`, `HOST_RE.test(d)`, `yalnızca bir kez gösterilir`, `h.reload()`, `h.open(`, `Modal`)
	// istemci yalnızca alan adı ve doğrulanmış seçenekleri gönderir
	for _, bad := range []string{`body.url`, `body.sha256`, `body.package`, `body.command`, "confirm(", "prompt("} {
		if strings.Contains(scr, bad) {
			t.Errorf("app_catalog.js: %s kullanılmamalı", bad)
		}
	}
	has("index.js", read("../../web/app/screens/index.js"), `import AppCatalog from "./app_catalog"`, `app_catalog: {`, `icon: I.Package`, `Component: AppCatalog`)
	has("icons.tsx", read("../../web/components/ingot/shell/icons.tsx"), `export const Package =`)
	has("page.js", read("../../web/app/page.js"), `php: "PHP uygulaması"`)
	en := read("../../web/app/en.json")
	has("en.json", en, `"Uygulama kataloğu": "App catalog"`, `"Bu sunucuya uygun"`, `"Kaynak ve gereksinimler"`, `"PHP sitesi"`, `"Kendi sunucunuzda dosya senkronizasyonu, paylaşım, takvim ve kişiler."`)
}

// Katalogdan kurulan "php" sitesinde API'nin reddettiği işlemler (yedek, dosya yöneticisi, zamanlı görev, kaynak
// sınırı, askıya alma) ne site sayfasında ne site listesi menüsünde görünür.
func TestPHPSiteHidesUnsupportedTiles(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Skip("web kaynağı yok")
		}
		return string(b)
	}
	sp := read("../../web/app/sitepage.js")
	for _, w := range []string{
		`const phpApp = site.kind === "php"`,
		`phpApp ? Promise.resolve([]) : g("/sites/" + site.id + "/backups")`,
		`...(phpApp ? [] : [{ id: "backups"`,
		`{!phpApp && <Card title="Son yedek">`,
		`<Tile hidden={phpApp} title="Yedekler"`,
		`<Tile hidden={phpApp} title="Dosya yöneticisi" desc="Dosyalarınız`,
		`<Tile hidden={phpApp} title="Dosya yöneticisi" desc="Tarayıcıdan`,
		`<Tile hidden={phpApp} title="Zamanlı görevler"`,
		`hidden={site.kind === "static" || phpApp} title="Kaynak limitleri"`,
		`<Tile hidden={!canEdit || phpApp} keep title={susp ?`,
	} {
		if !strings.Contains(sp, w) {
			t.Errorf("sitepage.js: %q eksik", w)
		}
	}
	pg := read("../../web/app/page.js")
	for _, w := range []string{
		`const phpApp = (s) => s.kind === "php"`,
		`onClick: () => openBackups(s), hidden: phpApp(s) }`,
		`setPage("file_manager"); }, hidden: phpApp(s) }`,
		`onClick: () => crOpen(s), hidden: s.kind === "static" || phpApp(s) }`,
		`onClick: () => lmOpen(s), hidden: s.kind === "static" || phpApp(s) }`,
		`s.status === "suspended" || phpApp(s) }`,
	} {
		if !strings.Contains(pg, w) {
			t.Errorf("page.js: %q eksik", w)
		}
	}
	if en := read("../../web/app/en.json"); !strings.Contains(en, `"Bu PHP uygulamasında panel yedeği, dosya yöneticisi`) {
		t.Error("en.json: php site notu çevirisi eksik")
	}
}
