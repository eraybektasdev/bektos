package agent

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

// Caddy site yapılandırmaları (basic_auth özetleri, tüm kiracıların alan adları ve PHP soket adları) ve PHP-FPM havuz
// dosyaları (site kullanıcıları, open_basedir) herkesçe okunabilir olmamalı: SFTP ana girişi ve cron aynı makinede
// site kullanıcısıyla koşar ve dosya sistemini görür. Bu dosyalar artık root'a aittir; Caddy dosyalarına yalnız
// `caddy` grubu (0640 root:caddy), havuz dosyalarına yalnız root (0640 root:root; php-fpm ana süreci root'tur) erişir.
const (
	caddySitesDir = "/etc/caddy/sites/"
)

func isCaddyConf(path string) bool {
	return strings.HasPrefix(path, caddySitesDir) && strings.HasSuffix(path, ".caddy")
}

func isFPMPool(path string) bool {
	if !strings.HasPrefix(path, "/etc/php/") || !strings.HasSuffix(path, ".conf") {
		return false
	}
	return strings.Contains(path, "/fpm/pool.d/")
}

func caddyGID() int {
	g, err := user.LookupGroup("caddy")
	if err != nil {
		return -1
	}
	n, err := strconv.Atoi(g.Gid)
	if err != nil {
		return -1
	}
	return n
}

// tightenConf, verilen yol için (mod, uid, gid) döndürür; ilgili değilse modu olduğu gibi bırakır (uid/gid = -1).
func tightenConf(path string, mode os.FileMode) (os.FileMode, int, int) {
	switch {
	case isCaddyConf(path):
		if g := caddyGID(); g >= 0 {
			return 0o640, 0, g
		}
	case isFPMPool(path):
		return 0o640, 0, 0
	}
	return mode, -1, -1
}

// TightenConfigModes mevcut kurulumlardaki dosyaları aynı kurala çeker (idempotent, en iyi çaba; hata sitelere dokunmaz).
// panel-agent açılışında bir kez çağrılır. Dönüş: değiştirilen dosya sayısı.
func TightenConfigModes() int {
	n := 0
	// dizin de 0750 root:caddy: kiracılar diğer sitelerin alan adı listesini göremesin (Caddy grup üyeliğiyle geçer)
	if g := caddyGID(); g >= 0 {
		if fi, err := os.Stat(strings.TrimSuffix(caddySitesDir, "/")); err == nil && fi.IsDir() {
			if fi.Mode().Perm() != 0o750 && os.Chmod(strings.TrimSuffix(caddySitesDir, "/"), 0o750) == nil {
				n++
			}
			_ = os.Chown(strings.TrimSuffix(caddySitesDir, "/"), 0, g)
		}
	}
	var files []string
	for _, pat := range []string{caddySitesDir + "*.caddy", "/etc/php/*/fpm/pool.d/*.conf"} {
		m, _ := filepath.Glob(pat)
		files = append(files, m...)
	}
	for _, f := range files {
		fi, err := os.Lstat(f)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		mode, uid, gid := tightenConf(f, fi.Mode().Perm())
		if uid < 0 {
			continue
		}
		if fi.Mode().Perm() != mode {
			if os.Chmod(f, mode) == nil {
				n++
			}
		}
		_ = os.Lchown(f, uid, gid)
	}
	return n
}
