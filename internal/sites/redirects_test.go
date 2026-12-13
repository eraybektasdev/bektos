package sites

import (
	"strings"
	"testing"
)

func TestApplyRedirectMatchesCaddyRules(t *testing.T) {
	rs := []RedirectRule{
		{From: "/eski", To: "/yeni", Code: 301},
		{From: "/blog", To: "https://haber.example.com/arsiv", Code: 302, Prefix: true},
		{From: "/blog/2020", To: "/arsiv/2020", Code: 301, Prefix: true, KeepRest: true},
		{From: "/docs", To: "/kilavuz/", Code: 301, Prefix: true, KeepRest: true},
	}
	for _, c := range []struct{ path, to string }{
		{"/eski", "/yeni"}, {"/ESKI", "/yeni"}, {"/eski/", ""}, {"/eskix", ""},
		{"/blog", "https://haber.example.com/arsiv"}, {"/blog/x/y", "https://haber.example.com/arsiv"}, {"/blogger", ""},
		{"/blog/2020", "/arsiv/2020"}, {"/blog/2020/05/yazi", "/arsiv/2020/05/yazi"}, {"/blog/2020x", "https://haber.example.com/arsiv"},
		{"/docs", "/kilavuz"}, {"/docs/a/b", "/kilavuz/a/b"}, {"/docs//evil.com", ""}, {"/docs/a b", ""}, {"/docs/%0d%0a", ""}, {"/docs/..%2f", ""},
	} {
		to, _, ok := ApplyRedirect(rs, c.path)
		if (c.to == "") == ok || to != c.to {
			t.Errorf("%q -> %q (ok=%v), beklenen %q", c.path, to, ok, c.to)
		}
	}
	// the carried rest can never produce a protocol-relative target
	for _, p := range []string{"/docs//evil.com", "/docs///evil.com/x", "/docs/\\evil.com"} {
		if to, _, ok := ApplyRedirect(rs, p); ok && strings.HasPrefix(to, "//") {
			t.Errorf("%q açık yönlendirmeye yol açıyor: %s", p, to)
		}
	}
}

func TestMaintenanceNormalizeAndRender(t *testing.T) {
	m, err := NormMaintenance(Maintenance{})
	if err != nil || m.Title == "" || m.Message == "" || m.Style != "light" || m.RetryAfter != DefaultRetryAfter || len(m.Allow) != 0 {
		t.Fatalf("varsayılanlar: %+v %v", m, err)
	}
	m, err = NormMaintenance(Maintenance{Title: " <script>alert(1)</script> ", Message: "a\r\nb 'c' \"d\" &", Allow: []string{"1.2.3.4", " ", "::ffff:1.2.3.4", "10.9.8.7/8", "2001:db8::1"}})
	if err != nil || len(m.Allow) != 3 || m.Allow[0] != "1.2.3.4" || m.Allow[1] != "10.0.0.0/8" {
		t.Fatalf("%+v %v", m, err)
	}
	page := RenderMaintenancePage(m)
	if strings.Contains(page, "<script>") || !strings.Contains(page, "&lt;script&gt;") || strings.Contains(page, "'c'") || strings.ContainsAny(page, "{}`") {
		t.Fatalf("kaçırma/yasak karakter: %s", page)
	}
	if !strings.Contains(page, "<p style=") || strings.Count(page, "<p style=") != 2 {
		t.Fatalf("ileti satırları ayrı paragraf olmalı: %s", page)
	}
	for _, bad := range []Maintenance{{Title: "a{b"}, {Message: "}"}, {Message: "`"}, {Title: "a\nb"}, {Message: "a\x00b"}, {Style: "x"}, {RetryAfter: 59}, {RetryAfter: 86401},
		{Allow: []string{"1.2.3.4/33"}}, {Allow: []string{"fe80::1%eth0"}}, {Allow: []string{"1.2.3.4 5.6.7.8"}}, {Allow: make([]string, MaxMaintAllow+1)}, {Title: strings.Repeat("ü", MaxMaintTitle+1)}} {
		if _, err := NormMaintenance(bad); err == nil {
			t.Errorf("kabul edildi: %+v", bad)
		}
	}
	for _, c := range ErrorPageCodes {
		p := DefaultErrorPage(c)
		if !strings.Contains(p, "<h1") || ValidateErrorPageHTML(p) != nil {
			t.Errorf("%d varsayılan sayfası geçersiz", c)
		}
	}
	if DefaultErrorPage(418) != "" || ValidErrorCode(418) || !ValidErrorCode(503) {
		t.Error("durum kodu kümesi")
	}
}
