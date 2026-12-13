"use client";
import { Fragment, useCallback, useEffect, useRef, useState } from "react";
import { DataTable, Modal } from "../../components/ingot/shell/kit";
import { confirmDialog } from "../dialogs";

// Bayiler (bkz. docs/bayiler.md). Yönetici: bayi hesapları, kota, marka. Bayi: kendi kullanımı, müşterileri, markası.
// Veri: yönetici GET/POST /resellers, GET/PATCH/DELETE /resellers/{id}; bayi GET/PATCH /reseller, /reseller/customers*.
const fmtMB = (v) => (v >= 1024 ? (v / 1024).toFixed(1) + " GB" : v + " MB");
const lim = (v, f = (x) => x) => (v > 0 ? f(v) : "sınırsız");
const validEmail = (v) => v === "" || (v.length <= 254 && /^[A-Za-z0-9._%+-]{1,64}@[A-Za-z0-9.-]{1,190}\.[A-Za-z]{2,63}$/.test(v));
const toInt = (v) => { const n = Number(v); return Number.isInteger(n) && n >= 0 ? n : NaN; };
// Çeviri (i18n.js) metin düğümü başına çalışır: dinamik ad ile sabit cümle ayrı düğümde ya da en.json'daki parça anahtarıyla biter.
const FULL = { sites: "site sayısı", clients: "müşteri sayısı", disk: "disk", traffic: "trafik" };

