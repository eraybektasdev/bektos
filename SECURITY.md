# Güvenlik politikası

bektOS bir sunucu yönetim paneli olduğu için güvenlik açıkları ciddiye alınır.

## Desteklenen sürümler
Proje henüz alfa aşamasındadır; yalnızca `main` dalının son hali desteklenir.

## Açık bildirme
Güvenlik açığını **herkese açık issue olarak açmayın.** Bunun yerine:

- GitHub'da **Security → Report a vulnerability** (özel güvenlik bildirimi) kullanın: <https://github.com/eraybektasdev/bektos/security/advisories/new>.

Herkese açık bir iletişim e-postası yayımlamıyoruz; bildirimler yalnızca bu özel kanaldan alınır.

Bildirimde şunlar yardımcı olur: etkilenen bileşen (paneld, panel-agent, arayüz, kurulum betiği), tekrar adımları, etki, varsa önerilen düzeltme.

Hedeflerimiz (en iyi çaba): 7 gün içinde yanıt, 90 gün içinde düzeltme ve eşgüdümlü açıklama.

## Kapsam ve bilinen tasarım sınırları
- `panel-agent` root yetkisiyle çalışır; yalnızca tipli işlemleri kabul eder. Bu sınırı aşan her bulgu kritik sayılır.
- Sitelerin ana SFTP girişi varsayılan olarak chroot'suzdur (belgelenmiş tasarım, `docs/sftp.md`); site başına "Yalnızca site klasörünü göster" ile `/srv/sites` içine kilitlenebilir. Ek SFTP hesapları chroot'ludur.
- Giden e-posta teslimi, spam filtresi ve virüs taraması kapsam dışıdır (bkz. `docs/mail.md`).
- Proje alfa aşamasındadır ve bağımsız bir dış güvenlik incelemesinden geçmemiştir; üretimde müşteri verisiyle kullanmadan önce kendi değerlendirmenizi yapın.

Bkz. [Panel güvenliği](docs/panel-security.md), [bilinen sınırlamalar](docs/STATUS.md) ve [9 Aralık 2026 tarihli iç denetim raporu](docs/history/denetim-2026-12-09.md).
