# Kullanıcılar ve roller

**Kullanıcılar** sayfası (yalnızca yönetici) ekip arkadaşları ve müşteriler için hesap açar.

| Rol | Yapabildikleri |
|---|---|
| **Yönetici** | Her şey, kullanıcı yönetimi dahil. |
| **İzleyici** | Panelin tamamını görür; hiçbir şeyi değiştiremez. Dosya içeriklerini, kullanıcı ve token listesini göremez. |
| **Bayi** | Yönetici tarafından açılır (Hesap → Bayiler). Kendi müşterilerini ve sitelerini (yalnız WordPress/statik) kotası dahilinde yönetir; başka bayinin/yöneticinin verisine, kullanıcı, token ve ayarlara giremez. Ayrıntı: [bayiler.md](bayiler.md). |
| **Müşteri** | Yalnızca kendisine atanan sitelerde yedek, dosya, veritabanı, PHP, zamanlı görev, tarama işlemleri. Site oluşturamaz, silemez, klonlayamaz; güvenlik duvarı, e-posta, DNS, bildirim, kullanıcı ve token ayarlarına giremez; diğer müşterilerin sitelerini göremez. |

- Her hesap kendi parolasını ve 2FA'sını yönetebilir (Ayarlar).
- Yetki kontrolü sunucuda tek bir yerde yapılır (arayüzde gizlemek yetmez): yasak bir adres 403 döner. Site ataması değiştirilince erişim anında değişir; kullanıcı silinince oturumları hemen kapanır.
- Kendinizi ve son yöneticiyi silemezsiniz.
- Kullanıcı yönetimi yalnızca tarayıcı oturumuyla yapılır, API token'ı ile yapılamaz.

## Hesap yönetimi: Kullanıcı erişimi (yönetici)

Hesap açmak ve site atamak için **Kullanıcılar**, var olan hesapları yönetmek için **Kullanıcı erişimi** sayfası kullanılır (Kullanıcılar sayfasındaki "Erişim, oturumlar ve giriş geçmişi" düğmesinden de açılır).

| İşlem | API (yalnızca yönetici, tarayıcı oturumu) | Not |
|---|---|---|
| E-posta, rol, parola düzenle | `PATCH /api/v1/users/{id}` gövde: `email`, `role`, `password` (yalnızca gönderilenler değişir) | Hepsi doğrulanmadan hiçbiri uygulanmaz. E-posta boş = sil; büyük/küçük harf duyarsız benzersiz (409). Parola 10-72 **bayt** (bcrypt sınırı; Türkçe karakterler 2 bayt sayılır): kurulum, kullanıcı, bayi ve parola değiştirme uçlarının hepsi aşımda anlaşılır 400 döner. |
| Askıya al | `POST /api/v1/users/{id}/suspend` gövde: `{"reason": "…"}` (isteğe bağlı, ≤200) | Giriş yapamaz, açık oturumları aynı anda silinir. Veri, site ataması ve paket korunur. Zaten askıdaysa değişiklik yapmaz. |
| Etkinleştir | `POST /api/v1/users/{id}/resume` | |
| Açık oturumlar | `GET /api/v1/users/{id}/sessions` | `id` (çerezin özetinin ilk 16 karakteri; çerezin kendisi değil), `ip`, `user_agent`, `created_at`, `expires_at`, `current`. |
| Oturumu sonlandır | `DELETE /api/v1/users/{id}/sessions/{sid}` | |
| Tüm oturumları kapat | `DELETE /api/v1/users/{id}/sessions` | Yanıt `{"revoked": n}`. Kendi hesabınızda geçerli oturum korunur. |
| Giriş geçmişi (kullanıcı) | `GET /api/v1/users/{id}/logins?status=ok\|failed&ip=&page=&per_page=` | Yeniden eskiye, `{items,total,page,per_page,pages}`. |
| Giriş geçmişi (tümü) | `GET /api/v1/logins?username=&status=&ip=&page=&per_page=` | Bilinmeyen kullanıcı adıyla yapılan denemeler dahil. |

