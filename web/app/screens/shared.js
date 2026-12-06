// Ortak yardımcılar: rol etiketi, ekran erişim kuralları.
import { SCREENS } from "./index";

export const ROLE_LABEL = { admin: "Yönetici", viewer: "İzleyici", client: "Müşteri" };

// Yerleşik sayfalar: hangi roller görebilir.
const BUILTIN = {
  home: ["admin", "viewer"], sites: ["admin", "viewer", "client"], site: ["admin", "viewer", "client"], newsite: ["admin", "viewer"],
  apps: ["admin", "viewer"], dns: ["admin", "viewer"], mail: ["admin", "viewer"], backup: ["admin", "viewer"],
  security: ["admin", "viewer"], firewall: ["admin", "viewer"], server: ["admin", "viewer"], monitor: ["admin", "viewer"],
  users: ["admin"], assistant: ["admin"], settings: ["admin", "viewer", "client"],
};

export const screenAllowed = (id, role) => {
  const s = SCREENS[id];
  if (!s) return false;
  return role === "admin" || (s.roles || []).includes(role);
};

// Bilinmeyen ya da yetkisiz sayfa kimliği güvenli varsayılana düşer (müşteri: siteler, diğerleri: anasayfa).
export const safePage = (id, role) => {
  const ok = BUILTIN[id] ? BUILTIN[id].includes(role) : screenAllowed(id, role);
  return ok ? id : role === "client" ? "sites" : "home";
};

// Toplu istek yardımcısı: en fazla `limit` eşzamanlı çağrı; hata tek öğeyi etkiler, hiçbir zaman fırlatmaz.
// Sonuç sırası girdiyle aynıdır: { ok: true, value } | { ok: false, error }.
export async function fanOut(items, fn, limit = 4) {
  const out = new Array(items.length);
  let next = 0;
  const worker = async () => {
    while (next < items.length) {
      const k = next++;
      try { out[k] = { ok: true, value: await fn(items[k], k) }; } catch (error) { out[k] = { ok: false, error }; }
    }
  };
  await Promise.all(Array.from({ length: Math.min(Math.max(1, limit), items.length) }, worker));
  return out;
}

// KB cinsinden boyutu okunur biçime çevirir (page.js'teki kbs ile aynı mantık).
export const fmtKB = (n) => { n = n || 0; return n >= 1048576 ? (n / 1048576).toFixed(1) + " GB" : n >= 1024 ? Math.round(n / 1024) + " MB" : n + " KB"; };
// Bayt cinsinden boyut (dosya girişleri).
export const fmtBytes = (n) => { n = n || 0; return n > 1048576 ? (n / 1048576).toFixed(1) + " MB" : n > 1024 ? Math.round(n / 1024) + " KB" : n + " B"; };

// Sitenin alan adı DNS durumu (GET /sites/{id}/dns-check satır durumu): [Pill tonu, kısa etiket, açıklama].
export const DNS_STATUS = {
  ok: ["pos", "DNS bu sunucuda", "A/AAAA kaydı bu sunucuyu gösteriyor."],
  mismatch: ["neg", "DNS başka adrese gidiyor", "Kayıt bu sunucuyu göstermiyor: alan adının A kaydını sunucunun IP adresine çevirin."],
  none: ["neg", "DNS kaydı yok", "Alan adı çözülmüyor: A kaydı ekleyin."],
  proxied: ["warn", "Cloudflare proxy açık", "Görünen adresler Cloudflare'in; gerçek hedef doğrulanamaz. SSL için proxy'yi kapatmak gerekebilir."],
  unknown: ["", "Sunucu IP'si bilinmiyor", "Alan adı / DNS sayfasından bu sunucunun genel IP adresini girin."],
  error: ["", "DNS denetlenemedi", "DNS sorgusu başarısız oldu; biraz sonra yeniden deneyin."],
};
