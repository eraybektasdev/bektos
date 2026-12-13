# Adminer ve WHMCS modülü

## Adminer
Sunucu sayfası → Adminer: bir alt alan adı verin (A kaydı sunucuya yönlenmeli). Debian'ın `adminer` paketi kurulur, kendi PHP-FPM havuzunda (`open_basedir` kısıtlı) ve Caddy `basic_auth` arkasında yayınlanır. Parola (kullanıcı `dbadmin`) bir kez gösterilir. Adminer içinde giriş için bir sitenin veritabanı kullanıcısı gerekir (wp-config.php); root yetkisi verilmez. API: `GET/POST/DELETE /api/v1/adminer` (yalnızca yönetici, yalnızca oturum).

## WHMCS modülü
`modules/whmcs/servers/bektos/bektos.php` dosyasını WHMCS'in `modules/servers/bektos/` klasörüne kopyalayın; sunucu tipi "bektOS", ana makine adı = panel adresi, kullanıcı/parola = 2FA'sız bir bektOS yönetici hesabı (ayrı bir hesap önerilir; kullanıcı ve paket işlemleri bilerek token'a kapalı olduğu için oturum açılır). Ürün seçenekleri: site türü ve (isteğe bağlı) paket adı.
- CreateAccount: site + müşteri girişi (+ paket) oluşturur.
- TerminateAccount: siteyi ve müşteri girişini siler.
- TestConnection: giriş ve yönetici rolünü doğrular.
- Suspend/Unsuspend: siteyi askıya alır / geri açar (`POST /sites/{id}/suspend|resume`, bkz. `askiya-alma.md`).
Gerçek bir WHMCS kurulumunda denenmedi; modül PHP ile bektOS test sunucusuna karşı çağrılarak (oluştur → sil) doğrulandı.

Veritabanları ekranı (Web → Veritabanları) yöneticiye Adminer durumunu gösterir: açıksa adres bağlantısı, kapalıysa Sunucu sayfasına yönlendiren bağlantı. Adres/parola burada yeniden üretilmez; müşteri ve izleyici bu bölümü görmez.
