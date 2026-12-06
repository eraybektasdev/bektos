"use client";
import { confirmDialog } from "../dialogs";
import { useCallback, useEffect, useRef, useState } from "react";
import { fanOut } from "./shared";

// Zafiyet taraması raporları: Güvenlik sayfasındaki "Tarama merkezi" (tüm WordPress siteleri, toplu tarama)
// ve site Güvenlik sekmesindeki son rapor paneli. Veri: GET /security/scans (özet), GET|POST /sites/{id}/scan (rapor).

const SEV = ["critical", "high", "medium", "low", "info"];
const SEV_LABEL = { critical: "kritik", high: "yüksek", medium: "orta", low: "düşük", info: "bilgi" };
const KIND_LABEL = { vulnerability: "zafiyet", integrity: "bütünlük", outdated: "güncel değil", webshell: "web shell" };
const sevTone = (s) => (s === "critical" || s === "high" ? "neg" : s === "medium" ? "warn" : "neutral");
const scoreTone = (n) => (n >= 80 ? "pos" : n >= 50 ? "warn" : "neg");
const STALE_DAYS = 7; // bundan eski rapor "eski" sayılır
const BULK_LIMIT = 2; // toplu taramada eşzamanlı istek (her tarama wp-cli çalıştırır)
const safeLink = (u) => (typeof u === "string" && /^https?:\/\//i.test(u) ? u : null);

const fmtWhen = (v) => (v ? new Date(v).toLocaleString("tr-TR") : "");
export const ago = (v, now = Date.now()) => {
  const t = new Date(v).getTime();
  if (!t) return "";
  const m = Math.max(0, Math.round((now - t) / 60000));
  if (m < 1) return "az önce";
  if (m < 60) return m + " dakika önce";
  if (m < 1440) return Math.floor(m / 60) + " saat önce";
  return Math.floor(m / 1440) + " gün önce";
};
export const isStale = (v, now = Date.now()) => !v || now - new Date(v).getTime() > STALE_DAYS * 86400000;

// Bir raporun (GET /sites/{id}/scan gövdesi) ayrıntı görünümü.
export function ScanReportView({ ui, report }) {
  const { Pill, Note } = ui;
  const list = report.findings || [];
  const counts = SEV.map((k) => [k, list.filter((f) => f.severity === k).length]).filter(([, n]) => n > 0);
  return <div className="bk-stack">
    <div style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center" }}>
      <Pill tone={scoreTone(report.score)}>puan {report.score}/100</Pill>
      {counts.map(([k, n]) => <Pill key={k} tone={sevTone(k)}>{n} {SEV_LABEL[k]}</Pill>)}
      <span className="ig-muted">{fmtWhen(report.at)} ({ago(report.at)})</span>
    </div>
    <Note>WordPress {report.core} · {report.plugins} eklenti · {report.themes} tema · zafiyet veritabanı: {report.vuln_db === "ok" ? "var" + (report.vuln_db_records ? " (" + report.vuln_db_records + " kayıt)" : "") : "yok"}</Note>
    {report.vuln_db !== "ok" && <div className="bk-banner" data-tone="warn"><span>Zafiyet veritabanı yüklü olmadığı için bilinen açıklar kontrol edilemedi; yalnızca dosya bütünlüğü ve yüklemelerdeki PHP dosyaları denetlendi. Veritabanını Güvenlik sayfasından güncelleyin.</span></div>}
    {isStale(report.at) && <div className="bk-banner" data-tone="warn"><span>Bu rapor yedi günden eski; güncel durumu göstermeyebilir. Yeniden tarayın.</span></div>}
    {list.length === 0 && <Note>Sorun bulunamadı. Bu, sitenin tamamen güvenli olduğunun garantisi değildir.</Note>}
    {list.map((x, i) => {
      const link = safeLink(x.link);
      return <div className="ig-list-row" key={i} style={{ alignItems: "flex-start" }}><div style={{ flex: 1, minWidth: 0 }}>
        <span className="ig-strong">{x.subject}</span> <Pill tone={sevTone(x.severity)}>{SEV_LABEL[x.severity] || x.severity}</Pill> <Pill>{KIND_LABEL[x.kind] || x.kind}</Pill>{x.cve && <> <Pill>{x.cve}</Pill></>}
        <div style={{ wordBreak: "break-word" }}>{x.title}</div>
        {x.fix && <Note>{x.fix}</Note>}
        {link && <Note><a href={link} target="_blank" rel="noopener noreferrer">Ayrıntı</a></Note>}
      </div></div>;
    })}
  </div>;
}

// Site Güvenlik sekmesi: son rapor + yeniden tarama.
export function SiteScanPanel({ ui, api, site, busy, canScan = true }) {
  const { Card, Btn, Note } = ui;
  const [rep, setRep] = useState(undefined); // undefined: yükleniyor, null: hiç taranmamış, { error } , rapor
  const [run, setRun] = useState(false);
  const [msg, setMsg] = useState("");
  const gen = useRef(0);
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  useEffect(() => {
    const my = ++gen.current;
    setRep(undefined); setMsg("");
    api("/sites/" + site.id + "/scan").then((r) => { if (gen.current === my && alive.current) setRep(r); })
      .catch((e) => { if (gen.current === my && alive.current) setRep(/henüz taranmadı|bulunamadı|404/i.test(e.message || "") ? null : { error: e.message || "hata" }); });
  }, [api, site.id]);
  const scan = async () => {
    const my = ++gen.current; const sid = site.id;
    setRun(true); setMsg("");
    try { const r = await api("/sites/" + sid + "/scan", "POST", {}); if (alive.current && gen.current === my) setRep(r); }
    catch (e) { if (alive.current) setMsg(e.message || "hata"); }
    finally { if (alive.current) setRun(false); }
  };
  return <Card title="Zafiyet taraması" sub="Çekirdek, eklenti ve temaları bilinen açıklara karşı kontrol eder; değişmiş çekirdek dosyalarını ve yüklemelerdeki PHP dosyalarını arar."
    action={canScan ? <Btn kind="primary" disabled={run || !!busy} onClick={scan}>{run ? "Taranıyor…" : rep && !rep.error ? "Yeniden tara" : "Tara"}</Btn> : null}>
    {msg && <div className="bk-banner" data-tone="neg"><span>{msg}</span></div>}
    {rep === undefined && <Note>Son rapor okunuyor…</Note>}
    {rep === null && <Note>Bu site henüz taranmadı.{canScan ? " “Tara” ile ilk raporu oluşturun." : ""}</Note>}
    {rep && rep.error && <div className="bk-banner" data-tone="warn"><span>Son rapor okunamadı: {rep.error}</span></div>}
    {rep && !rep.error && <ScanReportView ui={ui} report={rep} />}
  </Card>;
}

// Güvenlik sayfası: tüm WordPress sitelerinin son tarama özeti, tek tek ve toplu tarama.
export function ScanCenter({ ui, api, sites, canScan, busy, fresh, onShown }) {
  const { Card, Btn, Note, Pill } = ui;
  const [data, setData] = useState(undefined); // undefined: yükleniyor, null: hata, { sites, totals }
  const [err, setErr] = useState("");
  const [open, setOpen] = useState(null); // { id, report?, error? }
  const [scanning, setScanning] = useState(() => new Set());
  const [bulk, setBulk] = useState(null); // { done, total, rows: [{ domain, ok, msg }], finished }
  const [msg, setMsg] = useState("");
  const alive = useRef(true);
  const cancel = useRef(false);
  const gen = useRef(0);
  useEffect(() => { alive.current = true; return () => { alive.current = false; cancel.current = true; }; }, []);

  // Siteler menüsünden taranan sitenin raporu sayfa açılırken hazır gelir.
  useEffect(() => {
    if (!fresh) return;
    const s = sites.find((x) => x.domain === fresh.domain && x.kind === "wordpress");
    if (s) setOpen({ id: s.id, report: fresh });
    if (onShown) onShown();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const load = useCallback(async () => {
    const my = ++gen.current;
    try { const r = await api("/security/scans"); if (alive.current && gen.current === my) { setData(r); setErr(""); } }
    catch (e) { if (alive.current && gen.current === my) { setErr(e.message || "hata"); setData((d) => d || null); } }
  }, [api]);
  useEffect(() => { load(); }, [load, sites]);

  const wpSites = sites.filter((s) => s.kind === "wordpress");
  const rows = (data?.sites || []).filter((r) => wpSites.some((s) => s.id === r.site_id));
  const byId = Object.fromEntries(wpSites.map((s) => [s.id, s]));

  const showReport = async (id) => {
    if (open && open.id === id) { setOpen(null); return; }
    setOpen({ id });
    try { const r = await api("/sites/" + id + "/scan"); if (alive.current) setOpen((o) => (o && o.id === id ? { id, report: r } : o)); }
    catch (e) { if (alive.current) setOpen((o) => (o && o.id === id ? { id, error: e.message || "hata" } : o)); }
  };
  // Taramadan çıkan raporu (POST yanıtı) doğrudan açar; özeti yeniler.
  const scanOne = async (id, reveal) => {
    setScanning((s) => new Set(s).add(id));
    try {
      const r = await api("/sites/" + id + "/scan", "POST", {});
      if (alive.current) setOpen((o) => (reveal || (o && o.id === id) ? { id, report: r } : o)); // toplu taramada yalnızca açık rapor tazelenir
      return r;
    } finally { if (alive.current) setScanning((s) => { const n = new Set(s); n.delete(id); return n; }); }
  };
  const doScan = async (r) => {
    setMsg("");
    try { await scanOne(r.site_id, true); await load(); } catch (e) { if (alive.current) setMsg(r.domain + ": " + (e.message || "hata")); }
  };

  const bulkScan = async () => {
    const list = rows.filter((r) => byId[r.site_id]);
    if (list.length === 0 || bulk && !bulk.finished) return;
    if (!(await confirmDialog(list.length + " WordPress sitesi sırayla taranacak (site başına birkaç saniye ile bir dakika arası). Tarama salt okunurdur; siteler etkilenmez. Devam edilsin mi?", { okLabel: "Taramayı başlat" }))) return;
    cancel.current = false; setMsg("");
    setBulk({ done: 0, total: list.length, rows: [], finished: false });
    await fanOut(list, async (r) => {
      if (cancel.current) return;
      let out;
      try { const rep = await scanOne(r.site_id); out = { domain: r.domain, ok: true, msg: rep.findings.length + " bulgu · puan " + rep.score + "/100" }; }
      catch (e) { out = { domain: r.domain, ok: false, msg: e.message || "hata" }; }
      if (alive.current) setBulk((b) => b && { ...b, done: b.done + 1, rows: [...b.rows, out] });
    }, BULK_LIMIT);
    if (alive.current) { setBulk((b) => b && { ...b, finished: true, stopped: cancel.current }); await load(); }
  };

  const t = data?.totals;
  const stat = (label, v) => <div className="ig-card" style={{ padding: 16, flex: "1 1 140px" }}><div className="ig-muted">{label}</div><div style={{ fontSize: 24, fontWeight: 600 }}>{v}</div></div>;
  const running = bulk && !bulk.finished;
  const crit = rows.reduce((n, r) => n + (r.counts?.critical || 0) + (r.counts?.high || 0), 0);
  const med = rows.reduce((n, r) => n + (r.counts?.medium || 0), 0);
  const stale = rows.filter((r) => r.scanned && isStale(r.at)).length;
  const never = rows.filter((r) => !r.scanned).length;

  return <Card title="Tarama merkezi" sub="WordPress sitelerinin son zafiyet taraması raporları. Tarama zamanlanmış çalışmaz; sonuçlar en son elle yapılan taramaya aittir."
    action={canScan ? <Btn kind="primary" disabled={!!busy || running || rows.length === 0} onClick={bulkScan}>{running ? "Taranıyor… " + bulk.done + "/" + bulk.total : "Tüm siteleri tara"}</Btn> : null}>
    <div className="bk-stack">
      {err && <div className="bk-banner" data-tone="warn"><span>{err}</span><button className="ig-ghost" onClick={load}>Yeniden dene</button></div>}
      {msg && <div className="bk-banner" data-tone="neg"><span>{msg}</span></div>}
      {data === undefined && <Note>Raporlar okunuyor…</Note>}
      {data && <div style={{ display: "flex", gap: 12, flexWrap: "wrap" }}>
        {stat("WordPress sitesi", rows.length)}
        {stat("Kritik / yüksek bulgu", crit)}
        {stat("Orta bulgu", med)}
        {stat("Hiç taranmamış", never)}
        {stat("Eski rapor", stale)}
      </div>}
      {data && rows.length === 0 && <Note>Taranacak WordPress sitesi yok.</Note>}
      {bulk && <div className="bk-banner" data-tone={bulk.finished && bulk.rows.some((x) => !x.ok) ? "warn" : undefined}>
        <span>{bulk.finished ? (bulk.stopped ? "Tarama durduruldu: " : "Toplu tarama bitti: ") : "Toplu tarama sürüyor: "}{bulk.done}/{bulk.total} site{bulk.rows.some((x) => !x.ok) ? " · " + bulk.rows.filter((x) => !x.ok).length + " hata" : ""}</span>
        {running ? <button className="ig-ghost" onClick={() => { cancel.current = true; }}>Kalanları durdur</button> : <button className="ig-ghost" onClick={() => setBulk(null)}>Kapat</button>}
      </div>}
      {bulk && bulk.rows.filter((x) => !x.ok).map((x, i) => <Note key={i}>{x.domain}: {x.msg}</Note>)}
      {rows.map((r) => {
        const s = byId[r.site_id];
        const isOpen = open && open.id === r.site_id;
        return <div key={r.site_id}>
          <div className="ig-list-row" style={{ flexWrap: "wrap", gap: 8 }}>
            <span className="ig-strong" style={{ flex: "1 1 200px", minWidth: 0, wordBreak: "break-all" }}>{r.domain}{s?.status === "suspended" && <> <Pill tone="warn">askıda</Pill></>}</span>
            {!r.scanned && <Pill>taranmadı</Pill>}
            {r.scanned && r.error && <span title={r.error}><Pill tone="neg">rapor okunamadı</Pill></span>}
            {r.scanned && !r.error && <>
              <Pill tone={scoreTone(r.score)}>puan {r.score}/100</Pill>
              {SEV.filter((k) => r.counts?.[k] > 0 && k !== "info").map((k) => <Pill key={k} tone={sevTone(k)}>{r.counts[k]} {SEV_LABEL[k]}</Pill>)}
              {r.findings === 0 && <Pill tone="pos">bulgu yok</Pill>}
              {r.vuln_db === "missing" && <span title="Tarama sırasında zafiyet veritabanı yüklü değildi"><Pill tone="warn">veritabanı yoktu</Pill></span>}
            </>}
            {r.scanned && <span className="ig-muted" title={fmtWhen(r.at)}>{ago(r.at)}{isStale(r.at) && " · eski"}</span>}
            {r.scanned && !r.error && <Btn disabled={!!busy} onClick={() => showReport(r.site_id)}>{isOpen ? "Raporu gizle" : "Rapor"}</Btn>}
            {canScan && <Btn disabled={!!busy || running || scanning.has(r.site_id)} onClick={() => doScan(r)}>{scanning.has(r.site_id) ? "Taranıyor…" : r.scanned ? "Yeniden tara" : "Tara"}</Btn>}
          </div>
          {isOpen && <div style={{ padding: "8px 0 12px 12px" }}>
            {!open.report && !open.error && <Note>Rapor okunuyor…</Note>}
            {open.error && <div className="bk-banner" data-tone="warn"><span>{open.error}</span></div>}
            {open.report && <ScanReportView ui={ui} report={open.report} />}
          </div>}
        </div>;
      })}
      {data && rows.length > 0 && <Note>Puan 100 hiçbir bulgu çıkmadığını gösterir. Taranmayan site güvenli demek değildir. Yedi günden eski rapor “eski” sayılır. Statik, Next.js ve Node.js siteleri için zararlı yazılım taramasını aşağıdan kullanın.</Note>}
    </div>
  </Card>;
}
