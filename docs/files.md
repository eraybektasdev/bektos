# Dosya yöneticisi

Panel → **Dosya yöneticisi** ekranı (menü: Araçlar; site sayfasında *Dosyalar*): klasörlerde gezin, metin dosyası düzenleyin, dosya yükleyin/indirin, klasör oluşturun, ad değiştirin, **izin (chmod)** verin, **zip'leyin / zip açın**, silin (**çöp kutusu**). WordPress, statik ve **Node.js / Next.js** siteleri için çalışır.

API: `GET /sites/{id}/files?path=`, `GET|PUT …/files/content`, `POST …/files/mkdir`, `POST …/files/rename`, `POST …/files/chmod`, `POST …/files/zip`, `POST …/files/unzip`, `DELETE …/files?path=` (çöp kutusuna taşır; `&permanent=1` kalıcı siler), `GET …/files/trash`, `POST …/files/trash/restore`, `DELETE …/files/trash?id=` (öğeyi kalıcı sil) ve `DELETE …/files/trash` (çöpü boşalt).
MCP: `list_files`, `read_file`, `write_file`, `delete_file` (çöpe taşır), `chmod_file`, `zip_files`, `unzip_file`, `list_trash`, `restore_trash_item`.

## Kök klasör
- WordPress ve statik sitelerde sitenin web kökü (`public/`).
- Node.js / Next.js sitelerinde **yayındaki güncel sürüm** (`current`, yani `releases/<zaman>`). Bu klasör git'ten derlenmiş koddur: yeni bir dağıtım yeni bir sürüm kurar ve buradaki elle değişiklikler yeni sürümde olmaz; uygulama dosyalardaki değişikliği ancak yeniden başlatılınca görür. Ortam değişkenleri (`.env`), önceki sürümler (`releases/`) ve çöp kutusu bu klasörün dışındadır; dosya yöneticisi onlara erişemez. Ekran bunu bir uyarıyla belirtir.

## Güvenlik modeli
- **Her işlem sitenin kendi sıradan kullanıcısı olarak çalışır** (root değil); yani dosya yöneticisi sitenin PHP kodundan fazlasını yapamaz.
- Yollar temizlenir, `realpath` ile çözülür ve **kök klasörün dışına çıkamaz** (`..` kök içinde kalır); dışarı işaret eden sembolik bağlantılar reddedilir. Silme ve ad değiştirme bağlantının kendisine uygulanır (hedefe dokunulmaz); okuma, yazma ve izin değiştirme bağlantı üzerinden reddedilir.
- **`wp-config.php` (veritabanı parolası) listede görünmez; okunamaz, yazılamaz, silinemez, taşınamaz, zip'e girmez, izni değişmez** (bir bağlantı üzerinden bile).
- Yazma geçici dosya + `mv` ile yapılır (yarım dosya kalmaz), eski dosya modu korunur.
- İndirilen dosya her zaman `application/octet-stream` + `attachment` + `nosniff` + `sandbox` CSP ile gelir; tarayıcıda sayfa gibi çalışamaz.
- Her yazma/silme/ad değiştirme/izin/zip/unzip/çöp işlemi denetim kaydına işlenir (`files.write`, `files.trash`, `files.chmod`, `files.zip`, `files.unzip`, `files.trash.restore`, `files.trash.purge`, `files.trash.empty`…). Salt okunur token yazamaz ama dosya içeriğini okuyabilir.

## İzin (chmod)
- Üç haneli sekizlik (`644`, `755`). Kurallar sunucuda ve ajanda ayrı ayrı denetlenir: **sahip dosyada en az okuma+yazma (6), klasörde okuma+yazma+girme (7)** kalmalı (site kendini kilitleyemez); **herkese yazma izni (…2, …3, …6, …7) verilemez** (777 gibi); setuid/setgid/sticky bitleri verilemez. Sembolik bağlantıya, `wp-config.php`'ye ve kök klasöre izin değiştirilemez.
- Klasör için "altındaki her şeye uygula" (özyinelemeli): dosyalara `mode`, klasörlere `dir_mode` verilir; bağlantılar izlenmez, bağlantı hedeflerine dokunulmaz.

## Zip / unzip
- **Zip**: seçilen en çok 200 öğe, en çok 1 GB (sıkıştırılmamış) yeni bir `.zip` dosyasına paketlenir; var olan dosyanın üzerine yazılmaz; arşiv kendi içine alınmaz, bağlantılar izlenmez (bağlantı olarak saklanır; ama içinde bağlantı olan arşiv sonradan açılamaz), `wp-config.php` eklenmez. Arşiv geçici adla yazılıp yeniden adlandırılır.
- **Unzip**: varsayılan olarak var olan dosyaların üzerine **yazmaz** (atlar). *Üzerine yaz* seçeneği sitenin alan adını yazarak onaylanır (`confirm_domain`; eski içerik geri alınamaz, önce yedek alın). Giriş listesi akışla, kırpılmadan okunur (büyük arşivde ortadaki bir bağlantı ya da kötü yol gizlenemez). Reddedilenler: `..` / mutlak yol içeren, **sembolik bağlantı içeren**, bozuk, 100.000'den fazla girişli ya da 2 GB'tan fazlaya açılacak arşivler (zip bombası). Çıkan dosyaların sahibi site kullanıcısıdır; `wp-config.php` arşivden çıkarılmaz. MCP'de üzerine yazma yoktur.
- Sunucuda `zip` ve `unzip` paketleri gerekir (`install/install.sh` kurar).

## Çöp kutusu
- **Sil** önce çöp kutusuna taşır (`<site klasörü>/.trash/`): web kökünün **dışındadır** (yayınlanmaz, yedeklere girmez) ama site diskinden yer kaplar. Öğeler **30 gün** sonra kendiliğinden silinir; en çok 500 öğe tutulur (dolunca yeni silme reddedilir: önce çöpü boşaltın).
- **Geri getir**: eski yerine döner, öğenin sahibi site kullanıcısıdır. Orada aynı adlı öğe varsa ya da klasör yoksa üzerine yazılmaz, hata verir; ekran başka bir konum sorar (`to`).
- **Kalıcı sil** ve **çöpü boşalt** geri alınamaz: alan adı onayı ister (`confirm_domain`). `DELETE …/files?path=…&permanent=1` çöpü atlayıp doğrudan siler (API; arayüzde yok, MCP'de yok).
- MCP `delete_file` çöpe taşır; kalıcı silme ve çöpü boşaltma MCP'de bilerek yoktur.

## Sınırlar
- Dosya başına en fazla 5 MB yüklenir (düzenleyici için 1 MB); büyük dosyalar için SFTP kullanın ([sftp.md](sftp.md): klasöre kilitli ek hesaplar).
- chown, arama, toplu taşıma/kopyalama yok.
- Çöp kutusu Node/Next'te de site klasöründedir (sürüm klasöründe değil): yeni dağıtım onu silmez.
- `.php` yüklemek mümkündür: yüklediğiniz kod sitede çalışır. Kendi ürettiğiniz dosyalar dışında dikkatli olun.
- Test: `test/e2e-sftp2.sh` (bölüm 9-12), regresyon `test/e2e-files.sh`.
