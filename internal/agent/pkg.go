package agent

import (
	"context"
	"fmt"
)

// rhelUnsupported: apt ile kurulan, RHEL ailesine (AlmaLinux/Rocky) henüz uyarlanmamış özellikler için açık hata.
// "apt-get bulunamadı" gibi anlaşılmaz bir mesaj yerine ne eksik olduğu ve belgenin yeri söylenir.
func rhelUnsupported(feature string) error {
	return fmt.Errorf("%s AlmaLinux/Rocky'de henüz desteklenmiyor (docs/almalinux.md); bu özellik yalnızca Ubuntu/Debian'da kullanılabilir", feature)
}

// pkgInstall dağıtımın paket yöneticisiyle paketleri kurar. Ad eşlemesi gerekmeyen, iki ailede aynı adlı küçük
// araçlar (unzip, zstd, ...) içindir; çağıranlar yalnızca sabit paket adları verir.
func (l *Linux) pkgInstall(ctx context.Context, pkgs ...string) error {
	if rhelFamily {
		_, e := l.H.Run(ctx, "", "dnf", append([]string{"-y", "-q", "install"}, pkgs...)...)
		return e
	}
	args := append([]string{"DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_SUSPEND=1", "apt-get", "-o", "DPkg::Lock::Timeout=120", "install", "-y"}, pkgs...)
	_, e := l.H.Run(ctx, "", "env", args...)
	return e
}

// sshService sshd'nin systemd birim adı: Debian/Ubuntu'da "ssh", RHEL ailesinde "sshd".
func sshService() string {
	if rhelFamily {
		return "sshd"
	}
	return "ssh"
}
