"use client";
import { StatCard, EmptyState } from "../../components/ingot/shell/kit";
import { confirmDialog } from "../dialogs";
import { useCallback, useEffect, useRef, useState } from "react";
import { DataTable, Modal, Icons as I } from "../../components/ingot/shell/kit";
import { fanOut } from "./shared";
import PhpVersions from "./php_install";
import { PhpSettingsForm, phpFormError } from "../php-settings";
import { Card, Tabs } from "../../components/ingot/shell/kit";

const FIELDS = [["memory_limit", "Bellek sınırı", "256M"], ["upload_max_filesize", "En büyük yükleme", "64M"], ["post_max_size", "post_max_size", "64M"], ["max_execution_time", "max_execution_time (sn)", "60"], ["max_input_vars", "max_input_vars", "3000"]];
const NUMERIC = ["max_execution_time", "max_input_vars"];
const ver = (v) => { const [a, b] = String(v).split(".").map(Number); return [a || 0, b || 0]; };
const newest = (list) => list.slice().sort((x, y) => { const a = ver(x), b = ver(y); return b[0] - a[0] || b[1] - a[1]; })[0];
const isOld = (v, top) => { if (!top) return false; const a = ver(v), b = ver(top); return a[0] < b[0] || (a[0] === b[0] && b[1] - a[1] >= 2); };
const emptyForm = () => Object.fromEntries(FIELDS.map(([k]) => [k, ""]));
const build = (form, base) => {
  const out = { ...base };
  FIELDS.forEach(([k]) => { const v = String(form[k] ?? "").trim(); if (v !== "") { if (NUMERIC.includes(k)) { if (!/^\d+$/.test(v)) throw new Error(k + " için yalnızca tam sayı girin (örn. 60)"); out[k] = Number(v); } else out[k] = v; } });
  return out;
};

