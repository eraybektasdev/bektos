package api

import (
	"encoding/json"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// trSim, web/app/i18n.js'teki tr() mantığını taklit eder: kırpılmış metin tam eşleşirse çevrilir, aksi halde 8+
// karakterlik parçalar uzundan kısaya değiştirilir. (Birim kuralları burada gerekmez.)
func trSim(en map[string]string, text string) string {
	un := strings.NewReplacer(`\n`, "\n", `\"`, `"`, `\\`, `\`)
	exact := map[string]string{}
	var frags []string
	for k, v := range en {
		k, v = un.Replace(k), un.Replace(v)
		exact[k] = v
		if len([]rune(strings.TrimSpace(k))) >= 8 {
			frags = append(frags, k)
		}
	}
	sort.SliceStable(frags, func(i, j int) bool { return len([]rune(frags[i])) > len([]rune(frags[j])) })
	core := strings.TrimSpace(text)
	if v, ok := exact[core]; ok {
		return strings.Replace(text, core, v, 1)
	}
	out := text
	for _, k := range frags {
		if strings.Contains(out, k) {
			out = strings.ReplaceAll(out, k, exact[k])
		}
	}
	return out
}

// Bayi ekranı İngilizcede yarım Türkçe kalmamalı; beyaz etiket panel adı çeviri katmanından geçmemeli.
func TestResellerScreenI18n(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Skip("web kaynağı yok")
		}
		return string(b)
	}
	var en map[string]string
	if err := json.Unmarshal([]byte(read("../../web/app/en.json")), &en); err != nil {
		t.Fatal(err)
	}
	scr := read("../../web/app/screens/resellers.js")
	// ekranın ürettiği metin düğümleri (ad/rakam örnek değerle); kaynakta aynen bulunmalı ki ekran değişince test bayatlamasın
	turkish := regexp.MustCompile(`[çğıöşüÇĞİÖŞÜ]|\b(silinsin|silindi|dolu|uygun|trafik|müşteri|hesap|dosya|yedek)`)
	for src, sample := range map[string]string{
		`": bayi hesabı kalıcı olarak silinsin mi? Müşterisi ya da sitesi varsa silinmez."`: "bayi-a: bayi hesabı kalıcı olarak silinsin mi? Müşterisi ya da sitesi varsa silinmez.",
		`": müşteri hesabı ve oturumları silinsin mi? Siteleri sizde kalır."`:               "ali: müşteri hesabı ve oturumları silinsin mi? Siteleri sizde kalır.",
		`": hesap silindi."`:                             "ali: hesap silindi.",
		`"Disk (site dosyaları + yedekler)"`:             "Disk (site dosyaları + yedekler)",
		`{"dolu"}`:                                       "dolu",
		`<Pill tone="pos">uygun</Pill>`:                  "uygun",
		`sites: "site sayısı"`:                           "site sayısı",
		`clients: "müşteri sayısı"`:                      "müşteri sayısı",
		`traffic: "trafik"`:                              "trafik",
		`{"site sayısı"}{": " + (c.sites || []).length}`: "site sayısı",
		`Siteler ({det.sites.length})`:                   "Siteler (",
		`Müşteriler ({det.clients.length})`:              "Müşteriler (",
		`" bayisi oluşturuldu."`:                         "ali bayisi oluşturuldu.",
		`" müşterisi oluşturuldu."`:                      "ali müşterisi oluşturuldu.",
		`": kota ve marka kaydedildi."`:                  "ali: kota ve marka kaydedildi.",
		`"Kota ve marka: "`:                              "Kota ve marka: ali",
		`"Siteleri ata: "`:                               "Siteleri ata: ali",
	} {
		if !strings.Contains(scr, src) {
			t.Errorf("resellers.js: %s bulunamadı (metin değiştiyse bu testi ve en.json'ı güncelleyin)", src)
			continue
		}
		if got := trSim(en, sample); turkish.MatchString(got) {
			t.Errorf("İngilizcede Türkçe kaldı: %q -> %q", sample, got)
		}
	}
	// beyaz etiket: marka adı ve üst çubuktaki çalışma alanı adı çevrilmez (i18n.js data-no-i18n'i atlar)
	kit := read("../../web/components/ingot/shell/kit.tsx")
	for _, want := range []string{`<span className="ig-brand ig-hide-c" data-no-i18n translate="no">`, `<span data-no-i18n translate="no">{workspace}</span>`} {
		if !strings.Contains(kit, want) {
			t.Errorf("kit.tsx: %q eksik (panel adı çeviriden geçer)", want)
		}
	}
	if i18n := read("../../web/app/i18n.js"); !strings.Contains(i18n, `[data-no-i18n]`) {
		t.Error("i18n.js: data-no-i18n işaretli öğeler atlanmalı")
	}
}
