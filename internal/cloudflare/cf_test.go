package cloudflare

import "testing"

func TestRecordCheckContent(t *testing.T) {
	p := func(n int) *int { return &n }
	ok := []Record{
		{Type: "A", Name: "a.com", Content: "1.2.3.4", TTL: 1},
		{Type: "AAAA", Name: "a.com", Content: "2001:db8::1", TTL: 300},
		{Type: "MX", Name: "a.com", Content: "mx.a.com", TTL: 1, Priority: p(0)},
		{Type: "TXT", Name: "a.com", Content: "v=spf1 -all", TTL: 1},
	}
	for _, r := range ok {
		if err := r.Check(); err != nil {
			t.Errorf("%+v: %v", r, err)
		}
	}
	bad := []Record{
		{Type: "A", Name: "a.com", Content: "2001:db8::1", TTL: 1},
		{Type: "A", Name: "a.com", Content: "999.1.1.1", TTL: 1},
		{Type: "A", Name: "a.com", Content: "host.example", TTL: 1},
		{Type: "AAAA", Name: "a.com", Content: "1.2.3.4", TTL: 1},
		{Type: "MX", Name: "a.com", Content: "mx.a.com", TTL: 1},
		{Type: "MX", Name: "a.com", Content: "mx.a.com", TTL: 1, Priority: p(70000)},
		{Type: "TXT", Name: "a.com", Content: "x", TTL: 1, Proxied: true},
	}
	for _, r := range bad {
		if r.Check() == nil {
			t.Errorf("reddedilmeliydi: %+v", r)
		}
	}
}
