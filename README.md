# bektOS

bektOS, **kendi Linux sunucunuza kurabileceğiniz ücretsiz ve açık kaynaklı bir hosting panelidir**. WordPress sitelerinizi, alan adlarınızı ve yedeklerinizi tarayıcınızdan yönetebilirsiniz. Aynı panelden statik siteler, Node.js ve Next.js uygulamaları da yayımlayabilirsiniz.

[Kurulum adımları](https://github.com/eraybektasdev/bektos/releases/tag/v0.1.0) · [Kullanım rehberleri](docs/README.md) · [Güncelleme](docs/update.md)

> **v0.1.0 alfa sürümüdür.** İlk deneme için ayrı bir test sunucusu kullanın. Siteler arasındaki yalıtım henüz tamamlanmadığı için farklı müşterilerin canlı sitelerini aynı sunucuda barındırmanızı önermiyoruz. [Bilinen sınırlamalar](docs/STATUS.md)

[![bektOS genel bakış ekranında etkin site sayısı, son 24 saatin işlemci kullanımı, bellek, depolama ve sistem durumu](docs/screenshots/genel-bakis.png)](docs/screenshots/genel-bakis.png)

*Ekran görüntüleri bektOS’un deneme ortamından alınmıştır. Siteler, sunucu ölçümleri ve yedekler örnek verilerle gösterilir.*

## Neler yapabilirsiniz?

| Yapmak istediğiniz işlem | Rehber |
| --- | --- |
| Yeni bir site açın veya mevcut WordPress sitenizi cPanel yedeğinden taşıyın. | [Site kurulumu](docs/site-yonetimi.md) · [Site taşıma](docs/import.md) |
| WordPress eklentilerini ve temalarını güncelleyin, değişiklikleri sitenizin bir kopyasında deneyin. | [WordPress araçları](docs/wp-toolkit.md) · [Site kopyalama](docs/clone.md) |
| Alt alan adı ekleyin, eski adresleri yönlendirin veya bakım sayfası açın. | [Alan adları](docs/alt-alan-adlari.md) · [Yönlendirmeler](docs/yonlendirmeler.md) |
| Yedekleri zamanlayın, sitenizi veya tek bir dosyayı geri yükleyin. | [Yedekleme ve geri yükleme](docs/backup.md) |
| Dosyalarınızı düzenleyin ve veritabanınızı dışa aktarın. | [Dosya yöneticisi](docs/files.md) · [Veritabanı araçları](docs/veritabani-araclari.md) |
| Ziyaretçi trafiğini izleyin ve sitenizin ne zaman çevrimdışı kaldığını görün. | [Trafik](docs/trafik.md) · [Kesinti geçmişi](docs/uptime.md) |

Ayrıca [e-posta kutularını yönetebilir](docs/eposta-yonetimi.md), [kullanıcı yetkilerini düzenleyebilir](docs/users.md) ve [WordPress tarama sonuçlarını inceleyebilirsiniz](docs/tarama-raporlari.md).

## Kurulum ve ilk site

Kurulum için yönetici yetkisiyle SSH üzerinden erişebildiğiniz bir Linux sunucusu gerekir. Temiz kurulum **Ubuntu 22.04, Ubuntu 24.04 ve Debian 12** üzerinde denendi. Bu rehber **amd64** (Intel veya AMD, 64 bit) sunucular içindir. ARM64 desteği deneyseldir.

1. **Paneli kurun.** Sunucunuzda [v0.1.0 kurulum adımlarını](https://github.com/eraybektasdev/bektos/releases/tag/v0.1.0) uygulayın. Kurulum sonunda gösterilen tek kullanımlık kodu ilk giriş için saklayın.
2. **Panele bağlanın.** Varsayılan kurulumda panele yalnızca sunucu üzerinden erişebilirsiniz. Kendi bilgisayarınızda aşağıdaki komutu çalıştırın. `kullanici` yerine SSH kullanıcı adınızı, `SUNUCU` yerine sunucunuzun IP adresini yazın.

   ```bash
   ssh -L 8443:127.0.0.1:8443 kullanici@SUNUCU
   ```

3. **Yönetici hesabınızı oluşturun.** Terminali açık bırakın ve tarayıcınızda [http://localhost:8443](http://localhost:8443) adresine gidin. Kodu **Kurulum belirteci** alanına girin.
4. **Sitenizi ekleyin.** Alan adınızı sunucunuza yönlendirin. Panelde **Siteler → Yeni site** yolunu izleyip site türünü seçin. Mevcut bir WordPress yedeğiniz varsa **Siteler → İçe aktar** seçeneğini kullanın.
5. **İlk yedeğinizi alın.** Siteler listesinden alan adınıza tıklayın. **Yedekler → Şimdi yedekle** ile ilk yedeği oluşturun.

| Yeni site oluşturma | Site yedekleri |
| --- | --- |
| [![Yeni site sihirbazında WordPress seçili. Diğer seçenekler Next.js, statik site ve Node.js.](docs/screenshots/yeni-site.png)](docs/screenshots/yeni-site.png) | [![Yedekler sekmesinde geçmiş yedeklerin tarihleri, boyutları ve Şimdi yedekle düğmesi](docs/screenshots/yedekler.png)](docs/screenshots/yedekler.png) |

Paneli kendi alan adınızdan HTTPS ile açmak için [panel ayarlarına](docs/panel-security.md) bakın.

<details>
<summary>Alternatif kurulum ve geliştirici araçları</summary>

### Hızlı kurulum

`get.sh` son sürümün işlemcinize uygun paketini indirir ve SHA-256 özetini doğrular. Bu yöntem Ubuntu 24.04’te (amd64) hem temiz sunucuda ilk kurulum hem de mevcut kurulumun üstüne yükseltme olarak denendi. arm64 paketi henüz bir sunucuda denenmedi.

```bash
curl -fsSL https://github.com/eraybektasdev/bektos/releases/latest/download/get.sh | sudo bash
```

### Yerel geliştirme

[Katkı rehberindeki](CONTRIBUTING.md) gereksinimleri kurduktan sonra `make run` ile paneli simülasyon modunda açabilirsiniz. Bu modda gerçek site veya servis oluşturulmaz. Testler için `make test` çalıştırın.

### Kaynaktan kurulum (amd64)

```bash
make build
ssh kullanici@SUNUCU 'mkdir -p ~/bektos'
scp -r bin/linux install kullanici@SUNUCU:~/bektos/
ssh kullanici@SUNUCU 'cd ~/bektos && sudo bash install/install.sh ./linux'
```

[REST API](docs/api.md) · [MCP](docs/mcp.md) · [Mimari](ARCHITECTURE.md) · [Yol haritası](ROADMAP.md) · [Doğrulama sonuçları](docs/STATUS.md)

</details>

## Lisans ve güvenlik

bektOS [GNU AGPL-3.0](LICENSE) lisansıyla yayımlanır. Güvenlik açıklarını [özel bildirim kanalı](SECURITY.md) üzerinden iletin.
