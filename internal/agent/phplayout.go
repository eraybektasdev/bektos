package agent

import (
	"context"
	"os"
	"strings"
)

// PHP dizin düzeni dağıtım ailesine göre değişir. Debian/Ubuntu aynı anda birden çok sürümü paketler (php8.3-fpm,
// /etc/php/8.3/fpm/pool.d). RHEL ailesi (AlmaLinux, Rocky) dağıtımın sunduğu TEK sürümü, sürüm numarasız adlarla
// sunar (php-fpm.service, /etc/php-fpm.d, /etc/php.d). Sürüm numarası burada yine "8.3" biçimindedir; RHEL'de o,
// kurulu tek PHP'nin sürümüdür. Çağıranlar yol/komut adlarını yalnız bu işlevlerden alır.

// rhelFamily: bu sistem RHEL ailesinden mi (os-release ID/ID_LIKE içinde rhel ya da fedora). Testlerde değiştirilir.
var rhelFamily = detectRHELFamily("/etc/os-release")

func detectRHELFamily(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || (k != "ID" && k != "ID_LIKE") {
			continue
		}
		for _, w := range strings.Fields(strings.Trim(v, `"'`)) {
			if w == "rhel" || w == "fedora" || w == "centos" {
				return true
			}
		}
	}
	return false
}

func fpmPoolDir(ver string) string {
	if rhelFamily {
		return "/etc/php-fpm.d"
	}
	return "/etc/php/" + ver + "/fpm/pool.d"
}

// fpmCmd: `php-fpm -t` için komut adı (PATH'te).
func fpmCmd(ver string) string {
	if rhelFamily {
		return "php-fpm"
	}
	return "php-fpm" + ver
}

// fpmBinary: php-fpm çalıştırılabilirinin mutlak yolu (kurulu mu denetimi için).
func fpmBinary(ver string) string { return "/usr/sbin/" + fpmCmd(ver) }

func fpmService(ver string) string {
	if rhelFamily {
		return "php-fpm"
	}
	return "php" + ver + "-fpm"
}

// phpCLI: o sürümün komut satırı PHP'si.
func phpCLI(ver string) string {
	if rhelFamily {
		return "php"
	}
	return "php" + ver
}

// phpIniDir: eklenti/ayar .ini dosyalarının dizini (sapi: "fpm" ya da "cli").
func phpIniDir(ver, sapi string) string {
	if rhelFamily {
		return "/etc/php.d"
	}
	return "/etc/php/" + ver + "/" + sapi + "/conf.d"
}

func isFPMPoolPath(path string) bool {
	if !strings.HasSuffix(path, ".conf") {
		return false
	}
	if strings.HasPrefix(path, "/etc/php-fpm.d/") {
		return true
	}
	return strings.HasPrefix(path, "/etc/php/") && strings.Contains(path, "/fpm/pool.d/")
}

// rhelPHPVersion RHEL'de kurulu tek PHP'nin "MAJOR.MINOR" sürümünü okur ("" = php-fpm kurulu değil).
func (l *Linux) rhelPHPVersion(ctx context.Context) string {
	if _, e := l.H.Run(ctx, "", "test", "-x", "/usr/sbin/php-fpm"); e != nil {
		return ""
	}
	out, e := l.H.Run(ctx, "", "php", "-r", `echo PHP_MAJOR_VERSION.".".PHP_MINOR_VERSION;`)
	if e != nil {
		return ""
	}
	if v := strings.TrimSpace(out); validPHPVer(v) {
		return v
	}
	return ""
}
