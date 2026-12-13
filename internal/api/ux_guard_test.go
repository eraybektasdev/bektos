package api

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Arayüz genel davranışları: 401'de giriş ekranına dönüş, modal pencereler (yerel confirm/prompt yok),
// adres tabanlı yönlendirme, ayarlar sekmeleri, mobil menü ve benzersiz menü simgeleri.
func TestUXGuards(t *testing.T) {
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
	client := read("../../web/app/apiclient.js")
	has("apiclient.js", client, `res.status === 401 && !AUTH_PATHS.has(path)`, `new Set(["/login", "/setup"])`, `onSessionExpired`, `export async function apiFetch`)
	pg := read("../../web/app/page.js")
	has("page.js", pg, `onSessionExpired(`, `expired: true`, `cancelDialogs()`, // oturum düşünce giriş ekranı
		`parseHash(location.hash)`, `window.addEventListener("hashchange"`, `history.replaceState`, // adres tabanlı yönlendirme
		`<DialogHost />`, `<Tabs label="Ayar bölümleri"`, `MySessionCards`, `tab={sub} onTab={setSub}`)
	if regexp.MustCompile(`await fetch\(|[^.\w]fetch\("/api`).MatchString(pg) {
		t.Error("page.js: ham fetch kullanılmış; apiFetch (401 denetimi) kullanın")
	}
	dlg := read("../../web/app/dialogs.js")
	has("dialogs.js", dlg, `export const confirmDialog`, `export const promptDialog`, `export const choiceDialog`, `role={d.danger ? "alertdialog" : "dialog"}`, `e.key === "Escape"`)
	shell := read("../../web/components/ingot/shell/kit.tsx")
	has("kit.tsx", shell, `useNarrow`, `ig-scrim`, `aria-controls="ig-sidebar"`, `position: "fixed", ...pos`, `loading = false`, `pageSize = 15`)
	css := read("../../web/components/ingot/shell/shell.css")
	has("shell.css", css, `.ig-sidebar[data-open="true"]`, `.ig-overlay-top`, `.ig-dialog-msg`, `100dvh`)
	if strings.Contains(read("../../web/app/globals.css"), "min-height:460px") {
		t.Error("globals.css: tablo min-height:460px kalıntısı (satır menüsü artık fixed konumlanıyor)")
	}
	// Yerel pencere yasağı (i18n.js üçüncü taraf sarmalayıcısı hariç).
	native := regexp.MustCompile(`(^|[^\w.$])(confirm|prompt|alert)\(`)
	filepath.Walk("../../web/app", func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || !strings.HasSuffix(p, ".js") || strings.HasSuffix(p, "i18n.js") {
			return nil
		}
		for i, l := range strings.Split(read(p), "\n") {
			if k := strings.Index(l, "//"); k >= 0 && !strings.Contains(l[:k], `"`) {
				l = l[:k]
			}
			if native.MatchString(l) {
				t.Errorf("%s:%d: yerel confirm/prompt/alert; dialogs.js kullanın", p, i+1)
			}
		}
		return nil
	})
	// Menü simgeleri benzersiz: page.js menüsü + ekran kayıt defteri.
	idx := read("../../web/app/screens/index.js")
	nav := pg[strings.Index(pg, "const nav0 = ["):strings.Index(pg, "Object.entries(SCREENS)")]
	seen := map[string]string{}
	re := regexp.MustCompile(`id: "(\w+)"[^}]*?icon: I\.(\w+)`)
	items := re.FindAllStringSubmatch(nav, -1)
	items = append(items, regexp.MustCompile(`(?m)^\s{2}(\w+): \{[^\n]*?icon: I\.(\w+)`).FindAllStringSubmatch(idx, -1)...)
	if len(items) < 20 {
		t.Fatalf("menü öğeleri okunamadı: %d", len(items))
	}
	for _, m := range items {
		if prev, dup := seen[m[2]]; dup {
			t.Errorf("menü simgesi yinelenmiş: %s (%s ve %s)", m[2], prev, m[1])
		}
		seen[m[2]] = m[1]
	}
	// Çeviriler.
	en := read("../../web/app/en.json")
	for _, k := range []string{`"Emin misiniz?"`, `"Oturumunuz sona erdi ya da başka yerden kapatıldı. Devam etmek için yeniden giriş yapın; kaldığınız sayfaya döneceksiniz."`,
		`"API ve entegrasyon"`, `"Menüyü kapat"`, `"Kaldır ve verileri sil"`} {
		if !strings.Contains(en, k) {
			t.Errorf("en.json: %s çevirisi eksik", k)
		}
	}
}
