package api

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// Müşteri güvenlik duvarı sayfasını açamaz (safePage "sites"e düşürür);
// bu yüzden günlük ekranındaki yönlendirme düğmesi müşteriye gösterilmemeli.
func TestLogsAllFirewallButtonHiddenForClient(t *testing.T) {
	b, err := os.ReadFile("../../web/app/screens/logs_all.js")
	if err != nil {
		t.Skip("web kaynağı yok")
	}
	re := regexp.MustCompile(`\{!client && <button[^\n]*h\.goto\("firewall"\)`)
	if !re.Match(b) {
		t.Fatal("logs_all.js: firewall düğmesi !client ile korunmalı")
	}
}

// Site özeti: müşteri /system/usage çağıramaz, toplu işlem yalnızca görünen satırlara uygulanır.
func TestSitesOverviewGuards(t *testing.T) {
	b, err := os.ReadFile("../../web/app/screens/sites_overview.js")
	if err != nil {
		t.Skip("web kaynağı yok")
	}
	src := string(b)
	for _, want := range []string{`client ? Promise.resolve()`, `visIds.has(String(s.id))`, `onView={onView}`, `setConfirm("backup")`, `setConfirm("resume")`, `RUNNING.set(RUNNING.p, null)`} {
		if !regexp.MustCompile(regexp.QuoteMeta(want)).MatchString(src) {
			t.Fatalf("sites_overview.js: %q eksik", want)
		}
	}
}

// Zamanlı görevler: görevi olmayan siteler satır olarak görünür, hata satırında çıktı eylemi yok, yazma yalnızca yönetici.
func TestCronAllGuards(t *testing.T) {
	b, err := os.ReadFile("../../web/app/screens/cron_all.js")
	if err != nil {
		t.Skip("web kaynağı yok")
	}
	src := string(b)
	for _, want := range []string{`kind: "none"`, `r.kind === "load" || r.kind === "err"`, `Zamanlı görev destekleyen site yok`, `hidden: !admin`, `{admin && <Btn kind="primary"`} {
		if !regexp.MustCompile(regexp.QuoteMeta(want)).MatchString(src) {
			t.Errorf("cron_all.js: %q yok", want)
		}
	}
}

// PHP yöneticisi: sayı alanları doğrulanır (60s -> hata, sessiz 0 yok), yenileme veriyi silmez,
// eski okuma yanıtı yeni yazmanın üstüne binmez, hata metinleri çevrilmiş olur.
func TestPhpAllGuards(t *testing.T) {
	b, err := os.ReadFile("../../web/app/screens/php_all.js")
	if err != nil {
		t.Skip("web kaynağı yok")
	}
	src := string(b)
	for _, want := range []string{`/^\d+$/.test(v)`, `wrote.current[s.id]`, `(wrote.current[s.id] || 0) < my`} {
		if !regexp.MustCompile(regexp.QuoteMeta(want)).MatchString(src) {
			t.Fatalf("php_all.js: %q eksik", want)
		}
	}
	if regexp.MustCompile(`setData\(\{\}\)`).MatchString(src) {
		t.Fatal("php_all.js: load veriyi silmemeli")
	}
	if regexp.MustCompile(`Number\(v\)\s*\|\|\s*0`).MatchString(src) {
		t.Fatal("php_all.js: sayı alanı sessizce 0'a düşmemeli")
	}
	en, err := os.ReadFile("../../web/app/en.json")
	if err == nil {
		for _, k := range []string{`"hata"`, `"için yalnızca tam sayı girin (örn. 60)"`} {
			if !regexp.MustCompile(regexp.QuoteMeta(k)).Match(en) {
				t.Fatalf("en.json: %s çevirisi eksik", k)
			}
		}
	}
}

// SFTP ve Git ekranı: KEY_RE sunucudaki NormalizePublicKey ile uyumlu kalmalı; yayın ilerleme/yenileme korumaları yerinde olmalı.
func TestDeployAccessGuards(t *testing.T) {
	b, err := os.ReadFile("../../web/app/screens/deploy_access.js")
	if err != nil {
		t.Skip("web kaynağı yok")
	}
	src := string(b)
	for _, want := range []string{`.length >= 40`, `h.sftp(s, () => loadOne(s))`, `h.hook(s, () => loadOne(s))`, `if (busy) return;`, `Yayınlanıyor`, `loadOne(s);`, `canWrite && !susp(s) && ready`, `gitable = (s) => s.kind === "nextjs" || s.kind === "node"`} {
		if !strings.Contains(src, want) {
			t.Fatalf("deploy_access.js: %q eksik", want)
		}
	}
	m := regexp.MustCompile(`const KEY_RE = /(.+)/;`).FindStringSubmatch(src)
	if m == nil {
		t.Fatal("KEY_RE bulunamadı")
	}
	re, err := regexp.Compile(m[1])
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("A", 68)
	for _, k := range []string{
		"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIabcdefghijklmnopqrstuvwxyz0123 user@host",
		"ssh-rsa " + long + "==",
		"ecdsa-sha2-nistp256 " + long,
		"ssh-ed25519 " + long + " ",
		"command=\"x\" ssh-ed25519 " + long,
		"ssh-dss " + long,
		"ssh-ed25519 " + long + "\nssh-rsa " + long,
		"ssh-ed25519 kisa",
		"ssh-ed25519",
	} {
		k = strings.TrimSpace(k)
		f := strings.Fields(k)
		jsOK := re.MatchString(k) && len(f) > 1 && len(f[1]) >= 40
		_, e := sites.NormalizePublicKey(k)
		if jsOK && e != nil {
			t.Errorf("arayüz kabul ediyor, sunucu reddediyor: %q (%v)", k, e)
		}
		if !jsOK && e == nil {
			t.Errorf("arayüz reddediyor, sunucu kabul ediyor: %q", k)
		}
	}
}

