"use client";
import { confirmDialog } from "../dialogs";
import { useCallback, useEffect, useRef, useState } from "react";
import { DataTable, Modal, Icons as I } from "../../components/ingot/shell/kit";
import { fmtTime } from "./account_parts";

const SCOPES = [["read", "Salt okunur"], ["full", "Tam yetki"], ["custom", "Özel (kaynak bazında izinler)"]];
const SCOPE_LABEL = { read: "salt okunur", full: "tam yetki", custom: "özel" };
const LEVELS = [["none", "Yok"], ["read", "Okuma"], ["write", "Okuma + yazma"]];
const LEVEL_LABEL = { read: "okuma", write: "yazma" };
const EXPIRY = [["90", "90 gün"], ["30", "30 gün"], ["7", "7 gün"], ["365", "1 yıl"], ["date", "Tarih seç…"], ["none", "Süresiz (önerilmez)"]];
const MAX_IPS = 50;
// Sunucunun kesin doğrulamasından önce hızlı kontrol: IPv4/IPv6 adresi ya da CIDR.
const IP_RE = /^[0-9a-fA-F:.]{2,45}(\/\d{1,3})?$/;
const DAY = 86400000;

export const splitIps = (v) => v.split(/[\s,;]+/).map((x) => x.trim()).filter(Boolean);
export const badIps = (v) => splitIps(v).filter((x) => !IP_RE.test(x) || !/[.:]/.test(x) || x.includes(":::"));
const isLoopback = (ip) => ip === "127.0.0.1" || ip === "::1";
const usedTime = (v) => (v && !String(v).startsWith("0001") ? fmtTime(v) : null);

// "yyyy-mm-dd" günün sonu (yerel) -> RFC 3339 (saniye duyarlıklı).
const endOfDay = (d) => { const [y, m, dd] = d.split("-").map(Number); return new Date(y, m - 1, dd, 23, 59, 59).toISOString().replace(/\.\d+Z$/, "Z"); };
const inDays = (n) => new Date(Date.now() + n * DAY).toISOString().replace(/\.\d+Z$/, "Z");
const tomorrow = () => { const d = new Date(Date.now() + DAY); return d.getFullYear() + "-" + String(d.getMonth() + 1).padStart(2, "0") + "-" + String(d.getDate()).padStart(2, "0"); };

// Seçimden istek alanı: undefined = gönderme, "" = süreyi kaldır.
const expiryValue = (sel, date) => (sel === "keep" ? undefined : sel === "none" ? "" : sel === "date" ? endOfDay(date) : inDays(Number(sel)));

function Remaining({ t, Pill }) {
  if (t.expired) return <Pill tone="neg">süresi doldu</Pill>;
  if (!t.expires_at) return <Pill tone="neutral">süresiz</Pill>;
  const left = new Date(t.expires_at).getTime() - Date.now();
  const days = Math.ceil(left / DAY);
  return <Pill tone={days <= 7 ? "warn" : "pos"}>{left < 3600000 ? "1 saatten az" : days <= 1 ? "1 günden az" : days + " gün"} kaldı</Pill>;
}

// İzin matrisi: her kaynak için Yok / Okuma / Okuma + yazma (kaynak listesi sunucudan gelir: GET /tokens/resources).
function Matrix({ ui, resources, perms, setPerms, disabled }) {
  const { Btn, Note } = ui;
  const setAll = (lvl) => setPerms(Object.fromEntries(resources.map((r) => [r.key, lvl])));
  return <div className="bk-stack" role="group" aria-label="İzin matrisi">
    <div style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center" }}>
      <Btn disabled={disabled} onClick={() => setAll("none")}>Hepsini kapat</Btn>
      <Btn disabled={disabled} onClick={() => setAll("read")}>Hepsi okuma</Btn>
      <Note>Kullanıcılar, token'lar, parola, 2FA ve asistan ayarları hiçbir özel token'la erişilemez.</Note>
    </div>
    {resources.map((r) => <div className="ig-list-row" key={r.key} style={{ flexWrap: "wrap" }} title={r.paths}>
      <span style={{ flex: "1 1 240px" }}>{r.label}</span>
      {LEVELS.map(([v, l]) => <label key={v} style={{ display: "flex", gap: 4, alignItems: "center", whiteSpace: "nowrap" }}>
        <input type="radio" name={"perm-" + r.key} disabled={disabled} checked={(perms[r.key] || "none") === v} onChange={() => setPerms({ ...perms, [r.key]: v })} />{l}</label>)}
    </div>)}
  </div>;
}

