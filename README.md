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
