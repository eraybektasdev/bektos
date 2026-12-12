"use client";
import { StatCard, EmptyState } from "../../components/ingot/shell/kit";
import { useCallback, useEffect, useRef, useState } from "react";
import { Modal } from "../../components/ingot/shell/kit";
import { DNS_STATUS } from "./shared";

// Alt alan adları, park alan adları ve ek alan adları: bir sitenin ek adresleri.
// API: GET /sites/{id}/hosts[?dns=1], POST/PUT/DELETE /sites/{id}/hosts (bkz. docs/alt-alan-adlari.md).
// Site sayfasının "Alan adları" sekmesi HostsPanel'i gömer; "Alt alan adları ve takma adlar" ekranı site seçicisiyle sarar.

let pendingSite = null;
export const openHostsFor = (id) => { pendingSite = Number(id); };

const KINDS = {
  subdomain: { label: "Alt alan adı", hint: "Sitenizin alt adresi (blog.ornek.com). Kendi belge kökü, yani kendi dosyaları vardır." },
  parked: { label: "Park alan adı", hint: "Başka bir alan adı; ana sitenin AYNI içeriğini gösterir (adres çubuğunda kendi adı kalır). Belge kökü seçilmez." },
  addon: { label: "Ek alan adı", hint: "Başka bir alan adı; siteye ait AYRI bir belge köküyle (kendi dosyalarıyla) yayınlanır." },
};
const CERT = { ok: ["pos", "SSL geçerli"], expiring: ["warn", "SSL yakında bitiyor"], expired: ["neg", "SSL süresi doldu"], pending: ["warn", "SSL bekliyor"] };
const HOST_RE = /^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/;
const SEG_RE = /^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/;
const RESERVED = ["wp-admin", "wp-content", "wp-includes"];

// İstemci ön denetimi (hızlı geri bildirim); asıl doğrulama sunucuda ve ajanda yapılır (sites.NormHostName / NormHostRoot).
const rootError = (root) => {
  const r = root.trim().replace(/^\/+|\/+$/g, "");
  if (!r) return "";
  const segs = r.split("/");
  if (r.length > 100 || segs.length > 4 || segs.some((s) => !SEG_RE.test(s) || s.includes("..") || s.endsWith("."))) return "Belge kökü harf, rakam, . _ - içeren klasör adlarından oluşmalı (örn. blog ya da siteler/blog); en fazla 4 düzey.";
  if (RESERVED.includes(segs[0].toLowerCase())) return "Belge kökü WordPress çekirdek klasörlerinde (wp-admin, wp-content, wp-includes) olamaz.";
  return "";
};
const hostFor = (kind, label, site) => {
  const v = label.trim().toLowerCase();
  if (kind !== "subdomain") return v;
  if (!v) return "";
  return v.endsWith("." + site) ? v : v.replace(/\.+$/, "") + "." + site;
};
const hostError = (kind, host, site) => {
  if (!HOST_RE.test(host)) return "Geçerli bir alan adı yazın (örn. " + (kind === "subdomain" ? "blog" : "ornek.org") + ").";
  if (host === site || host === "www." + site) return "Bu zaten sitenin kendi adresi.";
  const below = host.endsWith("." + site);
  if (kind === "subdomain" && !below) return "Alt alan adı şu alan adının altında olmalı: " + site;
  if (kind !== "subdomain" && below) return "Bu adres sitenin alt alan adı olmalı: tür olarak “Alt alan adı”nı seçin.";
  return "";
};

// Belge kökü seçici: yeni klasör (varsayılan) / var olan klasör / elle yazılan klasör.
function RootPicker({ ui, dirs, sel, text, onSel, onText, auto, disabled }) {
  const { Field, Txt, Note } = ui;
  return <>
    <Field label="Belge kökü (sitenin public klasörü altında)">
      <select className="ig-field" value={sel} disabled={disabled} onChange={(e) => onSel(e.target.value)}>
        <option value="">Yeni klasör aç: public/{auto || "…"}</option>
        {dirs.map((d) => <option key={d} value={"d:" + d}>public/{d}</option>)}
        <option value="__custom">Başka bir klasör adı yaz…</option>
      </select>
    </Field>
    {sel === "__custom" && <Field label="Klasör adı"><Txt v={text} set={onText} placeholder="blog  ya da  siteler/blog" disabled={disabled} /></Field>}
  </>;
}

