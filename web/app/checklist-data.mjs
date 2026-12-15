// İlk kullanım kontrol listesi: ilk sitenin DNS, SSL ve yedek durumundan türetilir.
// Veri alınamadıysa adım "unknown" olur; hiçbir zaman "tamam" sayılmaz.
export function checklistSteps(site, dns, certs, sched, backups) {
  if (!site) return [];
  const dnsOk = dns && !dns.error ? ["ok", "proxied"].includes(dns.status) : null;
  const own = (certs || []).filter(c => c.domain === site.domain);
  const sslOk = certs ? own.some(c => c.status === "ok") : null;
  const backupOk = sched && backups && !sched.error
    ? backups.length > 0 || !!sched.enabled || (!sched.configured && !!sched.global_auto)
    : null;
  const state = v => v === null ? "unknown" : v ? "done" : "todo";
  return [
    { id: "dns", state: state(dnsOk), title: "Alan adını bu sunucuya yönlendirin",
      hint: "Alan adının A kaydı bu sunucunun IP adresini göstermeli.", action: "DNS durumu", page: "dns" },
    { id: "ssl", state: state(sslOk), title: "SSL sertifikasının alınmasını bekleyin",
      hint: "DNS doğru olunca sertifika otomatik alınır.", action: "SSL durumu", page: "domains_ssl" },
    { id: "backup", state: state(backupOk), title: "İlk yedeği alın ya da otomatik yedeği açın",
      hint: "Yedeksiz bir site, bir hatada geri getirilemez.", action: "Yedekler", page: "site", tab: "backups" },
  ];
}

export const checklistDone = steps => steps.length > 0 && steps.every(s => s.state === "done");
