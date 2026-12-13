package api

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Kullanıcı erişimi ekranları: yalnızca yönetici (roles: []), kendini kilitleme düğmeleri gizli, çeviriler tam.
func TestUserAccessScreenGuards(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Skip("web kaynağı yok")
		}
		return string(b)
	}
	idx := read("../../web/app/screens/index.js")
	if !regexp.MustCompile(`user_access: \{[^\n]*roles: \[\][^\n]*Component: UserAccess`).MatchString(idx) {
		t.Fatal("index.js: user_access yalnızca yönetici olmalı (roles: [])")
	}
	if !regexp.MustCompile(`my_sessions: \{[^\n]*roles: \["viewer", "client"\][^\n]*Component: MySessions`).MatchString(idx) {
		t.Fatal("index.js: my_sessions her rol için kayıtlı olmalı")
	}
	pg := read("../../web/app/page.js")
	if !strings.Contains(pg, `(!SCREENS[n.id] || (n.roles || []).includes("viewer"))`) {
		t.Fatal("page.js: izleyicinin menüsü kayıt defterindeki rollere uymalı (yönetici ekranı izleyiciye görünmesin)")
	}
	ua := read("../../web/app/screens/user_access.js")
	for _, want := range []string{
		`hidden: u.disabled || isSelf(u) || lastAdmin(u)`, // askıya al: kendine ve son yöneticiye gösterilmez
		`disabled={isSelf(edit.u) || lastAdmin(edit.u)}`,  // rol seçici kilitli
		`Kendi parolanızı Ayarlar bölümünden`,             // kendi parolası için ayrı akış
		`Parola sıfırlanınca kullanıcının tüm açık oturumları kapanır`,
		`kind="danger" disabled={busy} onClick={doSuspend}`, // askıya alma onay penceresi
	} {
		if !strings.Contains(ua, want) {
			t.Errorf("user_access.js: %q eksik", want)
		}
	}
	parts := read("../../web/app/screens/account_parts.js")
	for _, want := range []string{`!s.current && <Btn`, `confirmDialog(`} {
		if !strings.Contains(parts, want) {
			t.Errorf("account_parts.js: %q eksik", want)
		}
	}
	en := read("../../web/app/en.json")
	for _, k := range []string{`"Kullanıcı erişimi"`, `"Oturumlarım"`, `"Giriş geçmişi"`, `"Hesabı askıya al:"`,
		`"son yönetici düşürülemez"`, `"hesabınız askıya alınmış; yöneticinizle görüşün"`, `"bu sizin geçerli oturumunuz; sonlandırmak için çıkış yapın"`,
		`"kendi hesabınızı askıya alamazsınız"`, `"Yanlış parola"`} {
		if !strings.Contains(en, k) {
			t.Errorf("en.json: %s çevirisi eksik", k)
		}
	}
}
