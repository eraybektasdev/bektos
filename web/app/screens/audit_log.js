"use client";
import { apiFetch } from "../apiclient";
import { useCallback, useEffect, useRef, useState } from "react";

const PER = [25, 50, 100, 200];
const EMPTY = { q: "", actor: "", action: "", status: "", ip: "", from: "", to: "" };
const isFailed = (a) => a.endsWith(".failed");
// Yerel gün sınırları RFC3339 olarak gönderilir (sunucu UTC'ye çevirir).
const dayStart = (d) => { const [y, m, dd] = d.split("-").map(Number); return new Date(y, m - 1, dd, 0, 0, 0).toISOString(); };
const dayEnd = (d) => { const [y, m, dd] = d.split("-").map(Number); return new Date(y, m - 1, dd, 23, 59, 59).toISOString(); };

export const auditQuery = (f, extra = {}) => {
  const p = new URLSearchParams();
  ["q", "actor", "action", "status", "ip"].forEach((k) => { if (f[k] && f[k].trim()) p.set(k, f[k].trim()); });
  if (f.from) p.set("from", dayStart(f.from));
  if (f.to) p.set("to", dayEnd(f.to));
  Object.entries(extra).forEach(([k, v]) => p.set(k, String(v)));
  return p.toString();
};

// Denetim kaydı: sunucu tarafı sayfalama ve süzgeçler (kullanıcı, işlem, durum, IP, tarih aralığı, serbest arama) ile CSV dışa aktarma.
// Veri: GET /audit?page=&per_page=&facets=1&… ; CSV: GET /audit?format=csv&… (süzgeçlere uyan tüm kayıtlar).
export default function AuditLog({ ui, api }) {
  const { PageHeader, Btn, Note, Pill, Txt } = ui;
  const [f, setF] = useState(EMPTY);       // arayüzdeki süzgeçler
  const [applied, setApplied] = useState(EMPTY); // sorguda kullanılanlar (arama gecikmeli uygulanır)
  const [page, setPage] = useState(1);
  const [per, setPer] = useState(50);
  const [data, setData] = useState(null);  // { items, total, pages, facets }
  const [facets, setFacets] = useState({ actors: [], actions: [], ips: [] });
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState(null);
  const [note, setNote] = useState(null);
  const [exporting, setExporting] = useState(false);
  const gen = useRef(0);
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; gen.current++; }; }, []);

  // Serbest arama ve IP kutusu yazarken her tuşta istek atmaz.
  useEffect(() => {
    const t = setTimeout(() => { setApplied((a) => (a.q === f.q.trim() && a.ip === f.ip.trim() ? a : { ...a, q: f.q.trim(), ip: f.ip.trim() })); }, 350);
    return () => clearTimeout(t);
  }, [f.q, f.ip]);
  useEffect(() => { setApplied((a) => (a.actor === f.actor && a.action === f.action && a.status === f.status && a.from === f.from && a.to === f.to ? a : { ...a, actor: f.actor, action: f.action, status: f.status, from: f.from, to: f.to })); }, [f.actor, f.action, f.status, f.from, f.to]);
  useEffect(() => { setPage(1); }, [applied, per]);

  const rangeBad = f.from && f.to && f.from > f.to;
  const load = useCallback(async (withFacets) => {
    if (rangeBad) return;
    const my = ++gen.current;
    setLoading(true); setError(null);
    try {
      const r = await api("/audit?" + auditQuery(applied, { page, per_page: per, ...(withFacets ? { facets: 1 } : {}) }));
      if (gen.current !== my || !alive.current) return;
      setData(r);
      if (r.facets) setFacets(r.facets);
      if (r.pages > 0 && page > r.pages) setPage(r.pages);
    } catch (e) { if (gen.current === my && alive.current) setError(e.message || "hata"); }
    finally { if (gen.current === my && alive.current) setLoading(false); }
  }, [api, applied, page, per, rangeBad]);
  useEffect(() => { load(page === 1 && !data); }, [load]); // eslint-disable-line react-hooks/exhaustive-deps

  const exportCsv = async () => {
    setExporting(true); setNote(null); setError(null);
    try {
      const res = await apiFetch("/api/v1/audit?" + auditQuery(applied, { format: "csv" }), { credentials: "same-origin" });
      if (!res.ok) { const j = await res.json().catch(() => ({})); throw new Error(j.error || "Dışa aktarılamadı"); }
      const blob = await res.blob();
      const m = /filename="([^"]+)"/.exec(res.headers.get("Content-Disposition") || "");
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url; a.download = m ? m[1] : "denetim-kaydi.csv";
      document.body.appendChild(a); a.click(); a.remove(); URL.revokeObjectURL(url);
      setNote(res.headers.get("X-Truncated") ? "CSV ilk 100000 kaydı içerir; daha fazlası için tarih aralığını daraltın." : "CSV indirildi (" + res.headers.get("X-Total-Count") + " kayıt).");
      load(false); // dışa aktarma da bir kayıt üretir
    } catch (e) { if (alive.current) setError(e.message || "hata"); }
    finally { if (alive.current) setExporting(false); }
  };

  const set = (k) => (v) => setF((x) => ({ ...x, [k]: v }));
  const filtered = Object.keys(EMPTY).some((k) => f[k]);
  const items = data?.items || [];
  const total = data?.total || 0;
  const pages = data?.pages || 0;
  const from = total === 0 ? 0 : (page - 1) * per + 1;
  const to = Math.min(total, page * per);

  return <>
    <PageHeader title="Denetim kaydı" sub="Kim, ne zaman, hangi IP adresinden neyi değiştirdi. Süzün, sayfalayın ya da CSV olarak indirin." />
    <div style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center", marginBottom: 8 }}>
      <div style={{ flex: "1 1 220px" }}><Txt v={f.q} set={set("q")} aria-label="Ara" placeholder="Ara: işlem, ayrıntı, alan adı, kullanıcı, IP…" maxLength={200} /></div>
      <select className="ig-field" aria-label="Kullanıcı" style={{ maxWidth: 180 }} value={f.actor} onChange={(e) => set("actor")(e.target.value)}>
        <option value="">Tüm kullanıcılar</option>{facets.actors.map((a) => <option key={a} value={a}>{a}</option>)}</select>
      <select className="ig-field" aria-label="İşlem" style={{ maxWidth: 200 }} value={f.action} onChange={(e) => set("action")(e.target.value)}>
        <option value="">Tüm işlemler</option>{facets.actions.map((a) => <option key={a} value={a}>{a}</option>)}</select>
      <select className="ig-field" aria-label="Durum" style={{ maxWidth: 150 }} value={f.status} onChange={(e) => set("status")(e.target.value)}>
        <option value="">Tüm durumlar</option><option value="ok">Tamam</option><option value="failed">Başarısız</option></select>
    </div>
    <div style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center", marginBottom: 10 }}>
      <div style={{ width: 180 }}><Txt v={f.ip} set={set("ip")} aria-label="IP adresi" list="audit-ips" placeholder="IP adresi" maxLength={45} /></div>
      <datalist id="audit-ips">{facets.ips.map((i) => <option key={i} value={i} />)}</datalist>
      <label style={{ display: "flex", gap: 6, alignItems: "center" }}>Başlangıç<input type="date" className="ig-field" aria-label="Başlangıç tarihi" style={{ width: 150 }} value={f.from} max={f.to || undefined} onChange={(e) => set("from")(e.target.value)} /></label>
      <label style={{ display: "flex", gap: 6, alignItems: "center" }}>Bitiş<input type="date" className="ig-field" aria-label="Bitiş tarihi" style={{ width: 150 }} value={f.to} min={f.from || undefined} onChange={(e) => set("to")(e.target.value)} /></label>
      <select className="ig-field" aria-label="Sayfa boyutu" style={{ width: 110 }} value={per} onChange={(e) => setPer(Number(e.target.value))}>
        {PER.map((n) => <option key={n} value={n}>{n} / sayfa</option>)}</select>
      {filtered && <Btn onClick={() => setF(EMPTY)}>Süzgeçleri temizle</Btn>}
      <Btn disabled={loading} onClick={() => load(true)}>Yenile</Btn>
      <Btn disabled={exporting || rangeBad} onClick={exportCsv}>{exporting ? "Hazırlanıyor…" : "CSV olarak indir"}</Btn>
    </div>
    {rangeBad && <div className="bk-banner" data-tone="warn"><span>Başlangıç tarihi bitiş tarihinden sonra olamaz.</span></div>}
    {note && <Note>{note}</Note>}
    {error && <div className="bk-banner" data-tone="warn"><span>{error}</span><button className="ig-ghost" onClick={() => load(false)}>Yeniden dene</button></div>}
    {loading && !data && <Note>Okunuyor…</Note>}
    {data && <div className="ig-card" style={{ padding: 16, opacity: loading ? 0.6 : 1 }}>
      {items.map((a) => <div className="ig-list-row" key={a.id} style={{ flexWrap: "wrap" }}>
        <span style={{ flex: "1 1 300px" }}><span className="ig-strong">{a.actor}</span> · <code>{a.action}</code> <Note>{a.detail}</Note></span>
        <span style={{ width: 130 }}>{a.ip ? <code>{a.ip}</code> : <Note>—</Note>}</span>
        <Pill tone={isFailed(a.action) ? "neg" : "pos"}>{isFailed(a.action) ? "başarısız" : "tamam"}</Pill>
        <span style={{ width: 160, textAlign: "right" }}>{new Date(a.at).toLocaleString()}</span>
      </div>)}
      {items.length === 0 && <p style={{ textAlign: "center", margin: 12 }}>{filtered ? "Süzgeçlere uyan kayıt yok" : "Kayıt yok"}</p>}
    </div>}
    {data && total > 0 && <div style={{ display: "flex", gap: 8, alignItems: "center", marginTop: 10, flexWrap: "wrap" }}>
      <Btn disabled={page <= 1 || loading} onClick={() => setPage(1)}>İlk</Btn>
      <Btn disabled={page <= 1 || loading} onClick={() => setPage((p) => Math.max(1, p - 1))}>Önceki</Btn>
      <span>Sayfa {page} / {pages}</span>
      <Btn disabled={page >= pages || loading} onClick={() => setPage((p) => p + 1)}>Sonraki</Btn>
      <Btn disabled={page >= pages || loading} onClick={() => setPage(pages)}>Son</Btn>
      <Note>{from}–{to} / {total} kayıt</Note>
    </div>}
  </>;
}
