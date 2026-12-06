"use client";
import { useCallback, useEffect, useRef, useState } from "react";
import { DataTable, Modal, Icons as I } from "../../components/ingot/shell/kit";
import { fanOut } from "./shared";

const KINDS = { wordpress: "WordPress", nextjs: "Next.js", node: "Node.js", static: "Statik site" };
const MAX_JOBS = 20; // sites.MaxCronJobs
const NAMED = { "@hourly": "Her saat başı", "@daily": "Her gün", "@weekly": "Her hafta", "@monthly": "Her ay" };
const PRESETS = [["*/5 * * * *", "Her 5 dakikada"], ["0 * * * *", "Her saat başı"], ["0 3 * * *", "Her gün 03:00"], ["0 3 * * 0", "Her pazar 03:00"]];
const humanSched = (s) => NAMED[s] || s;
const short = (c) => (c.length > 60 ? c.slice(0, 57) + "…" : c);
const cronable = (s) => !!KINDS[s.kind] && s.kind !== "static"; // statik sitede cron yok (agent reddeder)

// Tüm sitelerin zamanlı görevleri tek tabloda. Veri: GET /sites/{id}/cron fan-out.
export default function CronAll({ ui, api, sites, me, h }) {
  const { PageHeader, Btn, Note, Pill, Field, Txt } = ui;
  const admin = me.role === "admin";
  const list = sites.filter(cronable);
  const [data, setData] = useState({}); // id -> { jobs, wpcron } | { error } (yoksa yükleniyor)
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState(null);
  const [logv, setLogv] = useState(null); // { domain, text }
  const [del, setDel] = useState(null); // { site, job, typed }
  const [add, setAdd] = useState(null); // { siteId, preset, schedule, command, label }
  const alive = useRef(true);
  const gen = useRef(0);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  const load = useCallback(async () => {
    const my = ++gen.current;
    setData({});
    await fanOut(list, async (s) => {
      let v;
      try { const r = await api("/sites/" + s.id + "/cron"); v = { jobs: (r.jobs || []).filter((j) => j.id !== "wpcron"), wpcron: !!r.wpcron }; } catch (e) { v = { error: e.message || "hata" }; }
      if (alive.current && gen.current === my) setData((d) => ({ ...d, [s.id]: v }));
    }, 4);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [api, sites]);
  useEffect(() => { load(); }, [load]);

  const susp = (s) => s.status === "suspended";
  const apply = (s, r) => setData((d) => ({ ...d, [s.id]: { jobs: (r.jobs || []).filter((j) => j.id !== "wpcron"), wpcron: !!r.wpcron } }));
  const act = async (fn) => { setBusy(true); setMsg(null); try { await fn(); } catch (e) { setMsg(e.message || "hata"); } finally { if (alive.current) setBusy(false); } };

  const rows = [];
  list.forEach((s) => {
    const d = data[s.id];
    if (!d) rows.push({ id: s.id + ":load", site: s, kind: "load" });
    else if (d.error) rows.push({ id: s.id + ":err", site: s, kind: "err", error: d.error });
    else if (d.jobs.length === 0) rows.push({ id: s.id + ":none", site: s, kind: "none" });
    else d.jobs.forEach((j) => rows.push({ id: s.id + ":" + j.id, site: s, kind: "job", job: j, wpcron: d.wpcron }));
  });
  const done = list.filter((s) => data[s.id] && !data[s.id].error);
  const total = done.reduce((n, s) => n + data[s.id].jobs.length, 0);
  const withJobs = done.filter((s) => data[s.id].jobs.length > 0);
  const wpOn = done.filter((s) => s.kind === "wordpress" && data[s.id].wpcron).length;
  const suspJobs = withJobs.filter(susp).length;

  const showLog = (s) => act(async () => { const r = await api("/sites/" + s.id + "/cron/log"); setLogv({ domain: s.domain, text: r.log || "(boş)" }); });
  const toggleWP = (s) => act(async () => { apply(s, await api("/sites/" + s.id + "/cron/wp", "POST", { enabled: !data[s.id].wpcron })); });
  const doDelete = () => act(async () => { const { site, job } = del; apply(site, await api("/sites/" + site.id + "/cron/" + job.id, "DELETE")); setDel(null); });
  const doAdd = () => act(async () => {
    const s = list.find((x) => String(x.id) === String(add.siteId));
    const sch = add.preset === "custom" ? add.schedule.trim() : add.preset;
    apply(s, await api("/sites/" + s.id + "/cron", "POST", { schedule: sch, command: add.command, label: add.label }));
    setAdd(null);
  });
  const addable = list.filter((s) => !susp(s) && data[s.id] && !data[s.id].error && data[s.id].jobs.length < MAX_JOBS);
  const openAdd = () => setAdd({ siteId: addable[0] ? String(addable[0].id) : "", preset: "0 3 * * *", schedule: "", command: "", label: "" });
  const addSite = add && list.find((s) => String(s.id) === String(add.siteId));

  const columns = [
    { key: "site", label: "Site", sort: (r) => r.site.domain, render: (r) => <span><button type="button" style={{ background: "none", border: 0, padding: 0, cursor: "pointer", font: "inherit", fontWeight: 600, color: "inherit", textDecoration: "underline", textUnderlineOffset: 3 }} onClick={() => h.open(r.site)}>{r.site.domain}</button>{" "}
      {susp(r.site) && <Pill tone="warn">askıda: çalışmıyor</Pill>}</span> },
    { key: "schedule", label: "Zamanlama", sort: (r) => r.job?.schedule || "", render: (r) => r.kind === "load" ? "…" : r.kind === "none" ? <span className="ig-muted">Görev yok</span> : r.kind === "err" ? <Pill tone="neg">okunamadı</Pill> : <span title={r.job.schedule}>{humanSched(r.job.schedule)}</span> },
    { key: "command", label: "Komut", render: (r) => r.kind === "err" ? <span className="ig-muted">{r.error}</span> : r.kind === "job" ? <code title={r.job.command}>{short(r.job.command)}</code> : "" },
    { key: "label", label: "Etiket", sort: (r) => r.job?.label || "", render: (r) => r.job?.label || "" },
    { key: "wp", label: "WordPress cron", render: (r) => r.site.kind !== "wordpress" || r.kind === "load" ? "–" : r.kind === "err" ? "–" : r.wpcron ? <Pill tone="pos">gerçek cron</Pill> : <Pill>wp-cron</Pill> },
  ];

  const toolbar = <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
    {admin && <Btn kind="primary" disabled={busy || !addable.length} onClick={openAdd}>Görev ekle</Btn>}
    <Btn disabled={busy} onClick={load}>Yenile</Btn>
  </div>;

  const actions = (r) => {
    const s = r.site; const sus = susp(s);
    return [
      { label: "Çıktıyı göster", icon: I.FileText, onClick: () => showLog(s), hidden: r.kind === "load" || r.kind === "err" },
      { label: "Siteyi yönet", icon: I.Settings, onClick: () => h.cron(s) },
      { label: data[s.id]?.wpcron ? "WordPress'in kendi zamanlayıcısına dön" : "Gerçek cron'a geç", icon: I.Refresh, onClick: () => toggleWP(s), hidden: !admin || s.kind !== "wordpress" || sus || r.kind !== "job" },
      { label: "Sil", icon: I.Trash, danger: true, onClick: () => setDel({ site: s, job: r.job, typed: "" }), hidden: !admin || sus || r.kind !== "job" },
    ];
  };

  const stat = (label, v) => <div className="ig-card" style={{ padding: 16, flex: "1 1 160px" }}><div className="ig-muted">{label}</div><div style={{ fontSize: 24, fontWeight: 600 }}>{v}</div></div>;
  const loading = list.some((s) => !data[s.id]);
  const errs = list.filter((s) => data[s.id]?.error).length;

  return <>
    <PageHeader title="Zamanlı görevler" sub="Tüm sitelerin cron görevleri tek tabloda. Komutlar yalnızca ilgili sitenin kendi kullanıcısıyla çalışır." />
    <div style={{ display: "flex", gap: 12, flexWrap: "wrap", marginBottom: 12 }}>
      {stat("Toplam görev", loading ? "…" : total)}
      {stat("Görevi olan site", loading ? "…" : withJobs.length)}
      {stat("Gerçek cron açık WordPress", loading ? "…" : wpOn)}
      {stat("Askıda olup görevi olan site", loading ? "…" : suspJobs)}
    </div>
    {msg && <div className="bk-banner" data-tone="warn"><span>{msg}</span></div>}
    {errs > 0 && <div className="bk-banner" data-tone="warn"><span>Bazı sitelerin görevleri okunamadı</span><button className="ig-ghost" onClick={load}>Yeniden dene</button></div>}
    {list.length === 0
      ? <div className="ig-card" style={{ padding: 24, textAlign: "center" }}><p>Zamanlı görev destekleyen site yok</p><p className="ig-muted">Statik sitelerde zamanlı görev bulunmaz; WordPress, Next.js ve Node.js siteleri burada listelenir.</p></div>
      : <DataTable title="Görevler" rows={rows} toolbar={toolbar} searchText={(r) => r.site.domain + " " + (r.job ? r.job.command + " " + (r.job.label || "") : "")}
          empty="Eşleşen görev yok." columns={columns} actions={actions} />}
    {!admin && <Note>Görevleri yalnızca yönetici ekleyip silebilir; burada okuyabilir ve çıktılarını görebilirsiniz.</Note>}
    {admin && <Note>Her site en fazla {MAX_JOBS} görev alabilir.{list.length > 0 && !loading ? " Kalan: " + list.filter((s) => data[s.id] && !data[s.id].error).map((s) => s.domain + " " + Math.max(0, MAX_JOBS - data[s.id].jobs.length)).join(", ") : ""}</Note>}
    {logv && <Modal title={"Cron çıktısı: " + logv.domain} onClose={() => setLogv(null)} footer={<Btn kind="primary" onClick={() => setLogv(null)}>Kapat</Btn>}><pre className="bk-pre">{logv.text}</pre></Modal>}
    {del && <Modal title="Görevi sil" onClose={() => setDel(null)} footer={<><Btn onClick={() => setDel(null)}>Vazgeç</Btn><Btn kind="danger" disabled={busy || del.typed !== del.site.domain} onClick={doDelete}>Sil</Btn></>}>
      <div className="bk-stack">
        <p>Bu görev silinecek: <code>{short(del.job.command)}</code></p>
        {msg && <div className="bk-banner" data-tone="warn"><span>{msg}</span></div>}
        <Field label={"Onaylamak için alan adını yazın: " + del.site.domain}><Txt v={del.typed} set={(v) => setDel({ ...del, typed: v })} /></Field>
      </div>
    </Modal>}
    {add && <Modal title="Görev ekle" onClose={() => setAdd(null)} footer={<><Btn onClick={() => setAdd(null)}>Vazgeç</Btn>
      <Btn kind="primary" disabled={busy || !add.siteId || !add.command.trim() || (add.preset === "custom" && !add.schedule.trim())} onClick={doAdd}>Görevi ekle</Btn></>}>
      <div className="bk-stack">
        {msg && <div className="bk-banner" data-tone="warn"><span>{msg}</span></div>}
        <Field label="Site"><select className="ig-field" value={add.siteId} onChange={(e) => setAdd({ ...add, siteId: e.target.value })}>
          {addable.map((s) => <option key={s.id} value={String(s.id)}>{s.domain}</option>)}</select></Field>
        <Field label="Ne zaman?"><select className="ig-field" value={add.preset} onChange={(e) => setAdd({ ...add, preset: e.target.value })}>
          {PRESETS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}<option value="custom">Özel…</option></select></Field>
        {add.preset === "custom" && <Field label="Zamanlama (dakika saat gün ay haftanın-günü)"><Txt v={add.schedule} set={(v) => setAdd({ ...add, schedule: v })} placeholder="*/10 * * * *" /></Field>}
        <Field label="Komut"><Txt v={add.command} set={(v) => setAdd({ ...add, command: v })} placeholder={addSite?.kind === "wordpress" ? "wp post list --post_status=draft" : "node scripts/temizle.js"} /></Field>
        <Field label="Etiket (isteğe bağlı)"><Txt v={add.label} set={(v) => setAdd({ ...add, label: v })} /></Field>
        {addSite && data[addSite.id] && <Note>Bu site için kalan görev hakkı: {Math.max(0, MAX_JOBS - data[addSite.id].jobs.length)}</Note>}
      </div>
    </Modal>}
  </>;
}
