# bektoswp: ücretsiz WordPress zafiyet veritabanı

bektOS panelinin güvenlik taraması, hangi eklenti/tema sürümünün açıklı olduğunu `bektoswp` veritabanından öğrenir.
Anahtar, hesap veya ücret gerekmez.

## Veri nereden geliyor
| Kaynak | Ne | Not |
|---|---|---|
| **NVD** (ABD Ulusal Zafiyet Veritabanı) | WordPress'i hedefleyen CVE kayıtları (~16.500) | Kamuya açık, ücretsiz. Hız sınırı: anahtarsız 30 sn'de 5 istek, bu yüzden ilk derleme ~2 dk sürer. İsteğe bağlı `NVD_API_KEY` ortam değişkeni bunu hızlandırır. |
| **Topluluk kayıtları** | `internal/bektoswp/advisories/*.json` | Elle yazılan, doğrulanmış kayıtlar. Pull request ile eklenir. |

Panel veritabanını ilk açılışta (yoksa) ve sonra günde bir kendisi derler (`-auto-update=false` ile kapatılır).
Elle: Panel → *Güvenlik veritabanı → Şimdi güncelle*, ya da komut satırı:

```bash
go run ./cmd/bektoswp build -out feed.json            # NVD + topluluk
go run ./cmd/bektoswp build -out feed.json -offline   # yalnızca topluluk kayıtları
go run ./cmd/bektoswp check                           # topluluk kayıtlarını doğrula
go run ./cmd/bektoswp lookup -feed feed.json plugin contact-form-7 5.3.1
```

## Topluluk kaydı ekleme
`internal/bektoswp/advisories/BWP-<yıl>-<sıra>.json` (örnek biçim: `internal/bektoswp/advisories/example.json`):

```json
{
  "id": "BWP-2026-0001",
  "title": "Foo eklentisinde kimlik doğrulamasız SQL enjeksiyonu",
  "type": "plugin",
  "slug": "foo",
  "affected": ">=1.0.0 <2.5.1",
  "patched": ["2.5.1"],
  "severity": "high",
  "cvss": 8.8,
  "cve": "CVE-2026-0000",
  "references": ["https://..."]
}
```

- `type`: `plugin`, `theme` veya `core`. `slug`: wordpress.org adresindeki ad.
- `affected`: en fazla iki koşul. `<`, `<=`, `>`, `>=`, `=` ya da `*` (tüm sürümler).
- Göndermeden önce `go run ./cmd/bektoswp check` çalıştırın. Her kaydın bir kaynağı (`references`) olmalı.

## Sınırlar (dürüst liste)
- **Kapsam Patchstack/Wordfence kadar geniş değil.** Onlar kendi araştırmacılarıyla CVE öncesi açıkları da toplar. NVD yalnızca CVE atanmış kayıtları içerir ve WordPress eklentilerini geç ve eksik işler.
  Örneğin NVD'de Elementor'un ana eklentisi `elementor` adıyla yoktur.
- **Ad eşleştirme tahminidir.** NVD ürün adları (`contact_form_7_plugin`) wordpress.org slug'ından farklı olabilir. Ad `-` ile normalleştirilir ve `-plugin`/`-theme` soneki atılarak iki ad denenir. Kaçan eşleşmeler olur.
- **Tür belirsizliği.** NVD eklenti/tema ayrımı yapmaz. Ayrımı olmayan kayıtlar hem eklenti hem tema olarak aranır (`any`).
- **Sahte alarm riski.** NVD verisi bazen "tüm sürümler" der. Çekirdek için sınırsız aralıklar bilerek yok sayılır. Şüpheli bir eşleşme görürseniz issue açın.
- **Sanal yama (virtual patching) yok.** Patchstack'in sanal yama özelliğinin karşılığı yoktur. Burada yalnızca tespit ve öneri vardır.
