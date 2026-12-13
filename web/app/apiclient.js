"use client";
// Panel API istemcisi: tek yerden fetch, hata ayıklama ve oturum düşmesi (401) bildirimi.
// Oturum süresi dolunca ya da başka yerden kapatılınca sunucu 401 döner; Home bileşeni bunu dinler ve
// kullanıcıyı (adres çubuğundaki sayfayı kaybetmeden) giriş ekranına döndürür.

const listeners = new Set();
// Giriş/kurulum çağrılarındaki 401 "parola hatalı" demektir, oturum düşmesi değildir.
const AUTH_PATHS = new Set(["/login", "/setup"]);

export const onSessionExpired = (fn) => { listeners.add(fn); return () => listeners.delete(fn); };
const notifyExpired = () => listeners.forEach((fn) => { try { fn(); } catch { /* dinleyici hatası istemciyi bozmasın */ } });

export async function api(path, method = "GET", body) {
  const res = await fetch("/api/v1" + path, {
    method, credentials: "same-origin",
    headers: { ...(body ? { "Content-Type": "application/json" } : {}), ...(method === "DELETE" ? { "X-Requested-With": "bektos" } : {}) },
    body: body ? JSON.stringify(body) : undefined,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    if (res.status === 401 && !AUTH_PATHS.has(path)) notifyExpired();
    const e = new Error(data.error || "Hata"); e.needCode = !!data.need_code; e.status = res.status; if (Array.isArray(data.steps)) e.steps = data.steps; throw e;
  }
  return data;
}

// JSON olmayan çağrılar (dosya indirme/yükleme, CSV): aynı oturum düşmesi denetimiyle ham fetch.
export async function apiFetch(url, init = {}) {
  const res = await fetch(url, { credentials: "same-origin", ...init });
  if (res.status === 401) notifyExpired();
  return res;
}
