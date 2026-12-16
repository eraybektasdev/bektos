// Yönetim durumu, sitenin dışarıdan erişilebilir olduğunu göstermez.
const active = new Set(["active", "running", "ok", "ready", "deployed"]);

export function siteState(site) {
  if (active.has(site.status)) return { label: "Etkin", tone: "pos" };
  if (site.status === "suspended") return { label: "Askıda", tone: "neutral" };
  if (site.status === "failed" || site.status === "error") return { label: "Hata", tone: "neg" };
  return { label: site.status || "Bilinmiyor", tone: "neutral" };
}

const sslStates = {
  expired: { label: "Süresi doldu", tone: "neg", priority: 3, message: "SSL sertifikasının süresi doldu" },
  expiring: { label: "Yakında bitiyor", tone: "warn", priority: 2, message: "SSL sertifikasının süresi yakında doluyor" },
  pending: { label: "Beklemede", tone: "warn", priority: 1, message: "SSL sertifikası bekleniyor" },
  ok: { label: "Geçerli", tone: "pos", priority: 0 },
};

export function sslState(cert) {
  const state = cert && Object.hasOwn(sslStates, cert.status) && sslStates[cert.status];
  if (!state) return { label: "Bilinmiyor", tone: "neutral", priority: 0 };
  if (cert.status === "expiring" && cert.issuer?.includes("Local"))
    return { label: "Yerel sertifika", tone: "neutral", priority: 0 };
  return state;
}

export function summarize(sites, certs, services, updates, version) {
  const byDomain = new Map();
  const suspended = new Set(sites.filter(s => s.status === "suspended").map(s => s.domain));
  for (const cert of certs || []) {
    const state = sslState(cert);
    if (!byDomain.has(cert.domain) || state.priority > byDomain.get(cert.domain).priority)
      byDomain.set(cert.domain, state);
  }
  const tasks = [];
  for (const [domain, state] of byDomain) {
    if (state.priority && !suspended.has(domain))
      tasks.push({ domain, ...state, page: "domains_ssl" });
  }
  const stopped = (services || []).filter(s => s.active === false);
  if (stopped.length) tasks.push({
    message: "Çalışmayan servisler", detail: stopped.map(s => s.name).join(", "),
    priority: 2, page: "server", tone: "warn",
  });
  const security = (updates?.pending || []).filter(p => p.security).length;
  if (security) tasks.push({
    message: "Bekleyen güvenlik güncellemeleri", detail: security,
    priority: 1, page: "server", tone: "warn",
  });
  if (version?.update_available && version.latest) tasks.push({
    message: "Yeni bir bektOS sürümü var", detail: version.latest,
    priority: 1, page: "server", tone: "warn",
  });
  const rows = sites.map(site => {
    const status = siteState(site);
    const ssl = byDomain.get(site.domain) || sslState(null);
    const priority = status.tone === "neg" ? 4 : site.status === "suspended" ? -1 : ssl.priority;
    return { site, status, ssl, priority };
  });
  const urgentFirst = (a, b) => b.priority - a.priority;
  return { tasks: tasks.sort(urgentFirst), rows: rows.sort(urgentFirst) };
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
