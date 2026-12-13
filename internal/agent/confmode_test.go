package agent

import "testing"

func TestConfModeClassification(t *testing.T) {
	for p, want := range map[string]bool{
		"/etc/caddy/sites/a.com.caddy":      true,
		"/etc/caddy/sites/_panel.caddy":     true,
		"/etc/caddy/Caddyfile":              false,
		"/etc/caddy/sites/x.caddy.tmp":      false,
		"/srv/sites/a.com/public/x.caddy":   false,
		"/etc/php/8.3/fpm/pool.d/w123.conf": false,
	} {
		if got := isCaddyConf(p); got != want {
			t.Errorf("isCaddyConf(%q)=%v", p, got)
		}
	}
	for p, want := range map[string]bool{
		"/etc/php/8.3/fpm/pool.d/w123.conf": true,
		"/etc/php/8.1/fpm/pool.d/www.conf":  true,
		"/etc/php/8.3/fpm/php.ini":          false,
		"/etc/php/8.3/cli/conf.d/x.conf":    false,
		"/etc/caddy/sites/a.caddy":          false,
	} {
		if got := isFPMPool(p); got != want {
			t.Errorf("isFPMPool(%q)=%v", p, got)
		}
	}
	// ilgisiz yol: mod ve sahiplik değişmez
	if m, u, g := tightenConf("/etc/opendkim.conf", 0o644); m != 0o644 || u != -1 || g != -1 {
		t.Errorf("ilgisiz yol değişmemeli: %v %d %d", m, u, g)
	}
	// havuz dosyası: 0640 root:root
	if m, u, g := tightenConf("/etc/php/8.3/fpm/pool.d/w1.conf", 0o644); m != 0o640 || u != 0 || g != 0 {
		t.Errorf("havuz: %v %d %d", m, u, g)
	}
}
