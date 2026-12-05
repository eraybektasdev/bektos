# WordPress çekirdek onarımı ve e-posta "tümünü yakala"

**Çekirdeği onar** (`POST /api/v1/sites/{id}/core-repair`, yalnızca yönetici): Güvenlik taraması çekirdekte değişmiş dosya bulursa kurulu sürümün resmi arşivi yeniden indirilir (`wp core download --force --skip-content`). `wp-content` ve `wp-config.php` değişmez. Çekirdekte olmaması gereken dosyalar silinmez, karantinaya alınır. Sonunda sağlama toplamları yeniden doğrulanır.

**Tümünü yakala**: E-posta → Takma ad bölümünde ad olarak `*` yazın. Postfix'e `@alan.adı hedef` yazılır; mevcut posta kutuları kendi kendilerine yönlendirilerek iletilerini kaybetmez.
