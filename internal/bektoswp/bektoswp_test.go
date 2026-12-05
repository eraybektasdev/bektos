package bektoswp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/bektos/bektos/internal/vuln"
)

func TestParseConstraints(t *testing.T) {
	r, err := ParseConstraints(">=1.0.0 <2.5.1")
	if err != nil || r.From != "1.0.0" || !r.FromInc || r.To != "2.5.1" || r.ToInc {
		t.Fatalf("%+v %v", r, err)
	}
	if r, _ := ParseConstraints("=3.1"); r.From != "3.1" || r.To != "3.1" || !r.FromInc || !r.ToInc {
		t.Fatalf("exact: %+v", r)
	}
	if r, _ := ParseConstraints("<=4.0"); r.From != "" || r.To != "4.0" || !r.ToInc {
		t.Fatalf("upper only: %+v", r)
	}
	for _, bad := range []string{"", "1.0", ">=1.0 <2 <3", "<$(x)", ">= 1.0"} {
		if _, err := ParseConstraints(bad); err == nil {
			t.Errorf("%q reddedilmeliydi", bad)
		}
	}
}

func TestAdvisoryValidation(t *testing.T) {
	good := `{"id":"BWP-2026-0001","title":"t","type":"plugin","slug":"foo","affected":"<2.0","severity":"high"}`
	cases := map[string]bool{
		good: true,
		`{"id":"x","title":"t","type":"plugin","slug":"foo","affected":"<2.0"}`:                               false, // bad id
		`{"id":"BWP-2026-0001","title":"t","type":"plugin","slug":"../x","affected":"<2.0"}`:                  false, // bad slug
		`{"id":"BWP-2026-0001","title":"t","type":"plugin","slug":"foo","affected":"<2.0","severity":"huge"}`: false,
		`{"id":"BWP-2026-0001","title":"","type":"plugin","slug":"foo","affected":"<2.0"}`:                    false,
		`{"id":"BWP-2026-0001","title":"t","type":"other","slug":"foo","affected":"<2.0"}`:                    false,
	}
	for js, ok := range cases {
		fsys := fstest.MapFS{"a.json": {Data: []byte(js)}}
		_, err := LoadAdvisories(fsys, ".")
		if (err == nil) != ok {
			t.Errorf("%s -> err=%v, beklenen ok=%v", js, err, ok)
		}
	}
	dup := fstest.MapFS{"a.json": {Data: []byte(good)}, "b.json": {Data: []byte(good)}}
	if _, err := LoadAdvisories(dup, "."); err == nil {
		t.Error("yinelenen id reddedilmeliydi")
	}
	// the embedded example must always be valid
	if _, err := LoadAdvisories(embeddedAdvisories, "advisories"); err != nil {
		t.Fatalf("gömülü kayıtlar geçersiz: %v", err)
	}
}

const nvdPlugins = `{"totalResults":4,"vulnerabilities":[
 {"cve":{"id":"CVE-2026-1001","descriptions":[{"lang":"en","value":"SQL injection in Contact Form 7 plugin"}],
   "metrics":{"cvssMetricV31":[{"cvssData":{"baseScore":9.8,"baseSeverity":"CRITICAL"}}]},
   "configurations":[{"nodes":[{"cpeMatch":[{"vulnerable":true,"criteria":"cpe:2.3:a:vendor:contact_form_7_plugin:*:*:*:*:*:wordpress:*:*","versionEndExcluding":"5.9"}]}]}]}},
 {"cve":{"id":"CVE-2026-1002","descriptions":[{"lang":"en","value":"XSS in Blue Memories theme"}],
   "metrics":{"cvssMetricV2":[{"baseSeverity":"MEDIUM","cvssData":{"baseScore":4.3}}]},
   "configurations":[{"nodes":[{"cpeMatch":[{"vulnerable":true,"criteria":"cpe:2.3:a:xuyiyang:blue_memories_theme:1.5:*:*:*:*:wordpress:*:*"}]}]}]}},
 {"cve":{"id":"CVE-2026-1003","descriptions":[{"lang":"en","value":"Not WordPress"}],
   "configurations":[{"nodes":[{"cpeMatch":[{"vulnerable":true,"criteria":"cpe:2.3:a:vendor:thing:1.0:*:*:*:*:node.js:*:*"}]}]}]}},
 {"cve":{"id":"CVE-2026-1004","descriptions":[{"lang":"en","value":"Only runs-on node, not vulnerable"}],
   "configurations":[{"nodes":[{"cpeMatch":[{"vulnerable":false,"criteria":"cpe:2.3:a:vendor:other:1.0:*:*:*:*:wordpress:*:*"}]}]}]}}
]}`