// Son kullanma + IP kısıtı alanları (oluşturma ve düzenleme ortak).
function Limits({ ui, v, set, info, edit }) {
  const { Field, Btn, Note } = ui;
  const bad = badIps(v.ips);
  const n = splitIps(v.ips).length;
  const addMine = () => { if (info.client_ip && !splitIps(v.ips).includes(info.client_ip)) set({ ...v, ips: (v.ips.trim() ? v.ips.trim() + "\n" : "") + info.client_ip }); };
  return <div className="bk-stack">
    <Field label="Son kullanma">
      <select className="ig-field" value={v.expSel} onChange={(e) => set({ ...v, expSel: e.target.value })}>
        {edit && <option value="keep">Değiştirme</option>}
        {EXPIRY.map(([k, l]) => <option key={k} value={k}>{l}</option>)}
      </select>
    </Field>
    {v.expSel === "date" && <Field label="Bu günün sonuna kadar geçerli"><input type="date" className="ig-field" min={tomorrow()} value={v.date} onChange={(e) => set({ ...v, date: e.target.value })} /></Field>}
    {v.expSel === "none" && <div className="bk-banner" data-tone="warn"><span>Süresiz token sızarsa siz iptal edene kadar çalışır. Mümkünse süre verin.</span></div>}
    <Field label={"İzinli IP adresleri (CIDR; boş = her yerden). Her satıra ya da virgülle biri, en fazla " + MAX_IPS}>
      <textarea className="ig-field" rows={3} value={v.ips} placeholder={"203.0.113.7\n198.51.100.0/24\n2001:db8::/32"} spellCheck={false} onChange={(e) => set({ ...v, ips: e.target.value })} />
    </Field>
    <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}>
      {info.client_ip && <Btn onClick={addMine}>Şu anki IP'mi ekle ({info.client_ip})</Btn>}
      {n > 0 && <Note>{n} adres/aralık</Note>}
    </div>
    {bad.length > 0 && <div className="bk-banner" data-tone="warn"><span>Geçersiz IP/CIDR: {bad.slice(0, 3).join(", ")}{bad.length > 3 ? "…" : ""}</span></div>}
    {n > MAX_IPS && <div className="bk-banner" data-tone="warn"><span>En fazla {MAX_IPS} adres girilebilir.</span></div>}
    {info.client_ip && isLoopback(info.client_ip) && n > 0 && <div className="bk-banner" data-tone="warn"><span>Panel isteklerde istemci IP'sini yerel adres (127.0.0.1) olarak görüyor: ters vekil (Caddy) önündeyse paneld'i <code>-trust-proxy</code> ile başlatın; aksi halde IP kısıtı yalnızca yerel istekleri ayırt edebilir.</span></div>}
    <Note>Panelin gördüğü istemci IP'si ters vekil önündeyse <code>X-Forwarded-For</code>'dan alınır. Süresi dolan token 401, izinli IP dışındaki istek 403 alır; ikisi de denetim kaydına yazılır.</Note>
  </div>;
}

