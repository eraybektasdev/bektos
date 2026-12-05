package sites

import "testing"

func TestValidateWPOptions(t *testing.T) {
	ok := Request{PHPVersion: "8.3", WPVersion: "6.9.1", Locale: "tr_TR", Title: "Blogum", AdminUser: "eray.b", AdminPassword: "uzun-bir-parola"}
	if err := ValidateWPOptions(ok); err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]Request{
		"php":     {PHPVersion: "8.3; rm"},
		"wp":      {WPVersion: "6.9 --path=/"},
		"locale":  {Locale: "tr_TR; id"},
		"title":   {Title: "a\nb"},
		"user":    {AdminUser: "a b"},
		"kısa":    {AdminUser: "ab"},
		"parola":  {AdminPassword: "kisa"},
		"parola2": {AdminPassword: "uzun-parola-ama\nsatir"},
	} {
		if ValidateWPOptions(r) == nil {
			t.Errorf("%s kabul edildi", name)
		}
	}
	if ValidateWPOptions(Request{}) != nil {
		t.Fatal("boş seçenekler geçerli olmalı")
	}
}
