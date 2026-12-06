# bektOS — ücretsiz, modern, AI-uyumlu hosting paneli

Durum: **v0.0.1 dikey dilim** (auth + site yönetimi API + UI). Sunucu işlemleri henüz simüle (dry-run); gerçek sağlayıcı `panel-agent` ile gelecek.

```bash
make build   # UI + Go binary → bin/paneld
make test
make run     # http://127.0.0.1:8443
```


## Gerçek sunucuya kurulum (Ubuntu 24.04 / Debian 12, temiz VPS)
```bash
make build
scp -r bin/linux install kullanici@SUNUCU:~/bektos/
ssh kullanici@SUNUCU 'cd ~/bektos && sudo bash install/install.sh ./linux'
```
Mimari: `paneld` (yetkisiz kullanıcı, API+UI) → unix socket → `panel-agent` (root, yalnızca tipli işlemler). WordPress: site başına Unix kullanıcısı, PHP-FPM havuzu (open_basedir), MariaDB kullanıcısı, Caddy + otomatik SSL, wp-cli.
**Uyarı:** Linux sağlayıcısı birim testlerle doğrulandı, gerçek sunucuda henüz denenmedi — önce bir test VPS'inde deneyin.

## Güvenlik taraması ve bektoswp
WordPress siteleri panelden taranır (zafiyetli eklenti/tema, değiştirilmiş çekirdek dosyası, yüklemelerde PHP dosyası). Zafiyet verisi bizim ücretsiz veritabanımız **bektoswp**'tan gelir (NVD + topluluk kayıtları, anahtar gerekmez). Ayrıntı, kayıt ekleme ve sınırlar: [docs/bektoswp.md](docs/bektoswp.md).

## Yapay zekâ ajanları
Panel API-first'tür: token'larla ve `bektos-mcp` (MCP sunucusu) ile ajanlar siteleri yönetebilir, tarayabilir. Ayrıntı: [docs/mcp.md](docs/mcp.md).

## Site askıya alma
Yönetici bir siteyi askıya alıp geri açabilir: 503 sayfası, PHP havuzu/uygulama servisi durur, zamanlı görevler ve otomatik yedekler atlanır, veri silinmez. Ayrıntı: [docs/askiya-alma.md](docs/askiya-alma.md).

Denetim kaydı sayfalanır; kullanıcı, işlem, durum, IP ve tarih aralığına göre süzülür, IP sütunu gösterir ve CSV olarak indirilir. Ayrıntı: [docs/denetim-kaydi.md](docs/denetim-kaydi.md).

Zafiyet taraması raporları Güvenlik sayfasındaki Tarama merkezinde ve site Güvenlik sekmesinde görünür (tarih, puan, önem derecesine göre bulgular); "Tüm siteleri tara" WordPress sitelerini sırayla tarar. Ayrıntı: [docs/tarama-raporlari.md](docs/tarama-raporlari.md).

## Kullanıcı erişimi
Yönetici başka kullanıcının e-posta, rol ve parolasını düzenleyebilir, hesabı askıya alıp etkinleştirebilir, açık oturumları listeleyip sonlandırabilir ve giriş geçmişini (zaman, IP, başarı) inceleyebilir; her kullanıcı kendi oturumlarını görür. Kendinizi kilitleyemez, son aktif yöneticiyi düşüremezsiniz. Ayrıntı: [docs/users.md](docs/users.md).
