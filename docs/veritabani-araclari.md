# Veritabanı araçları (WordPress siteleri)

Ekran: sol menü **Araçlar → Veritabanı araçları** (ya da Site sayfası → Dosya ve veri → "Veritabanı araçları"). Dört sekme: **Tablolar ve bakım**, **Döküm indir / yükle**, **Kullanıcı yetkileri**, **Uzaktan erişim**. Site ve veritabanı (ana ya da ek veritabanlarından biri) üstten seçilir.

**Serbest SQL çalıştırılmaz.** Her işlem tiplenmiş bir ajan işlemidir (`dbtools`, `dbdump`, `dbremote`; `internal/agent/dbtools.go`, doğrulama `internal/sites/dbtools.go`): ifadeler sabit şablonlardan kurulur, tablo/veritabanı/adres adları önce biçim (regex) sonra **canlı veritabanına karşı** doğrulanır. Yalnızca WordPress siteleri (veritabanı kullanmayan türler 400 alır).

## 1. Tablo bakımı
- Liste: ad, motor, satır tahmini, veri/dizin boyutu, **boş alan** (OPTIMIZE ile geri kazanılabilir). Görünümler (view) listelenmez.
- Eylemler: **check** (denetle, salt okunur), **analyze**, **optimize**, **repair**. Tablo seçilmezse tümü, seçilirse yalnız seçililer (en çok 200; adlar `^[A-Za-z0-9_$-]{1,64}$` ve canlı listede olmalı; olmayan ad işlemin tamamını reddeder, hiçbir şey çalışmaz). 40'ar tablo gruplanır; sonuç tablo başına `ok | warning | error` + ileti.
- **repair** tablo dosyalarını yeniden yazar ve okunamayan satırları silebilir: `confirm_domain` (alan adı) ister ve **önce otomatik yedek** alır; yedek alınamazsa hiçbir şey değiştirilmez. **optimize** çalışırken tabloyu kilitleyebilir ve diskte geçici yer ister (arayüz onay sorar).
- Askıdaki sitede bakım yapılmaz (okuma serbest).

