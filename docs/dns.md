# Alan adı / DNS (Cloudflare)

**Alan adı / DNS** sayfası, Cloudflare hesabınızdaki DNS kayıtlarını panelden yönetir.

1. Cloudflare'de *Zone → DNS → Edit* izinli bir API anahtarı oluşturun, panele yapıştırın. Anahtar kaydedilmeden önce doğrulanır; kaydedildikten sonra bir daha gösterilmez.
2. Bu sunucunun genel IP adresini girin.
3. **Yönlendir**: `alan.com` ve `www.alan.com` için A/AAAA kaydı yazar ya da var olanı günceller. Proxy kapalı yazılır; Caddy'nin SSL sertifikasını otomatik alabilmesi için.
4. Kayıt listesinden A, AAAA, CNAME, TXT, MX, CAA kayıtları eklenip silinebilir.

## Güvenlik
- Kayıt ekleme/silme, yönlendirme ve anahtar değişimi yalnızca tarayıcı oturumuyla yapılır; API token'ı (AI ajan) kayıtları **okuyabilir**, değiştiremez.
- Yalnızca `api.cloudflare.com` ile konuşulur; bölge/kayıt kimlikleri 32 karakterlik onaltılık olmalıdır, ad ve değerde satır sonu reddedilir.

## Sınırlar
- Yalnızca Cloudflare. Başka DNS sağlayıcıları ve gömülü DNS sunucusu yok.
- Cloudflare'in 50'den fazla bölge ve 200'den fazla kayıt için sayfalaması desteklenmiyor.
- Gerçek Cloudflare hesabıyla denenmedi; sahte bir API sunucusuyla test edildi.
