# Zafiyet taraması raporları ve toplu tarama

WordPress sitelerinin zafiyet taraması (çekirdek, eklenti ve tema sürümlerini `bektoswp` veritabanıyla karşılaştırır; değişmiş çekirdek dosyalarını ve yüklemelerdeki PHP dosyalarını arar) her çalıştığında raporu kaydedilir. Bu sayfa kaydedilmiş raporları görme ve tüm siteleri tek seferde tarama içindir. Zararlı yazılım (dosya imzası) taraması ayrıdır: `malware.md`.

## Panelde
- **Güvenlik → Tarama merkezi:** tüm WordPress siteleri tek listede. Her satırda son tarama zamanı ("3 gün önce"), puan (100 = bulgu yok), önem derecesine göre bulgu sayıları, "taranmadı" ya da "eski" (7 günden eski) işareti. **Rapor** ayrıntıyı açar: bulgu başına önem, tür (zafiyet / bütünlük / güncel değil / web shell), CVE, ne yapılacağı. **Tara / Yeniden tara** o siteyi tarar.
- **Tüm siteleri tara** (yalnızca yönetici): WordPress sitelerini sırayla (en fazla 2 eşzamanlı) tarar, ilerleme "3/12" olarak görünür, hata veren site diğerlerini durdurmaz. "Kalanları durdur" sürmekte olan taramayı bitirip kalanları atlar; sayfadan ayrılırsanız da kalan siteler taranmaz. Başlatmadan önce onay istenir. Askıdaki siteler de taranır (dosyalar yerinde olduğu için tarama çalışır; satırda "askıda" yazar).
- **Siteler → (site) → Güvenlik:** o sitenin son raporu ve **Yeniden tara**. Müşteri rolü kendi sitesinin raporunu görür ve tarayabilir; izleyici raporları görür, tarayamaz.
- Siteler tablosundaki "Güvenlik taraması" eylemi taramayı yapıp Güvenlik sayfasında raporu açık gösterir.

## API
| Uç | Ne |
|---|---|
| `GET /api/v1/security/scans` | Tüm WordPress sitelerinin son tarama **özeti**: `sites[]` (`site_id`, `domain`, `status`, `scanned`, `at`, `score`, `findings`, `counts{critical,high,medium,low,info}`, `core`, `plugins`, `themes`, `vuln_db`, `error`) ve `totals` (`sites`, `scanned`, `never`, `findings`, `critical`, `high`, `medium`, `low`). Hiç taranmamış site `scanned: false`. Bulgu ayrıntısı ve düzeltme metni yoktur. |
| `GET /api/v1/sites/{id}/scan` | Bir sitenin tam son raporu (404: henüz taranmadı). |
| `POST /api/v1/sites/{id}/scan` | Siteyi tarar, raporu kaydeder, denetim kaydı (`site.scan`) yazar; orta ve üstü bulgu varsa `security_scan` bildirimi üretir. |

**Toplu tarama** sunucuda tek uç değildir; arayüz her WordPress sitesi için `POST /sites/{id}/scan` çağırır. API ile aynısı için `GET /security/scans` ile site listesini alıp her biri için tarayın (site başına birkaç saniye ile bir dakika sürebilir; uzun HTTP isteğinden kaçınmak için bilerek böyle tasarlandı). Her tarama ayrı denetim kaydı bırakır.

## Yetkiler
- `GET /security/scans` yalnızca **yönetici** ve **izleyici** rolü ile, tam/okuma token'ı ya da `security` okuma izni olan özel token ile çalışır. **Müşteri** rolü ve **siteye kısıtlı token** bu genel özeti göremez (403); onlar yalnızca kendi sitelerinin `GET /sites/{id}/scan` raporunu okur. Gerekçe: genel özet başka sitelerin alan adlarını ve güvenlik durumunu ifşa eder.
- Salt okunur token tarama çalıştırabilir (tarama siteyi değiştirmez).
- Yazan bir uç yoktur; rapor silme ya da düzenleme yok (site silinince raporu da silinir).

## MCP
`list_scan_reports` (salt okunur): özetin aynısı. Ayrıntı için `get_last_scan`, yenilemek için `scan_site`.

## Sınırlar
- Tarama zamanlanmış çalışmaz; rapor en son elle yapılan taramanın sonucudur, 7 günden eskiyse "eski" işaretlenir.
- Site başına yalnızca **son** rapor saklanır; geçmiş ve karşılaştırma yok.
- Zafiyet veritabanı yüklü değilse bilinen açıklar kontrol edilemez; rapor bunu belirtir (Güvenlik sayfasından veritabanını güncelleyin).
- Statik, Next.js ve Node.js sitelerinde zafiyet taraması yoktur (yalnızca zararlı yazılım taraması).
- Toplu tarama tarayıcıdan yürütülür: sekme kapanırsa kalanlar taranmaz (süren tek tarama sunucuda biter).