## 2. SQL dökümü indirme
- `GET /sites/{id}/db/dump/download?db=` → `.sql.gz`. Ajan `mysqldump --single-transaction --quick | gzip` ile root-only geçici bir klasöre (`/var/tmp/bektos-dbdump.*`, `0700`) yazar, boyutu bildirir ve **akıtarak** gönderir (bellekte tutulmaz); akış bitince ya da kopunca geçici dosya silinir. İndirme eksik kalırsa (boyut tutmazsa) bağlantı kesilir: yarım döküm tam gibi görünmez.
- Döküm parola karmaları ve müşteri verisi içerir: **yalnızca tarayıcı oturumu** (API token'ı, salt okunur token ve izleyici rolü indiremez; müşteri yalnız kendi sitesini).
- Döküm dosya adı `<alan>-<db>-<tarih>.sql.gz`. Ek veritabanı için `db=<ad>`.

## 3. SQL dökümü yükleme / içe aktarma
İki adım (yükleme, sonra içe aktarma), ikisi de yalnızca tarayıcı oturumu:
1. `PUT /sites/{id}/db/uploads/{ad}` — gövde diske **akıtılır** (belleğe alınmaz; en çok 8 GB). Ad `.sql` ya da `.sql.gz` ile bitmeli (harf, rakam, `. _ -`; yol, `..`, gizli dosya yok). Dosya `incoming/sql-<site kimliği>-<ad>` olarak `0600` saklanır: bir sitenin yüklemesi başka sitenin içe aktarmasında kullanılamaz. `GET …/db/uploads` bekleyenleri, `DELETE …/db/uploads/{ad}` siler.
2. `POST /sites/{id}/db/import {db, file, wipe, confirm_domain}` — **her zaman alan adı onayı** ister (döküm aynı anahtarlı satırların üzerine yazar; `wipe:true` ise önce veritabanındaki tüm tablolar silinir).

Ajanın sırası: dosya var ve sembolik bağlantı değil → **otomatik güvenlik yedeği** (alınamazsa hiçbir şey değişmez) → dosya root-only geçici klasöre taşınır (`/var/tmp/bektos-dbimp.*`) → (`wipe` ise tablolar `DROP`) → **tek kullanımlık MariaDB kullanıcısı** (`bkimp_*`, parola kimlik dosyasında `0600`, komut satırında yok; yalnız hedef veritabanında `ALL`) ile `mysql` çalışır → kullanıcı ve geçici klasör **başarıda da hatada da** silinir. Döküm **root olarak çalışmaz**: başka sitenin veritabanına yazamaz/silemez, kullanıcı oluşturamaz, `GRANT` veremez, dosyaya yazamaz (e2e'de 6 kötü niyetli döküm denendi). İşlem 3 saate kadar sürebilir (`.sql.gz` akıtılarak açılır; `--max-allowed-packet=256M`).
- Hata olursa yanıt, dönülecek **güvenlik yedeğinin adını** içerir (Yedekler'den geri yüklenir). Başarısız içe aktarmada yüklenen dosya tüketilmiştir; yeniden yüklemek gerekir.
- Ana veritabanına yüklenince tablo öneki `wp-config.php` ile karşılaştırılır; uyuşmazsa **UYARI** adımı çıkar (site kurulum ekranı gösterebilir).
- İşlem sürerken ajan kilidi tutulur: sunucudaki diğer yönetim işlemleri sıraya girer (çok büyük dökümlerde bunu bilin). Uzun istek için panel sunucusunun yazma süresi bu uçta 3 saat 20 dakikaya uzatılır.

## 4. Kullanıcı-yetki matrisi (salt okunur)
`GET /sites/{id}/db/privileges`: sitenin MariaDB kullanıcıları (`w<11 hex>` ve `_ek`'li olanlar; **başka sitelerin kullanıcıları görünmez**) satırlarda, sitenin veritabanları sütunlarda. Hücre: **Tam yetki** (bu veritabanı üzerindeki tüm yetkiler) / **Kısmi** (ayrıntı rozetin üstünde) / yok. Uyarılar: kendi veritabanında yetkisi yok, başka veritabanına da yetkili, sitenin dışındaki şemalara yetkili, sunucu geneli yetki, `GRANT OPTION`, uzak adresten bağlanabilir. Ekran yetki **değiştirmez**.

## 5. Uzaktan erişim izin listesi (varsayılan KAPALI)
İki katman:
- **Sunucu anahtarı (yalnız yönetici, yalnız oturum):** `GET|PUT /api/v1/system/db-remote`. Varsayılanda MariaDB yalnızca `127.0.0.1`'de dinler. Açmak `/etc/mysql/mariadb.conf.d/99-bektos-remote.cnf` (`bind-address = 0.0.0.0`) yazar ve **MariaDB'yi yeniden başlatır** (birkaç saniye tüm sitelerin veritabanı erişilemez): `confirm: "mariadb"` ister. Başlatma ya da dinleme başarısızsa dosya geri alınır. Kapatmak: uzak hesap varsa `drop_entries:true` olmadan reddedilir; hesapları siler, dosyayı kaldırır, yeniden başlatır. Dinleme panelin dosyasından gelmiyorsa (başka yapılandırma) kapatma elle yapılır, panel söyler. Güvenlik duvarı sıkı kipteyse ve 3306 açık değilse ekran uyarır (panel portu kendisi açmaz).
- **Site bazlı izin listesi:** `GET|POST|DELETE /sites/{id}/db/remote`. Her giriş, **o adrese özel** bir MariaDB hesabıdır (`'<kullanıcı>'@'<adres>'`, rastgele 24 karakter parola, yalnız seçili veritabanında `ALL`, ana kullanıcıyla aynı bağlantı sınırı). Kabul edilen adres: tek IPv4, IPv4 CIDR (**en geniş /24**) ya da tek IPv6 adresi; `%`, joker, ad, boş/loopback/multicast/link-local adresler reddedilir. Site başına en çok 10 giriş. Sunucu anahtarı kapalıyken ekleme reddedilir. **Parola yalnızca oluşturma yanıtında** bir kez gösterilir, saklanmaz, denetime/günlüğe yazılmaz; ekleme ve silme **yalnız tarayıcı oturumu** (token yetmez). Silme adresi yazdırır (`confirm`), hesabın açık uzak oturumlarını keser ve hesabı siler.
- Hesaplar MariaDB'dedir (`mysql.user` tek doğruluk kaynağı). Ek veritabanı ya da site silinince onun uzak hesapları da silinir; Kaynak limitleri'ndeki bağlantı sınırı uzak hesaplara da uygulanır.

## Yetki ve denetim
- Yönetici ve müşteri (kendi sitesi) yazabilir; izleyici ve salt okunur token yalnız okur; token yalnız `database` kaynağında (`/sites/{id}/db*`) bakımı yapabilir, döküm/yükleme/içe aktarma/uzak hesap işlemleri oturum ister. Sunucu anahtarı yalnız yönetici oturumudur.
- Denetim kaydı: `db.maintain`, `db.dump.download`, `db.upload`, `db.upload.delete`, `db.import`, `db.remote.add`, `db.remote.delete`, `server.db-remote.enable|disable` (başarısızlar `.failed`). Parola hiçbir kayıtta yoktur.
- MCP: `list_db_tables`, `maintain_db_tables` (repair `confirm_domain` ister), `get_db_privileges`, `get_db_remote_access`. Döküm, içe aktarma, uzak hesap ve sunucu anahtarı MCP'de yoktur.

## Sınırlar
- Uzak hesaplar yedeğe girmez (yedekte `db.sql` vardır, MariaDB hesapları yoktur); geri yüklemeden sonra gerekirse yeniden ekleyin. Klonlama ve canlıya aktarma uzak hesapları taşımaz.
- MariaDB bağlantıyı istemci adresine göre eşler; sunucu bağlantı için ters DNS çözerse "Host 'ad' is not allowed" iletisi adresin değil adın yazılmasıdır, izin yine IP üzerinden verilir. Proxy/NAT arkasındaki istemcinin görünen adresi izin verilen adres olmalıdır.
- Uzak bağlantı **TLS'siz** olabilir (panel sunucuya sertifika kurmaz): parolayı ağda düz gider. Hassas veri için SSH tüneli ya da VPN tercih edin; MariaDB TLS yapılandırması bu sürümde yok.
- Büyük `optimize`/`repair`/içe aktarma ajan kilidini uzun süre tutar; bu sırada diğer yönetim işlemleri bekler. Disk dolu ise içe aktarma MariaDB hatasıyla biter (güvenlik yedeği disk alanı da ister). Yükleme boyutu için disk kotası denetimi yoktur.
- Ek veritabanlarının görünümleri/tetikleyicileri dökümde mysqldump'ın varsayılanıyla gelir; saklı yordam ve olaylar (`--routines --events`) dökümde YOK.
- Yükleme sırasında ilerleme çubuğu yoktur (yalnız "Yükleniyor…" iletisi).
