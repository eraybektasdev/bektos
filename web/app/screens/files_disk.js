"use client";
import { StatCard, EmptyState } from "../../components/ingot/shell/kit";
import { useCallback, useEffect, useRef, useState } from "react";
import { Card, DataTable, Icons as I } from "../../components/ingot/shell/kit";
import { fmtKB, fmtBytes } from "./shared";

const KINDS = { wordpress: "WordPress", nextjs: "Next.js", node: "Node.js", static: "Statik site" };
const hasFm = (s) => s.kind === "wordpress" || s.kind === "static";

// Tüm sitelerin disk kullanımı. Veri: GET /system/usage, GET /system/metrics (isteğe bağlı), GET /sites/{id}/files?path=/.
export default function FilesDisk({ ui, api, sites, me, h }) {
  const { PageHeader, Btn, Note, Pill } = ui;
  const [usage, setUsage] = useState(undefined); // undefined: yükleniyor, null: hata, {domain: u}
  const [at, setAt] = useState(0);
  const [total, setTotal] = useState(0); // sunucu disk toplamı (bayt); 0: bilinmiyor
  const [sel, setSel] = useState(null);
  const [top, setTop] = useState(undefined); // undefined: yükleniyor, null: hata, [] giriş listesi
  const alive = useRef(true);
  const gen = useRef(0);
  const pgen = useRef(0);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  const load = useCallback(async (fresh) => {
    const my = ++gen.current;
    try {
      const r = await api("/system/usage" + (fresh ? "?fresh=1" : ""));
      if (!alive.current || gen.current !== my) return;
      setUsage(Object.fromEntries((r.sites || []).map((u) => [u.domain, u]))); setAt(r.at || 0);
    } catch (e) { if (alive.current && gen.current === my) setUsage(null); return; }
    try {
      const m = await api("/system/metrics?hours=1");
      if (alive.current && gen.current === my) setTotal(m?.latest?.disk_total || 0);
    } catch (e) { if (alive.current) setTotal(0); }
  }, [api]);
  useEffect(() => { load(false); }, [load]);

  const pick = async (s) => {
    const my = ++pgen.current;
    setSel(s.id); setTop(undefined);
    if (!hasFm(s)) return;
    try {
      const r = await api("/sites/" + s.id + "/files?path=" + encodeURIComponent("/"));
      if (alive.current && pgen.current === my) setTop(r.entries || []);
    } catch (e) { if (alive.current && pgen.current === my) setTop(null); }
  };

  const u = (s) => (usage ? usage[s.domain] : null);
  const rows = sites.map((s) => { const x = u(s); const d = x?.disk_kb || 0, b = x?.backup_kb || 0; return { id: String(s.id), site: s, d, b, t: d + b, known: !!x }; });
  const sumD = rows.reduce((a, r) => a + r.d, 0), sumB = rows.reduce((a, r) => a + r.b, 0);
  const big = [...rows].sort((a, b) => b.t - a.t).slice(0, 3).filter((r) => r.t > 0);
  const share = (r) => total > 0 ? (r.t * 1024 * 100) / total : null;
  const link = (s) => <button type="button" style={{ background: "none", border: 0, padding: 0, cursor: "pointer", font: "inherit", fontWeight: 600, color: "inherit", textDecoration: "underline", textUnderlineOffset: 3 }} onClick={() => pick(s)}>{s.domain}</button>;

  const columns = [
    { key: "site", label: "Site", sort: (r) => r.site.domain, render: (r) => link(r.site) },
    { key: "kind", label: "Tür", sort: (r) => r.site.kind, render: (r) => KINDS[r.site.kind] || r.site.kind },
    { key: "d", label: "Disk", sort: (r) => r.d, render: (r) => r.known ? fmtKB(r.d) : "–" },
    { key: "b", label: "Yedek boyutu", sort: (r) => r.b, render: (r) => r.known ? fmtKB(r.b) : "–" },
    { key: "t", label: "Toplam", sort: (r) => r.t, render: (r) => r.known ? fmtKB(r.t) : "–" },
    { key: "p", label: "Sunucu diskindeki pay", sort: (r) => share(r) ?? -1, render: (r) => { const p = share(r); return !r.known || p === null ? "–" : <span style={{ display: "inline-flex", alignItems: "center", gap: 8 }}><span style={{ display: "inline-block", width: 90, height: 8, borderRadius: 4, background: "var(--fu-border, #e5e7eb)" }}><span style={{ display: "block", height: 8, borderRadius: 4, width: Math.min(100, p) + "%", background: "var(--fu-primary, #2563eb)" }} /></span>{p < 0.1 ? "<0.1" : p.toFixed(1)}%</span>; } },
    { key: "fm", label: "Dosya yöneticisi", render: (r) => hasFm(r.site) ? <Pill tone="pos">var</Pill> : <Pill>yok</Pill> },
  ];
  const actions = (r) => [
    { label: "Dosyalar", icon: I.FileText, onClick: () => h.files(r.site), hidden: !hasFm(r.site) },
    { label: "Yedekleri yönet", icon: I.Download, onClick: () => h.backups(r.site) },
    { label: "Klasör kırılımı", icon: I.Gauge, onClick: () => pick(r.site) },
  ];
  const toolbar = <Btn onClick={() => load(true)}>Yenile</Btn>;

  const cur = sites.find((s) => s.id === sel);
  const entries = Array.isArray(top) ? top : [];
  const largest = [...entries].filter((e) => e.type === "file").sort((a, b) => (b.size || 0) - (a.size || 0)).slice(0, 10);

  return <>
    <PageHeader title="Dosyalar ve disk kullanımı" sub="Tüm sitelerin dosya ve yedek boyutları; dosya yöneticisine buradan girin." />
    {usage === null && <div className="bk-banner" data-tone="warn"><span>Kullanım okunamadı</span><button className="ig-ghost" onClick={() => load(true)}>Yeniden dene</button></div>}
    <div className="ig-grid" style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit,minmax(220px,1fr))", gap: 12, marginBottom: 12 }}>
      <Card title="Toplam site diski" sub={at ? new Date(at * 1000).toLocaleString() : ""}><div className="ig-strong" style={{ fontSize: 22 }}>{usage ? fmtKB(sumD) : "…"}</div></Card>
      <Card title="Toplam yedek diski"><div className="ig-strong" style={{ fontSize: 22 }}>{usage ? fmtKB(sumB) : "…"}</div></Card>
      <Card title="En büyük 3 site">{!usage ? "…" : big.length === 0 ? <span className="ig-muted">–</span> : big.map((r) => <div className="ig-list-row" key={r.id}><span style={{ flex: 1 }}>{r.site.domain}</span><span>{fmtKB(r.t)}</span></div>)}</Card>
    </div>
    {sites.length === 0
      ? <div className="ig-card"><EmptyState title="Henüz site yok" description="İlgili siteleri oluşturduğunuzda bu bölümden yönetebilirsiniz." site /></div>
      : <DataTable title="Site başına disk" rows={rows} toolbar={toolbar} searchText={(r) => r.site.domain} empty="Eşleşen site yok." columns={columns} actions={actions} />}
    <Note>Disk kotası uygulanmıyor; değerler bilgi amaçlıdır. Yer açmak için eski yedekleri silebilirsiniz.</Note>
    {cur && <Card title={cur.domain + ": en üst düzey klasörler"} sub="Kök dizin">
      {!hasFm(cur) ? <Note>Dosya yöneticisi yalnızca WordPress ve statik siteler için kullanılabilir.</Note>
        : top === undefined ? "…"
        : top === null ? <div className="bk-banner" data-tone="warn"><span>Dosyalar okunamadı</span><button className="ig-ghost" onClick={() => pick(cur)}>Yeniden dene</button></div>
        : <>
          {entries.length === 0 && <Note>Klasör boş.</Note>}
          {entries.map((e) => <div className="ig-list-row" key={e.name}><span style={{ flex: 1, wordBreak: "break-all" }}>{e.type === "dir" ? "📁 " : e.type === "link" ? "🔗 " : "📄 "}{e.name}</span><span className="ig-muted">{e.type === "dir" ? "klasör" : fmtBytes(e.size)}</span></div>)}
          {largest.length > 0 && <><div className="ig-strong" style={{ marginTop: 12 }}>Boyuta göre en büyük dosyalar</div>
            {largest.map((e) => <div className="ig-list-row" key={e.name}><span style={{ flex: 1, wordBreak: "break-all" }}>{e.name}</span><span>{fmtBytes(e.size)}</span></div>)}</>}
          <Note>Klasör boyutları dosya listesinde bulunmaz; yalnız kökteki dosyalar sıralanır.</Note>
        </>}
    </Card>}
  </>;
}
