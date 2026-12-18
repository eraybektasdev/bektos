package agent

import (
	"os"
	"os/exec"
)

// SELinux (AlmaLinux/Rocky: zorlayıcı kalır, kapatılmaz). install.sh /srv/sites ağacını httpd_sys_rw_content_t,
// site kökündeki .env dosyasını ve `current` bağlantısını etc_t olarak etiketleyen kalıcı kurallar yazar (semanage fcontext). systemd (init_t)
// httpd_sys_rw_content_t dosya ve bağlantılarını okuyamaz; Node birimlerinin EnvironmentFile ve WorkingDirectory bağlantısı bu yüzden etc_t olmalıdır. Yeni
// dosya üst dizinin etiketini miras alır; kural farklıysa (ör. .env) yazan kod aşağıdakilerle etiketi düzeltir.

// selinuxActive: çekirdekte SELinux açık mı (RHEL ailesi dışında hiçbir şey yapılmaz).
var selinuxActive = func() bool {
	_, err := os.Stat("/sys/fs/selinux/enforce")
	return err == nil
}

// relabelPath: tek dosya/dizinin etiketini kalıcı kurallara göre düzeltir (en iyi çaba; hata yazmayı bozmaz).
func relabelPath(path string) {
	if !selinuxActive() {
		return
	}
	_ = exec.Command("restorecon", "-F", "--", path).Run()
}

// relabelTree: dizin ağacını kalıcı kurallara göre yeniden etiketler (yedek geri yükleme, taşıma, klonlama sonrası).
func relabelTree(path string) {
	if !selinuxActive() {
		return
	}
	_ = exec.Command("restorecon", "-RF", "--", path).Run()
}