export default function Resellers({ ui, api, me, sites }) {
  const { PageHeader, Btn, Note, Pill, Field, Txt, Card } = ui;
  const admin = me.role === "admin";
  const [data, setData] = useState(undefined); // yönetici: {resellers}; bayi: {reseller, usage}
  const [custs, setCusts] = useState(null);
  const [sel, setSel] = useState(null); // yönetici: ayrıntısı açılan bayi
  const [det, setDet] = useState(null);
  const [form, setForm] = useState(null); // {kind: "new"|"limits"|"cust"|"custedit"|"sites", ...}
  const [brand, setBrand] = useState({ name: "", logo: "" });
  const [err, setErr] = useState(null);
  const [ok, setOk] = useState(null);
  const [busy, setBusy] = useState(false);
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  const load = useCallback(async () => {
    try {
      const r = await api(admin ? "/resellers" : "/reseller");
      if (!alive.current) return;
      setData(r); setErr(null);
      if (!admin) {
        setBrand({ name: r.reseller.panel_name || "", logo: r.reseller.logo_url || "" });
        setCusts(await api("/reseller/customers"));
      }
    } catch (e) { if (alive.current) { setErr(e.message || "hata"); setData((x) => x || null); } }
  }, [api, admin]);
  useEffect(() => { load(); }, [load]);

  useEffect(() => {
    if (!admin || !sel) { setDet(null); return; }
    let live = true;
    api("/resellers/" + sel).then((r) => { if (live) setDet(r); }).catch(() => { if (live) setDet(null); });
    return () => { live = false; };
  }, [api, admin, sel, data]);

  const act = async (fn, okMsg) => {
    setBusy(true); setErr(null); setOk(null); setForm((f) => f && { ...f, msg: null });
    try { await fn(); if (!alive.current) return; setForm(null); if (okMsg) setOk(okMsg); await load(); }
    catch (e) { if (alive.current) { setErr(e.message || "hata"); setForm((f) => f && { ...f, msg: e.message || "hata" }); } }
    finally { if (alive.current) setBusy(false); }
  };

  // ---- yönetici ----
  const newForm = () => setForm({ kind: "new", username: "", password: "", email: "", max_sites: "5", max_clients: "5", disk_mb: "0", traffic_gb: "0", panel_name: "", logo_url: "" });
  const limitsForm = (r) => setForm({ kind: "limits", r, max_sites: String(r.max_sites), max_clients: String(r.max_clients), disk_mb: String(r.disk_mb), traffic_gb: String(r.traffic_gb), panel_name: r.panel_name || "", logo_url: r.logo_url || "" });
  const nums = (f) => ({ max_sites: toInt(f.max_sites), max_clients: toInt(f.max_clients), disk_mb: toInt(f.disk_mb), traffic_gb: toInt(f.traffic_gb) });
  const numsBad = (f) => Object.values(nums(f)).some(Number.isNaN);
  const saveNew = () => act(async () => {
    await api("/resellers", "POST", { username: form.username.trim(), password: form.password, email: form.email.trim(), ...nums(form), panel_name: form.panel_name.trim(), logo_url: form.logo_url.trim() });
  }, form.username.trim() + " bayisi oluşturuldu.");
  const saveLimits = () => act(async () => {
    await api("/resellers/" + form.r.id, "PATCH", { ...nums(form), panel_name: form.panel_name.trim(), logo_url: form.logo_url.trim() });
  }, form.r.username + ": kota ve marka kaydedildi.");
  const delReseller = async (r) => {
    if (!(await confirmDialog(r.username + ": bayi hesabı kalıcı olarak silinsin mi? Müşterisi ya da sitesi varsa silinmez.", { danger: true, okLabel: "Sil" }))) return;
    act(async () => { await api("/resellers/" + r.id, "DELETE"); if (sel === r.id) setSel(null); }, r.username + ": hesap silindi.");
  };

  // ---- bayi ----
  const saveBrand = () => act(async () => { await api("/reseller", "PATCH", { panel_name: brand.name.trim(), logo_url: brand.logo.trim() }); window.dispatchEvent(new Event("bektos:me-changed")); }, "Marka kaydedildi.");
  const saveCust = () => act(async () => { await api("/reseller/customers", "POST", { username: form.username.trim(), password: form.password, email: form.email.trim() }); }, form.username.trim() + " müşterisi oluşturuldu.");
  const saveCustEdit = () => act(async () => {
    const b = {};
    if (form.email.trim() !== (form.c.email || "")) b.email = form.email.trim();
    if (form.password) b.password = form.password;
    if (Object.keys(b).length === 0) return;
    await api("/reseller/customers/" + form.c.id, "PATCH", b);
  }, form.c.username + ": kaydedildi" + (form.password ? "; parola sıfırlandı, oturumları kapandı." : "."));
  const saveSites = () => act(async () => { await api("/reseller/customers/" + form.c.id + "/sites", "PUT", { sites: form.sites }); }, form.c.username + ": site ataması kaydedildi.");
  const delCust = async (c) => {
    if (!(await confirmDialog(c.username + ": müşteri hesabı ve oturumları silinsin mi? Siteleri sizde kalır.", { danger: true, okLabel: "Sil" }))) return;
    act(async () => { await api("/reseller/customers/" + c.id, "DELETE"); }, c.username + ": hesap silindi.");
  };

  const usageRows = (r, u) => [
    ["Site", u.sites + " / " + lim(r.max_sites), u.full.includes("sites")],
    ["Müşteri", u.clients + " / " + lim(r.max_clients), u.full.includes("clients")],
    ["Disk (site dosyaları + yedekler)", u.disk_known ? fmtMB(u.disk_mb) + " / " + lim(r.disk_mb, (v) => fmtMB(v)) : "ölçülemedi", u.full.includes("disk")],
    ["Trafik (bu ay)", fmtMB(u.traffic_mb) + " / " + lim(r.traffic_gb, (v) => v + " GB"), u.full.includes("traffic")],
  ];
  const err_ = err && <div className="bk-banner" data-tone="neg"><span>{err}</span></div>;
  const ok_ = ok && <div className="bk-banner" data-tone="pos"><span>{ok}</span></div>;
  const brandFields = (f) => <>
    <Field label="Panel adı (boşsa bektOS; en çok 40 karakter, düz metin)"><Txt v={f.panel_name} set={(v) => setForm({ ...f, panel_name: v })} maxLength={40} /></Field>
    <Field label="Logo adresi (isteğe bağlı, https://…)"><Txt v={f.logo_url} set={(v) => setForm({ ...f, logo_url: v })} maxLength={300} placeholder="https://ornek.com/logo.png" /></Field>
  </>;
  const limitFields = (f) => <>
    <div className="bk-form">
      <Field label="En çok site"><Txt v={f.max_sites} set={(v) => setForm({ ...f, max_sites: v })} type="number" min="0" /></Field>
      <Field label="En çok müşteri"><Txt v={f.max_clients} set={(v) => setForm({ ...f, max_clients: v })} type="number" min="0" /></Field>
      <Field label="Disk (MB)"><Txt v={f.disk_mb} set={(v) => setForm({ ...f, disk_mb: v })} type="number" min="0" /></Field>
      <Field label="Aylık trafik (GB)"><Txt v={f.traffic_gb} set={(v) => setForm({ ...f, traffic_gb: v })} type="number" min="0" /></Field>
    </div>
    <Note>0 = sınırsız. Disk ve trafik kotası dolunca yeni site açılamaz; var olan siteler kesilmez.</Note>
  </>;

  // ================= yönetici görünümü =================
  if (admin) {
    const rows = data?.resellers || [];
    const cols = [
      { key: "u", label: "Bayi", sort: (r) => r.username, render: (r) => <button type="button" style={{ background: "none", border: 0, padding: 0, cursor: "pointer", font: "inherit", fontWeight: 600, color: "inherit", textDecoration: "underline", textUnderlineOffset: 3 }} onClick={() => setSel(r.id)}>{r.username}</button> },
      { key: "p", label: "Panel adı", render: (r) => r.panel_name || "–" },
      { key: "c", label: "Müşteri", sort: (r) => r.clients, render: (r) => r.clients + " / " + lim(r.max_clients) },
      { key: "s", label: "Site", sort: (r) => r.sites, render: (r) => r.sites + " / " + lim(r.max_sites) },
      { key: "d", label: "Disk", render: (r) => (r.usage.disk_known ? fmtMB(r.usage.disk_mb) : "–") + " / " + lim(r.disk_mb, (v) => fmtMB(v)) },
      { key: "t", label: "Trafik (ay)", render: (r) => fmtMB(r.usage.traffic_mb) + " / " + lim(r.traffic_gb, (v) => v + " GB") },
      { key: "f", label: "Durum", render: (r) => r.disabled ? <Pill tone="warn">askıda</Pill> : r.usage.full.length ? <Pill tone="warn">{"dolu"}{r.usage.full.map((x, i) => <Fragment key={x}>{i ? ", " : ": "}{FULL[x]}</Fragment>)}</Pill> : <Pill tone="pos">uygun</Pill> },
    ];
    return <>
      <PageHeader title="Bayiler" sub="Kendi müşterilerini ve sitelerini yöneten bayi hesapları. Her bayi kotasıyla sınırlıdır ve yalnızca kendi verisini görür." actions={<Btn kind="primary" onClick={newForm}>Yeni bayi</Btn>} />
      <Note>Disk ve trafik kotası yalnızca yeni site açılışını engeller; var olan siteleri kesmez ve dosya sistemi kotası değildir. Ölçümler birkaç dakika gecikebilir.</Note>
      {err_}{ok_}
      <Card title="Bayi hesapları">
        {data === undefined ? <Note>Yükleniyor…</Note> : data === null ? <Note>Liste okunamadı.</Note> :
          <DataTable columns={cols} rows={rows.map((r) => ({ ...r, id: String(r.id) }))} empty="Henüz bayi yok. “Yeni bayi” ile başlayın."
            actions={(row) => { const r = rows.find((x) => String(x.id) === row.id); return [
              { label: "Ayrıntı", onClick: () => setSel(r.id) },
              { label: "Kota ve marka", onClick: () => limitsForm(r) },
              { label: "Sil", danger: true, onClick: () => delReseller(r) }]; }} />}
      </Card>
      {sel && det && <Card title={det.reseller.username + " — ayrıntı"} sub="Bayinin müşterileri ve siteleri. Hesap parolası ve e-postası için Kullanıcı erişimi sayfasını kullanın.">
        <div style={{ display: "flex", gap: 24, flexWrap: "wrap", marginBottom: 12 }}>{usageRows(det.reseller, det.usage).map(([l, v, full]) => <span key={l}>{l}: <b>{v}</b>{full && <> <Pill tone="warn">dolu</Pill></>}</span>)}</div>
        <div className="bk-form">
          <div><span className="ig-strong">Müşteriler ({det.clients.length})</span>{det.clients.length === 0 ? <Note>Müşteri yok.</Note> : det.clients.map((c) => <div key={c.id} className="ig-list-row"><span style={{ flex: 1 }}>{c.username}{c.email && <span className="ig-muted"> · {c.email}</span>}</span><Pill>{"site sayısı"}{": " + (c.sites || []).length}</Pill></div>)}</div>
          <div><span className="ig-strong">Siteler ({det.sites.length})</span>{det.sites.length === 0 ? <Note>Site yok.</Note> : det.sites.map((s) => <div key={s.id} className="ig-list-row"><span style={{ flex: 1 }}>{s.domain}</span><Pill>{s.kind}</Pill>{s.status === "suspended" && <Pill tone="warn">askıda</Pill>}</div>)}</div>
        </div>
      </Card>}
      {form?.kind === "new" && <Modal title="Yeni bayi" onClose={() => !busy && setForm(null)} footer={<><Btn onClick={() => setForm(null)} disabled={busy}>Vazgeç</Btn><Btn kind="primary" disabled={busy || form.username.trim().length < 3 || form.password.length < 10 || numsBad(form) || !validEmail(form.email.trim())} onClick={saveNew}>Oluştur</Btn></>}>
        <div className="bk-stack">
          {form.msg && <div className="bk-banner" data-tone="warn"><span>{form.msg}</span></div>}
          <div className="bk-form">
            <Field label="Kullanıcı adı"><Txt v={form.username} set={(v) => setForm({ ...form, username: v })} autoComplete="off" /></Field>
            <Field label="E-posta (isteğe bağlı)"><Txt v={form.email} set={(v) => setForm({ ...form, email: v })} type="email" autoComplete="off" /></Field>
          </div>
          <Field label="Parola (en az 10 karakter)"><Txt v={form.password} set={(v) => setForm({ ...form, password: v })} type="password" autoComplete="new-password" /></Field>
          {limitFields(form)}
          {brandFields(form)}
        </div>
      </Modal>}
      {form?.kind === "limits" && <Modal title={"Kota ve marka: " + form.r.username} onClose={() => !busy && setForm(null)} footer={<><Btn onClick={() => setForm(null)} disabled={busy}>Vazgeç</Btn><Btn kind="primary" disabled={busy || numsBad(form)} onClick={saveLimits}>Kaydet</Btn></>}>
        <div className="bk-stack">
          {form.msg && <div className="bk-banner" data-tone="warn"><span>{form.msg}</span></div>}
          {limitFields(form)}
          <Note>Kotayı mevcut kullanımın altına çekmek var olan siteleri ya da müşterileri silmez; yalnızca yeni açılışı engeller.</Note>
          {brandFields(form)}
        </div>
      </Modal>}
    </>;
  }

  // ================= bayi görünümü =================
  const r = data?.reseller;
  const mySites = sites || [];
  const siteName = (id) => (mySites.find((s) => s.id === id) || {}).domain || "#" + id;
  const emailBad = form && (form.kind === "cust" || form.kind === "custedit") && !validEmail(form.email.trim());
  const ccols = [
    { key: "u", label: "Müşteri", sort: (c) => c.username, render: (c) => <span className="ig-strong">{c.username}</span> },
    { key: "e", label: "E-posta", render: (c) => c.email || "–" },
    { key: "s", label: "Siteler", render: (c) => (c.sites || []).length === 0 ? <span className="ig-muted">atanmamış</span> : (c.sites || []).map(siteName).join(", ") },
    { key: "d", label: "Durum", render: (c) => c.disabled ? <Pill tone="warn">askıda</Pill> : <Pill tone="pos">etkin</Pill> },
  ];
  return <>
    <PageHeader title="Müşterilerim" sub="Müşteri hesapları açın, onlara kendi sitelerinizden atayın. Müşteri yalnızca atadığınız siteleri görür." actions={<Btn kind="primary" disabled={r && r.max_clients > 0 && data.usage.clients >= r.max_clients} onClick={() => setForm({ kind: "cust", username: "", password: "", email: "" })}>Yeni müşteri</Btn>} />
    {err_}{ok_}
    <Card title="Kotanız ve kullanımınız" sub="Disk ve trafik kotası dolunca yeni site açılamaz; var olan siteleriniz kesilmez. Artırmak için yöneticinize başvurun.">
      {data === undefined ? <Note>Yükleniyor…</Note> : data === null ? <Note>Bilgi okunamadı.</Note> :
        <div style={{ display: "flex", gap: 24, flexWrap: "wrap" }}>{usageRows(r, data.usage).map(([l, v, full]) => <span key={l}>{l}: <b>{v}</b>{full && <> <Pill tone="warn">dolu</Pill></>}</span>)}</div>}
    </Card>
    <Card title="Müşteriler">
      {custs === null ? <Note>Yükleniyor…</Note> :
        <DataTable columns={ccols} rows={custs.map((c) => ({ ...c, id: String(c.id) }))} empty="Henüz müşteri yok."
          actions={(row) => { const c = custs.find((x) => String(x.id) === row.id); return [
            { label: "Siteleri ata", onClick: () => setForm({ kind: "sites", c, sites: [...(c.sites || [])] }) },
            { label: "E-posta / parola", onClick: () => setForm({ kind: "custedit", c, email: c.email || "", password: "" }) },
            { label: "Sil", danger: true, onClick: () => delCust(c) }]; }} />}
    </Card>
    <Card title="Panel görünümü (beyaz etiket)" sub="Sizin ve müşterilerinizin panelinde üst köşede görünen ad ve logo.">
      <div className="bk-stack">
        <Field label="Panel adı (boşsa bektOS; en çok 40 karakter, düz metin)"><Txt v={brand.name} set={(v) => setBrand({ ...brand, name: v })} maxLength={40} /></Field>
        <Field label="Logo adresi (isteğe bağlı, https://…)"><Txt v={brand.logo} set={(v) => setBrand({ ...brand, logo: v })} maxLength={300} placeholder="https://ornek.com/logo.png" /></Field>
        <Note>Logo adresine müşterilerinizin tarayıcısı doğrudan bağlanır (adres yalnızca resim olarak yüklenir). Geçersiz ya da açılmayan adreste baş harf rozeti gösterilir.</Note>
        <div><Btn kind="primary" disabled={busy} onClick={saveBrand}>Kaydet</Btn></div>
      </div>
    </Card>
    {form?.kind === "cust" && <Modal title="Yeni müşteri" onClose={() => !busy && setForm(null)} footer={<><Btn onClick={() => setForm(null)} disabled={busy}>Vazgeç</Btn><Btn kind="primary" disabled={busy || form.username.trim().length < 3 || form.password.length < 10 || emailBad} onClick={saveCust}>Oluştur</Btn></>}>
      <div className="bk-stack">
        {form.msg && <div className="bk-banner" data-tone="warn"><span>{form.msg}</span></div>}
        <Field label="Kullanıcı adı"><Txt v={form.username} set={(v) => setForm({ ...form, username: v })} autoComplete="off" /></Field>
        <Field label="E-posta (isteğe bağlı)"><Txt v={form.email} set={(v) => setForm({ ...form, email: v })} type="email" autoComplete="off" /></Field>
        <Field label="Parola (en az 10 karakter)"><Txt v={form.password} set={(v) => setForm({ ...form, password: v })} type="password" autoComplete="new-password" /></Field>
        <Note>Hesap oluşturulunca müşteri hiçbir siteyi göremez; “Siteleri ata” ile site verin.</Note>
      </div>
    </Modal>}
    {form?.kind === "custedit" && <Modal title={"Müşteri: " + form.c.username} onClose={() => !busy && setForm(null)} footer={<><Btn onClick={() => setForm(null)} disabled={busy}>Vazgeç</Btn><Btn kind="primary" disabled={busy || emailBad || (form.password !== "" && form.password.length < 10)} onClick={saveCustEdit}>Kaydet</Btn></>}>
      <div className="bk-stack">
        {form.msg && <div className="bk-banner" data-tone="warn"><span>{form.msg}</span></div>}
        <Field label="E-posta (boş bırakırsanız silinir)"><Txt v={form.email} set={(v) => setForm({ ...form, email: v })} type="email" autoComplete="off" /></Field>
        <Field label="Yeni parola (boş bırakırsanız değişmez)"><Txt v={form.password} set={(v) => setForm({ ...form, password: v })} type="password" autoComplete="new-password" placeholder="en az 10 karakter" /></Field>
        <Note>Parola sıfırlanınca müşterinin açık oturumları kapanır.</Note>
      </div>
    </Modal>}
    {form?.kind === "sites" && <Modal title={"Siteleri ata: " + form.c.username} onClose={() => !busy && setForm(null)} footer={<><Btn onClick={() => setForm(null)} disabled={busy}>Vazgeç</Btn><Btn kind="primary" disabled={busy} onClick={saveSites}>Kaydet</Btn></>}>
      <div className="bk-stack">
        {form.msg && <div className="bk-banner" data-tone="warn"><span>{form.msg}</span></div>}
        {mySites.length === 0 ? <Note>Henüz siteniz yok. Siteler sayfasından “Yeni site” ile açın.</Note> : mySites.map((s) => <label key={s.id} style={{ display: "flex", gap: 8, alignItems: "center" }}><input type="checkbox" checked={form.sites.includes(s.id)} onChange={(e) => setForm({ ...form, sites: e.target.checked ? [...form.sites, s.id] : form.sites.filter((x) => x !== s.id) })} />{s.domain}</label>)}
      </div>
    </Modal>}
  </>;
}
