package sites

import (
	"strings"
	"testing"
)

func TestNormHostName(t *testing.T) {
	ok := []struct{ kind, in, want string }{
		{HostSubdomain, "Blog.Ornek.com", "blog.ornek.com"}, {HostSubdomain, "a.b.ornek.com", "a.b.ornek.com"},
		{HostParked, "park.org", "park.org"}, {HostAddon, "Ek-Site.net", "ek-site.net"}, {HostParked, "ornek.com.tr", "ornek.com.tr"},
	}
	for _, c := range ok {
		if got, err := NormHostName("ornek.com", c.kind, c.in); err != nil || got != c.want {
			t.Errorf("%s %q: %q %v", c.kind, c.in, got, err)
		}
	}
	bad := []struct{ kind, in string }{
		{HostSubdomain, "ornek.com"}, {HostSubdomain, "www.ornek.com"}, {HostSubdomain, "x.baska.org"}, {HostSubdomain, "xornek.com"},
		{HostParked, "blog.ornek.com"}, {HostAddon, "www.ornek.com"}, {HostAddon, "ornek.com"}, {"x", "a.ornek.com"},
		{HostSubdomain, ""}, {HostSubdomain, "a b.ornek.com"}, {HostSubdomain, "a{x}.ornek.com"}, {HostParked, "localhost"}, {HostParked, "10.0.0.1"},
		{HostParked, "park.org/x"}, {HostParked, "park.org:8080"}, {HostParked, "*.park.org"}, {HostParked, strings.Repeat("a", 64) + ".org"},
	}
	for _, c := range bad {
		if got, err := NormHostName("ornek.com", c.kind, c.in); err == nil {
			t.Errorf("%s %q kabul edildi: %q", c.kind, c.in, got)
		}
	}
}

func TestNormHostRoot(t *testing.T) {
	ok := map[string]string{"": "blog.ornek.com", "blog": "blog", "/blog/": "blog", " siteler/blog ": "siteler/blog", "a_b-c.d": "a_b-c.d", "a/b/c/d": "a/b/c/d"}
	for in, want := range ok {
		if got, err := NormHostRoot(in, "blog.ornek.com"); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"..", "a/..", "../a", "a/../b", ".git", "a/.env", "a b", "a\nb", "a;b", "a{b}", "a`b", "a\"b", "wp-admin", "WP-Content/x", "wp-includes", "a/b/c/d/e", "a//b", strings.Repeat("a", 101), "a.", "é", "a\\b", "-x", "a:b"} {
		if got, err := NormHostRoot(in, "x.ornek.com"); err == nil {
			t.Errorf("%q kabul edildi: %q", in, got)
		}
	}
}

func TestHostMarkerRoundTrip(t *testing.T) {
	for _, e := range []HostEntry{
		{Host: "blog.ornek.com", Kind: HostSubdomain, Root: "blog"},
		{Host: "park.org", Kind: HostParked, WWW: true},
		{Host: "ek.net", Kind: HostAddon, Root: "siteler/ek", WWW: true},
	} {
		got, site, ok := ParseHostMarker(HostMarker(e, "ornek.com"))
		if !ok || site != "ornek.com" || got != e {
			t.Errorf("%+v → %+v %q %v", e, got, site, ok)
		}
	}
	for _, line := range []string{
		"# bektOS host kind=subdomain site=ornek.com host=blog.ornek.com", // no root
		"# bektOS host kind=subdomain site=ornek.com host=blog.ornek.com root=../x",
		"# bektOS host kind=parked site=ornek.com host=park.org root=x www=1",
		"# bektOS host kind=parked site=ornek.com host=park.org", // missing www
		"# bektOS host kind=addon site=ornek.com host=blog.ornek.com root=x www=1",
		"# bektOS host kind=subdomain site=ornek.com host=x.baska.org root=x",
		"# bektOS host kind=other site=ornek.com host=park.org www=1",
		"# bektOS host kind=parked site=ornek.com host=park.org www=1 extra", "x# bektOS host kind=parked site=a.com host=b.org www=1",
	} {
		if _, _, ok := ParseHostMarker(line); ok {
			t.Errorf("güvenilmemeli: %q", line)
		}
	}
}
