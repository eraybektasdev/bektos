// Genel bakışın veri mantığı (saf işlevler; test: overview.test.mjs).
// Okuma durumu her kaynakta aynıdır: undefined = okunuyor, null = okunamadı, diğerleri = yanıt.

// Bildirim eşikleri internal/api/watch.go ile aynı olmalı (sslWarnDays, sslCritDays).
const SSL_WARN_DAYS = 14;
const SSL_CRIT_DAYS = 7;

/** Tek sertifika için uyarı; sorun yoksa null. */
export function certIssue(cert) {
  if (!cert) return null;
  if (cert.status === "pending") return { tone: "warn", rank: 3, message: "SSL sertifikası bekleniyor" };
  // Caddy'nin yerel CA'sı saatlik ömürlü, kendini yenileyen sertifika verir: süresinin dolması arıza değildir.
  if (cert.issuer?.includes("Local")) return null;
  const dated = !!cert.not_after && Number.isFinite(cert.days_left);
  if (cert.status === "expired" || (dated && cert.days_left < 0)) return { tone: "neg", rank: 0, message: "SSL sertifikasının süresi doldu" };
  if (dated && cert.days_left <= SSL_WARN_DAYS) return {
    tone: cert.days_left <= SSL_CRIT_DAYS ? "neg" : "warn", rank: 1 + cert.days_left / 100,
    message: "SSL sertifikasının süresi yakında doluyor",
    detail: cert.days_left === 0 ? "Bugün bitiyor" : cert.days_left + " gün kaldı",
  };
  if (cert.status === "expiring") return { tone: "warn", rank: 2, message: "SSL sertifikasının süresi yakında doluyor" };
  return null;
}

const failedSite = (status) => status === "failed" || status === "error";
const TONE_ORDER = { neg: 0, warn: 1, off: 2, info: 3 };
const unchecked = (key, message) => ({ key, tone: "off", icon: "Support", message, detail: "Sonuç alınamadı; sorun yok anlamına gelmez", action: "Yeniden dene", to: { retry: true } });
const some = (names) => names.slice(0, 3).join(", ") + (names.length > 3 ? " …" : "");

/**
 * "Dikkat isteyenler" listesi. version yalnız yöneticiye verilir.
 * Her öğe: subject (kullanıcı verisi, çevrilmez) ya da count + message, isteğe bağlı detail, action ve hedef (to).
 */
export function attention({ sites = [], sitesFailed = false, mon, certs, services, updates, uptime, version, now = Date.now() / 1000 }) {
  const items = [];
  const suspended = new Set(sites.filter((s) => s.status === "suspended").map((s) => s.domain));
  if (sitesFailed) items.push(unchecked("check-sites", "Site listesi okunamadı"));
  // Ölçüm okunamadıysa ya da eskiyse disk ve bellek denetlenmemiştir.
  if (mon === null || (mon && !resourceUsage(mon.latest, now))) items.push(unchecked("check-metrics", "Kaynak kullanımı denetlenemedi"));
  for (const site of sites) {
    if (failedSite(site.status)) items.push({ key: "site-" + site.id, tone: "neg", icon: "Globe", subject: site.domain, message: "sitesi hata durumunda", action: "Siteyi aç", to: { site: site.id } });
  }
  if (uptime === null) items.push(unchecked("check-uptime", "Site kesintileri denetlenemedi"));
  for (const row of uptime?.sites || []) {
    if (row.up === false && !suspended.has(row.domain)) items.push({ key: "down-" + row.domain, tone: "neg", icon: "Support", subject: row.domain, message: "sitesi yanıt vermiyor", action: "Kesintileri gör", to: { page: "uptime" } });
  }
  if (services === null) items.push(unchecked("check-services", "Servisler denetlenemedi"));
  const stopped = (services || []).filter((s) => s.active === false).map((s) => s.name);
  if (stopped.length) items.push({
    key: "services", tone: "neg", icon: "Server", action: "Servisleri aç", to: { page: "server" },
    ...(stopped.length === 1 ? { subject: stopped[0], message: "çalışmıyor" } : { count: stopped.length, message: "servis çalışmıyor", detail: some(stopped), raw: true }),
  });
  if (certs === null) items.push(unchecked("check-ssl", "SSL sertifikaları denetlenemedi"));
  const byDomain = new Map();
  for (const cert of certs || []) {
    const issue = certIssue(cert);
    if (issue && !suspended.has(cert.domain) && !(byDomain.get(cert.domain)?.rank <= issue.rank)) byDomain.set(cert.domain, issue);
  }
  for (const [domain, issue] of [...byDomain].sort((a, b) => a[1].rank - b[1].rank)) {
    items.push({ key: "ssl-" + domain, icon: "Certificate", subject: domain, ...issue, action: "Alan adını aç", to: { ssl: domain } });
  }
  if (updates === null) items.push(unchecked("check-updates", "Güncellemeler denetlenemedi"));
  const security = (updates?.pending || []).filter((p) => p.security);
  if (security.length) items.push({ key: "security", tone: "warn", icon: "Shield", count: security.length, message: "güvenlik güncellemesi bekliyor", detail: some(security.map((p) => p.name).filter(Boolean)), raw: true, action: "Güncellemeleri gör", to: { page: "server" } });
  if (updates?.reboot_required) items.push({ key: "reboot", tone: "warn", icon: "Refresh", message: "Sunucu yeniden başlatılmayı bekliyor", action: "Sunucuyu aç", to: { page: "server" } });
  if (version?.update_available && version.latest) items.push({ key: "version", tone: "info", icon: "Package", message: "Yeni bir bektOS sürümü var", detail: version.latest, raw: true, action: "Güncellemeyi gör", to: { page: "server" } });
  return items.map((item, i) => ({ item, i })).sort((a, b) => TONE_ORDER[a.item.tone] - TONE_ORDER[b.item.tone] || a.i - b.i).map((x) => x.item);
}