export function HostsPanel({ ui, api, site, canWrite, admin }) {
  const { Btn, Note, Pill, Field, Txt, Switch } = ui;
  const [data, setData] = useState(null); // GET /sites/{id}/hosts
  const [dns, setDns] = useState({}); // host -> { status, note, addrs }
  const [dnsBusy, setDnsBusy] = useState(false);
  const [err, setErr] = useState("");
  const [msg, setMsg] = useState(null); // { tone, text }
  const [busy, setBusy] = useState(false);
  const [form, setForm] = useState(null); // ekleme penceresi
  const [edit, setEdit] = useState(null); // belge kökü penceresi
  const [del, setDel] = useState(null); // kaldırma penceresi
  const alive = useRef(true);
  const gen = useRef(0);
  const dgen = useRef(0);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  const susp = site.status === "suspended" || !!data?.suspended;
  const isAdmin = !!data?.can_manage_domains;
  const ro = !canWrite || susp;

  const loadDns = useCallback(async () => {
    const my = ++dgen.current;
    setDnsBusy(true);
    try {
      const r = await api("/sites/" + site.id + "/hosts?dns=1");
      if (alive.current && dgen.current === my) { const m = {}; (r.hosts || []).forEach((x) => { if (x.dns) m[x.host] = x.dns; }); setDns(m); }
    } catch { /* DNS durumu isteğe bağlı: liste yine de görünür */ } finally { if (alive.current && dgen.current === my) setDnsBusy(false); }
  }, [api, site.id]);
  const load = useCallback(async () => {
    const my = ++gen.current;
    setData(null); setErr(""); setDns({});
    try {
      const r = await api("/sites/" + site.id + "/hosts");
      if (!alive.current || gen.current !== my) return;
      setData(r);
      if ((r.hosts || []).length) loadDns();
    } catch (e) { if (alive.current && gen.current === my) setErr(e.message || "hata"); }
  }, [api, site.id, loadDns]);
  useEffect(() => { load(); }, [load]);

  const act = async (fn) => { setBusy(true); setMsg(null); try { await fn(); } catch (e) { if (alive.current) setMsg({ tone: "neg", text: e.message || "hata" }); } finally { if (alive.current) setBusy(false); } };
  const applied = (r, text) => {
    setData(r);
    const parts = [text, ...(r.steps || []).slice(-1)];
    if (r.dns_error) parts.push("DNS yazılamadı: " + r.dns_error);
    else if ((r.dns_steps || []).length) parts.push("DNS: " + r.dns_steps.join(" · "));
    setMsg({ tone: r.dns_error ? "warn" : "pos", text: parts.join(" · ") });
    loadDns();
  };

  // ---- ekleme ----
  const kinds = !data ? [] : data.info?.docroots ? (isAdmin ? ["subdomain", "parked", "addon"] : ["subdomain"]) : (isAdmin ? ["parked"] : []);
  const openAdd = () => setForm({ kind: kinds[0], label: "", sel: "", text: "", dns: !!data.dns_automation, err: "" });
  const formHost = form ? hostFor(form.kind, form.label, site.domain) : "";
  const formRoot = form ? (form.kind === "parked" ? "" : form.sel === "__custom" ? form.text : form.sel.startsWith("d:") ? form.sel.slice(2) : "") : "";
  const save = () => {
    const bad = hostError(form.kind, formHost, site.domain) || rootError(formRoot);
    if (bad) { setForm({ ...form, err: bad }); return; }
    act(async () => {
      try {
        const body = { kind: form.kind, host: formHost, dns: form.dns && !!data.dns_automation };
        if (form.kind !== "parked" && formRoot.trim()) body.root = formRoot.trim();
        applied(await api("/sites/" + site.id + "/hosts", "POST", body), "Adres eklendi: " + formHost);
        setForm(null);
      } catch (e) { setForm((x) => x && { ...x, err: e.message || "hata" }); }
    });
  };

  // ---- belge kökü ----
  const openEdit = (x) => setEdit({ host: x.host, sel: (data.info?.dirs || []).includes(x.root) ? "d:" + x.root : "__custom", text: x.root, err: "" });
  const editRoot = edit ? (edit.sel === "__custom" ? edit.text : edit.sel.slice(2)) : "";
  const saveEdit = () => {
    const bad = !editRoot.trim() ? "Belge kökü boş olamaz." : rootError(editRoot);
    if (bad) { setEdit({ ...edit, err: bad }); return; }
    act(async () => {
      try { applied(await api("/sites/" + site.id + "/hosts", "PUT", { host: edit.host, root: editRoot.trim() }), "Belge kökü değişti: " + edit.host); setEdit(null); }
      catch (e) { setEdit((x) => x && { ...x, err: e.message || "hata" }); }
    });
  };

  // ---- kaldırma ----
  const doDel = () => act(async () => {
    try {
      const q = "?host=" + encodeURIComponent(del.host) + "&confirm_host=" + encodeURIComponent(del.typed) + (del.dns ? "&dns=1" : "");
      applied(await api("/sites/" + site.id + "/hosts" + q, "DELETE"), "Adres kaldırıldı: " + del.host);
      setDel(null);
    } catch (e) { setDel((x) => x && { ...x, err: e.message || "hata" }); }
  });

  const retrySsl = (x) => act(async () => {
    const out = await api("/sites/" + site.id + "/ssl/retry", "POST", { domain: x.host });
    setMsg({ tone: "pos", text: x.host + ": " + (out.steps || []).join(" · ") });
    load();
  });

  const hosts = data?.hosts || [];
  const dnsPill = (x) => {
    const d = dns[x.host];
    if (!d) return dnsBusy ? <Pill>DNS denetleniyor…</Pill> : null;
    const [tone, label, tip] = DNS_STATUS[d.status] || ["", d.status, ""];
    return <span title={d.note || tip}><Pill tone={tone || "neutral"}>{label}</Pill></span>;
  };
  const certPill = (x) => { const [tone, label] = CERT[x.cert?.status || "pending"] || ["", x.cert?.status]; return <Pill tone={tone}>{label}</Pill>; };
  const lim = data?.limits || {};

  return <div className="bk-stack">
    {msg && <div className="bk-banner" data-tone={msg.tone}><span>{msg.text}</span><button className="ig-ghost" onClick={() => setMsg(null)}>Kapat</button></div>}
    {susp && <div className="bk-banner" data-tone="warn"><span>Site askıda: ek adresler de 503 sayfası gösterir; değiştirmek için önce siteyi geri açın.</span></div>}
    {err && <div className="bk-banner" data-tone="neg"><span>{err}</span><button className="ig-ghost" onClick={load}>Yeniden dene</button></div>}
    {!data && !err && <Note>Okunuyor…</Note>}
    {data && <>
      <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
        <span className="ig-muted" style={{ flex: 1 }}>{hosts.length} / {lim.hosts} adres</span>
        <Btn disabled={busy} onClick={load}>Yenile</Btn>
        {hosts.length > 0 && <Btn disabled={busy || dnsBusy} onClick={loadDns}>DNS'i denetle</Btn>}
        {!ro && kinds.length > 0 && <Btn kind="primary" disabled={busy || hosts.length >= lim.hosts} onClick={openAdd}>Adres ekle</Btn>}
      </div>
      {hosts.length === 0 && <Note>Henüz alt alan adı, park alan adı ya da ek alan adı yok.</Note>}
      {hosts.map((x) => <div className="ig-list-row" key={x.host} style={{ flexWrap: "wrap", gap: 8 }}>
        <div style={{ flex: 1, minWidth: 220 }}>
          <a href={"https://" + x.host + "/"} target="_blank" rel="noreferrer" className="ig-strong">{x.host}</a>
          <div style={{ display: "flex", gap: 6, marginTop: 4, flexWrap: "wrap" }}>
            <Pill tone={x.kind === "subdomain" ? "info" : x.kind === "addon" ? "pos" : "neutral"}>{KINDS[x.kind]?.label || x.kind}</Pill>
            {x.root ? <Pill><code>public/{x.root}</code></Pill> : <Pill>ana sitenin içeriği</Pill>}
            {x.www && <Pill>www → {x.host}</Pill>}
            {certPill(x)}{dnsPill(x)}
          </div>
        </div>
        {!ro && x.root && (x.kind === "subdomain" || isAdmin) && <Btn disabled={busy} onClick={() => openEdit(x)}>Belge kökü</Btn>}
        {!ro && admin && <Btn disabled={busy} onClick={() => retrySsl(x)}>SSL'yi yeniden dene</Btn>}
        {!ro && (x.kind === "subdomain" || isAdmin) && <Btn kind="danger" disabled={busy} onClick={() => setDel({ host: x.host, typed: "", dns: false, err: "" })}>Kaldır</Btn>}
      </div>)}
      {data.info && !data.info.docroots && <Note>Bu site bir uygulama (Node.js / Next.js): ayrı belge kökü olmaz, yalnızca park alan adı eklenebilir.</Note>}
      {!ro && !isAdmin && <Note>Park ve ek alan adlarını (başka alan adları) yalnızca yönetici ekleyebilir; alt alan adlarını siz yönetebilirsiniz.</Note>}
      <Note>Her adresin A kaydı bu sunucuya yönlenmelidir{data.server_ip ? " (sunucu IP adresi: " + data.server_ip + ")" : ""}; SSL sertifikası otomatik alınır. Cloudflare bağlıysa kayıtlar eklenirken otomatik oluşturulabilir. Bir adresi kaldırmak belge kökündeki dosyaları SİLMEZ. Alt alan adı ve ek alan adı klasörleri sitenin public klasörü altındadır: dosya yöneticisi, SFTP ve yedeklerde görünür, ana adresten de /klasör yoluyla erişilebilir. Park ve ek alan adları ana sitenin yönlendirme, dizin koruması ve bakım modu ayarlarını devralmaz; WordPress ana adresine yönlendirebilir.</Note>
    </>}

    {form && <Modal title="Adres ekle" onClose={() => setForm(null)} footer={<><Btn onClick={() => setForm(null)}>Vazgeç</Btn><Btn kind="primary" disabled={busy} onClick={save}>Ekle</Btn></>}>
      <div className="bk-stack">
        {form.err && <div className="bk-banner" data-tone="neg"><span>{form.err}</span></div>}
        <Field label="Tür"><select className="ig-field" value={form.kind} onChange={(e) => setForm({ ...form, kind: e.target.value, err: "" })}>
          {kinds.map((k) => <option key={k} value={k}>{KINDS[k].label}</option>)}</select></Field>
        <Note>{KINDS[form.kind].hint}</Note>
        <Field label={form.kind === "subdomain" ? "Alt alan adı (örn. blog)" : "Alan adı (örn. ornek.org)"}>
          <Txt v={form.label} set={(v) => setForm({ ...form, label: v, err: "" })} placeholder={form.kind === "subdomain" ? "blog" : "ornek.org"} autoFocus />
        </Field>
        {form.kind === "subdomain" && formHost && <Note>Adres: <code>{formHost}</code></Note>}
        {form.kind !== "parked" && <RootPicker ui={ui} dirs={data.info?.dirs || []} sel={form.sel} text={form.text} auto={formHost} onSel={(v) => setForm({ ...form, sel: v, err: "" })} onText={(v) => setForm({ ...form, text: v, err: "" })} />}
        {form.kind !== "parked" && <Note>{form.sel === "" || form.sel === "__custom" ? "Klasör yoksa oluşturulur ve içine örnek bir sayfa konur." : "Klasördeki dosyalar olduğu gibi yayınlanır."}{data.info?.site_kind === "wordpress" ? " Bu klasörde PHP çalışır (sitenin PHP havuzu); ayrı bir WordPress kurarsanız Veritabanları ekranından ek veritabanı oluşturun." : ""}</Note>}
        {data.dns_automation
          ? <div className="ig-list-row"><span style={{ flex: 1 }}>Cloudflare'de DNS kayıtlarını otomatik oluştur: <code>{(formHost || "…") + (form.kind === "subdomain" ? "" : ", www." + (formHost || "…"))}</code> → <code>{data.server_ip || "?"}</code></span><Switch on={form.dns} onChange={(v) => setForm({ ...form, dns: v })} label="DNS otomasyonu" /></div>
          : <Note>DNS otomasyonu kapalı (Cloudflare bağlı değil ya da yetkiniz yok): adresin A kaydını bu sunucunun IP adresine{data.server_ip ? " (" + data.server_ip + ")" : ""} elle yönlendirin.</Note>}
      </div>
    </Modal>}

    {edit && <Modal title={edit.host + " · belge kökü"} onClose={() => setEdit(null)} footer={<><Btn onClick={() => setEdit(null)}>Vazgeç</Btn><Btn kind="primary" disabled={busy} onClick={saveEdit}>Kaydet</Btn></>}>
      <div className="bk-stack">
        {edit.err && <div className="bk-banner" data-tone="neg"><span>{edit.err}</span></div>}
        <RootPicker ui={ui} dirs={data.info?.dirs || []} sel={edit.sel} text={edit.text} auto={edit.host} onSel={(v) => setEdit({ ...edit, sel: v === "" ? "__custom" : v, err: "" })} onText={(v) => setEdit({ ...edit, text: v, err: "" })} />
        <Note>Klasör yoksa oluşturulur. Önceki klasördeki dosyalar silinmez.</Note>
      </div>
    </Modal>}

    {del && <Modal title="Adresi kaldır" onClose={() => setDel(null)} footer={<><Btn onClick={() => setDel(null)}>Vazgeç</Btn><Btn kind="danger" disabled={busy || del.typed.trim().toLowerCase() !== del.host} onClick={doDel}>Kaldır</Btn></>}>
      <div className="bk-stack">
        {del.err && <div className="bk-banner" data-tone="neg"><span>{del.err}</span></div>}
        <p><code>{del.host}</code> artık bu siteyi göstermeyecek; ziyaretçiler bu adrese ulaşamaz. Belge kökündeki dosyalar silinmez.</p>
        <Field label={"Onaylamak için adresi yazın: " + del.host}><Txt v={del.typed} set={(v) => setDel({ ...del, typed: v })} autoFocus /></Field>
        {data?.dns_automation && <div className="ig-list-row"><span style={{ flex: 1 }}>Cloudflare'deki DNS kayıtlarını da sil (yalnızca bu sunucuyu gösteren A/AAAA kayıtları)</span><Switch on={del.dns} onChange={(v) => setDel({ ...del, dns: v })} label="DNS kayıtlarını sil" /></div>}
      </div>
    </Modal>}
  </div>;
}

export default function Hosts({ ui, me, api, sites, h }) {
  const { PageHeader, Btn, Field } = ui;
  const list = sites.filter((s) => s.kind);
  const [sid, setSid] = useState(() => (pendingSite && list.some((s) => s.id === pendingSite) ? pendingSite : list[0]?.id || 0));
  useEffect(() => { pendingSite = null; }, []);
  useEffect(() => { if (list.length && !list.some((s) => s.id === sid)) setSid(list[0].id); }, [list.length, sid]); // eslint-disable-line react-hooks/exhaustive-deps
  const site = list.find((s) => s.id === sid);
  return <>
    <PageHeader title="Alt alan adları ve takma adlar" sub="Siteye alt alan adı, park alan adı (aynı içerik) ve ek alan adı (ayrı belge kökü) ekleyin. Caddy yapılandırması otomatik doğrulanır, SSL otomatik alınır, Cloudflare bağlıysa DNS kayıtları eklenir." />
    {list.length === 0 ? <div className="ig-card"><EmptyState title="Henüz site yok" description="İlgili siteleri oluşturduğunuzda bu bölümden yönetebilirsiniz." site /></div> : <>
      <div style={{ display: "flex", gap: 12, alignItems: "flex-end", flexWrap: "wrap", marginBottom: 12 }}>
        <Field label="Site"><select className="ig-field" value={sid} onChange={(e) => setSid(Number(e.target.value))}>
          {list.map((s) => <option key={s.id} value={s.id}>{s.domain}{s.status === "suspended" ? " (askıda)" : ""}</option>)}</select></Field>
        {site && <Btn onClick={() => h.open(site)}>Site sayfası</Btn>}
      </div>
      {site && <HostsPanel key={site.id} ui={ui} api={api} site={site} canWrite={me.role !== "viewer"} admin={me.role === "admin"} h={h} />}
    </>}
  </>;
}
