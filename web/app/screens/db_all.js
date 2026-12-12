"use client";
import { confirmDialog } from "../dialogs";
import { useCallback, useEffect, useRef, useState } from "react";
import { DataTable, EmptyState, Icons as I } from "../../components/ingot/shell/kit";
import { fanOut } from "./shared";

const KINDS = { wordpress: "WordPress", nextjs: "Next.js", node: "Node.js", static: "Statik site" };
const mb = (kb) => (Math.round(((kb || 0) / 1024) * 10) / 10).toLocaleString();
const CLEAN = [["revisions", "Revizyonları temizle", "revisions", "eski yazı revizyonu"], ["spam", "Spam yorumları sil", "spam_comments", "spam yorum"], ["trash", "Çöp yorumları sil", "trash_comments", "çöpteki yorum"], ["transients", "Süresi dolan önbelleği sil", "transients", ""], ["optimize", "Tabloları optimize et", "", ""]];

// Tüm sitelerin veritabanları. Veri: GET /sites/{id}/db + /db/extra fan-out, GET /adminer (yalnız yönetici).
export default function DbAll({ ui, api, sites, me, h }) {
  const { PageHeader, Btn, Note, Pill } = ui;
  const admin = me.role === "admin";
  const canWrite = me.role !== "viewer";
  const [showAll, setShowAll] = useState(false);
  const [data, setData] = useState({}); // id -> { info, extra } | { error }
  const [ad, setAd] = useState(null); // { enabled, host } | { denied }
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState(null);
  const alive = useRef(true);
  const gen = useRef(0);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  const wps = sites.filter((s) => s.kind === "wordpress");
  const others = sites.length - wps.length;

  const loadOne = useCallback(async (s) => {
    let v;
    try {
      const info = await api("/sites/" + s.id + "/db");
      let extra = null;
      try { extra = (await api("/sites/" + s.id + "/db/extra")).dbs || []; } catch (e) { extra = null; }
      v = { info, extra };
    } catch (e) { v = { error: e.message || "hata" }; }
    if (alive.current) setData((d) => ({ ...d, [s.id]: v }));
  }, [api]);
  const load = useCallback(async () => {
    const my = ++gen.current;
    setData({});
    await fanOut(wps, async (s) => { if (gen.current === my) await loadOne(s); }, 4);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loadOne, sites]);
  useEffect(() => { load(); }, [load]);
  useEffect(() => {
    if (!admin) return;
    api("/adminer").then((r) => alive.current && setAd(r)).catch(() => alive.current && setAd({ denied: true }));
  }, [api, admin]);

  const clean = async (s, op, label, n) => {
    if (op !== "optimize" && op !== "transients" && !(await confirmDialog(s.domain + ": " + (n ? n + " " : "") + label + " kalıcı olarak silinsin mi?\nÖnce otomatik yedek alınır; gerekirse Yedekler'den geri dönebilirsiniz.", { danger: true }))) return;
    setBusy(true); setMsg(null);
    try { const r = await api("/sites/" + s.id + "/db/clean", "POST", { op }); setMsg({ tone: "pos", text: s.domain + ": " + (r.steps || []).join(" · ") }); await loadOne(s); }
    catch (e) { setMsg({ tone: "neg", text: s.domain + ": " + (e.message || "hata") }); }
    finally { if (alive.current) setBusy(false); }
  };

  const list = showAll ? sites : wps;
  const rows = list.map((s) => ({ id: String(s.id), site: s, d: data[s.id], wp: s.kind === "wordpress" }));
  const loading = wps.some((s) => !data[s.id]);
  const errs = wps.filter((s) => data[s.id]?.error).length;
  const link = (s) => <button type="button" style={{ background: "none", border: 0, padding: 0, cursor: "pointer", font: "inherit", fontWeight: 600, color: "inherit", textDecoration: "underline", textUnderlineOffset: 3 }} onClick={() => h.open(s)}>{s.domain}</button>;
  const cell = (r, f) => !r.wp ? <span className="ig-muted">–</span> : !r.d ? "…" : r.d.error ? <span className="ig-muted">–</span> : f(r.d);
  const columns = [
    { key: "site", label: "Site", sort: (r) => r.site.domain, render: (r) => <span>{link(r.site)}{" "}{!r.wp && <Pill>{KINDS[r.site.kind] || r.site.kind}</Pill>}{r.d?.error && <Pill tone="neg">okunamadı</Pill>}</span> },
    { key: "db", label: "DB adı", render: (r) => !r.wp ? <span className="ig-muted">bu tür DB kullanmıyor</span> : cell(r, (d) => d.info.name) },
    { key: "user", label: "DB kullanıcısı", render: (r) => cell(r, (d) => d.info.name) },
    { key: "size", label: "Boyut (MB)", sort: (r) => r.d?.info?.size_kb || 0, render: (r) => cell(r, (d) => mb(d.info.size_kb)) },
    { key: "tables", label: "Tablo", sort: (r) => r.d?.info?.tables?.length || 0, render: (r) => cell(r, (d) => (d.info.tables || []).length) },
    { key: "extra", label: "Ek veritabanı", sort: (r) => r.d?.extra?.length || 0, render: (r) => cell(r, (d) => d.extra === null ? <span className="ig-muted">okunamadı</span> : d.extra.length) },
  ];
  const ok = (r) => r.wp && r.d && !r.d.error;
  const susp = (r) => r.site.status === "suspended";
  const actions = (r) => [
    { label: "Ek veritabanları", icon: I.Gauge, onClick: () => h.extradb(r.site), hidden: !ok(r) || !canWrite || susp(r) },
    ...CLEAN.map(([op, label, key, unit]) => ({ label, icon: I.Refresh, onClick: () => clean(r.site, op, unit || label, key ? r.d.info[key] : 0), hidden: !ok(r) || !canWrite || susp(r) || busy || (key && !r.d.info[key]) })),
    { label: "Ayrıntı", icon: I.FileText, onClick: () => h.db(r.site), hidden: !ok(r) },
    { label: "Yeniden dene", icon: I.Refresh, onClick: () => loadOne(r.site), hidden: !r.d?.error },
  ];
  const toolbar = <div style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center" }}>
    <label style={{ display: "flex", gap: 6, alignItems: "center" }}><input type="checkbox" checked={showAll} onChange={(e) => setShowAll(e.target.checked)} />Tümünü göster</label>
    <Btn onClick={load}>Yenile</Btn>
  </div>;

  return <>
    <PageHeader title="Veritabanları" sub="Tüm sitelerin veritabanı boyutları, temizlik ve ek veritabanları." />
    {admin && <div className="ig-card" style={{ padding: 16, marginBottom: 12 }}>
      <div className="ig-strong">Adminer</div>
      {!ad ? <div className="ig-muted">…</div>
        : ad.denied ? <Note>Bu bölüm yalnızca yöneticiye açıktır.</Note>
        : ad.enabled ? <div className="ig-list-row"><span style={{ flex: 1 }}>Adres: <a href={"https://" + ad.host} target="_blank" rel="noreferrer">{ad.host}</a></span><Pill tone="pos">açık</Pill></div>
        : <div className="ig-list-row"><span style={{ flex: 1 }} className="ig-muted">Adminer kapalı.</span><button className="ig-ghost" onClick={() => h.goto("server")}>Sunucu sayfasında etkinleştir</button></div>}
      <Note>Adminer adresi ve parolası burada tekrar üretilmez; giriş için bir sitenin veritabanı kullanıcısı gerekir.</Note>
    </div>}
    {msg && <div className="bk-banner" data-tone={msg.tone}><span>{msg.text}</span></div>}
    {errs > 0 && <div className="bk-banner" data-tone="warn"><span>Bazı sitelerin veritabanı bilgisi okunamadı</span><button className="ig-ghost" onClick={load}>Yeniden dene</button></div>}
    {wps.length === 0 && !showAll
      ? <div className="ig-card"><EmptyState title="Veritabanı kullanan site yok" description="WordPress sitelerinizin veritabanları bu bölümde listelenir." icon={I.Database} tone="blue" action={toolbar} site /></div>
      : <DataTable title="Site veritabanları" rows={rows} toolbar={toolbar} searchText={(r) => r.site.domain} empty={loading ? "…" : "Eşleşen site yok."} columns={columns} actions={actions} />}
    {!showAll && others > 0 && <Note>Veritabanı kullanmayan {others} site (Next.js, Node.js, statik) gizli.</Note>}
  </>;
}
