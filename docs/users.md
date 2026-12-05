# Kullanıcılar ve roller

**Kullanıcılar** sayfası (yalnızca yönetici) ekip arkadaşları ve müşteriler için hesap açar.

| Rol | Yapabildikleri |
|---|---|
| **Yönetici** | Her şey, kullanıcı yönetimi dahil. |
| **İzleyici** | Panelin tamamını görür; hiçbir şeyi değiştiremez. Dosya içeriklerini, kullanıcı ve token listesini göremez. |
| **Müşteri** | Yalnızca kendisine atanan sitelerde yedek, dosya, veritabanı, PHP, zamanlı görev, tarama işlemleri. Site oluşturamaz, silemez, klonlayamaz; güvenlik duvarı, e-posta, DNS, bildirim, kullanıcı ve token ayarlarına giremez; diğer müşterilerin sitelerini göremez. |

- Her hesap kendi parolasını ve 2FA'sını yönetebilir (Ayarlar).
- Yetki kontrolü sunucuda tek bir yerde yapılır (arayüzde gizlemek yetmez): yasak bir adres 403 döner. Site ataması değiştirilince erişim anında değişir; kullanıcı silinince oturumları hemen kapanır.
- Kendinizi ve son yöneticiyi silemezsiniz.
- Kullanıcı yönetimi yalnızca tarayıcı oturumuyla yapılır, API token'ı ile yapılamaz.

## Sınırlar
- Müşteriler panel kullanıcısıdır; sunucuda SFTP/SSH hesabı değildir (bkz. SFTP).
- Kota ve fatura yok; rol sayısı sabit (üçü).
- Müşteri, atanan sitesinde dosya yöneticisiyle o sitenin tüm dosyalarını (wp-config.php dahil) okuyabilir; bu kendi sitesidir.
- API token'ları (AI ajan) rol sisteminden bağımsızdır, yöneticiler oluşturur.
