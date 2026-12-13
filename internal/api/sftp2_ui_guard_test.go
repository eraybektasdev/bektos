package api

import (
	"os"
	"strings"
	"testing"
)

// Dosya yöneticisi ve SFTP hesapları ekranları: kayıt defterinde kayıtlı, yazma işlemleri izleyiciye/askıdaki siteye kapalı,
// yıkıcı işlemler onay ister (çöp kutusuna taşıma, kalıcı silme: alan adı, hesap silme: hesap adı), eski sürükleme çekmecesi
// kalmadı, çeviriler tam.
func TestFileManagerAndSftpAccountsScreenGuards(t *testing.T) {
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
	noNative := func(name, src string) {
		t.Helper()
		for _, l := range strings.Split(src, "\n") {
			if strings.Contains(l, " confirm(") || strings.Contains(l, " prompt(") || strings.Contains(l, "window.confirm") || strings.Contains(l, "window.prompt") {
				t.Errorf("%s: yerel pencere: %s", name, l)
			}
		}
	}

	fm := read("../../web/app/screens/file_manager.js")
	has("file_manager.js", fm, `export const openFileManagerFor`, `me.role !== "viewer"`, `"/sites/" + sid + "/files`,
		`/zip"`, `/unzip"`, `/chmod"`, `/trash/restore"`, `/trash`, `confirm_domain`, `expect: site.domain`, `overwrite = true`,
		`confirmDialog(`, `choiceDialog(`, `promptDialog(`, `my = ++gen.current`, `gen.current === my`, `tgen.current === my`,
		`nextjs`, `export const chmodError`, `const toTrash`)
	if !strings.Contains(fm, `kind: "danger"`) && !strings.Contains(fm, `kind="danger"`) {
		t.Error("file_manager.js: tehlikeli işlem düğmesi yok")
	}
	noNative("file_manager.js", fm)

	sa := read("../../web/app/screens/sftp_accounts.js")
	has("sftp_accounts.js", sa, `export const openSftpAccountsFor`, `me.role !== "viewer"`, `site?.status === "suspended"`, `/sftp/accounts`,
		`"?confirm=" + encodeURIComponent`, `expect: a.name`, `/password"`, `/key"`, `setSecret(null)`, `my = ++gen.current`, `gen.current === my`,
		`data.ssh_installed`, `export const nameError`, `export const dirError`, `export const keyError`)
	noNative("sftp_accounts.js", sa)

	idx := read("../../web/app/screens/index.js")
	has("index.js", idx, `import FileManager from "./file_manager"`, `file_manager: {`, `Component: FileManager`,
		`import SftpAccounts from "./sftp_accounts"`, `sftp_accounts: {`, `Component: SftpAccounts`)

	page := read("../../web/app/page.js")
	has("page.js", page, `import { openFileManagerFor } from "./screens/file_manager"`, `openFileManagerFor(s.id); setPage("file_manager")`)
	for _, gone := range []string{"fmUrl", "fmOpen", "setFm("} {
		if strings.Contains(page, gone) {
			t.Errorf("page.js: eski dosya yöneticisi çekmecesi kalıntısı: %s", gone)
		}
	}
	sp := read("../../web/app/sitepage.js")
	has("sitepage.js", sp, `openSftpAccountsFor(site.id); h.goto("sftp_accounts")`)
	if strings.Contains(sp, `hidden={!wp && site.kind !== "static"} title="Dosya yöneticisi"`) || strings.Contains(sp, `title="Dosya yöneticisi" hidden={!wp && site.kind !== "static"}`) {
		t.Error("sitepage.js: dosya yöneticisi Node/Next sitelerinde gizli kalmış")
	}
	has("notifications.js", read("../../web/app/screens/notifications.js"), `["sftp_quota"`)

	en := read("../../web/app/en.json")
	has("en.json", en, `"SFTP hesapları": "SFTP accounts"`, `"Çöp kutusu": "Trash"`, `"Zip'le": "Zip"`, `"İzinler": "Permissions"`,
		`"Çöp kutusunu boşalt": "Empty the trash"`, `"Hesap ekle": "Add account"`, `"SFTP kotası": "SFTP quota"`)
}