// API anahtarları (yalnızca yönetici): oluşturma (kapsam, kaynak bazında izin matrisi, site kısıtı, son kullanma, IP kısıtı),
// mevcut anahtarın sınırlarını değiştirme ve iptal. Sunucu her sınırı ayrıca zorlar; bu ekran yalnızca arayüzdür.
// Veri: GET /tokens, POST /tokens, PATCH /tokens/{id}, DELETE /tokens/{id}, GET /tokens/resources.
export default function ApiTokens({ ui, api, sites }) {
  const { PageHeader, Btn, Note, Pill, Field, Txt } = ui;
  const [tokens, setTokens] = useState(null);
  const [info, setInfo] = useState({ resources: [], client_ip: "", trust_proxy: false });
  const [err, setErr] = useState(null);
  const [ok, setOk] = useState(null);
  const [busy, setBusy] = useState(false);
  const [create, setCreate] = useState(null); // { name, scope, perms, siteOn, sites, lim, msg }
  const [edit, setEdit] = useState(null);     // { t, perms, lim, msg }
  const [secret, setSecret] = useState(null); // { name, token } yalnızca bir kez
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  const load = useCallback(async () => {
    try { const l = await api("/tokens"); if (alive.current) { setTokens(l || []); setErr(null); } }
    catch (e) { if (alive.current) { setErr(e.message || "hata"); setTokens((x) => x || []); } }
  }, [api]);
  const loadInfo = useCallback(async () => { try { const r = await api("/tokens/resources"); if (alive.current) setInfo(r); } catch (e) { if (alive.current) setErr(e.message || "hata"); } }, [api]);
  useEffect(() => { load(); loadInfo(); }, [load, loadInfo]);

  const newLimits = () => ({ expSel: "90", date: "", ips: "" });
  const openCreate = () => { setOk(null); setSecret(null); loadInfo(); setCreate({ name: "", scope: "read", perms: {}, siteOn: false, sites: [], lim: newLimits(), msg: null }); };
  const hasPerm = (p) => Object.values(p).some((x) => x === "read" || x === "write");
  const limBad = (l) => badIps(l.ips).length > 0 || splitIps(l.ips).length > MAX_IPS || (l.expSel === "date" && !l.date);

  const doCreate = async () => {
    const c = create;
    const body = { name: c.name.trim(), scope: c.scope };
    if (c.scope === "custom") body.perms = Object.fromEntries(Object.entries(c.perms).filter(([, v]) => v !== "none"));
    if (c.siteOn) body.sites = c.sites;
    const exp = expiryValue(c.lim.expSel, c.lim.date);
    if (exp) body.expires_at = exp;
    const ips = splitIps(c.lim.ips);
    if (ips.length) body.allowed_ips = ips;
    setBusy(true); setCreate((x) => ({ ...x, msg: null }));
    try {
      const r = await api("/tokens", "POST", body);
      if (!alive.current) return;
      setCreate(null); setSecret({ name: r.info?.name || body.name, token: r.token }); await load();
    } catch (e) { if (alive.current) setCreate((x) => x && { ...x, msg: e.message || "hata" }); }
    finally { if (alive.current) setBusy(false); }
  };

  const openEdit = (t) => { setOk(null); loadInfo(); setEdit({ t, perms: { ...(t.perms || {}) }, lim: { expSel: "keep", date: "", ips: (t.allowed_ips || []).join("\n") }, msg: null }); };
  const doEdit = async () => {
    const { t, perms, lim } = edit;
    const body = {};
    const exp = expiryValue(lim.expSel, lim.date);
    if (exp !== undefined) body.expires_at = exp;
    const ips = splitIps(lim.ips);
    if (ips.join(",") !== (t.allowed_ips || []).join(",")) body.allowed_ips = ips;
    if (t.scope === "custom" && JSON.stringify(Object.entries(perms).filter(([, v]) => v !== "none").sort()) !== JSON.stringify(Object.entries(t.perms || {}).sort())) body.perms = Object.fromEntries(Object.entries(perms).filter(([, v]) => v !== "none"));
    if (Object.keys(body).length === 0) { setEdit(null); return; }
    setBusy(true); setEdit((x) => ({ ...x, msg: null }));
    try { await api("/tokens/" + t.id, "PATCH", body); if (!alive.current) return; setEdit(null); setOk(t.name + ": sınırlar güncellendi."); await load(); }
    catch (e) { if (alive.current) setEdit((x) => x && { ...x, msg: e.message || "hata" }); }
    finally { if (alive.current) setBusy(false); }
  };

  const revoke = async (t) => {
    if (!(await confirmDialog(t.name + " anahtarı iptal edilsin mi? Bu anahtarı kullanan ajanlar ve betikler hemen erişimi kaybeder; geri alınamaz.", { danger: true, okLabel: "İptal et" }))) return;
    setBusy(true); setErr(null); setOk(null);
    try { await api("/tokens/" + t.id, "DELETE"); if (alive.current) { setOk(t.name + " iptal edildi."); await load(); } }
    catch (e) { if (alive.current) setErr(e.message || "hata"); }
    finally { if (alive.current) setBusy(false); }
  };
  const copy = async () => { try { await navigator.clipboard.writeText(secret.token); setOk("Anahtar panoya kopyalandı."); } catch { setErr("Kopyalanamadı; anahtarı elle seçip kopyalayın."); } };

  const domain = (i) => sites?.find((x) => x.id === i)?.domain || "#" + i;
  const cols = [
    { key: "name", label: "Ad", sort: (t) => t.name.toLowerCase(), render: (t) => <span><span className="ig-strong">{t.name}</span> <Pill tone={t.scope === "full" ? "warn" : "neutral"}>{SCOPE_LABEL[t.scope] || t.scope}</Pill></span> },
    { key: "limits", label: "Kapsam", render: (t) => <span>
      {t.scope === "custom" && <Note>{Object.entries(t.perms || {}).filter(([, v]) => v !== "none").map(([k, v]) => k + ": " + LEVEL_LABEL[v]).join(" · ")}</Note>}
      {t.site_scoped && <Note>Siteler: {(t.sites || []).map(domain).join(", ") || "(yok)"}</Note>}
      {t.scope !== "custom" && !t.site_scoped && <span className="ig-muted">–</span>}</span> },
    { key: "ips", label: "IP kısıtı", sort: (t) => (t.allowed_ips || []).length, render: (t) => (t.allowed_ips || []).length ? <span title={t.allowed_ips.join("\n")}><Pill tone="pos">{t.allowed_ips.length === 1 ? t.allowed_ips[0] : t.allowed_ips.length + " adres"}</Pill></span> : <span className="ig-muted">her yerden</span> },
    { key: "exp", label: "Süre", sort: (t) => (t.expired ? 0 : t.expires_at ? new Date(t.expires_at).getTime() : Infinity), render: (t) => <span><Remaining t={t} Pill={Pill} />{t.expires_at && <Note>{fmtTime(t.expires_at)}</Note>}</span> },
    { key: "used", label: "Son kullanım", sort: (t) => usedTime(t.last_used) ? new Date(t.last_used).getTime() : 0, render: (t) => usedTime(t.last_used) || <span className="ig-muted">hiç kullanılmadı</span> },
  ];
  const actions = (t) => [
    { label: "Sınırları düzenle", icon: I.Settings, onClick: () => openEdit(t) },
    { label: "İptal et", icon: I.Trash, danger: true, onClick: () => revoke(t) },
  ];

  const tokenFull = (t) => t.scope === "full" && !(t.allowed_ips || []).length;
  const editBad = edit && (limBad(edit.lim) || (edit.t.scope === "custom" && !hasPerm(edit.perms)));
  const looser = edit && ((edit.t.allowed_ips || []).length > 0 && splitIps(edit.lim.ips).length === 0 || (edit.t.expires_at && edit.lim.expSel === "none"));

  return <>
    <PageHeader title="API anahtarları" sub="Yapay zekâ ajanları, MCP ve betikler için erişim anahtarları. Her anahtara kapsam, kaynak bazında izin, site kısıtı, son kullanma tarihi ve IP kısıtı verin." actions={<Btn kind="primary" disabled={busy} onClick={openCreate}>Yeni anahtar</Btn>} />
    {ok && <div className="bk-banner" data-tone="pos"><span>{ok}</span></div>}
    {err && <div className="bk-banner" data-tone="warn"><span>{err}</span><button className="ig-ghost" onClick={() => { load(); loadInfo(); }}>Yeniden dene</button></div>}
    {secret && <div className="ig-card" style={{ padding: 16, marginBottom: 12 }}><div className="bk-stack">
      <span className="ig-strong">“{secret.name}” anahtarı oluşturuldu; şimdi kopyalayın, bir daha gösterilmez:</span>
      <code style={{ wordBreak: "break-all" }}>{secret.token}</code>
      <Note>MCP için: <code>BEKTOS_URL=http://127.0.0.1:8443 BEKTOS_TOKEN=… bektos-mcp</code></Note>
      <div style={{ display: "flex", gap: 8 }}><Btn onClick={copy}>Kopyala</Btn><Btn onClick={() => setSecret(null)}>Kapat</Btn></div></div></div>}
    {<DataTable title="Anahtarlar" loading={tokens === null} rows={(tokens || []).map((t) => ({ ...t, id: String(t.id) }))} toolbar={<Btn disabled={busy} onClick={load}>Yenile</Btn>}
      searchText={(t) => t.name + " " + t.scope + " " + (t.allowed_ips || []).join(" ")} empty="Henüz API anahtarı yok." columns={cols} actions={(r) => actions(tokens.find((t) => String(t.id) === r.id) || r)} />}
    <Note>Anahtar yalnızca oluşturulurken gösterilir; panelde yalnızca özeti (hash) saklanır. Süre, IP kısıtı, izin matrisi ve site kısıtı birlikte (VE) uygulanır; hiçbiri diğerini gevşetmez. Hiçbir anahtar token yönetemez, parola/2FA/kullanıcı işlemi yapamaz. Ayrıntı: docs/api-izinleri.md.</Note>

    {create && <Modal title="Yeni API anahtarı" onClose={() => !busy && setCreate(null)} footer={<><Btn disabled={busy} onClick={() => setCreate(null)}>Vazgeç</Btn>
      <Btn kind="primary" disabled={busy || !create.name.trim() || limBad(create.lim) || (create.siteOn && create.sites.length === 0) || (create.scope === "custom" && !hasPerm(create.perms))} onClick={doCreate}>Oluştur</Btn></>}>
      <div className="bk-stack">
        {create.msg && <div className="bk-banner" data-tone="warn"><span>{create.msg}</span></div>}
        <Field label="Ad (en fazla 60 karakter)"><Txt v={create.name} set={(v) => setCreate({ ...create, name: v })} placeholder="ör. claude" maxLength={60} autoComplete="off" /></Field>
        <Field label="Kapsam"><select className="ig-field" value={create.scope} onChange={(e) => setCreate({ ...create, scope: e.target.value })}>{SCOPES.map(([k, l]) => <option key={k} value={k}>{l}</option>)}</select></Field>
        {create.scope === "read" && <Note>Yalnızca bakar ve tarama yapar.</Note>}
        {create.scope === "full" && <div className="bk-banner" data-tone="warn"><span>Tam yetkili anahtar site oluşturup silebilir. Mümkünse siteyle, IP'yle ve süreyle sınırlayın.</span></div>}
        {create.scope === "custom" && <Matrix ui={ui} resources={info.resources} perms={create.perms} setPerms={(p) => setCreate({ ...create, perms: p })} disabled={busy} />}
        <div className="bk-stack">
          <label style={{ display: "flex", gap: 6, alignItems: "center" }}><input type="checkbox" checked={create.siteOn} onChange={(e) => setCreate({ ...create, siteOn: e.target.checked })} />Yalnızca seçili siteler</label>
          {create.siteOn && <><Note>Anahtar yalnızca işaretli sitelerde çalışır; site oluşturma/silme ve sunucu geneli uçlara erişemez. Sonradan açılan siteler otomatik eklenmez.</Note>
            {(sites || []).map((x) => <label key={x.id} style={{ display: "flex", gap: 6, alignItems: "center" }}><input type="checkbox" checked={create.sites.includes(x.id)} onChange={(e) => setCreate({ ...create, sites: e.target.checked ? [...create.sites, x.id] : create.sites.filter((i) => i !== x.id) })} />{x.domain}</label>)}</>}
        </div>
        <Limits ui={ui} v={create.lim} set={(lim) => setCreate({ ...create, lim })} info={info} />
      </div>
    </Modal>}

    {edit && <Modal title={"Sınırları düzenle: " + edit.t.name} onClose={() => !busy && setEdit(null)} footer={<><Btn disabled={busy} onClick={() => setEdit(null)}>Vazgeç</Btn><Btn kind="primary" disabled={busy || editBad} onClick={doEdit}>Kaydet</Btn></>}>
      <div className="bk-stack">
        {edit.msg && <div className="bk-banner" data-tone="warn"><span>{edit.msg}</span></div>}
        <Note>Kapsam ve site kısıtı sonradan değiştirilemez; gerekirse yeni anahtar oluşturup eskisini iptal edin. Anahtarın değeri değişmez.</Note>
        {edit.t.expired && <div className="bk-banner" data-tone="warn"><span>Bu anahtarın süresi dolmuş. Yeni bir tarih verirseniz yeniden çalışır.</span></div>}
        {edit.t.scope === "custom" && <Matrix ui={ui} resources={info.resources} perms={edit.perms} setPerms={(p) => setEdit({ ...edit, perms: p })} disabled={busy} />}
        <Limits ui={ui} v={edit.lim} set={(lim) => setEdit({ ...edit, lim })} info={info} edit />
        {looser && <div className="bk-banner" data-tone="warn"><span>Bu değişiklik anahtarın sınırlarını gevşetiyor (IP kısıtı ya da süre kalkıyor).</span></div>}
        {tokenFull(edit.t) && <Note>Bu anahtar tam yetkili ve IP kısıtsız: bir IP listesi eklemek sızıntı riskini azaltır.</Note>}
      </div>
    </Modal>}
  </>;
}
