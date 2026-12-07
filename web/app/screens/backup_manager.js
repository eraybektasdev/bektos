"use client";
import { useCallback, useEffect, useRef, useState } from "react";
import { DataTable, Modal, Icons as I } from "../../components/ingot/shell/kit";
import { confirmDialog, promptDialog, choiceDialog } from "../dialogs";
import { fanOut, fmtBytes } from "./shared";

const KINDS = { wordpress: "WordPress", nextjs: "Next.js", node: "Node.js", static: "Statik site" };
const backupable = (s) => !!KINDS[s.kind];
const DAYS = ["Pazar", "Pazartesi", "Salı", "Çarşamba", "Perşembe", "Cuma", "Cumartesi"];
const EVERY = [1, 2, 3, 4, 6, 8, 12]; // store.HourlyEvery
const MAX_KEEP = 60; // sites.MaxBackupKeep
const SCOPE_SHORT = { all: "Tam", files: "Dosyalar", db: "Veritabanı" };
const SCOPE_LONG = { all: "Tam (dosyalar + veritabanı)", files: "Yalnız dosyalar", db: "Yalnız veritabanı" };
const pad = (n) => String(n).padStart(2, "0");
const dt = (v) => (v ? new Date(v).toLocaleString() : "–");
const hasFiles = (s) => s.kind === "wordpress" || s.kind === "static"; // tekil geri yükleme (agent kuralı)

// Zamanlama özeti: düz metin (sıralama için) ve parçalara bölünmüş etiket (her parça ayrı düğüm olduğundan çeviri tek tek uygulanır).
// Saatler UTC'dir.
export const scheduleText = (sc) => {
  if (!sc) return "";
  if (!sc.configured) return sc.global_auto ? "Genel varsayılan: her gün" : "Otomatik yedek kapalı";
  if (!sc.enabled) return "Kapalı";
  if (sc.freq === "hourly") return "Saatlik " + sc.every + " :" + pad(sc.minute);
  if (sc.freq === "weekly") return "Haftalık " + sc.weekday + " " + pad(sc.hour) + ":" + pad(sc.minute);
  return "Günlük " + pad(sc.hour) + ":" + pad(sc.minute);
};
export function ScheduleLabel({ sc }) {
  if (!sc) return "…";
  if (!sc.configured) return <span>{sc.global_auto ? "Genel varsayılan: her gün" : "Otomatik yedek kapalı"}</span>;
  if (!sc.enabled) return <span>Kapalı</span>;
  const hm = " " + pad(sc.hour) + ":" + pad(sc.minute) + " UTC";
  if (sc.freq === "hourly") return <span><span>Saatlik</span> · {sc.every === 1 ? <span>Her saat</span> : <><span>{sc.every}</span> <span>saatte bir</span></>} · {":" + pad(sc.minute)}</span>;
  if (sc.freq === "weekly") return <span><span>Haftalık</span> · <span>{DAYS[sc.weekday]}</span>{hm}</span>;
  return <span><span>Günlük</span> ·{hm}</span>;
}

