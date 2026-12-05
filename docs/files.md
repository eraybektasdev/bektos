# Dosya yöneticisi

Panel → WordPress sitesi → *Dosyalar*: klasörlerde gezin, metin dosyası düzenleyin, dosya yükleyin/indirin, klasör oluşturun, ad değiştirin, silin.
API: `GET /sites/{id}/files?path=`, `GET|PUT /sites/{id}/files/content`, `POST …/files/mkdir`, `POST …/files/rename`, `DELETE …/files?path=`. MCP: `list_files`, `read_file`, `write_file`, `delete_file`.

## Güvenlik modeli
- **Her işlem sitenin kendi sıradan kullanıcısı olarak çalışır** (root değil); yani dosya yöneticisi sitenin PHP kodundan fazlasını yapamaz.
- Yollar temizlenir, `realpath` ile çözülür ve **site klasörünün (`public/`) dışına çıkamaz**; dışarı işaret eden sembolik bağlantılar reddedilir. Silme/ad değiştirme bağlantının kendisine uygulanır, gösterdiği hedefe değil.
- **`wp-config.php` (veritabanı parolası) listede görünmez; okunamaz, yazılamaz, silinemez, taşınamaz** (bir bağlantı üzerinden bile).
- Yazma geçici dosya + `mv` ile yapılır (yarım dosya kalmaz), eski dosya modu korunur.
- İndirilen dosya her zaman `application/octet-stream` + `attachment` + `nosniff` + `sandbox` CSP ile gelir; tarayıcıda sayfa gibi çalışamaz.
- Her yazma/silme/ad değiştirme denetim kaydına işlenir. Salt okunur token yazamaz/silemez ama dosya içeriğini okuyabilir.

## Sınırlar
- Yalnızca WordPress siteleri (Next.js/Node kodu git'ten gelir, `.env` panelden yönetilir).
- Dosya başına en fazla 5 MB (düzenleyici için 1 MB). Büyük dosyalar için SFTP henüz yok.
- Silme geri alınamaz (Çöp kutusu yok); önemli değişiklikten önce yedek alın.
- İzin (chmod/chown), sıkıştırma/açma, arama yok.
- `.php` yüklemek mümkündür: yüklediğiniz kod sitede çalışır. Kendi ürettiğiniz dosyalar dışında dikkatli olun.