const nvdCore = `{"totalResults":2,"vulnerabilities":[
 {"cve":{"id":"CVE-2007-0001","descriptions":[{"lang":"en","value":"Ancient core CVE recorded as all versions"}],
   "configurations":[{"nodes":[{"cpeMatch":[{"vulnerable":true,"criteria":"cpe:2.3:a:wordpress:wordpress:*:*:*:*:*:*:*:*"}]}]}]}},
 {"cve":{"id":"CVE-2026-2001","descriptions":[{"lang":"en","value":"WordPress core flaw"}],
   "metrics":{"cvssMetricV31":[{"cvssData":{"baseScore":7.5,"baseSeverity":"HIGH"}}]},
   "configurations":[{"nodes":[{"cpeMatch":[{"vulnerable":true,"criteria":"cpe:2.3:a:wordpress:wordpress:*:*:*:*:*:*:*:*","versionStartIncluding":"6.0","versionEndExcluding":"6.4.3"}]}]}]}}
]}`

func fakeNVD() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Query().Get("virtualMatchString"), "wordpress:wordpress") {
			_, _ = w.Write([]byte(nvdCore))
			return
		}
		_, _ = w.Write([]byte(nvdPlugins))
	}))
}

func TestBuildEndToEnd(t *testing.T) {
	srv := fakeNVD()
	defer srv.Close()
	feed, err := Build(context.Background(), Options{NVDBase: srv.URL, Delay: 1})
	if err != nil {
		t.Fatal(err)
	}
	n, by := feed.Stats()
	if by["nvd"] != 3 || by["community"] != 1 || n != 4 {
		t.Fatalf("kayıt dağılımı hatalı: %v", by)
	}
	path := filepath.Join(t.TempDir(), "feed.json")
	if err := feed.Write(path); err != nil {
		t.Fatal(err)
	}
	idx, err := vuln.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ids := func(es []vuln.Entry) string {
		var s []string
		for _, e := range es {
			s = append(s, e.ID)
		}
		return strings.Join(s, ",")
	}
	cases := []struct{ typ, slug, ver, want string }{
		{"plugin", "contact-form-7", "5.8", "CVE-2026-1001"}, // suffix "_plugin" stripped from NVD name
		{"plugin", "contact-form-7", "5.9", ""},              // fixed in 5.9
		{"plugin", "contact-form-7-plugin", "5.0", "CVE-2026-1001"},
		{"theme", "blue-memories", "1.5", "CVE-2026-1002"}, // exact version
		{"theme", "blue-memories", "1.6", ""},
		{"core", "wordpress", "6.4.2", "CVE-2026-2001"},
		{"core", "wordpress", "5.9", ""}, // below the start version
		{"core", "wordpress", "6.4.3", ""},
		{"core", "wordpress", "7.1.5", ""},                                 // unbounded "all versions" core CVE must not match current releases
		{"plugin", "bektoswp-example-plugin", "1.1.0", "BWP-EXAMPLE-0001"}, // community advisory
		{"plugin", "bektoswp-example-plugin", "1.2.0", ""},
		{"plugin", "thing", "1.0", ""}, // non-WordPress CPE ignored
		{"plugin", "other", "1.0", ""}, // not vulnerable
	}
	for _, c := range cases {
		if got := ids(idx.Match(c.typ, c.slug, c.ver)); got != c.want {
			t.Errorf("%s/%s@%s: %q, beklenen %q", c.typ, c.slug, c.ver, got, c.want)
		}
	}
	e := idx.Match("plugin", "contact-form-7", "5.0")[0]
	if e.CVSS != 9.8 || e.Rating != "critical" {
		t.Errorf("CVSS hatalı: %+v", e)
	}
	if e := idx.Match("theme", "blue-memories", "1.5")[0]; e.Rating != "medium" || e.CVSS != 4.3 {
		t.Errorf("CVSS v2 hatalı: %+v", e)
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), `"source":"nvd"`) {
		t.Error("kaynak alanı yazılmalı")
	}
}

func TestNVDRetriesAfterRateLimit(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(403)
			return
		}
		_, _ = w.Write([]byte(`{"totalResults":0,"vulnerabilities":[]}`))
	}))
	defer srv.Close()
	n := &NVD{Base: srv.URL} // Delay 0 -> no real waiting in tests
	if _, err := n.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls < 2 {
		t.Errorf("403 sonrası tekrar denenmeliydi (çağrı=%d)", calls)
	}
}
