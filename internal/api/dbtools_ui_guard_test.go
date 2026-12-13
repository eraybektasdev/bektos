package api

import (
	"os"
	"strings"
	"testing"
)

// Veritabanı araçları ekranı: kayıt defterinde kayıtlı, yazma işlemleri izleyiciye/askıdaki siteye kapalı, yıkıcı işlemler
// (onarım, içe aktarma, uzak erişimi açma/kaldırma) alan adı/adres/"mariadb" yazdırarak onaylanır, parola yalnız bir kez gösterilir,
// sunucu anahtarı yalnız yöneticide görünür, çeviriler tam.
func TestDBToolsScreenGuards(t *testing.T) {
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
	scr := read("../../web/app/screens/db_tools.js")
	has("db_tools.js", scr, `me.role !== "viewer"`, `site?.status === "suspended"`, `const ro = !canWrite || susp`, `const admin = me.role === "admin"`,
		`expect: site.domain`, `expect: "mariadb"`, `expect: e.address`, `confirm_domain`, `/db/tables`, `/maintain`, `/privileges`, `/dump/download`, `/uploads`, `/import`, `/remote`, `/system/db-remote`,
		`export const openDbToolsFor`, `my = ++gen.current`, `gen.current === my`, `setCred(null)`, `{admin ? `, `me.role === "viewer" ?`, `choiceDialog(`, `promptDialog(`)
	// the one-time password lives in state only: never in storage, never in the address
	for _, bad := range []string{"localStorage", "sessionStorage", "location.hash"} {
		if strings.Contains(scr, bad) {
			t.Errorf("db_tools.js: %s kullanılmamalı (parola)", bad)
		}
	}
	idx := read("../../web/app/screens/index.js")
	has("index.js", idx, `import DbTools from "./db_tools"`, `db_tools: {`, `Component: DbTools`)
	has("sitepage.js", read("../../web/app/sitepage.js"), `openDbToolsFor(site.id); h.goto("db_tools")`)
	en := read("../../web/app/en.json")
	has("en.json", en, `"Veritabanı araçları": "Database tools"`, `"Tablolar ve bakım"`, `"Uzaktan erişim"`, `"Kullanıcı yetkileri"`, `"Döküm indir / yükle"`, `"Uzak veritabanı hesabı"`)
	api := read("../../web/app/apiclient.js")
	has("apiclient.js", api, `e.steps = data.steps`)
	for _, l := range strings.Split(scr, "\n") {
		if strings.Contains(l, " confirm(") || strings.Contains(l, " prompt(") || strings.Contains(l, "window.confirm") {
			t.Errorf("yerel pencere: %s", l)
		}
	}
}
