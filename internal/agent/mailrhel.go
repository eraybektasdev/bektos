package agent

import (
	"context"
	"fmt"
)

// RHEL ailesi (AlmaLinux/Rocky) için posta ve webmail farkları. Debian/Ubuntu değerleri varsayılandır; rhelFamily'ye
// bağlı olanlar paket adı, yol ve kullanıcı adıdır. Mantık (Postfix/Dovecot/OpenDKIM/Roundcube yapılandırması) ortaktır.

// Debian/Ubuntu ve RHEL değerleri; rhelFamily testlerde değiştirilebildiği için her çağrıda yeniden hesaplanır.

// mailLogFile: rsyslog'un posta günlüğü (yoksa fail2ban journal'dan okur, bkz. mailBruteforce).
func mailLogFile() string { return pick("/var/log/mail.log", "/var/log/maillog") }

// rcShare: Roundcube'un kurulu olduğu dizin (Caddy kök dizini).
func rcShare() string { return pick("/usr/share/roundcube", "/usr/share/roundcubemail") }

// wmConf, wmMain: webmail yapılandırma dosyaları; wmUser: webmail PHP-FPM havuzunun kullanıcısı.
func wmConf() string {
	return pick("/etc/roundcube/bektos.inc.php", "/etc/roundcubemail/bektos.inc.php")
}
func wmMain() string {
	return pick("/etc/roundcube/config.inc.php", "/etc/roundcubemail/config.inc.php")
}
func wmUser() string { return pick("www-data", "apache") }

// pfMapType: Postfix harita türü. RHEL 10 Postfix'i Berkeley DB yerine LMDB ile derlenir ("hash:" yoktur).
func pfMapType() string { return pick("hash", "lmdb") }

// rcData: RHEL'de Roundcube'un yazılabilir verisi (sqlite, geçici dosyalar).
const rcData = "/var/lib/roundcubemail"

func pick(deb, rhel string) string {
	if rhelFamily {
		return rhel
	}
	return deb
}

// mailPackagesRHEL: Dovecot'un imap/lmtp/passwd-file parçaları ana pakettedir; Sieve ayrıca dovecot-pigeonhole'dur.
var mailPackagesRHEL = []string{"postfix", "dovecot", "opendkim", "opendkim-tools", "openssl"}

// mailSELinuxPrep posta dizinlerini SELinux altında doğru etiketler. Politika modülü yüklenmez; yalnızca dağıtımın
// kendi türleri atanır. SELinux kapalıysa hiçbir şey yapmaz.
func (l *Linux) mailSELinuxPrep(ctx context.Context) {
	if !rhelFamily || !selinuxActive() {
		return
	}
	// Politika /var/vmail'i zaten mail_home_rw_t, /var/lib/postfix'i postfix_data_t yapar; sorun, dizinin root olarak
	// (postfix check) sonradan oluşup üst dizinin türünü almasıdır. Önce oluştur, sonra politikaya göre etiketle.
	_, _ = l.H.Run(ctx, "", "install", "-d", "-m", "0700", "-o", "postfix", "-g", "root", "/var/lib/postfix")
	// Sitelerin PHP mail()/sendmail çağrısı httpd_t içinde çalışır; Postfix'in yapılandırmasını okuyup postdrop'a
	// geçebilmesi için bu boolean gerekir. Posta sunucusu yokken açılmaz (imajdaki exim etkin değil, işe yaramaz).
	_, _ = l.H.Run(ctx, "", "setsebool", "-P", "httpd_can_sendmail", "on")
	relabelTree("/var/lib/postfix")
	relabelTree("/var/spool/postfix")
	relabelTree("/etc/postfix")
	relabelTree(vmailRoot)
	relabelTree(dkimDir)
	relabelTree(mailTLSDir)
}

// rcMainConfig: RHEL paketi config.inc.php'yi kendisi oluşturmaz (Debian'da dbconfig yapar). sqlite ve des_key burada üretilir.
func rcMainConfig(desKey string) string {
	return "<?php\n$config = [];\n$config['db_dsnw'] = 'sqlite:///" + rcData + "/sqlite.db?mode=0640';\n" +
		"$config['des_key'] = '" + desKey + "';\n" +
		"$config['temp_dir'] = '" + rcData + "/temp';\n" +
		"$config['log_dir'] = '/var/log/roundcubemail';\n"
}

// rcInstallRHEL Roundcube'u EPEL'den kurar ve veritabanını ilk kez oluşturur.
func (l *Linux) rcInstallRHEL(ctx context.Context, add func(string)) error {
	if e := l.pkgInstall(ctx, "roundcubemail", "php-pdo"); e != nil {
		return fmt.Errorf("Roundcube kurulamadı: %s", shortErr(e))
	}
	add("Roundcube kuruldu")
	return nil
}

// rcInitRHEL ana yapılandırmayı yoksa oluşturur ve sqlite şemasını site/havuz kullanıcısıyla kurar.
func (l *Linux) rcInitRHEL(ctx context.Context) error {
	run := func(n string, a ...string) error { _, e := l.H.Run(ctx, "", n, a...); return e }
	if _, e := l.H.Run(ctx, "", "test", "-f", wmMain()); e != nil {
		key, e := randHex(12)
		if e != nil {
			return e
		}
		if e := l.H.WriteFile(wmMain(), []byte(rcMainConfig(key)), 0o640); e != nil {
			return e
		}
		_ = run("chown", "root:"+wmUser(), wmMain())
		_ = run("chmod", "0640", wmMain())
	}
	_ = run("install", "-d", "-m", "0770", "-o", "root", "-g", wmUser(), rcData+"/temp")
	if _, e := l.H.Run(ctx, "", "test", "-s", rcData+"/sqlite.db"); e != nil {
		// bin/initdb.sh şemayı kurar ama çıkışta "table users already exists" hatasıyla döner; şemayı doğrudan yüklemek kesindir.
		load := "runuser -u " + wmUser() + " -- sqlite3 " + rcData + "/sqlite.db < " + rcShare() + "/SQL/sqlite.initial.sql"
		if e := run("sh", "-c", load); e != nil {
			return fmt.Errorf("Roundcube veritabanı oluşturulamadı: %s", shortErr(e))
		}
	}
	relabelTree(rcData)
	return nil
}

// dkimLabel anahtar dizinini opendkim'in SELinux türüyle etiketler.
func dkimLabel(path string) {
	if rhelFamily {
		relabelTree(path)
	}
}
