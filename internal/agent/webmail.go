package agent

import (
	"context"
	"fmt"
	"strings"
)

const (
	wmPool   = "bektos-webmail"
	wmSock   = "/run/php/bektos-webmail.sock"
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
		"\troot * " + rcShare() + "\n" +
		"\t@blocked path /config/* /temp/* /logs/* /SQL/* /bin/* /vendor/* /README* /INSTALL* /LICENSE* /CHANGELOG* /UPGRADING* /composer.*\n" +
		"\trespond @blocked 404\n" +
		"\theader {\n\t\tX-Frame-Options SAMEORIGIN\n\t\tX-Content-Type-Options nosniff\n\t\tReferrer-Policy same-origin\n\t}\n" +
		"\trequest_header -X-Forwarded-For\n\trequest_header -X-Real-IP\n" +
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
// Failed logins go to syslog with the real client address (PHP-FPM's REMOTE_ADDR is the browser's address; no proxy
// is trusted, so a forged X-Forwarded-For is ignored). Dovecot only sees 127.0.0.1 for these logins, so fail2ban
// watches Roundcube's own log (bektos-webmail-auth).
$config['log_driver'] = 'syslog';
$config['syslog_id'] = 'roundcube';
$config['syslog_facility'] = LOG_MAIL;
$config['log_logins'] = true;
// Every webmail message reaches Postfix from 127.0.0.1, which shares one rate counter: bound what one user can send.
$config['sendmail_delay'] = 3;
$config['max_recipients'] = 50;
`
}

const (
	f2bWmFilter = "/etc/fail2ban/filter.d/bektos-webmail-auth.conf"
	f2bWmJail   = "/etc/fail2ban/jail.d/bektos-webmail-auth.conf"
)

// wmFilter matches Roundcube's failed-login line only. It is pinned at both ends because two parts of the line are
// chosen by the (unauthenticated) client: the user name, which Roundcube writes unescaped, and the X-Forwarded-For /
// X-Real-IP values it appends to the address. fail2ban uses search, so an unanchored pattern let "x from 8.8.8.8 in
// session q" as a user name ban 8.8.8.8. Here the line must start with the syslog tag ("roundcube", optionally preceded
// by up to two tokens such as the host name), the greedy .* makes <HOST> the LAST "from" of the line, the proxy group
// may hold only address characters, and the line must end with Roundcube's own "in session <id> (error: <n>)".
// The "IMAP Error: Login failed" line is not matched: with log_logins on Roundcube does not write it, and its tail
// was open to the same injection. The vhost also drops incoming X-Forwarded-For / X-Real-IP (wmVhost).
const wmFilter = `[Definition]
failregex = ^\s*(?:\S+\s+){0,2}roundcube(?:\[\d+\])?: Failed login for .* from <HOST>(?: \((?:X-Real-IP: [0-9A-Fa-f:.]+,?)?(?:X-Forwarded-For: [0-9A-Fa-f:., ]+)?\))? in session \S+ \(error: \d+\)$
ignoreregex =
`

func wmJail(logfile bool) string {
	return f2bJail("bektos-webmail-auth", "roundcube", logfile, 8, "http,https")
}

// webmailBruteforce puts webmail password guessing under fail2ban (on: write the jail; off: remove it). Never fails the
// webmail setup; says so when the protection could not be switched on.
func (l *Linux) webmailBruteforce(ctx context.Context, on bool, add func(string)) {
	if !on {
		if _, e := l.H.Run(ctx, "", "test", "-f", f2bWmJail); e != nil {
			return
		}
		_ = l.H.Remove(f2bWmJail)
		_ = l.H.Remove(f2bWmFilter)
		_, _ = l.H.Run(ctx, "", "fail2ban-client", "reload")
		return
	}
	if _, e := l.H.Run(ctx, "", "test", "-x", "/usr/bin/fail2ban-client"); e != nil {
		add("UYARI: fail2ban kurulu değil; webmail parola denemelerine karşı koruma açılamadı (apt install fail2ban)")
		return
	}
	_, logErr := l.H.Run(ctx, "", "test", "-f", mailLogFile())
	if l.H.WriteFile(f2bWmFilter, []byte(wmFilter), 0o644) != nil || l.H.WriteFile(f2bWmJail, []byte(wmJail(logErr == nil)), 0o644) != nil {
		add("UYARI: webmail için fail2ban koruması yazılamadı")
		return
	}
	if _, e := l.H.Run(ctx, "", "fail2ban-client", "reload"); e != nil {
		_ = l.H.Remove(f2bWmJail)
		add("UYARI: webmail için fail2ban koruması yüklenemedi: " + shortErr(e))
		return
	}
	add("webmail giriş koruması açıldı: 10 dakikada 8 başarısız giriş satırı → 1 saat engel (http/https)")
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
	poolPath := poolFile(ver, wmPool)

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
		l.webmailBruteforce(ctx, false, add)
		add("webmail kapatıldı (kurulu paketler ve posta kutuları olduğu gibi kaldı)")
		return nil
	}

	if e := run("", "test", "-d", rcShare()); e != nil {
		if rhelFamily {
			if e := l.rcInstallRHEL(ctx, add); e != nil {
				return e
			}
		} else {
			pre := "roundcube-core roundcube/dbconfig-install boolean true\nroundcube-core roundcube/database-type select sqlite3\nroundcube-core roundcube/reconfigure-webserver multiselect \n"
			if e := run(pre, "debconf-set-selections"); e != nil {
				return fmt.Errorf("debconf ayarlanamadı: %s", shortErr(e))
			}
			if e := run("", "env", "DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_SUSPEND=1", "apt-get", "-o", "DPkg::Lock::Timeout=120", "install", "-y", "--no-install-recommends", "roundcube-core", "roundcube-sqlite3"); e != nil {
				return fmt.Errorf("Roundcube kurulamadı: %s", shortErr(e))
			}
			add("Roundcube kuruldu")
		}
	}
	if rhelFamily {
		if e := l.rcInitRHEL(ctx); e != nil {
			return e
		}
	}
	if e := l.H.WriteFile(wmConf(), []byte(wmRoundcubeConf()), 0o640); e != nil {
		return e
	}
	_ = run("", "chown", "root:"+wmUser(), wmConf())
	_ = run("", "chmod", "0640", wmConf())
	if main, e := l.H.Run(ctx, "", "cat", "--", wmMain()); e == nil && !strings.Contains(main, wmConf()) {
		if e := l.H.WriteFile(wmMain(), []byte(strings.TrimRight(main, "\n")+"\ninclude_once('"+wmConf()+"');\n"), 0o640); e != nil {
			return e
		}
		_ = run("", "chown", "root:"+wmUser(), wmMain())
		_ = run("", "chmod", "0640", wmMain())
	}
	pool := "[" + wmPool + "]\nuser = " + wmUser() + "\ngroup = " + wmUser() + "\nlisten = " + wmSock + "\nlisten.owner = " + webUser + "\nlisten.group = " + webUser + "\nlisten.mode = 0660\n" +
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
	l.webmailBruteforce(ctx, true, add)
	add("webmail https://" + host + " adresinde yayında")
	return nil
}
