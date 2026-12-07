package api

import (
	"os"
	"strings"
	"testing"
)

// PHP sürümü kurma/kaldırma bölümü: yalnız yönetici görür, her işlem yazılan sözcükle onaylanır (sunucunun beklediği
// confirm: php<sürüm> / ondrej), iş sürerken yoklanır ve ekrandan çıkınca yoklama durur, yerel pencere kullanılmaz, çeviriler tam.
func TestPHPInstallScreenGuards(t *testing.T) {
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
	scr := read("../../web/app/screens/php_install.js")
	has("php_install.js", scr, `"/system/php"`, `"/system/php/status"`, `"/system/php/install"`, `"/system/php/remove"`, `"/system/php/repo"`,
		`const word = "php" + v.version`, `expect: word`, `expect: "ondrej"`, `confirm: typed`, `promptDialog(`,
		`setInterval(`, `clearInterval(t)`, `alive.current`, `disabled={busy || running}`, `v.can_install`, `v.can_remove`, `data.repo.ubuntu`)
	for _, l := range strings.Split(scr, "\n") {
		if strings.Contains(l, " confirm(") || strings.Contains(l, " prompt(") || strings.Contains(l, "window.confirm") {
			t.Errorf("yerel pencere: %s", l)
		}
	}
	all := read("../../web/app/screens/php_all.js")
	has("php_all.js", all, `import PhpVersions from "./php_install"`, `{me.role === "admin" && <PhpVersions ui={ui} api={api} onChanged={load} />}`)
	en := read("../../web/app/en.json")
	has("en.json", en, `"PHP sürümü kur / kaldır": "Install / remove PHP version"`, `"Depoyu etkinleştir": "Enable the repository"`, `"PHP sürümünü kur"`, `"PHP sürümünü kaldır"`)
}
