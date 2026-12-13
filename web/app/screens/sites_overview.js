"use client";
import { EmptyState } from "../../components/ingot/shell/kit";
import { useCallback, useEffect, useRef, useState } from "react";
import { DataTable, Modal } from "../../components/ingot/shell/kit";
import { fanOut } from "./shared";

const KINDS = { wordpress: "WordPress", nextjs: "Next.js", node: "Node.js", static: "Statik site" };
const DAY = 86400000;
const mb = (kb) => (kb / 1024).toFixed(kb >= 10240 ? 0 : 1);
const fmtDate = (v) => new Date(v).toLocaleDateString("tr-TR");
const BULK_TITLE = { backup: "Yedekleme sonucu", update: "Güncelleme sonucu", suspend: "Askıya alma sonucu", resume: "Geri açma sonucu" };
// Ekrandan çıkılsa da süren toplu işlemin durumu burada tutulur.
const RUNNING = { p: null, r: null, set: null };

// Toplu durum tablosu: tüm siteler tek ekranda, veri geldikçe satırlar dolar.
export default function SitesOverview({ ui, api, sites, me, h }) {
  const { PageHeader, Btn, Note, Pill } = ui;
  const admin = me.role === "admin";
  const client = me.role === "client"; // /system/usage müşteriye kapalı: kullanım sütunları gösterilmez
  const canWrite = me.role !== "viewer";
  const [usage, setUsage] = useState(undefined); // undefined: yükleniyor, null: hata, {domain: SiteUsage}
  const [ssl, setSsl] = useState(undefined);
  const [per, setPer] = useState({}); // id -> { php, bk, wp } (undefined: yükleniyor, null: hata)
  const [fails, setFails] = useState(0);
  const [sel, setSel] = useState(() => new Set());
  const [progress, setProgress] = useState(() => RUNNING.p); // { label, done, total }
  const [vis, setVis] = useState({ page: [], filtered: null }); // tablonun görünen satırları
  const onView = useCallback((page, filtered) => setVis((v) => (v.page.length === page.length && v.filtered?.length === filtered.length && page.every((r, i) => r.id === v.page[i].id) && filtered.every((r, i) => r.id === v.filtered[i].id) ? v : { page, filtered })), []);
  const [confirm, setConfirm] = useState(null); // "update" | "suspend"
  const [result, setResult] = useState(() => RUNNING.r); // { kind, rows: [{domain, state, msg}] }
  const alive = useRef(true);
  const gen = useRef(0);
  const working = !!progress;

  useEffect(() => {
    alive.current = true;
    return () => { alive.current = false; RUNNING.set = null; };
  }, []);

  const load = useCallback(async (fresh) => {
    const my = ++gen.current;
    const live = () => alive.current && gen.current === my;
    let bad = 0;
    setFails(0); setUsage(undefined); setSsl(undefined); setPer({});
    const patch = (id, key, val) => live() && setPer((p) => ({ ...p, [id]: { ...(p[id] || {}), [key]: val } }));
    const fail = () => { bad++; live() && setFails(bad); };
    const jobs = [
      client ? Promise.resolve().then(() => { if (live()) setUsage(null); }) : api("/system/usage" + (fresh ? "?fresh=1" : "")).then((r) => { if (live()) setUsage(Object.fromEntries((r.sites || []).map((u) => [u.domain, u]))); }).catch(() => { if (live()) setUsage(null); fail(); }),
      api("/ssl").then((r) => { if (live()) setSsl(Object.fromEntries((r || []).map((c) => [c.domain, c]))); }).catch(() => { if (live()) setSsl(null); fail(); }),
    ];
    const list = [...sites];
    jobs.push(fanOut(list, async (s) => {
      const wp = s.kind === "wordpress";
      const tasks = [api("/sites/" + s.id + "/backups").then((l) => patch(s.id, "bk", (l || []).reduce((m, b) => Math.max(m, new Date(b.created_at).getTime() || 0), 0)), () => { patch(s.id, "bk", null); fail(); })];
      if (wp) {
        tasks.push(api("/sites/" + s.id + "/php").then((r) => patch(s.id, "php", r.version || "?"), () => { patch(s.id, "php", null); fail(); }));
        tasks.push(api("/sites/" + s.id + "/wp").then((r) => patch(s.id, "wp", (r.core_update ? 1 : 0) + (r.plugins || []).filter((x) => x.update_version).length + (r.themes || []).filter((x) => x.update_version).length), () => { patch(s.id, "wp", null); fail(); }));
      }
      await Promise.all(tasks);
    }, 4));
    await Promise.all(jobs);
  }, [api, sites]);

  useEffect(() => { load(false); }, [load]);
  // Başka ekrana gidilip dönülse de süren toplu işlemin ilerleme ve sonucu bu bileşene akar.
  useEffect(() => {
    RUNNING.set = (p, r) => { if (!alive.current) return; setProgress(p); setResult(r); if (!p) load(false); };
    return () => { if (RUNNING.set) RUNNING.set = null; };
  }, [load]);
  // Silinen siteler seçimden düşer.
  useEffect(() => { setSel((s) => { const ids = new Set(sites.map((x) => String(x.id))); const n = new Set([...s].filter((i) => ids.has(i))); return n.size === s.size ? s : n; }); }, [sites]);

  // Toplu işlem yalnızca tabloda süzülmüş (görünen) satırlardaki seçili sitelere uygulanır.
  const visIds = new Set((vis.filtered || sites).map((r) => String(r.id)));
  const picked = sites.filter((s) => sel.has(String(s.id)) && visIds.has(String(s.id)));
  const susp = (s) => s.status === "suspended";
  const tabOf = (s) => (susp(s) ? "Askıda" : KINDS[s.kind] || s.kind);
  const wpPicked = picked.filter((s) => s.kind === "wordpress");

  const bulk = async (kind, list) => {
    setConfirm(null); setResult(null);
    RUNNING.r = null; RUNNING.p = { label: BULK_TITLE[kind], done: 0, total: list.length };
    setProgress(RUNNING.p);
    const rows = [];
    let done = 0;
    await fanOut(list, async (s) => {
      let row;
      if ((kind === "backup" || kind === "update") && susp(s)) row = { domain: s.domain, state: "skip", msg: "askıda" };
      else if (kind === "update" && s.kind !== "wordpress") row = { domain: s.domain, state: "skip", msg: "WordPress değil" };
      else if (kind === "suspend" && susp(s)) row = { domain: s.domain, state: "skip", msg: "zaten askıda" };
      else if (kind === "resume" && !susp(s)) row = { domain: s.domain, state: "skip", msg: "askıda değil" };
      else {
        try {
          if (kind === "backup") { const r = await api("/sites/" + s.id + "/backups", "POST", {}); row = { domain: s.domain, state: "ok", msg: r.remote_error ? "uzağa kopyalanamadı: " + r.remote_error : "" }; }
          else if (kind === "update") { await api("/sites/" + s.id + "/update", "POST", { target: "all" }); row = { domain: s.domain, state: "ok", msg: "" }; }
          else { await api("/sites/" + s.id + "/" + kind, "POST", {}); row = { domain: s.domain, state: "ok", msg: "" }; }
        } catch (e) { row = { domain: s.domain, state: "err", msg: e.message }; }
      }
      rows.push(row); done++;
      RUNNING.p = { label: BULK_TITLE[kind], done, total: list.length };
      if (RUNNING.set) RUNNING.set(RUNNING.p, null);
    }, 1);
    RUNNING.p = null; RUNNING.r = { kind, rows };
    if (kind === "suspend" || kind === "resume") h.reload();
    if (RUNNING.set) RUNNING.set(null, RUNNING.r);
  };

  const toggle = (id) => setSel((s) => { const n = new Set(s); n.has(id) ? n.delete(id) : n.add(id); return n; });
  const pageIds = vis.page.map((r) => String(r.id));
  const allOn = pageIds.length > 0 && pageIds.every((i) => sel.has(i));
  const cell = (v, f) => (v === undefined ? "…" : v === null ? "?" : f(v));

  const columns = [
    ...(canWrite ? [{ key: "sel", label: <input type="checkbox" aria-label="Bu sayfadaki satırların tümünü seç" checked={allOn} disabled={working} onChange={() => setSel((c) => { const n = new Set(c); pageIds.forEach((i) => (allOn ? n.delete(i) : n.add(i))); return n; })} />, width: 36,
      render: (s) => <input type="checkbox" aria-label={s.domain} checked={sel.has(s.id)} disabled={working} onChange={() => toggle(s.id)} /> }] : []),
    { key: "domain", label: "Alan adı", sort: (s) => s.domain, render: (s) => <button type="button" className="ig-link" style={{ background: "none", border: 0, padding: 0, cursor: "pointer", font: "inherit", fontWeight: 600, color: "inherit", textDecoration: "underline", textUnderlineOffset: 3 }} onClick={() => h.open(s)}>{s.domain}</button> },
    { key: "kind", label: "Tür", sort: (s) => s.kind, render: (s) => <Pill>{KINDS[s.kind] || s.kind}</Pill> },
    { key: "status", label: "Durum", sort: (s) => s.status, render: (s) => (susp(s) ? <Pill tone="warn">askıda</Pill> : <Pill tone="pos">{s.status}</Pill>) },
    { key: "php", label: "PHP", render: (s) => (s.kind !== "wordpress" ? "–" : cell(per[s.id]?.php, (v) => v)) },
    ...(client ? [] : [{ key: "disk", label: "Disk (MB)", sort: (s) => usage?.[s.domain]?.disk_kb ?? -1, render: (s) => cell(usage, (u) => (u[s.domain] ? mb(u[s.domain].disk_kb) : "–")) },
    { key: "bkmb", label: "Yedek (MB)", sort: (s) => usage?.[s.domain]?.backup_kb ?? -1, render: (s) => cell(usage, (u) => (u[s.domain] ? mb(u[s.domain].backup_kb) : "–")) },
    { key: "mem", label: "Bellek (MB)", sort: (s) => usage?.[s.domain]?.rss_kb ?? -1, render: (s) => cell(usage, (u) => (u[s.domain] ? mb(u[s.domain].rss_kb) : "–")) },
    { key: "cpu", label: "CPU %", sort: (s) => usage?.[s.domain]?.cpu ?? -1, render: (s) => cell(usage, (u) => (u[s.domain] ? u[s.domain].cpu.toFixed(1) : "–")) }]),
    { key: "ssl", label: "SSL", sort: (s) => ssl?.[s.domain]?.days_left ?? -9999, render: (s) => cell(ssl, (m) => { const c = m[s.domain]; if (!c) return <Pill>yok</Pill>;
      return <Pill tone={c.status === "ok" ? "pos" : c.status === "pending" ? "neutral" : "warn"}>{c.status === "pending" ? "bekliyor" : c.status === "expired" ? "süresi doldu" : c.days_left + " gün"}</Pill>; }) },
    { key: "backup", label: "Son yedek", sort: (s) => per[s.id]?.bk ?? -1, render: (s) => cell(per[s.id]?.bk, (t) => (!t ? <Pill tone="warn">yok</Pill> : Date.now() - t > 7 * DAY ? <Pill tone="warn">{fmtDate(t)}</Pill> : fmtDate(t))) },
    { key: "wpu", label: "WP güncelleme", sort: (s) => per[s.id]?.wp ?? -1, render: (s) => (s.kind !== "wordpress" ? "–" : cell(per[s.id]?.wp, (n) => (n ? <Pill tone="warn">{n}</Pill> : "0"))) },
  ];

  const toolbar = <div style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center" }}>
    {canWrite && picked.length > 0 && <>
      <span className="ig-muted">{picked.length} site seçili</span>
      <Btn disabled={working} onClick={() => setConfirm("backup")}>Seçilileri yedekle</Btn>
      {admin && <Btn disabled={working || !wpPicked.length} onClick={() => setConfirm("update")}>Seçili WordPress sitelerini güncelle</Btn>}
      {admin && <Btn disabled={working || !picked.some((s) => !susp(s))} onClick={() => setConfirm("suspend")}>Askıya al</Btn>}
      {admin && <Btn disabled={working || !picked.some(susp)} onClick={() => setConfirm("resume")}>Geri aç</Btn>}
    </>}
    <Btn disabled={working} onClick={() => load(true)}>Yenile</Btn>
  </div>;

  const confirmList = confirm === "update" ? wpPicked : confirm === "resume" ? picked.filter(susp) : confirm === "backup" ? picked.filter((s) => !susp(s)) : picked.filter((s) => !susp(s));
  const CONFIRM = { backup: ["Siteleri yedekle", "Yedekle", "yedeklenecek."], resume: ["Siteleri geri aç", "Geri aç", "geri açılacak."], update: ["WordPress sitelerini güncelle", "Güncelle", "güncellenecek. Her biri öncesinde otomatik yedek alınır; site açılmazsa kendiliğinden eski haline döner. Süre site başına 1-5 dk olabilir."], suspend: ["Siteleri askıya al", "Askıya al", "askıya alınacak; ziyaretçiler siteye erişemez."] };
  const sum = (kind) => result.rows.filter((r) => r.state === kind).length;

  return <>
    <PageHeader title="Site özeti" sub="Tüm sitelerin durumu, kaynak kullanımı, SSL ve yedek bilgisi tek tabloda." />
    {fails > 0 && <div className="bk-banner" data-tone="warn"><span>Bazı veriler alınamadı</span><button className="ig-ghost" onClick={() => load(false)}>Yeniden dene</button></div>}
    {progress && <div className="bk-banner" data-tone="info"><span>⏳ {progress.label} {progress.done}/{progress.total}</span></div>}
    {sites.length === 0
      ? <div className="ig-card"><EmptyState title="Henüz site yok" description="Yeni sitenizi oluşturun; kaynak kullanımı, SSL ve yedek bilgilerini buradan takip edin." site /></div>
      : <DataTable title="Siteler" rows={sites.map((s) => ({ ...s, id: String(s.id) }))} toolbar={toolbar}
          tabs={{ label: "Tür", value: tabOf, options: [...new Set(sites.map(tabOf))] }}
          searchText={(s) => s.domain} empty="Eşleşen site yok." columns={columns}
          onView={onView} actions={h.siteActions ? (s) => h.siteActions(sites.find((x) => String(x.id) === s.id)) : undefined} />}
    {confirm && <Modal title={CONFIRM[confirm][0]} onClose={() => setConfirm(null)}
      footer={<><Btn onClick={() => setConfirm(null)}>Vazgeç</Btn><Btn kind={confirm === "suspend" ? "danger" : "primary"} onClick={() => bulk(confirm, picked)}>{CONFIRM[confirm][1]}</Btn></>}>
      <div className="bk-stack">
        <p>{confirmList.length} site {CONFIRM[confirm][2]}</p>
        <Note>{confirmList.map((s) => s.domain).join(", ")}</Note>
        {confirm !== "resume" && picked.some(susp) && <Note>Askıdaki siteler atlanır.</Note>}
      </div>
    </Modal>}
    {result && <Modal title={BULK_TITLE[result.kind]} onClose={() => setResult(null)} footer={<Btn kind="primary" onClick={() => setResult(null)}>Kapat</Btn>}>
      <div className="bk-stack">
        <p>{sum("ok")} başarılı · {sum("err")} başarısız · {sum("skip")} atlandı</p>
        {result.rows.map((r) => <div className="ig-list-row" key={r.domain}>
          <span className="ig-strong" style={{ flex: 1 }}>{r.domain}</span>
          <Pill tone={r.state === "ok" ? "pos" : r.state === "err" ? "neg" : "warn"}>{r.state === "ok" ? "başarılı" : r.state === "err" ? "başarısız" : "atlandı"}</Pill>
          {r.msg && <span className="ig-muted">{r.msg}</span>}
        </div>)}
      </div>
    </Modal>}
  </>;
}
