# Katkı rehberi

bektOS'a katkı vermek istediğiniz için teşekkürler. Bu belge geliştirme ortamını, test komutlarını ve proje kurallarını özetler. Başlamadan önce `docs/STATUS.md` dosyasını okuyun (dal durumu, test ortamları, doğrulama durumu, bilinen eksikler).

## Geliştirme ortamı
- Go (sürüm `go.mod` içinde yazılıdır).
- Node.js **20**: `next build` için Node 20 gerekir; daha eski sürümlerde arayüz derlemesi başarısız olabilir.
- Konteyner e2e testleri için Docker.

## Komutlar
- Go: `go vet ./... && go test ./...` (kısayol: `make test`)
- Arayüzü derleme: `bash test/build-ui.sh`
- Arayüz testleri: `cd web && npm test`
- Çeviri eksikleri: `python3 web/scripts/i18n-missing.py`

Bir değişiklik göndermeden önce ilgili komutların geçtiğinden emin olun.

## Çeviri (i18n) kuralı
Arayüz metinleri ve belgeler Türkçedir. **Türkçe metin anahtardır**; İngilizce karşılığı `web/app/en.json` dosyasında tutulur. Koda yeni bir Türkçe metin eklediğinizde aynı metni anahtar yaparak `en.json`'a İngilizcesini ekleyin. Ayrıntı ve sınırlar: `docs/i18n.md`.

## "Gerçek sunucuda denenmedi" politikası
Gerçek bir sunucuda denenmemiş bir şey "çalışıyor" diye yazılmaz. Konteyner testi veya birim testi gerçek sunucu doğrulaması yerine geçmez. PR açıklamasında ve belgelerde neyin nerede doğrulandığını açıkça belirtin; denenmeyen kısımları "denenmedi" olarak işaretleyin ve doğrulama durumunu `docs/STATUS.md` içinde güncel tutun.

## Konteyner e2e testleri
Üst düzeyde: önce `bash test/build-ui.sh`, sonra `bash test/deploy-container.sh both` ile test konteynerini kurun, ardından `bash test/e2e-all.sh` tüm `test/e2e-*.sh` betiklerini sırayla koşturur. Seçenekler, önkoşullar ve uyarılar `test/e2e-all.sh` başındaki yorumlarda ve `docs/STATUS.md` içindedir. Bazı betikler test sitelerini siler; betiğin başındaki notları okuyun.

## Commit ve PR kuralları
- Küçük, tek konulu commit'ler; mesajlar Türkçe ve ne/neden'i anlatan kısa bir özetle başlar.
- PR açıklaması `.github/pull_request_template.md` şablonunu doldurur: özet, çalıştırılan testler, gerçek sunucu durumu.
- Yeni davranış için test ve belge (Türkçe) ekleyin; yeni arayüz metni için `en.json` girişi unutulmamalıdır.
- Güvenlik açıklarını herkese açık issue olarak açmayın; bkz. `SECURITY.md`.

## Davranış kuralları
Katılımınız [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) kurallarına tabidir.

## Lisans
bektOS AGPL-3.0 ile lisanslıdır (`LICENSE`). Katkı göndererek katkınızın aynı lisans altında yayımlanmasını kabul etmiş olursunuz.
