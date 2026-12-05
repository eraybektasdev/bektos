package agent

import "testing"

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
