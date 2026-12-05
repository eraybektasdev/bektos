package vuln

import (
	"strings"
	"testing"
)

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0", "1.0.0", 0}, {"2.10", "2.9", 1}, {"1.2.3", "1.2.10", -1}, {"6.4.1", "6.4.1", 0},
		{"1.0-beta", "1.0", -1}, {"1.0rc1", "1.0beta2", 1}, {"1.0", "1.0.1", -1},
		{"1.0pl1", "1.0", 1}, {"5.9.10", "5.10", -1}, {"1.0-alpha", "1.0-beta", -1},
	}
	for _, c := range cases {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("Compare(%q,%q)=%d, beklenen %d", c.a, c.b, got, c.want)
		}
		if got := Compare(c.b, c.a); got != -c.want {
			t.Errorf("simetri: Compare(%q,%q)=%d", c.b, c.a, got)
		}
	}
}

// Fixture follows the documented range structure of the feed; the real feed must be
// verified against a live API key.
const fixture = `{
 "r1": {"id":"r1","title":"SQLi in Foo","cve":"CVE-2026-1","cvss":{"score":9.8,"rating":"Critical"},
   "software":[{"type":"plugin","slug":"foo","affected_versions":{"* - 2.5.0":{"from_version":"*","from_inclusive":true,"to_version":"2.5.0","to_inclusive":true}},"patched_versions":["2.5.1"]}]},
 "r2": {"id":"r2","title":"XSS in Foo 3.x","cvss":{"score":5.4,"rating":"Medium"},
   "software":[{"type":"plugin","slug":"foo","affected_versions":{"3.0.0 - 3.2.0":{"from_version":"3.0.0","from_inclusive":true,"to_version":"3.2.0","to_inclusive":false}}}]},
 "r3": {"id":"r3","title":"Core thing","software":[{"type":"core","slug":"wordpress","affected_versions":{"x":{"from_version":"6.0","from_inclusive":true,"to_version":"6.4.2","to_inclusive":true}}}]}
}`

func TestMatch(t *testing.T) {
	idx, err := ParseFeed(strings.NewReader(fixture))
	if err != nil || idx.Count != 3 {
		t.Fatalf("parse: %v count=%d", err, idx.Count)
	}
	ids := func(es []Entry) string {
		s := ""
		for _, e := range es {
			s += e.ID + ","
		}
		return s
	}
	cases := []struct{ typ, slug, ver, want string }{
		{"plugin", "foo", "2.5.0", "r1,"}, // upper bound inclusive
		{"plugin", "foo", "2.5.1", ""},    // patched
		{"plugin", "foo", "3.0.0", "r2,"}, // lower bound inclusive
		{"plugin", "foo", "3.2.0", ""},    // upper bound exclusive
		{"plugin", "FOO", "1.0", "r1,"},   // case-insensitive, open lower bound
		{"plugin", "bar", "1.0", ""},      // unknown slug
		{"core", "wordpress", "6.4.2", "r3,"},
		{"core", "wordpress", "6.5", ""},
		{"plugin", "foo", "", ""}, // unknown version never matches
	}
	for _, c := range cases {
		if got := ids(idx.Match(c.typ, c.slug, c.ver)); got != c.want {
			t.Errorf("%s/%s@%s: %q, beklenen %q", c.typ, c.slug, c.ver, got, c.want)
		}
	}
	e := idx.Match("plugin", "foo", "2.0")[0]
	if e.CVSS != 9.8 || e.Rating != "critical" || e.CVE != "CVE-2026-1" || len(e.Patched) != 1 {
		t.Errorf("alanlar hatalı: %+v", e)
	}
}

func TestParseFeedRejectsGarbage(t *testing.T) {
	for _, s := range []string{"", "[]", "<html>", "{}"} {
		if _, err := ParseFeed(strings.NewReader(s)); err == nil {
			t.Errorf("%q reddedilmeliydi", s)
		}
	}
}
