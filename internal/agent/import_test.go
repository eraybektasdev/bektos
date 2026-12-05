package agent

import "testing"

func TestPickDocroot(t *testing.T) {
	got, err := pickDocroot([]string{
		"/s/cpmove-u/homedir/public_html/wp-content/plugins/x/wp-config.php",
		"/s/cpmove-u/homedir/public_html/blog/wp-config.php",
		"/s/cpmove-u/homedir/public_html/wp-config.php",
	})
	if err != nil || got != "/s/cpmove-u/homedir/public_html" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := pickDocroot([]string{"", "/s/a/wp-content/themes/t/wp-config.php"}); err == nil {
		t.Fatal("wp-config yoksa hata beklenir")
	}
}

func TestPickSQL(t *testing.T) {
	files := []string{"/s/cp/mysql.sql", "/s/cp/mysql/u_wp1.sql", "/s/cp/mysql/u_other.sql"}
	if got, err := pickSQL(files, "u_wp1"); err != nil || got != "/s/cp/mysql/u_wp1.sql" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := pickSQL(files, "missing"); err == nil {
		t.Fatal("belirsiz seçimde hata beklenir")
	}
	if got, err := pickSQL([]string{"/s/mysql.sql", "/s/db.sql"}, ""); err != nil || got != "/s/db.sql" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := pickSQL([]string{"/s/mysql.sql"}, ""); err == nil {
		t.Fatal("yalnızca mysql.sql içe aktarılmamalı")
	}
}

func TestPickDocrootOtherPanels(t *testing.T) {
	for in, want := range map[string]string{
		"/s/domains/ornek.com/public_html/wp-config.php":       "/s/domains/ornek.com/public_html",       // DirectAdmin
		"/s/backup/x/httpdocs/wp-config.php":                   "/s/backup/x/httpdocs",                   // Plesk
		"/s/web/ornek.com.tgz.d/httpdocs/wp-config.php":        "/s/web/ornek.com.tgz.d/httpdocs",        // Plesk nested archive
		"/s/home/user/web/ornek.com/public_html/wp-config.php": "/s/home/user/web/ornek.com/public_html", // Hestia/Vesta
	} {
		if got, err := pickDocroot([]string{in}); err != nil || got != want {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
}