Giriş kaydı: zaman, kullanıcı adı, IP, tarayıcı, sonuç ve başarısızlık nedeni (`bad_password`, `unknown_user`, `bad_code`, `disabled`). Kayıtlar en çok 180 gün ve 50000 satır tutulur; kullanıcı listesi `last_login` ve açık oturum sayısını (`sessions`) gösterir. Bilinmeyen kullanıcı adları yalnızca giriş geçmişine yazılır (denetim kaydını şişirmez), kontrol karakterleri temizlenir ve 64 karaktere kısaltılır. IP, `clientIP` kuralıyla (güvenilir ters vekil varsa `X-Forwarded-For`) belirlenir.

Koruma kuralları (sunucuda uygulanır, arayüz yalnızca yansıtır; reddedilen işlem denetim kaydına `user.update.failed` / `user.suspend.failed` olarak yazılır):
- **Kendinizi kilitleyemezsiniz:** kendi hesabınızı askıya alamaz, kendi rolünüzü değiştiremez ve parolanızı bu uçtan sıfırlayamazsınız (parola için Ayarlar'daki mevcut-parola doğrulamalı akış). Kendi e-postanızı değiştirebilirsiniz.
- **Son aktif yönetici** düşürülemez, askıya alınamaz, silinemez. Askıdaki yönetici "aktif" sayılmaz. İşlemler tek kilit altında sıralanır: iki yönetici aynı anda birbirini düşürmeye çalışsa bile en az biri kalır.
- Parola sıfırlanınca hedef kullanıcının tüm oturumları kapanır; askıdaki hesabın çerezi geçersizdir (oturumu doğrulayan sorgu askıdaki hesapları dışlar).
- Müşteri rolünden çıkarılan hesabın site atamaları ve paketi silinir (eski erişim, tekrar müşteri yapılınca sessizce geri gelmesin diye).
- Askıdaki müşteri adına "müşteri olarak gir" yapılamaz.
- Askıdaki hesap, **parolayı doğru girerse** neden bildirimi görür ("hesabınız askıya alınmış", 403); yanlış parolada her zaman genel hata döner (hesabın varlığı sızmaz).
- Askı yalnızca panel hesabını kapatır; hesabın oluşturduğu API token'ları ve sunucudaki SFTP hesapları ayrıdır (bkz. api-izinleri.md, sftp.md).

## Oturumlarım (her rol)

**Oturumlarım** sayfası kendi hesabınızın açık oturumlarını ve giriş geçmişini gösterir: `GET /api/v1/me/sessions`, `DELETE /api/v1/me/sessions/{sid}`, `DELETE /api/v1/me/sessions` (geçerli oturum dışındakileri kapatır), `GET /api/v1/me/logins`. Geçerli oturumu bu uçlarla kapatamazsınız (çıkış yapın); başkasının oturumuna dokunamazsınız (404). Müşteri ve izleyici de kullanabilir; token ile çağrılamaz.

Denetim kaydı işlemleri: `user.update`, `user.suspend`, `user.resume`, `user.session.revoke`, `user.sessions.revoke`, `session.revoke`, `session.revoke_others`, askıdaki hesaba giriş denemesi için `login.failed`.

## Sınırlar
- Müşteriler panel kullanıcısıdır; sunucuda SFTP/SSH hesabı değildir (bkz. SFTP).
- Fatura yok; kota yalnız bayilere uygulanır (yalnız yeni açılışı engeller, bkz. bayiler.md). Roller: yönetici, izleyici, müşteri, bayi. Bayi rolü Kullanıcılar sayfasından verilemez ve değiştirilemez; hesap Bayiler sayfasından açılır.
- Oturum süresi 24 saattir ve kullanımla uzamaz; "son görülme" izlenmez (yalnızca açılış zamanı ve adresi). Oturum listesi tarayıcı kimliğini (User-Agent) olduğu gibi kısaltarak gösterir, doğrulamaz.
- Hesap birleştirme, e-posta doğrulaması ve "parolamı unuttum" e-postası yok: e-posta yalnızca iletişim bilgisidir. Parola sıfırlama yönetici tarafından yapılır.
- Giriş geçmişi hız sınırlayıcıdan sonraki (429) denemeleri kaydetmez; saldırı sırasında tablo şişmez.
- Müşteri, atanan sitesinde dosya yöneticisiyle o sitenin tüm dosyalarını (wp-config.php dahil) okuyabilir; bu kendi sitesidir.
- API token'ları (AI ajan) rol sisteminden bağımsızdır, yöneticiler oluşturur. İstenirse belirli sitelere kısıtlanabilir (bkz. api-izinleri.md, Site kısıtı).
