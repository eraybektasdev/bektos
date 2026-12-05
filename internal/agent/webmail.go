package agent

import (
	"context"
	"fmt"
	"strings"
)

const (
	wmPool   = "bektos-webmail"
	wmSock   = "/run/php/bektos-webmail.sock"
	wmConf   = "/etc/roundcube/bektos.inc.php"
	wmMain   = "/etc/roundcube/config.inc.php"
	wmMarker = "# bektOS webmail"
)

func (l *Linux) webmailOn(ctx context.Context, host string) bool {
	if host == "" {
		return false
	}
	out, e := l.H.Run(ctx, "", "cat", "--", caddyDir+"/"+host+".caddy")
	return e == nil && strings.Contains(out, wmMarker)
}

func wmVhost(host string) string {
	return host + " {\n\t" + wmMarker + "\n" +
		"\troot * /usr/share/roundcube\n" +
		"\t@blocked path /config/* /temp/* /logs/* /SQL/* /bin/* /vendor/* /README* /INSTALL* /LICENSE* /CHANGELOG* /UPGRADING* /composer.*\n" +
		"\trespond @blocked 404\n" +
		"\theader {\n\t\tX-Frame-Options SAMEORIGIN\n\t\tX-Content-Type-Options nosniff\n\t\tReferrer-Policy same-origin\n\t}\n" +
		"\tencode zstd gzip\n" +
		"\tphp_fastcgi unix/" + wmSock + "\n" +
		"\tfile_server\n}\n"
}

func wmRoundcubeConf() string {
	// Roundcube talks to the local Dovecot/Postfix with the user's own mailbox login; nothing leaves this machine.
	return `<?php
$config['imap_host'] = 'ssl://127.0.0.1:993';
$config['imap_conn_options'] = ['ssl' => ['verify_peer' => false, 'verify_peer_name' => false]];
$config['smtp_host'] = 'tls://127.0.0.1:587';
$config['smtp_user'] = '%u';
$config['smtp_pass'] = '%p';
$config['smtp_conn_options'] = ['ssl' => ['verify_peer' => false, 'verify_peer_name' => false]];
$config['product_name'] = 'Webmail';
$config['support_url'] = '';
$config['login_autocomplete'] = 0;
$config['session_lifetime'] = 30;
$config['ip_check'] = true;
$config['enable_installer'] = false;
$config['plugins'] = ['archive', 'zipdownload'];
`
}

// webmail installs Roundcube from the distribution (sqlite, no Apache) and serves it on the mail host name, or removes it again.
func (l *Linux) webmail(ctx context.Context, st mState, on bool, add func(string)) error {
	run := func(stdin, n string, a ...string) error { _, e := l.H.Run(ctx, stdin, n, a...); return e }
	host := st.Hostname
	caddyPath := caddyDir + "/" + host + ".caddy"
	reload := func(restore string) error {
		if e := run("", "caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"); e != nil {
			_ = l.H.WriteFile(caddyPath, []byte(restore), 0o644)
			return fmt.Errorf("Caddy yapılandırması geçersiz: %s", shortErr(e))
		}
		if e := run("", "systemctl", "reload", "caddy"); e != nil {
			_ = l.H.WriteFile(caddyPath, []byte(restore), 0o644)
			return fmt.Errorf("Caddy yeniden yüklenemedi: %s", shortErr(e))
		}
		return nil
	}
	plain := host + " {\n\trespond \"bektOS mail\" 200\n}\n"
	ver := ""
	if out, e := l.H.Run(ctx, "", "php", "-r", `echo PHP_MAJOR_VERSION.".".PHP_MINOR_VERSION;`); e == nil {
		ver = strings.TrimSpace(out)
	}
	if !validPHPVer(ver) {
		return fmt.Errorf("PHP bulunamadı; webmail için PHP-FPM gerekli")
	}
	poolPath := "/etc/php/" + ver + "/fpm/pool.d/" + wmPool + ".conf"

	if !on {
		if !l.webmailOn(ctx, host) {
			return nil
		}
		if e := l.H.WriteFile(caddyPath, []byte(plain), 0o644); e != nil {
			return e
		}
		if e := reload(wmVhost(host)); e != nil {
			return e
		}
		_ = l.H.Remove(poolPath)
		_ = l.reloadPHP(ctx, ver)
		add("webmail kapatıldı (kurulu paketler ve posta kutuları olduğu gibi kaldı)")
		return nil
	}

	if e := run("", "test", "-d", "/usr/share/roundcube"); e != nil {
		pre := "roundcube-core roundcube/dbconfig-install boolean true\nroundcube-core roundcube/database-type select sqlite3\nroundcube-core roundcube/reconfigure-webserver multiselect \n"
		if e := run(pre, "debconf-set-selections"); e != nil {
			return fmt.Errorf("debconf ayarlanamadı: %s", shortErr(e))
		}
		if e := run("", "env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "install", "-y", "--no-install-recommends", "roundcube-core", "roundcube-sqlite3"); e != nil {
			return fmt.Errorf("Roundcube kurulamadı: %s", shortErr(e))
		}
		add("Roundcube kuruldu")
	}
	if e := l.H.WriteFile(wmConf, []byte(wmRoundcubeConf()), 0o640); e != nil {
		return e
	}
	_ = run("", "chown", "root:www-data", wmConf)
	_ = run("", "chmod", "0640", wmConf)
	if main, e := l.H.Run(ctx, "", "cat", "--", wmMain); e == nil && !strings.Contains(main, wmConf) {
		if e := l.H.WriteFile(wmMain, []byte(strings.TrimRight(main, "\n")+"\ninclude_once('"+wmConf+"');\n"), 0o640); e != nil {
			return e
		}
		_ = run("", "chown", "root:www-data", wmMain)
		_ = run("", "chmod", "0640", wmMain)
	}
	pool := "[" + wmPool + "]\nuser = www-data\ngroup = www-data\nlisten = " + wmSock + "\nlisten.owner = " + webUser + "\nlisten.group = " + webUser + "\nlisten.mode = 0660\n" +
		"pm = ondemand\npm.max_children = 8\npm.process_idle_timeout = 30s\n" +
		"php_admin_value[expose_php] = off\nphp_admin_value[session.cookie_httponly] = 1\n"
	if e := l.H.WriteFile(poolPath, []byte(pool), 0o644); e != nil {
		return e
	}
	if e := l.reloadPHP(ctx, ver); e != nil {
		_ = l.H.Remove(poolPath)
		return fmt.Errorf("PHP-FPM yeniden yüklenemedi: %s", shortErr(e))
	}
	cur, _ := l.H.Run(ctx, "", "cat", "--", caddyPath)
	if cur == "" {
		cur = plain
	}
	if e := l.H.WriteFile(caddyPath, []byte(wmVhost(host)), 0o644); e != nil {
		return e
	}
	if e := reload(cur); e != nil {
		return e
	}
	add("webmail https://" + host + " adresinde yayında")
	return nil
}
