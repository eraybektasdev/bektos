package api

import (
	"os"
	"regexp"
	"testing"
)

// Tarama raporu arayüzü: bağlantılar yalnızca http(s), HTML basılmaz, toplu tarama sınırlı ve durdurulabilir,
// yazma düğmeleri canScan ile korunur, ekran sayfalara bağlı ve çeviriler var.
func TestScanReportUIGuards(t *testing.T) {
	b, err := os.ReadFile("../../web/app/screens/scan_report.js")
	if err != nil {
		t.Skip("web kaynağı yok")
	}
	src := string(b)
	for _, want := range []string{
		`/^https?:\/\//i.test(u)`, `rel="noopener noreferrer"`, `BULK_LIMIT`, `cancel.current = true`, `confirmDialog(list.length`,
		`canScan ? <Btn`, `{canScan && <Btn`, `/security/scans`, `catch (e) { out = `, `isStale`,
	} {
		if !regexp.MustCompile(regexp.QuoteMeta(want)).MatchString(src) {
			t.Errorf("scan_report.js: %q eksik", want)
		}
	}
	if regexp.MustCompile(`dangerouslySetInnerHTML`).MatchString(src) {
		t.Error("scan_report.js: HTML basılmamalı")
	}
	for f, want := range map[string]string{
		"../../web/app/page.js":     `<ScanCenter ui={ui} api={api} sites={sites} canScan={me.role === "admin"}`,
		"../../web/app/sitepage.js": `<SiteScanPanel ui={ui} api={api} site={site}`,
	} {
		p, err := os.ReadFile(f)
		if err != nil {
			t.Skip("web kaynağı yok")
		}
		if !regexp.MustCompile(regexp.QuoteMeta(want)).Match(p) {
			t.Errorf("%s: %q yok", f, want)
		}
	}
	if en, err := os.ReadFile("../../web/app/en.json"); err == nil {
		for _, k := range []string{`"Tarama merkezi"`, `"Tüm siteleri tara"`, `"gün önce"`, `"taranmadı"`} {
			if !regexp.MustCompile(regexp.QuoteMeta(k)).Match(en) {
				t.Errorf("en.json: %s çevirisi eksik", k)
			}
		}
	}
}
