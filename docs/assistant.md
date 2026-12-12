# Panel içi asistan

Yönetici kendi LLM anahtarını girer (Anthropic ya da OpenAI uyumlu uç nokta); anahtar girilmeden hiçbir yere veri gitmez.
Panel → Asistan. API: `GET/PUT/DELETE /api/v1/assistant`, `POST /api/v1/assistant/chat` (yalnızca yönetici, yalnızca tarayıcı oturumu).

## Güvenlik tasarımı
- **Yalnızca okur.** Her sohbet için kısa ömürlü, `read` kapsamlı bir token üretilir ve iş bitince silinir; model yazma yapamaz (API 403 verir).
  Araç listesi de yalnızca okuma araçlarıyla sınırlıdır (siteler, günlükler, tarama, yedek listesi, güvenlik duvarı durumu, kaynak kullanımı, denetim günlüğü…). Dosya içeriği okunmaz.
- Araç çıktıları (günlük, tarama sonucu) modele "güvenilmeyen veri" olarak verilir; yine de yanıltıcı metin modeli yanlış bir şey söyletebilir. Yanıtı panelde doğrulayın.
- API anahtarı panel veritabanında saklanır, arayüze geri gösterilmez, denetim günlüğüne yazılmaz.
- Model servisi adresi https olmalıdır ve iç ağ adreslerine bağlanılmaz (webhook bildirimleriyle aynı koruma); bu yüzden yerel modeller (Ollama) desteklenmez.
- Aynı anda tek konuşma; en fazla 8 model çağrısı, 3 dakika zaman aşımı. Süre, panel araç çağrılarını da (örn. site tarama) kapsar: dolunca çağrı bırakılır, konuşma kilidi ve geçici token serbest kalır. Bir panel işleyicisi çökerse (panik) araç artık "başarılı, boş yanıt" almaz: açık bir 500 hata yanıtı ("panel işlemi beklenmedik bir hatayla durdu; sonuç alınamadı") döner, ayrıntı yalnız panel günlüğüne yazılır.

## Gizlilik
Sorduğunuz sorular ve araçların döndürdüğü site bilgileri (alan adları, günlük satırları, tarama sonuçları) seçtiğiniz sağlayıcıya gönderilir.

## Doğrulama durumu
Birim testleri: Anthropic ve OpenAI araç döngüleri, hata/döngü sınırı, uçtan uca (sahte model sunucusu → panel araçları → yanıt), geçici token temizliği, izleyici rolünün erişememesi.
**Gerçek bir LLM servisiyle denenmedi** (API anahtarım yok); istek/yanıt biçimleri sağlayıcı belgelerine göre yazıldı.
