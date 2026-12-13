package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// E-posta yönetimi ekranı: kayıt defterinde kayıtlı, kullandığı her API yolu gerçekten var, yazma düğmeleri yalnız yöneticiye açık,
// parola bir kez gösterilir ve kapanışta silinir, yerel pencere yok, çeviriler tam.
func TestMailManagerScreenGuards(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Skip("web kaynağı yok")
		}
		return string(b)
	}
	scr := read("../../web/app/screens/mail_manager.js")
	for _, w := range []string{`const canWrite = me.role === "admin"`, `{canWrite && <>`, `setCred(null)`, `confirmDialog(`, `promptDialog(`, `chkGen.current === my`, `gen.current !== my`,
		`export const quotaError`, `export const destsError`, `/mail/boxes/quota`, `/mail/boxes/reset`, `/mail/forwards`, `/mail/autoresponders`, `/mail/check/`, `/mail/usage`} {
		if !strings.Contains(scr, w) {
			t.Errorf("mail_manager.js: %q eksik", w)
		}
	}
	for _, l := range strings.Split(scr, "\n") {
		if strings.Contains(l, " confirm(") || strings.Contains(l, " prompt(") || strings.Contains(l, "window.confirm") || strings.Contains(l, "alert(") {
			t.Errorf("yerel pencere: %s", l)
		}
	}
	if strings.Contains(scr, "localStorage") || strings.Contains(scr, "sessionStorage") {
		t.Error("parola/veri tarayıcı depolamasına yazılmamalı")
	}
	idx := read("../../web/app/screens/index.js")
	for _, w := range []string{`import MailManager from "./mail_manager"`, `mail_manager: {`, `Component: MailManager`, `label: "E-posta yönetimi"`, `after: "mail"`} {
		if !strings.Contains(idx, w) {
			t.Errorf("index.js: %q eksik", w)
		}
	}

	// ekranın çağırdığı her yol OpenAPI'de (yani gerçekten kayıtlı)
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, sites.DryRun{}).Handler()
	var doc struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(do(t, h, "GET", "/api/v1/openapi.json", "", nil).Body.Bytes(), &doc); err != nil || len(doc.Paths) == 0 {
		t.Fatal("openapi okunamadı", err)
	}
	re := regexp.MustCompile(`api\("(/mail[A-Za-z0-9/_-]*)"(?:, "([A-Z]+)")?`)
	found := 0
	for _, m := range re.FindAllStringSubmatch(scr, -1) {
		found++
		ok := false
		for p, ms := range doc.Paths {
			if p == "/api/v1"+m[1] || (strings.HasSuffix(m[1], "/") && strings.HasPrefix(p, "/api/v1"+m[1])) {
				if m[2] == "" || ms[strings.ToLower(m[2])] != nil {
					ok = true
				}
			}
		}
		if !ok {
			t.Errorf("ekran var olmayan uç çağırıyor: %s %s", m[2], m[1])
		}
	}
	if found < 8 {
		t.Errorf("ekrandaki API çağrıları okunamadı: %d", found)
	}

	en := read("../../web/app/en.json")
	for _, k := range []string{`"E-posta yönetimi": "Email management"`, `"Parolayı sıfırla": "Reset password"`, `"Otomatik yanıt": "Auto reply"`} {
		if !strings.Contains(en, k) {
			t.Errorf("en.json: %s eksik", k)
		}
	}
}