// Tüm WordPress sitelerinin PHP sürümü ve sınırları. Veri: GET /sites/{id}/php fan-out; yazma: PUT /sites/{id}/php.
export default function PhpAll({ ui, api, sites, me, h }) {
  const { PageHeader, Btn, Note, Pill, Field, Txt } = ui;
  const canWrite = me.role !== "viewer";
  const wps = sites.filter((s) => s.kind === "wordpress");
  const others = sites.length - wps.length;
  const [view, setView] = useState("sites");
  const [data, setData] = useState({}); // id -> php yanıtı | { error }
  const [sel, setSel] = useState(() => new Set());
  const [edit, setEdit] = useState(null); // { site, version, form }
  const [bulk, setBulk] = useState(null); // { kind: "version"|"limits", version, form }
  const [progress, setProgress] = useState(null);
  const [result, setResult] = useState(null); // { title, rows }
  const [msg, setMsg] = useState(null); // { tone, text }
  const [busy, setBusy] = useState(false);
  const alive = useRef(true);
  const gen = useRef(0);
  const wrote = useRef({}); // id -> en son yazma sırası (eski okuma yanıtı yeni yazmanın üstüne binmesin)
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  const load = useCallback(async () => {
    const my = ++gen.current; // veri silinmez: yenileme sırasında satırlar ve açık pencere yerinde kalır
    await fanOut(wps, async (s) => {
      let v;
      try { v = await api("/sites/" + s.id + "/php"); } catch (e) { v = { error: e.message || "hata" }; }
      if (alive.current && gen.current === my && (wrote.current[s.id] || 0) < my) setData((d) => ({ ...d, [s.id]: v }));
    }, 4);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [api, sites]);
  useEffect(() => { load(); }, [load]);

  const susp = (s) => s.status === "suspended";
  const ok = (s) => data[s.id] && !data[s.id].error;
  const loading = wps.some((s) => !data[s.id]);
  const loaded = wps.filter(ok);
  const installed = {};
  loaded.forEach((s) => (data[s.id].installed || []).forEach((v) => { installed[v] = installed[v] || 0; }));
  loaded.forEach((s) => { installed[data[s.id].version] = (installed[data[s.id].version] || 0) + 1; });
  const versions = Object.keys(installed).sort((a, b) => { const x = ver(a), y = ver(b); return y[0] - x[0] || y[1] - x[1]; });
  const top = newest(versions);
  const errs = wps.filter((s) => data[s.id]?.error).length;
  const selectable = canWrite ? wps.filter((s) => ok(s) && !susp(s)) : [];
  const picked = selectable.filter((s) => sel.has(String(s.id)));
  const allOn = selectable.length > 0 && picked.length === selectable.length;
  const toggle = (id) => setSel((p) => { const n = new Set(p); n.has(id) ? n.delete(id) : n.add(id); return n; });

  const put = async (s, version, settings) => {
    const r = await api("/sites/" + s.id + "/php", "PUT", { version, settings });
    wrote.current[s.id] = ++gen.current; // sürmekte olan okumaları geçersiz kıl
    if (alive.current) setData((d) => ({ ...d, [s.id]: r }));
    return r;
  };

  const openEdit = (s) => { const d = data[s.id]; setMsg(null); setEdit({ site: s, version: d.version, form: Object.fromEntries(FIELDS.map(([k]) => [k, d.settings?.[k] ? String(d.settings[k]) : ""])) }); };
  const saveEdit = async () => {
    const { site, version, form } = edit; const d = data[site.id];
    if (version !== d.version && !(await confirmDialog("PHP " + d.version + " → " + version + " sürümüne geçilsin mi?\nÖnce yapılandırma denenir; site yanıt vermezse kendiliğinden eski sürüme dönülür.", { okLabel: "Sürümü değiştir" }))) return;
    setBusy(true); setMsg(null);
    try { const r = await put(site, version, build(form, {})); setMsg({ tone: "pos", text: site.domain + ": " + (r.steps || []).join(" · ") }); setEdit(null); }
    catch (e) { setMsg({ tone: "neg", text: site.domain + ": değişiklik uygulanamadı, eski değer korundu. " + (e.message || "") }); }
    finally { if (alive.current) setBusy(false); }
  };

  const runBulk = async () => {
    const b = bulk; const list = picked;
    if (b.kind !== "version") { try { build(b.form, {}); } catch (e) { setMsg({ tone: "neg", text: e.message }); return; } }
    setBulk(null); setResult(null); setMsg(null);
    setProgress({ done: 0, total: list.length });
    const rows = [];
    for (let i = 0; i < list.length; i++) {
      const s = list[i]; const d = data[s.id];
      if (!alive.current) return;
      setProgress({ done: i, total: list.length, current: s.domain });
      try {
        if (b.kind === "version") {
          if (!(d.installed || []).includes(b.version)) throw new Error("PHP " + b.version + " bu sitede kurulu değil");
          if (d.version === b.version) { rows.push({ domain: s.domain, state: "skip", msg: "zaten PHP " + b.version }); continue; }
          await put(s, b.version, d.settings || {});
        } else await put(s, d.version, build(b.form, d.settings || {}));
        rows.push({ domain: s.domain, state: "ok", msg: "uygulandı" });
      } catch (e) { rows.push({ domain: s.domain, state: "err", msg: e.message || "hata" }); }
    }
    if (!alive.current) return;
    setProgress(null); setSel(new Set());
    setResult({ title: b.kind === "version" ? "PHP sürümü değiştirme sonucu" : "Sınır uygulama sonucu", rows });
  };

  const columns = [
    ...(canWrite ? [{ key: "sel", label: <input type="checkbox" aria-label="Tümünü seç" checked={allOn} disabled={!!progress} onChange={() => setSel(allOn ? new Set() : new Set(selectable.map((s) => String(s.id))))} />, width: 36,
      render: (r) => ok(r.site) && !susp(r.site) ? <input type="checkbox" aria-label={r.site.domain} checked={sel.has(r.id)} disabled={!!progress} onChange={() => toggle(r.id)} /> : null }] : []),
    { key: "site", label: "Site", sort: (r) => r.site.domain, render: (r) => <span><button type="button" style={{ background: "none", border: 0, padding: 0, cursor: "pointer", font: "inherit", fontWeight: 600, color: "inherit", textDecoration: "underline", textUnderlineOffset: 3 }} onClick={() => h.open(r.site)}>{r.site.domain}</button>{" "}{susp(r.site) && <Pill tone="warn">askıda</Pill>}</span> },
    { key: "ver", label: "PHP", sort: (r) => r.d?.version || "", render: (r) => !r.d ? "…" : r.d.error ? <Pill tone="neg">okunamadı</Pill> : <span>{r.d.version}{isOld(r.d.version, top) && <>{" "}<Pill tone="warn">eski sürüm</Pill></>}</span> },
    ...FIELDS.map(([k, label]) => ({ key: k, label, render: (r) => !r.d ? "…" : r.d.error ? <span className="ig-muted">{r.d.error}</span> : r.d.settings?.[k] ? String(r.d.settings[k]) : <span className="ig-muted">{(r.d.defaults || {})[k] ?? "–"}</span> })),
  ];
  const rows = wps.map((s) => ({ id: String(s.id), site: s, d: data[s.id] }));
  const actions = (r) => [
    { label: "Düzenle", icon: I.Settings, onClick: () => openEdit(r.site), hidden: !canWrite || susp(r.site) || !ok(r.site) },
    { label: "Gelişmiş", icon: I.Hammer, onClick: () => h.php(r.site), hidden: !ok(r.site) },
    { label: "Yeniden dene", icon: I.Refresh, onClick: load, hidden: !r.d?.error },
  ];
  const stat = (label, v) => <StatCard label={label} value={v} />;
  const toolbar = <div style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center" }}>
    {canWrite && picked.length > 0 && <>
      <span className="ig-muted">{picked.length} site seçili</span>
      <Btn disabled={!!progress} onClick={() => setBulk({ kind: "version", version: top || "", form: emptyForm() })}>Seçililerin PHP sürümünü değiştir</Btn>
      <Btn disabled={!!progress} onClick={() => setBulk({ kind: "limits", version: "", form: emptyForm() })}>Seçililere sınırları uygula</Btn></>}
    <Btn disabled={!!progress} onClick={load}>Yenile</Btn>
  </div>;

  const formFields = (form, set) => <div className="bk-form">{FIELDS.map(([k, label, ph]) => <Field key={k} label={label}><Txt v={form[k]} set={(v) => set({ ...form, [k]: v })} placeholder={ph} /></Field>)}</div>;
  const editData = edit && data[edit.site.id];

  return <>
    <PageHeader title="PHP yöneticisi" sub="Tüm WordPress sitelerinin PHP sürümü ve sınırları. Değişiklikte yapılandırma denenir; site yanıt vermezse eski haline döner." />
    <Tabs label="PHP yönetim bölümleri" value={view} onChange={setView} items={[{ id: "sites", label: "Site ayarları", icon: I.Globe }, ...(me.role === "admin" ? [{ id: "runtime", label: "Sunucu sürümleri", icon: I.Server }] : [])]} />
    {view === "runtime" && <>{me.role === "admin" && <PhpVersions ui={ui} api={api} onChanged={load} />}</>}
    {view === "sites" && <>
    <Card title="Kurulu PHP sürümleri" icon={I.Hammer} tone="violet">
      {loading && loaded.length === 0 ? <div className="ig-muted">…</div>
        : versions.length === 0 ? <div className="ig-muted">Sürüm bilgisi yok</div>
        : <div style={{ display: "flex", gap: 8, flexWrap: "wrap", marginTop: 8 }}>{versions.map((v) => <Pill key={v} tone={isOld(v, top) ? "warn" : undefined}>{"PHP " + v + ": " + installed[v] + " site"}</Pill>)}</div>}
      <Note>{me.role === "admin" ? "Yeni sürüm kurmak için Sunucu sürümleri sekmesini kullanın. " : "Yeni sürüm kurmayı yalnızca yönetici yapabilir. "}Kurulu en yeni sürümden iki minör geride olan siteler sarı rozetle işaretlenir.</Note>
    </Card>
    <div style={{ display: "flex", gap: 12, flexWrap: "wrap", marginBottom: 12 }}>
      {stat("WordPress sitesi", wps.length)}
      {stat("Eski sürümde", loading ? "…" : loaded.filter((s) => isOld(data[s.id].version, top)).length)}
    </div>
    {msg && <div className="bk-banner" data-tone={msg.tone}><span>{msg.text}</span></div>}
    {errs > 0 && <div className="bk-banner" data-tone="warn"><span>Bazı sitelerin PHP bilgisi okunamadı</span><button className="ig-ghost" onClick={load}>Yeniden dene</button></div>}
    {progress && <div className="bk-banner" data-tone="info"><span>Uygulanıyor {progress.done + 1} / {progress.total}: {progress.current}</span></div>}
    {wps.length === 0
      ? <div className="ig-card"><EmptyState title="WordPress sitesi yok" description="WordPress sitelerinizi oluşturduktan sonra PHP sürümünü ve kaynak sınırlarını buradan yönetebilirsiniz." icon={I.Hammer} tone="violet" site /></div>
      : <DataTable title="WordPress siteleri" rows={rows} toolbar={toolbar} searchText={(r) => r.site.domain} empty="Eşleşen site yok." columns={columns} actions={actions} />}
    {others > 0 && <Note>PHP kullanmayan {others} site (Next.js, Node.js, statik) tabloda yer almaz.</Note>}
    </>}
    {edit && editData && <Modal title={"PHP ayarları: " + edit.site.domain} onClose={() => setEdit(null)} footer={<><Btn onClick={() => setEdit(null)}>Vazgeç</Btn><Btn kind="primary" disabled={busy || !!phpFormError(edit.form)} onClick={saveEdit}>Uygula</Btn></>}>
      <div className="bk-stack">
        {msg && <div className="bk-banner" data-tone={msg.tone}><span>{msg.text}</span></div>}
        <PhpSettingsForm ui={ui} data={editData} value={{ ...edit.form, version: edit.version }} onChange={({ version, ...form }) => setEdit({ ...edit, version, form })} disabled={busy} />
        {phpFormError(edit.form) && <div className="bk-banner" data-tone="neg" role="alert">{phpFormError(edit.form)}</div>}
      </div>
    </Modal>}
    {bulk && <Modal title={bulk.kind === "version" ? "Seçililerin PHP sürümünü değiştir" : "Seçililere sınırları uygula"} onClose={() => setBulk(null)}
      footer={<><Btn onClick={() => setBulk(null)}>Vazgeç</Btn><Btn kind="primary" disabled={bulk.kind === "version" ? !bulk.version : FIELDS.every(([k]) => !String(bulk.form[k]).trim())} onClick={runBulk}>{picked.length + " siteye uygula"}</Btn></>}>
      <div className="bk-stack">
        {msg && <div className="bk-banner" data-tone={msg.tone}><span>{msg.text}</span></div>}
        {bulk.kind === "version"
          ? <Field label="PHP sürümü"><select className="ig-field" value={bulk.version} onChange={(e) => setBulk({ ...bulk, version: e.target.value })}>{versions.map((v) => <option key={v} value={v}>PHP {v}</option>)}</select></Field>
          : <><Note>Yalnızca doldurduğunuz alanlar değişir; diğer ayarlar korunur.</Note>{formFields(bulk.form, (f) => setBulk({ ...bulk, form: f }))}</>}
        <Note>Siteler sırayla işlenir; hata veren site atlanır ve sonunda özet gösterilir. Her sitede önce yapılandırma denenir, başarısızsa eski haline döner.</Note>
      </div>
    </Modal>}
    {result && <Modal title={result.title} onClose={() => setResult(null)} footer={<Btn kind="primary" onClick={() => setResult(null)}>Kapat</Btn>}>
      <div className="bk-stack">
        <p>{result.rows.filter((r) => r.state === "ok").length} başarılı, {result.rows.filter((r) => r.state === "skip").length} atlandı, {result.rows.filter((r) => r.state === "err").length} hatalı.</p>
        {result.rows.map((r) => <div key={r.domain} className="ig-list-row"><span className="ig-strong" style={{ flex: 1 }}>{r.domain}</span><Pill tone={r.state === "ok" ? "pos" : r.state === "err" ? "neg" : undefined}>{r.msg}</Pill></div>)}
      </div>
    </Modal>}
  </>;
}
