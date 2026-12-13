# www vhost'u ve sertifika (ACME NXDOMAIN gürültüsü)

Sorun: her sitenin Caddy dosyası `www.<alan> { redir ... }` bloğuyla başlar. Caddy bu ad için de sertifika ister;
www'nin DNS kaydı yoksa ACME sürekli NXDOMAIN ile başarısız olur ve panel "DNS kaydı yok" gösterir.

Karar (en az riskli): **yeni vhost yazılırken** `www.<alan>` DNS'te kesin olarak yoksa (NXDOMAIN) www bloğu yazılmaz.
- Kayıt varsa, sorgu zaman aşımı/başka hata verirse, çözümleyici tanımsızsa: blok yazılır (eski davranış).
- `*.localhost`, `*.test`, `*.local`, `*.internal`, noktasız adlar: DNS'e sorulmaz, blok hep yazılır (e2e değişmez).
- `tls internal` / on-demand kullanılmaz.
- Kod: `internal/agent/www.go` (`maybeWWW`, `maybeWAF` içinden çağrılır; WordPress, statik, uygulama kataloğu, node, klon,
  taşıma ve ek adres yazma yolları). Çözümleyici `Linux.LookupHost`; `cmd/panel-agent` gerçek çözümleyiciyi bağlar.
- Testler: `internal/agent/www_test.go` (birim, sahte çözümleyici).

Bilinen sınırlar (dürüst durum):
- Yeniden değerlendirme YOK: www DNS kaydı sonradan eklenirse blok kendiliğinden gelmez; vhost yeniden üretilince
  (ör. askıya alma/geri açma bunu yapmaz, saklanan içeriği döner) gelir. Gerekirse site yeniden oluşturulur ya da
  bloğu elle eklenir. Sonraki adım: panelde "www yönlendirmesini yeniden değerlendir" eylemi.
- Taşıma sonrası `_redir-*.caddy` ve `eski, www.eski { }` birleşik yönlendirme blokları bu düzeltmenin dışındadır.
- www kaydı başka bir sunucuya çözülüyorsa blok yine yazılır (yalnızca NXDOMAIN ele alınır).
- Gerçek sunucuda DENENMEDİ: yalnızca birim testleri geçti (`go vet`, `go test ./internal/agent ./internal/api`);
  gerçek Caddy/ACME günlüğü ve gerçek DNS ile doğrulama yapılmadı. e2e betikleri bu değişiklikle koşturulmadı
  (kod yolu yalnızca `.localhost` adlarında devre dışı olduğu için beklenti değişmemeli).
