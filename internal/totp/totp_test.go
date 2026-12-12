package totp

import "testing"

// RFC 6238 appendix B vectors (SHA-1, secret "12345678901234567890"), last 6 of the 8-digit codes.
func TestRFCVectors(t *testing.T) {
	secret := enc.EncodeToString([]byte("12345678901234567890"))
	for _, c := range []struct {
		unix int64
		want string
	}{{59, "287082"}, {1111111109, "081804"}, {1234567890, "005924"}, {2000000000, "279037"}} {
		got, err := Code(secret, c.unix/Period)
		if err != nil || got != c.want {
			t.Errorf("t=%d got %s want %s (%v)", c.unix, got, c.want, err)
		}
	}
}

func TestVerifyWindowAndReplay(t *testing.T) {
	s, err := NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	now := int64(1_800_000_000)
	code, _ := Code(s, now/Period)
	step, ok := Verify(s, code, now, 0)
	if !ok || step != now/Period {
		t.Fatal("current code rejected")
	}
	if _, ok := Verify(s, code, now, step); ok {
		t.Fatal("replay accepted")
	}
	prev, _ := Code(s, now/Period-1)
	if _, ok := Verify(s, prev, now, 0); !ok {
		t.Fatal("previous step should be tolerated")
	}
	old, _ := Code(s, now/Period-5)
	if _, ok := Verify(s, old, now, 0); ok {
		t.Fatal("old code accepted")
	}
	if _, ok := Verify(s, "12345", now, 0); ok {
		t.Fatal("short code accepted")
	}
}
