package sites

import "testing"

func TestValidateExtraDBName(t *testing.T) {
	for _, ok := range []string{"a", "shop", "wp2", "abcdefghijklmnop"} {
		if _, err := ValidateExtraDBName(ok); err != nil {
			t.Errorf("%q reddedildi: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "abcdefghijklmnopq", "Shop", "1a", "a_b", "a-b", "a b", "a;b", "a`b", "a'b", "..", "çay", "main", "mysql", "test"} {
		if _, err := ValidateExtraDBName(bad); err == nil {
			t.Errorf("%q kabul edildi", bad)
		}
	}
}