func TestMentionsDomain(t *testing.T) {
	for _, c := range []struct {
		t    string
		want bool
	}{
		{"a.com yedek alındı", true}, {"site a.com.", true}, {"data.com yedek", false},
		{"extra.com", false}, {"mail.a.com ayarı", false}, {"a.com.tr", false}, {"x=a.com;", true},
	} {
		if got := mentionsDomain(c.t, "a.com"); got != c.want {
			t.Errorf("%q: %v", c.t, got)
		}
	}
}

func TestLogsAllGuards(t *testing.T) {
	b, err := os.ReadFile("../../web/app/screens/logs_all.js")
	if err != nil {
		t.Skip("web kaynağı yok")
	}
	src := string(b)
	for _, want := range []string{`/audit?domain=`, `siteRef`, `lines.map((x) => x.t).join`, `lines.slice(-MAX_LINES)`} {
		if !strings.Contains(src, want) {
			t.Errorf("logs_all.js: %q yok", want)
		}
	}
	if strings.Contains(src, `.includes(d))`) {
		t.Error("logs_all.js: istemci tarafı alt dizgi süzmesi kalmış")
	}
}

// Dosyalar ve disk: /system/usage müşteriye 403 verdiği için ekran müşteriye açılmaz,
// site seçimi yarış durumuna karşı sayaçla korunur, yenilemede tablo boşalmaz, çeviriler vardır.
func TestFilesDiskGuards(t *testing.T) {
	b, err := os.ReadFile("../../web/app/screens/files_disk.js")
	if err != nil {
		t.Skip("web kaynağı yok")
	}
	src := string(b)
	for _, want := range []string{`pgen.current === my`, `share(r) ?? -1`} {
		if !strings.Contains(src, want) {
			t.Errorf("files_disk.js: %q yok", want)
		}
	}
	if strings.Contains(src, "setUsage(undefined);\n    try") {
		t.Error("files_disk.js: yenilemede usage sıfırlanmamalı")
	}
	idx, _ := os.ReadFile("../../web/app/screens/index.js")
	if !regexp.MustCompile(`files_disk:[^\n]*roles: \["viewer"\]`).Match(idx) {
		t.Error("files_disk müşteriye açılmamalı")
	}
	en, _ := os.ReadFile("../../web/app/en.json")
	for _, k := range []string{`"var":`, `"Kullanım okunamadı":`, `"Dosyalar okunamadı":`} {
		if !strings.Contains(string(en), k) {
			t.Errorf("en.json: %s yok", k)
		}
	}
}

// DNS kayıt düzenleyici: yazma yalnızca yönetici, toplu uygulama yalnızca güncel önizlemeden sonra ve onaylı,
// silme/yönlendirme onay penceresiyle; site ekranında DNS göstergesi var.
func TestDnsRecordsGuards(t *testing.T) {
	b, err := os.ReadFile("../../web/app/screens/dns_records.js")
	if err != nil {
		t.Skip("web kaynağı yok")
	}
	src := string(b)
	for _, want := range []string{`hidden: !admin`, `...(admin ? [{ id: "bulk"`, `!previewFresh`, `dry_run: true`, `setConfirmBulk(true)`, `kind="danger"`, `/dns-check`, `!dns?.server_ip`, `chkGen.current === my`, `recGen.current === my`} {
		if !strings.Contains(src, want) {
			t.Errorf("dns_records.js: %q eksik", want)
		}
	}
	idx, err := os.ReadFile("../../web/app/screens/index.js")
	if err != nil || !strings.Contains(string(idx), "dns_records:") {
		t.Error("dns_records ekranı kayıt defterinde yok")
	}
	sp, err := os.ReadFile("../../web/app/sitepage.js")
	if err != nil || !strings.Contains(string(sp), `"/dns-check"`) || !strings.Contains(string(sp), "dcOk.id") && !strings.Contains(string(sp), "dc.id === site.id") {
		t.Error("sitepage.js: DNS göstergesi (dns-check, eski yanıt koruması) eksik")
	}
}
