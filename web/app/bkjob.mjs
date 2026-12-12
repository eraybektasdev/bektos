// Yedek / geri yükleme ajanda arka plan işidir. İstek kısa sürede bitmezse sunucu 202 + {job:{id,state:"running"}} döner;
// sonuç buradaki yoklamayla (GET /sites/{id}/backups/job?id=...) gelir. Sayfa kapansa ya da bağlantı kopsa da iş sunucuda sürer.
// get(path) bir JSON döndürür ya da hata fırlatır; sleep(ms) ve onStep test için dışarıdan verilir.
export async function waitBackupJob(siteId, first, { get, sleep = (ms) => new Promise((ok) => setTimeout(ok, ms)), onStep, every = 3000, maxBad = 5 } = {}) {
  let r = first, bad = 0;
  const id = r.job && r.job.id;
  while (r.job && r.job.state === "running") {
    if (onStep) onStep(r.job.step || "");
    await sleep(every);
    try { r = await get("/sites/" + siteId + "/backups/job" + (id ? "?id=" + encodeURIComponent(id) : "")); bad = 0; }
    catch (x) {
      if (++bad >= maxBad) throw new Error("İşin durumu okunamadı (" + (x && x.message ? x.message : "bağlantı hatası") + "). İşlem sunucuda sürüyor olabilir; yedek listesine ve siteye bir süre sonra bakın.");
    }
  }
  const st = r.job ? r.job.state : "";
  if (st === "failed") throw new Error(r.error || r.job.error || "İşlem başarısız");
  if (st === "none") throw new Error("İşin kaydı bulunamadı (sunucudaki ajan yeniden başlamış ya da kayıt silinmiş olabilir). Yedek listesini ve siteyi kontrol edin.");
  return r;
}