/** Başlıktaki özet. loading: en az bir kaynak henüz yanıtlamadı. */
export function attentionSummary(items, { loading = false } = {}) {
  const problems = items.filter((i) => i.tone === "neg" || i.tone === "warn").length;
  const failed = items.filter((i) => i.tone === "off").length;
  return { problems, failed, loading, clear: !loading && !problems && !failed };
}

export function resourceUsage(sample, now) {
  if (!sample?.ts || now - sample.ts > 300) return null;
  const percent = (value, total) => Number.isFinite(value) && total > 0 ? 100 * value / total : null;
  return {
    cpu: Number.isFinite(sample.cpu) ? sample.cpu : null,
    memory: percent(sample.mem_used, sample.mem_total),
    disk: percent(sample.disk_used, sample.disk_total),
  };
}

/**
 * Bu oturumu başlatan kayıt dışındaki en yeni başarılı giriş. En yeni kayıt her zaman bu oturum değildir:
 * aynı hesaba sonradan başka yerden girilmiş olabilir ve asıl görülmesi gereken odur.
 */
export function otherLogin(logins, sessions) {
  const current = Array.isArray(sessions) ? sessions.find((s) => s.current) : null;
  const started = Date.parse(current?.created_at);
  if (!(started > 0) || !logins?.items) return null;
  const own = logins.items.find((l) => l.ip === current.ip && Math.abs(Date.parse(l.at) - started) <= 2000);
  // Oturumun kendi kaydı yoksa (parola değişince oturum giriş kaydı olmadan yenilenir) eski kayıtlardan
  // hangisinin bu tarayıcıya ait olduğu bilinemez; yalnız oturumdan sonraki girişler kesin olarak başkadır.
  return logins.items.find((l) => own ? l !== own : Date.parse(l.at) > started) || null;
}

/** internal/api/version.go parseSemver ile aynı kural: karşılaştırılamayan sürüme "Güncel" denemez. */
export const comparableVersion = (v) => /^v?\d+\.\d+\.\d+$/.test((v || "").trim());

const metric = {
  cpu: (s) => s.cpu,
  memory: (s) => s.mem_total > 0 ? 100 * s.mem_used / s.mem_total : null,
  disk: (s) => s.disk_total > 0 ? 100 * s.disk_used / s.disk_total : null,
};

/**
 * Küçük grafiğin parçaları: x zamana göre (0..1, pencerenin tamamı), y yüzde (0..100).
 * Ölçüm boşluğu (panel kapalıyken) çizgiyle doldurulmaz; her kesintisiz aralık ayrı parçadır.
 */
export function sparkSegments(samples, key, hours, now) {
  const from = now - hours * 3600;
  const gap = 4 * Math.max(60, hours * 3600 / 240);
  const segments = [];
  let last = -Infinity;
  for (const s of samples || []) {
    const y = metric[key](s);
    if (s.ts < from || !Number.isFinite(y)) continue;
    if (s.ts - last > gap) segments.push([]);
    segments.at(-1).push([Math.min(1, (s.ts - from) / (now - from)), Math.min(100, Math.max(0, y))]);
    last = s.ts;
  }
  return segments;
}

// Araç ızgarasının grupları. Kimlikler page.js menüsü ve screens/index.js kayıt defteriyle aynıdır;
// burada olmayan yeni bir ekran "Diğer" grubunda görünür (kaybolmaz).
export const TOOL_GROUPS = [
  ["Web siteleri", ["sites", "sites_overview", "import", "apps", "app_catalog", "wp_toolkit", "php_all", "cron_all"]],
  ["Dosyalar ve dağıtım", ["file_manager", "files_disk", "sftp_accounts", "deploy_access"]],
  ["Alan adları", ["domains_ssl", "dns", "dns_records", "hosts", "redirects"]],
  ["E-posta", ["mail", "mail_manager"]],
  ["Veritabanı ve yedek", ["db_all", "db_tools", "backup", "backup_manager"]],
  ["Güvenlik", ["security", "firewall", "ipblock", "api_tokens"]],
  ["İzleme", ["monitor", "uptime", "site_traffic", "logs_all", "audit", "notifications"]],
  ["Sunucu ve hesap", ["server", "users", "resellers", "user_access", "assistant", "my_sessions", "settings"]],
];

/** Menüde görülebilen öğeleri (rol süzgeci uygulanmış) gruplara dağıtır. */
export function toolGroups(items) {
  const byId = new Map(items.map((i) => [i.id, i]));
  const groups = TOOL_GROUPS.map(([label, ids]) => [label, ids.filter((id) => byId.has(id)).map((id) => byId.get(id))]);
  const known = new Set(TOOL_GROUPS.flatMap(([, ids]) => ids));
  const rest = items.filter((i) => !known.has(i.id) && i.id !== "home" && i.id !== "tools");
  if (rest.length) groups.push(["Diğer", rest]);
  return groups.filter(([, list]) => list.length);
}
