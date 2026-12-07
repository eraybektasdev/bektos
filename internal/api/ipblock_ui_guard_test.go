package api

import (
	"os"
	"strings"
	"testing"
)

// IP engeli ekranı: kayıt defterinde kayıtlı, yazma işlemleri izleyiciye/askıdaki siteye kapalı, tehlikeli işlemler alan adı
// onayı ister (sunucunun confirm_domain yanıtı modalla sorulur), günlükler ekranında "IP engelle" kısayolu var, çeviriler tam.
func TestIPBlockScreenGuards(t *testing.T) {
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
	scr := read("../../web/app/screens/ipblock.js")
	has("ipblock.js", scr, `me.role !== "viewer"`, `site?.status === "suspended"`, `const ro = !canWrite || susp`, `confirm_domain`, `expect: site.domain`,
		`"/sites/" + sid + "/ipblock"`, `/hotlink`, `/mode`, `export async function blockIpDialog`, `export const openIpBlockFor`, `withDomainConfirm`,
		`confirmDialog(`, `my = ++gen.current`, `gen.current === my`)
	idx := read("../../web/app/screens/index.js")
	has("index.js", idx, `import IpBlock from "./ipblock"`, `ipblock: {`, `Component: IpBlock`)
	logs := read("../../web/app/screens/logs_all.js")
	has("logs_all.js", logs, `import { blockIpDialog, openIpBlockFor } from "./ipblock"`, `const canBlock = me.role !== "viewer" && site && site.status !== "suspended"`,
		`{canBlock && ip.trim() &&`, `{canBlock && <Btn kind="danger"`, `Bu IP'yi engelle`)
	has("sitepage.js", read("../../web/app/sitepage.js"), `openIpBlockFor(site.id); h.goto("ipblock")`)
	en := read("../../web/app/en.json")
	has("en.json", en, `"IP engeli ve hotlink": "IP blocking and hotlink"`, `"Bu IP'yi engelle": "Block this IP"`, `"Hotlink koruması": "Hotlink protection"`, `"En çok istek yapan IP adresleri"`)
	if strings.Contains(scr, "confirm(") || strings.Contains(scr, "prompt(") {
		// dialogs.js'in confirmDialog/promptDialog adları bu desene uymaz; yerel pencere kullanılmamalı
		for _, l := range strings.Split(scr, "\n") {
			if strings.Contains(l, " confirm(") || strings.Contains(l, " prompt(") || strings.Contains(l, "window.confirm") {
				t.Errorf("yerel pencere: %s", l)
			}
		}
	}
}