// Tüm sitelerin yedek zamanlaması, saklama sayısı, kapsamı; yedek gezintisi, tekil geri yükleme, indirme.
// Veri: GET /sites/{id}/backups/schedule + GET /sites/{id}/backups fan-out.
export default function BackupManager({ ui, api, sites, me, h }) {
  const { PageHeader, Btn, Note, Pill, Field, Txt, Switch } = ui;
  const admin = me.role === "admin";
  const canWrite = me.role !== "viewer";
  const canDownload = me.role !== "viewer"; // arşiv parola içerir: izleyici indiremez (sunucu da reddeder)
  const list = sites.filter(backupable);
  const [data, setData] = useState({}); // id -> { sched, backups } | { error }
  const [msg, setMsg] = useState(null); // { tone, text }
  const [busy, setBusy] = useState(false);
  const [ed, setEd] = useState(null); // zamanlama düzenleyici
  const [mg, setMg] = useState(null); // { site, backups } yedek listesi
  const [br, setBr] = useState(null); // { site, name, scope, path, entries, truncated, loading, error } arşiv gezgini
  const alive = useRef(true);
  const gen = useRef(0);
  const bgen = useRef(0);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  const loadOne = useCallback(async (s) => {
    let v;
    try {
      const [sched, backups] = await Promise.all([api("/sites/" + s.id + "/backups/schedule"), api("/sites/" + s.id + "/backups")]);
      v = { sched, backups: Array.isArray(backups) ? backups : [] };
    } catch (e) { v = { error: e.message || "hata" }; }
    if (alive.current) setData((d) => ({ ...d, [s.id]: v }));
    return v;
  }, [api]);
  const load = useCallback(async () => {
    const my = ++gen.current;
    setData({});
    await fanOut(list, async (s) => { if (gen.current === my) await loadOne(s); }, 4);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loadOne, sites]);
  useEffect(() => { load(); }, [load]);

  const act = async (fn) => { setBusy(true); setMsg(null); try { await fn(); } catch (e) { if (alive.current) setMsg({ tone: "neg", text: e.message || "hata" }); } finally { if (alive.current) setBusy(false); } };
  const susp = (s) => s.status === "suspended";

  // ---- zamanlama ----
  const openEdit = (s) => {
    const sc = data[s.id]?.sched; if (!sc) return;
    setEd({ site: s, enabled: sc.configured ? sc.enabled : true, freq: sc.freq, every: sc.every || 6, hour: sc.hour, minute: sc.minute, weekday: sc.weekday, scope: sc.scope || "all", keep: sc.keep || 7, err: "" });
  };
  const num = (v, lo, hi) => { const n = Number(v); return v !== "" && Number.isInteger(n) && n >= lo && n <= hi ? n : null; };
  const edErr = (e) => {
    if (num(e.keep, 1, MAX_KEEP) === null) return "Saklanacak yedek sayısı 1-60 arasında bir tam sayı olmalı."; // MAX_KEEP
    if (e.freq !== "hourly" && num(e.hour, 0, 23) === null) return "Saat 0 ile 23 arasında olmalı.";
    if (num(e.minute, 0, 59) === null) return "Dakika 0 ile 59 arasında olmalı.";
    return "";
  };
  const saveEdit = () => {
    const bad = edErr(ed); if (bad) { setEd({ ...ed, err: bad }); return; }
    const body = { enabled: ed.enabled, freq: ed.freq, every: Number(ed.every), hour: ed.freq === "hourly" ? 0 : Number(ed.hour), minute: Number(ed.minute), weekday: Number(ed.weekday), scope: ed.scope, keep: Number(ed.keep) };
    act(async () => {
      const put = (b) => api("/sites/" + ed.site.id + "/backups/schedule", "PUT", b);
      let r;
      try { r = await put(body); }
      catch (e) {
        if (e.status !== 409) { setEd((x) => x && { ...x, err: e.message || "hata" }); return; }
        // Saklama sayısı düşürülüyor: eski yedekler silinecek, açık onay iste.
        if (!(await confirmDialog(e.message + "\n\nDevam edilsin mi?", { danger: true, okLabel: "Eski yedekleri sil" }))) return;
        try { r = await put({ ...body, confirm_prune: true }); } catch (e2) { setEd((x) => x && { ...x, err: e2.message || "hata" }); return; }
      }
      setData((d) => ({ ...d, [ed.site.id]: { ...d[ed.site.id], sched: r } }));
      setMsg({ tone: "pos", text: ed.site.domain + ": zamanlama kaydedildi." });
      setEd(null);
    });
  };

  // ---- şimdi yedekle ----
  const backupNow = (s) => act(async () => {
    const wp = s.kind === "wordpress";
    const scope = wp ? await choiceDialog("Ne yedeklensin? Site: " + s.domain, [{ value: "all", label: "Tam (dosyalar + veritabanı)" }, { value: "files", label: "Yalnız dosyalar" }, { value: "db", label: "Yalnız veritabanı" }], { title: "Şimdi yedekle" }) : "all";
    if (!scope) return;
    const r = await api("/sites/" + s.id + "/backups", "POST", { scope });
    const v = await loadOne(s);
    if (mg && mg.site.id === s.id && v.backups) setMg({ site: s, backups: v.backups });
    setMsg({ tone: r.remote_error ? "warn" : "pos", text: s.domain + ": yedek alındı." + (r.remote_error ? " Uzağa kopyalanamadı: " + r.remote_error : "") });
  });

  // ---- yedek listesi ----
  const openList = (s) => { const v = data[s.id]; setMg({ site: s, backups: v?.backups || [] }); setBr(null); };
  const refreshList = (s) => act(async () => { const v = await loadOne(s); if (v.backups) setMg({ site: s, backups: v.backups }); });
  const del = (s, b) => act(async () => {
    if (!(await confirmDialog(dt(b.created_at) + " tarihli yedek silinsin mi? Geri alınamaz.", { danger: true, okLabel: "Sil" }))) return;
    await api("/sites/" + s.id + "/backups/" + b.name, "DELETE");
    const v = await loadOne(s); if (v.backups) setMg({ site: s, backups: v.backups });
  });
  const restoreAll = (s, b) => act(async () => {
    const typed = await promptDialog("Geri yükleme " + s.domain + " sitesinin şu anki dosya ve veritabanının üzerine yazar (öncesinde güvenlik yedeği alınır).\nOnaylamak için alan adını yazın:", { title: "Yedeği geri yükle", label: s.domain, expect: s.domain, okLabel: "Geri yükle" });
    if (typed === null) return;
    const r = await api("/sites/" + s.id + "/backups/" + b.name + "/restore", "POST", { confirm_domain: typed });
    setMsg({ tone: "pos", text: s.domain + ": geri yüklendi. " + (r.steps || []).join(" · ") });
    await loadOne(s);
  });

  // ---- arşiv gezgini ve tekil geri yükleme ----
  const browse = async (s, name, path) => {
    const my = ++bgen.current;
    setBr((x) => ({ ...(x && x.name === name ? x : {}), site: s, name, path, loading: true, error: "" }));
    try {
      const r = await api("/sites/" + s.id + "/backups/" + name + "/files?path=" + encodeURIComponent(path));
      if (alive.current && bgen.current === my) setBr({ site: s, name, path, scope: r.scope, entries: r.entries || [], truncated: !!r.truncated, loading: false, error: "" });
    } catch (e) { if (alive.current && bgen.current === my) setBr({ site: s, name, path, entries: [], loading: false, error: e.message || "hata" }); }
  };
  const restoreOne = (e) => act(async () => {
    const full = br.path ? br.path + "/" + e.name : e.name;
    const typed = await promptDialog((e.dir ? "Geri yüklenecek klasör: " : "Geri yüklenecek dosya: ") + full + "\n" + (e.dir ? "Klasördeki dosyalar yedektekiyle değişir; yalnız şu an var olan başka dosyalara dokunulmaz." : "Şu anki dosyanın üzerine yazılır.") + " Öncesinde dosyaların güvenlik yedeği alınır.\nOnaylamak için alan adını yazın:", { title: "Tek öğeyi geri yükle", label: br.site.domain, expect: br.site.domain, okLabel: "Geri yükle" });
    if (typed === null) return;
    const r = await api("/sites/" + br.site.id + "/backups/" + br.name + "/restore-path", "POST", { path: full, confirm_domain: typed });
    setMsg({ tone: "pos", text: br.site.domain + ": " + (r.steps || []).join(" · ") });
    await loadOne(br.site);
  });
  const up = () => { const p = br.path.split("/").slice(0, -1).join("/"); browse(br.site, br.name, p); };

  const link = (s) => <button type="button" style={{ background: "none", border: 0, padding: 0, cursor: "pointer", font: "inherit", fontWeight: 600, color: "inherit", textDecoration: "underline", textUnderlineOffset: 3 }} onClick={() => h.open(s)}>{s.domain}</button>;
  const rows = list.map((s) => ({ id: String(s.id), site: s, d: data[s.id] }));
  const lastOf = (d) => (d?.backups || [])[0];
  const columns = [
    { key: "site", label: "Site", sort: (r) => r.site.domain, render: (r) => <span>{link(r.site)} {susp(r.site) && <Pill tone="warn">askıda: yedeklenmiyor</Pill>}{r.d?.error && <Pill tone="neg">okunamadı</Pill>}</span> },
    { key: "sched", label: "Zamanlama", sort: (r) => scheduleText(r.d?.sched), render: (r) => !r.d ? "…" : r.d.error ? <span className="ig-muted">–</span> : <ScheduleLabel sc={r.d.sched} /> },
    { key: "scope", label: "Kapsam", sort: (r) => r.d?.sched?.scope || "", render: (r) => !r.d || r.d.error ? "–" : !r.d.sched.configured ? <Pill>Tam</Pill> : <Pill>{SCOPE_SHORT[r.d.sched.scope]}</Pill> },
    { key: "keep", label: "Saklama", sort: (r) => r.d?.sched?.keep || 0, render: (r) => !r.d || r.d.error ? "–" : <span>{r.d.sched.keep} <span className="ig-muted">· {(r.d.backups || []).filter((b) => b.local).length} sunucuda</span></span> },
    { key: "last", label: "Son yedek", sort: (r) => lastOf(r.d)?.created_at || "", render: (r) => !r.d ? "…" : r.d.error ? "–" : lastOf(r.d) ? <span>{dt(lastOf(r.d).created_at)} <Pill>{SCOPE_SHORT[lastOf(r.d).scope || "all"]}</Pill></span> : <span className="ig-muted">yok</span> },
    { key: "run", label: "Son otomatik çalışma", render: (r) => !r.d || r.d.error ? "–" : !r.d.sched.last_status ? <span className="ig-muted">–</span> : <span title={r.d.sched.last_error || ""}><Pill tone={r.d.sched.last_status === "ok" ? "pos" : "neg"}>{r.d.sched.last_status === "ok" ? "başarılı" : "başarısız"}</Pill> {dt(r.d.sched.last_run)}</span> },
    { key: "next", label: "Sonraki", sort: (r) => r.d?.sched?.next_run || "", render: (r) => !r.d || r.d.error ? "–" : r.d.sched.next_run ? dt(r.d.sched.next_run) : <span className="ig-muted">–</span> },
  ];
  const actions = (r) => {
    const s = r.site, ok = r.d && !r.d.error;
    return [
      { label: "Zamanlamayı düzenle", icon: I.Calendar, onClick: () => openEdit(s), hidden: !ok || !canWrite },
      { label: "Şimdi yedekle", icon: I.Play, onClick: () => backupNow(s), hidden: !ok || !canWrite || busy },
      { label: "Yedekler, gezinti ve geri yükleme", icon: I.Download, onClick: () => openList(s), hidden: !ok },
      { label: "Yeniden dene", icon: I.Refresh, onClick: () => loadOne(s), hidden: !r.d?.error },
    ];
  };
  const toolbar = <Btn disabled={busy} onClick={load}>Yenile</Btn>;
  const loading = list.some((s) => !data[s.id]);
  const errs = list.filter((s) => data[s.id]?.error).length;
  const on = list.filter((s) => data[s.id]?.sched?.enabled).length;
  const failed = list.filter((s) => data[s.id]?.sched?.last_status === "failed").length;
  const stat = (label, v) => <div className="ig-card" style={{ padding: 16, flex: "1 1 160px" }}><div className="ig-muted">{label}</div><div style={{ fontSize: 24, fontWeight: 600 }}>{v}</div></div>;
  const globalAuto = list.map((s) => data[s.id]?.sched).find(Boolean)?.global_auto;

  const edSite = ed?.site;
  const lowering = ed && data[edSite.id]?.backups && data[edSite.id].backups.filter((b) => b.local).length > (Number(ed.keep) || 0);

  return <>
    <PageHeader title="Yedek yöneticisi" sub="Site başına otomatik yedek zamanlaması, saklama sayısı ve kapsamı; yedeklerden tek dosya geri yükleme ve indirme." />
    <div style={{ display: "flex", gap: 12, flexWrap: "wrap", marginBottom: 12 }}>
      {stat("Site", list.length)}
      {stat("Kendi zamanlaması açık", loading ? "…" : on)}
      {stat("Son otomatik yedeği başarısız", loading ? "…" : failed)}
    </div>
    {msg && <div className="bk-banner" data-tone={msg.tone}><span>{msg.text}</span><button className="ig-ghost" onClick={() => setMsg(null)}>Kapat</button></div>}
    {errs > 0 && <div className="bk-banner" data-tone="warn"><span>Bazı sitelerin yedek bilgisi okunamadı</span><button className="ig-ghost" onClick={load}>Yeniden dene</button></div>}
    {list.length === 0
      ? <div className="ig-card" style={{ padding: 24, textAlign: "center" }}><p>Yedeklenebilir site yok</p></div>
      : <DataTable title="Site başına yedekleme" rows={rows} toolbar={toolbar} searchText={(r) => r.site.domain} empty="Eşleşen site yok." columns={columns} actions={actions} />}
    <Note>Zamanlaması olmayan siteler {globalAuto === false ? "otomatik yedeklenmez (sunucu -auto-backup=false ile başlatılmış)" : "günde bir kez tam yedeklenir"}; bir site için zamanlama kaydedince yalnızca o zamanlama geçerli olur. Zamanlar UTC’dir. Askıdaki site yedeklenmez; geri açılınca kaçırılan yedek bir kez alınır.</Note>
    <Note>Yedekler sunucu diskinde durur; sunucu giderse onlar da gider. Sunucu dışına kopya için sol menüdeki “Yedekleme” sayfasından uzak depo (S3) tanımlayın.</Note>
    {!canWrite && <Note>İzleyici olarak zamanlamaları görebilirsiniz; değiştiremez, yedek indiremezsiniz.</Note>}

    {ed && <Modal title={"Yedek zamanlaması: " + edSite.domain} onClose={() => setEd(null)} footer={<><Btn onClick={() => setEd(null)}>Vazgeç</Btn><Btn kind="primary" disabled={busy} onClick={saveEdit}>Kaydet</Btn></>}>
      <div className="bk-stack">
        {ed.err && <div className="bk-banner" data-tone="neg"><span>{ed.err}</span></div>}
        <div className="ig-list-row"><span style={{ flex: 1 }}>Otomatik yedek</span><Switch on={ed.enabled} onChange={(v) => setEd({ ...ed, enabled: v })} label="Otomatik yedek" /></div>
        <Field label="Sıklık"><select className="ig-field" value={ed.freq} onChange={(e) => setEd({ ...ed, freq: e.target.value })}>
          <option value="hourly">Saatlik</option><option value="daily">Günlük</option><option value="weekly">Haftalık</option></select></Field>
        {ed.freq === "hourly" && <Field label="Kaç saatte bir"><select className="ig-field" value={ed.every} onChange={(e) => setEd({ ...ed, every: Number(e.target.value) })}>
          {EVERY.map((n) => <option key={n} value={n}>{n === 1 ? "Her saat" : n + " saatte bir"}</option>)}</select></Field>}
        {ed.freq === "weekly" && <Field label="Gün"><select className="ig-field" value={ed.weekday} onChange={(e) => setEd({ ...ed, weekday: Number(e.target.value) })}>
          {DAYS.map((d, i) => <option key={i} value={i}>{d}</option>)}</select></Field>}
        <div className="bk-form">
          {ed.freq !== "hourly" && <Field label="Saat (UTC, 0-23)"><Txt v={ed.hour} set={(v) => setEd({ ...ed, hour: v })} type="number" min="0" max="23" /></Field>}
          <Field label="Dakika (0-59)"><Txt v={ed.minute} set={(v) => setEd({ ...ed, minute: v })} type="number" min="0" max="59" /></Field>
        </div>
        <Field label="Ne yedeklensin?"><select className="ig-field" value={ed.scope} onChange={(e) => setEd({ ...ed, scope: e.target.value })}>
          <option value="all">{SCOPE_LONG.all}</option><option value="files">{SCOPE_LONG.files}</option>{edSite.kind === "wordpress" && <option value="db">{SCOPE_LONG.db}</option>}</select></Field>
        <Field label="Sunucuda saklanacak yedek sayısı (1-60)"><Txt v={ed.keep} set={(v) => setEd({ ...ed, keep: v })} type="number" min="1" max={MAX_KEEP} /></Field>
        {lowering && <div className="bk-banner" data-tone="warn"><span>Sunucuda {data[edSite.id].backups.filter((b) => b.local).length} yedek var; bu sayıyı düşürürseniz bir sonraki yedekte en eski yedekler silinir (kaydederken onay istenir).</span></div>}
        <Note>{ed.enabled ? <><span>Plan:</span> <ScheduleLabel sc={{ configured: true, enabled: true, freq: ed.freq, every: Number(ed.every), hour: Number(ed.hour) || 0, minute: Number(ed.minute) || 0, weekday: Number(ed.weekday) }} />.</> : "Zamanlama kapalı: otomatik yedek alınmaz (saklama sayısı yine geçerlidir)."} Yedeklerin hepsi (elle alınanlar dahil) bu saklama sayısına göre budanır; yalnız dosya ya da yalnız veritabanı yedekleri de sayıya dahildir.</Note>
      </div>
    </Modal>}

    {mg && !br && <Modal title={"Yedekler: " + mg.site.domain} onClose={() => setMg(null)} footer={<>
      {canWrite && <Btn disabled={busy} onClick={() => backupNow(mg.site)}>Şimdi yedekle</Btn>}<Btn disabled={busy} onClick={() => refreshList(mg.site)}>Yenile</Btn><Btn kind="primary" onClick={() => setMg(null)}>Kapat</Btn></>}>
      <div className="bk-stack">
        {mg.backups.length === 0 && <Note>Henüz yedek yok.</Note>}
        {mg.backups.map((b) => <div className="ig-list-row" key={b.name} style={{ flexWrap: "wrap", gap: 8 }}>
          <div style={{ flex: 1, minWidth: 200 }}><span className="ig-strong">{dt(b.created_at)}</span>
            <div style={{ display: "flex", gap: 6, marginTop: 4, flexWrap: "wrap" }}><Pill>{SCOPE_SHORT[b.scope || "all"]}</Pill><Pill>{fmtBytes(b.size)}</Pill>{b.local && <Pill tone="info">sunucuda</Pill>}{b.remote && <Pill tone="pos">uzakta</Pill>}</div></div>
          {hasFiles(mg.site) && (b.scope || "all") !== "db" && <Btn disabled={busy} onClick={() => browse(mg.site, b.name, "")}>Göz at</Btn>}
          {canDownload && b.local && <a className="ig-btn" href={"/api/v1/sites/" + mg.site.id + "/backups/" + b.name + "/download"} download>İndir</a>}
          {canWrite && <Btn disabled={busy} onClick={() => restoreAll(mg.site, b)}>{b.local ? "Tümünü geri yükle" : "Uzaktan geri yükle"}</Btn>}
          {canWrite && <Btn kind="danger" disabled={busy} onClick={() => del(mg.site, b)}>Sil</Btn>}
        </div>)}
        {canDownload && <Note>İndirilen arşiv veritabanı parolası ve .env dosyası içerir; güvenli bir yerde saklayın. Burada yalnızca sunucuda duran yedekler indirilebilir.</Note>}
        {!hasFiles(mg.site) && <Note>Tek dosya geri yükleme yalnızca WordPress ve statik siteler içindir; bu sitede “Tümünü geri yükle” kullanın.</Note>}
        {admin && <Note>Yalnız veritabanı yedeğinde dosya, yalnız dosya yedeğinde veritabanı yoktur; geri yükleme yalnız yedekte olan kısmı değiştirir.</Note>}
      </div>
    </Modal>}

    {br && <Modal title={"Yedek içeriği: " + br.site.domain + " · " + dt((mg?.backups.find((b) => b.name === br.name) || {}).created_at)} onClose={() => setBr(null)} footer={<Btn kind="primary" onClick={() => setBr(null)}>Yedek listesine dön</Btn>}>
      <div className="bk-stack">
        <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}>
          <Btn disabled={br.loading || !br.path} onClick={up}>Üst klasör</Btn>
          <code style={{ wordBreak: "break-all" }}>/{br.path}</code>
        </div>
        {br.error && <div className="bk-banner" data-tone="neg"><span>{br.error}</span><button className="ig-ghost" onClick={() => browse(br.site, br.name, br.path)}>Yeniden dene</button></div>}
        {br.loading && <Note>…</Note>}
        {!br.loading && !br.error && br.entries.length === 0 && <Note>Bu klasör boş.</Note>}
        {!br.loading && br.entries.map((e) => <div className="ig-list-row" key={e.name} style={{ gap: 8 }}>
          {e.dir
            ? <button type="button" style={{ flex: 1, textAlign: "left", background: "none", border: 0, padding: 0, cursor: "pointer", font: "inherit", wordBreak: "break-all" }} onClick={() => browse(br.site, br.name, br.path ? br.path + "/" + e.name : e.name)}>📁 {e.name}</button>
            : <span style={{ flex: 1, wordBreak: "break-all" }}>📄 {e.name}</span>}
          {canWrite && !(br.site.kind === "wordpress" && !br.path && e.name === "wp-config.php") && <Btn disabled={busy || susp(br.site)} onClick={() => restoreOne(e)}>Geri yükle</Btn>}
        </div>)}
        {br.truncated && <Note>Liste ilk {br.entries.length} öğeyle sınırlı; daha derindeki bir klasöre girin.</Note>}
        {susp(br.site) && <Note>Site askıda: tek öğe geri yüklemek için önce siteyi geri açın.</Note>}
        <Note>Klasör geri yüklemesi birleştirir: yedekteki dosyalar yazılır, şu an var olup yedekte olmayan dosyalara dokunulmaz. wp-config.php tek başına geri yüklenmez; bunun için tüm yedeği geri yükleyin.</Note>
      </div>
    </Modal>}
  </>;
}
