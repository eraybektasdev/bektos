package agent

import (
	"context"
	"testing"
)

func TestParseCertEnd(t *testing.T) {
	iss, end, err := parseCertEnd("notAfter=Mar  3 12:00:00 2027 GMT\nissuer=C=US, O=Let's Encrypt, CN=R11\n")
	if err != nil || iss != "Let's Encrypt" || end.Year() != 2027 || end.Month() != 3 || end.Day() != 3 {
		t.Fatal(iss, end, err)
	}
	if _, _, err := parseCertEnd("issuer=x"); err == nil {
		t.Fatal("tarihsiz çıktı hata vermeli")
	}
}

func TestCertStatus(t *testing.T) {
	for d, want := range map[int]string{-1: "expired", 0: "expiring", 13: "expiring", 14: "ok", 80: "ok"} {
		if certStatus(d) != want {
			t.Errorf("%d: %s", d, certStatus(d))
		}
	}
}

type certHost struct {
	*fakeHost
	find string // output of the find over Caddy's certificate store
	ends map[string]string
}

func (h *certHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	switch name {
	case "ls":
		return "ornek.com.caddy\n", nil
	case "find":
		return h.find, nil
	case "openssl":
		return h.ends[args[len(args)-1]], nil
	}
	return h.fakeHost.Run(ctx, stdin, name, args...)
}

// Caddy keeps a directory per issuer: a stale, expired certificate of one CA next to the valid one of another must
// never make the site look expired (that raised a false "certificate expired" alarm every day), in either find order.
func TestSSLKeepsLatestCertificatePerDomain(t *testing.T) {
	oldP := caddyCerts + "/acme-v02.api.letsencrypt.org-directory/ornek.com/ornek.com.crt"
	newP := caddyCerts + "/acme.zerossl.com-v2-dv90/ornek.com/ornek.com.crt"
	ends := map[string]string{
		oldP: "notAfter=Jan  1 00:00:00 2020 GMT\nissuer=O=Let's Encrypt\n",
		newP: "notAfter=Jan  1 00:00:00 2099 GMT\nissuer=O=ZeroSSL\n",
	}
	for _, find := range []string{oldP + "\n" + newP, newP + "\n" + oldP} {
		l := &Linux{H: &certHost{fakeHost: newFake(), find: find, ends: ends}}
		res, err := l.SSL()
		if err != nil || len(res) != 1 {
			t.Fatalf("%v %+v", err, res)
		}
		if c := res[0]; c.Issuer != "ZeroSSL" || c.Status != "ok" || c.DaysLeft < 0 {
			t.Fatalf("en geç biten sertifika seçilmeli (sıra %q): %+v", find, c)
		}
	}
}
