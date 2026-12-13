"use client";
import { StatCard, EmptyState } from "../../components/ingot/shell/kit";
import { useCallback, useEffect, useRef, useState } from "react";
import { DataTable, Modal, Tabs, Icons as I } from "../../components/ingot/shell/kit";
import { DNS_STATUS, fanOut } from "./shared";

const TYPES = ["A", "AAAA", "CNAME", "TXT", "MX", "CAA"];
const PROXYABLE = new Set(["A", "AAAA", "CNAME"]);
const MAX_BULK = 100; // api.dnsBulkMax
const BULK_STATUS = { planned: ["pos", "eklenecek (yeni)"], created: ["pos", "eklendi"], exists: ["", "zaten var (atlanır)"], duplicate: ["", "listede yinelendi"], invalid: ["neg", "geçersiz kayıt"], failed: ["neg", "hata"] };
const ttlLabel = (t) => (t === 1 ? "otomatik" : t + " sn");

const parseTTL = (v) => {
  if (v === undefined || v === "" || /^(auto|otomatik)$/i.test(v)) return { ttl: 1 };
  if (!/^\d+$/.test(v)) return { err: "TTL sayı ya da 'auto' olmalı" };
  const n = Number(v);
  if (n !== 1 && (n < 60 || n > 86400)) return { err: "TTL 1 (otomatik) ya da 60-86400 olmalı" };
  return { ttl: n };
};

// Toplu ekleme metnini kayıtlara çevirir. Satır biçimi:
//   TÜR AD DEĞER [TTL]        A www 203.0.113.5 300
//   MX AD ÖNCELİK SUNUCU [TTL]  MX @ 10 mx.alan.com
//   TXT AD METİN                TXT _dmarc v=DMARC1; p=none      (metin satır sonuna kadar)
// Boş satırlar ve # ile başlayanlar atlanır.
export function parseBulk(text) {
  const items = [], errors = [];
  text.split(/\r?\n/).forEach((raw, i) => {
    const line = raw.trim();
    if (!line || line.startsWith("#")) return;
    const bad = (msg) => errors.push({ line: i + 1, msg });
    const t = line.split(/\s+/);
    const type = t[0].toUpperCase();
    if (!TYPES.includes(type)) return bad("tür desteklenmiyor (" + TYPES.join(", ") + ")");
    if (t.length < 3) return bad("tür, ad ve değer gerekli");
    const name = t[1];
    let rec;
    if (type === "TXT") {
      const m = line.match(/^\S+\s+\S+\s+([\s\S]+)$/);
      let c = m[1].trim();
      if (c.length > 1 && c.startsWith('"') && c.endsWith('"')) c = c.slice(1, -1);
      rec = { type, name, content: c, ttl: 1 };
    } else if (type === "MX") {
      if (!/^\d+$/.test(t[2]) || Number(t[2]) > 65535) return bad("MX için önce 0-65535 arası öncelik yazın (MX @ 10 mx.alan.com)");
      if (!t[3]) return bad("MX sunucu adı eksik");
      const ttl = parseTTL(t[4]);
      if (ttl.err) return bad(ttl.err);
      rec = { type, name, content: t[3], ttl: ttl.ttl, priority: Number(t[2]) };
    } else {
      const ttl = parseTTL(t[3]);
      if (ttl.err) return bad(ttl.err);
      rec = { type, name, content: t[2], ttl: ttl.ttl };
    }
    items.push({ ...rec, line: i + 1 });
  });
  if (items.length + errors.length > MAX_BULK) errors.push({ line: 0, msg: "tek seferde en çok " + MAX_BULK + " kayıt eklenebilir" });
  return { items, errors };
}

// DNS kayıt düzenleyici (Cloudflare): kayıt düzenleme, toplu ekleme, sitelerin DNS'inin bu sunucuya gidip gitmediği.
export default function DnsRecords({ ui, api, sites, me, h }) {
  const { PageHeader, Btn, Note, Pill, Field, Txt } = ui;
  const admin = me.role === "admin";
  const [tab, setTab] = useState(null); // null: bilgi gelince seçilir
  const [dns, setDns] = useState(null); // { configured, server_ip } | { error }
  const [zones, setZones] = useState([]);
  const [zone, setZone] = useState("");
  const [recs, setRecs] = useState(null);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState(null);
  const [ok, setOk] = useState(null);
  const [edit, setEdit] = useState(null); // { id, type, name, content, ttl, proxied, priority, was }
  const [del, setDel] = useState(null);
  const [text, setText] = useState("");
  const [prev, setPrev] = useState(null); // { text, zone, results, planned, skipped } | { text, errors }
  const [confirmBulk, setConfirmBulk] = useState(false);
  const [done, setDone] = useState(null); // son toplu uygulama sonucu
  const [chk, setChk] = useState({}); // site id -> { rows, status } | { error }
  const [fix, setFix] = useState(null); // site
  const alive = useRef(true);
  const zoneRef = useRef("");
  const recGen = useRef(0);
  const chkGen = useRef(0);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  const loadRecs = useCallback(async (id) => {
    const my = ++recGen.current;
    setRecs(null);
    try { const r = await api("/dns/zones/" + id + "/records"); if (alive.current && recGen.current === my) setRecs(r || []); }
    catch (e) { if (alive.current && recGen.current === my) { setRecs([]); setMsg(e.message || "hata"); } }
  }, [api]);

  const loadInfo = useCallback(async () => {
    try {
      const d = await api("/dns");
      if (!alive.current) return;
      setDns(d);
      setTab((t) => t || (d.configured ? "records" : "status"));
      if (d.configured) {
        const z = (await api("/dns/zones")) || [];
        if (!alive.current) return;
        setZones(z);
        const pick = z.find((x) => x.id === zoneRef.current) ? zoneRef.current : z[0]?.id || "";
        zoneRef.current = pick;
        setZone(pick);
        if (pick) loadRecs(pick);
      }
    } catch (e) { if (alive.current) { setDns({ error: e.message || "hata" }); setTab((t) => t || "status"); } }
  }, [api, loadRecs]);
  useEffect(() => { loadInfo(); }, [loadInfo]);

  const loadChk = useCallback(async () => {
    const my = ++chkGen.current;
    setChk({});
    await fanOut(sites, async (s) => {
      let v;
      try { v = await api("/sites/" + s.id + "/dns-check"); } catch (e) { v = { error: e.message || "hata" }; }
      if (alive.current && chkGen.current === my) setChk((d) => ({ ...d, [s.id]: v }));
    }, 3);
  }, [api, sites]);
  useEffect(() => { if (tab === "status") loadChk(); }, [tab, loadChk]);

  const act = async (fn) => { setBusy(true); setMsg(null); setOk(null); try { await fn(); } catch (e) { setMsg(e.message || "hata"); } finally { if (alive.current) setBusy(false); } };
  const zoneName = zones.find((z) => z.id === zone)?.name || "";
  const short = (v) => v.length > 70 ? v.slice(0, 67) + "…" : v;

  // ---- düzenleme ----
  const openEdit = (r) => setEdit({ id: r.id, type: r.type, name: r.name, content: r.content, ttl: String(r.ttl), proxied: !!r.proxied, priority: r.priority != null ? String(r.priority) : "10", was: r });
  const editErr = () => {
    if (!edit) return "";
    if (!edit.name.trim() || !edit.content.trim()) return "ad ve değer gerekli";
    const n = Number(edit.ttl);
    if (!/^\d+$/.test(edit.ttl) || (n !== 1 && (n < 60 || n > 86400))) return "TTL 1 (otomatik) ya da 60-86400 olmalı";
    if (edit.type === "MX" && (!/^\d+$/.test(edit.priority) || Number(edit.priority) > 65535)) return "MX önceliği 0-65535 olmalı";
    return "";
  };
  const doEdit = () => act(async () => {
    const b = { type: edit.type, name: edit.name.trim(), content: edit.content.trim(), ttl: Number(edit.ttl), proxied: PROXYABLE.has(edit.type) && edit.proxied };
    if (edit.type === "MX") b.priority = Number(edit.priority);
    await api("/dns/zones/" + zone + "/records/" + edit.id, "PUT", b);
    setOk(edit.name + " kaydı güncellendi.");
    setEdit(null);
    await loadRecs(zone);
  });
  const doDel = () => act(async () => {
    await api("/dns/zones/" + zone + "/records/" + del.id, "DELETE");
    setOk(del.name + " kaydı silindi.");
    setDel(null);
    await loadRecs(zone);
  });

  // ---- toplu ekleme ----
  const preview = () => act(async () => {
    setDone(null);
    const p = parseBulk(text);
    if (p.errors.length || !p.items.length) { setPrev({ text, errors: p.errors.length ? p.errors : [{ line: 0, msg: "eklenecek kayıt yok" }] }); return; }
    const body = { dry_run: true, records: p.items.map(({ line, ...r }) => r) };
    const r = await api("/dns/zones/" + zone + "/bulk", "POST", body);
    setPrev({ text, zone, results: r.results, planned: r.planned, skipped: r.skipped, lines: p.items.map((x) => x.line), rejected: r.invalid > 0 });
    if (r.invalid > 0) setMsg(r.invalid + " kayıt geçersiz; düzeltmeden uygulanamaz.");
  });
  const apply = () => act(async () => {
    const p = parseBulk(text);
    const r = await api("/dns/zones/" + zone + "/bulk", "POST", { records: p.items.map(({ line, ...x }) => x) });
    setConfirmBulk(false);
    setDone(r);
    setPrev(null);
    setText("");
    setOk(r.created + " kayıt eklendi" + (r.skipped ? ", " + r.skipped + " kayıt atlandı" : "") + (r.failed ? ", " + r.failed + " kayıt hatalı" : "") + ".");
    await loadRecs(zone);
  });
  const previewFresh = prev && prev.results && !prev.rejected && prev.text === text && prev.zone === zone;

  // ---- sunucuya yönlendirme ----
  const doFix = () => act(async () => {
    const r = await api("/dns/point", "POST", { domain: fix.domain });
    setOk(fix.domain + ": " + (r.steps || []).join(" · "));
    const s = fix;
    setFix(null);
    try { const v = await api("/sites/" + s.id + "/dns-check"); setChk((d) => ({ ...d, [s.id]: v })); } catch { /* eski sonuç kalır */ }
  });

  const dnsPill = (row) => { const [tone, label] = DNS_STATUS[row.status] || ["", row.status]; return <span title={row.note || DNS_STATUS[row.status]?.[2] || ""}><Pill tone={tone || "neutral"}>{label}</Pill></span>; };

  const recRows = (recs || []).map((r) => ({ ...r, id: r.id }));
  const recCols = [
    { key: "type", label: "Tür", sort: (r) => r.type, render: (r) => <Pill>{r.type}</Pill> },
    { key: "name", label: "Ad", sort: (r) => r.name, render: (r) => <code>{r.name}</code> },
    { key: "content", label: "Değer", sort: (r) => r.content, render: (r) => <code style={{ wordBreak: "break-all" }}>{r.priority != null ? r.priority + " " : ""}{short(r.content)}</code> },
    { key: "ttl", label: "TTL", sort: (r) => r.ttl, render: (r) => ttlLabel(r.ttl) },
    { key: "proxy", label: "Proxy", render: (r) => (r.proxied ? <Pill tone="warn">açık</Pill> : <span className="ig-muted">–</span>) },
  ];
  const recActions = (r) => [
    { label: "Düzenle", icon: I.Gauge, onClick: () => openEdit(r), hidden: !admin },
    { label: "Sil", icon: I.Gauge, danger: true, onClick: () => setDel(r), hidden: !admin },
  ];

  const chkRows = sites.map((s) => ({ id: String(s.id), site: s, c: chk[s.id] }));
  const chkCols = [
    { key: "site", label: "Site", sort: (r) => r.site.domain, render: (r) => <button type="button" style={{ background: "none", border: 0, padding: 0, cursor: "pointer", font: "inherit", fontWeight: 600, color: "inherit", textDecoration: "underline", textUnderlineOffset: 3 }} onClick={() => h.open(r.site)}>{r.site.domain}</button> },
    { key: "main", label: "Alan adı", sort: (r) => r.c?.status || "", render: (r) => !r.c ? <span className="ig-muted">denetleniyor…</span> : r.c.error ? <span><Pill>DNS denetlenemedi</Pill> <span className="ig-muted">{r.c.error}</span></span> : dnsPill({ status: r.c.status }) },
    { key: "addr", label: "Çözülen adres", render: (r) => <code>{(r.c?.rows?.[0]?.addrs || []).join(", ") || "–"}</code> },
    { key: "extra", label: "www ve takma adlar", render: (r) => !r.c || r.c.error ? "–" : <span style={{ display: "inline-flex", gap: 6, flexWrap: "wrap" }}>{r.c.rows.slice(1).map((x) => <span key={x.domain} title={x.domain + (x.note ? ": " + x.note : "")}><span className="ig-muted">{x.domain}</span> {dnsPill(x)}</span>)}</span> },
  ];
  const chkActions = (r) => [{ label: "Cloudflare ile bu sunucuya yönlendir", icon: I.Gauge, onClick: () => setFix(r.site), hidden: !admin || !dns?.configured || !dns?.server_ip || !r.c || !["mismatch", "none", "proxied"].includes(r.c.status) }];
  const cnt = (st) => chkRows.filter((r) => r.c && !r.c.error && r.c.status === st).length;

  if (!dns || !tab) return <><PageHeader title="DNS kayıt düzenleyici" sub="Cloudflare kayıtlarını düzenleyin, toplu ekleyin; sitelerin DNS'inin bu sunucuya gidip gitmediğini görün." /><Note>Okunuyor…</Note></>;

  return <>
    <PageHeader title="DNS kayıt düzenleyici" sub="Cloudflare kayıtlarını düzenleyin, toplu ekleyin; sitelerin DNS'inin bu sunucuya gidip gitmediğini görün." actions={<Pill tone={dns.configured ? "pos" : "neutral"}>{dns.configured ? "Cloudflare bağlı" : "Cloudflare bağlı değil"}</Pill>} />
    <Tabs label="DNS" value={tab} onChange={(t) => { setTab(t); setMsg(null); setOk(null); }} items={[{ id: "records", label: "Kayıtlar" }, ...(admin ? [{ id: "bulk", label: "Toplu ekle" }] : []), { id: "status", label: "Sunucuya yönlenme" }]} />
    {msg && <div className="bk-banner" data-tone="warn"><span>{msg}</span></div>}
    {ok && <div className="bk-banner" data-tone="pos"><span>{ok}</span></div>}
    {dns.error && <div className="bk-banner" data-tone="warn"><span>{dns.error}</span><button className="ig-ghost" onClick={loadInfo}>Yeniden dene</button></div>}

    {(tab === "records" || tab === "bulk") && !dns.configured && !dns.error && <div className="ig-card" style={{ padding: 24, textAlign: "center", marginTop: 12 }}>
      <p>Kayıtları yönetmek için önce Cloudflare API anahtarını bağlayın.</p><Btn kind="primary" onClick={() => h.goto("dns")}>Alan adı / DNS sayfasına git</Btn></div>}

    {(tab === "records" || tab === "bulk") && dns.configured && <div style={{ display: "flex", gap: 8, alignItems: "center", margin: "12px 0" }}>
      <span className="ig-muted">Bölge</span>
      <select className="ig-field" style={{ maxWidth: 320 }} value={zone} onChange={(e) => { zoneRef.current = e.target.value; setZone(e.target.value); setPrev(null); setDone(null); loadRecs(e.target.value); }}>{zones.map((z) => <option key={z.id} value={z.id}>{z.name}</option>)}</select>
      <Btn disabled={busy || !zone} onClick={() => loadRecs(zone)}>Yenile</Btn>
    </div>}

    {tab === "records" && dns.configured && (zones.length === 0 ? <div className="ig-card"><EmptyState title="Hesapta bölge (alan adı) yok" description="İlgili kayıtları eklediğinizde burada listelenir." /></div>
      : <DataTable title={"DNS kayıtları: " + zoneName} rows={recRows} searchText={(r) => r.type + " " + r.name + " " + r.content}
          empty={recs ? "Eşleşen kayıt yok." : "Okunuyor…"} columns={recCols} actions={recActions} />)}
    {tab === "records" && dns.configured && admin && <Note>Kaydın tamamı gönderilir; yayılma TTL kadar sürebilir. Proxy (turuncu bulut) açık kayıtlarda gerçek IP gizlenir ve Caddy sertifika alamayabilir.</Note>}

    {tab === "bulk" && admin && dns.configured && <div className="ig-card" style={{ padding: 16 }}><div className="bk-stack">
      <Field label={"Kayıtlar (satır başına bir kayıt, en çok " + MAX_BULK + ")"}>
        <textarea className="ig-field" rows={9} style={{ fontFamily: "ui-monospace, monospace" }} value={text} onChange={(e) => setText(e.target.value)}
          placeholder={"A www 203.0.113.5 300\nCNAME blog www.alan.com\nMX @ 10 mx.alan.com\nTXT _dmarc v=DMARC1; p=none"} />
      </Field>
      <Note>Biçim: <code>TÜR AD DEĞER [TTL]</code>; MX için <code>MX AD ÖNCELİK SUNUCU [TTL]</code>; TXT değeri satır sonuna kadar alınır. Ad: <code>@</code> (bölgenin kendisi), <code>www</code> gibi görece ad ya da tam ad. TTL boşsa otomatik. # ile başlayan satırlar atlanır. Zaten var olan kayıtlar atlanır.</Note>
      <div style={{ display: "flex", gap: 8 }}>
        <Btn disabled={busy || !text.trim() || !zone} onClick={preview}>Önizle</Btn>
        <Btn kind="primary" disabled={busy || !previewFresh || !prev.planned} onClick={() => setConfirmBulk(true)}>Uygula{previewFresh && prev.planned ? " (" + prev.planned + " kayıt)" : ""}</Btn>
      </div>
      {prev?.errors && <div className="bk-banner" data-tone="warn"><span>{prev.errors.map((e) => (e.line ? e.line + ". satır: " : "") + e.msg).join(" · ")}</span></div>}
      {prev?.results && <div>
        {prev.text !== text && <Note>Metin değişti; uygulamadan önce yeniden önizleyin.</Note>}
        {prev.results.map((r, i) => { const [tone, label] = BULK_STATUS[r.status] || ["", r.status]; return <div className="ig-list-row" key={i} style={{ flexWrap: "wrap" }}>
          <Pill tone={tone}>{label}</Pill><Pill>{r.type}</Pill><code style={{ flex: 1, minWidth: 160, wordBreak: "break-all" }}>{r.name} → {short(r.content)}</code>{r.error && <span className="ig-muted">{r.error}</span>}{prev.lines?.[i] && <span className="ig-muted">{prev.lines[i]}. satır</span>}</div>; })}
      </div>}
      {done && <div>{done.results.map((r, i) => { const [tone, label] = BULK_STATUS[r.status] || ["", r.status]; return <div className="ig-list-row" key={i} style={{ flexWrap: "wrap" }}>
        <Pill tone={tone}>{label}</Pill><Pill>{r.type}</Pill><code style={{ flex: 1, minWidth: 160, wordBreak: "break-all" }}>{r.name} → {short(r.content)}</code>{r.error && <span className="ig-muted">{r.error}</span>}</div>; })}</div>}
    </div></div>}

    {tab === "status" && <>
      <div style={{ display: "flex", gap: 12, flexWrap: "wrap", margin: "12px 0" }}>
        {[["DNS bu sunucuda", "ok"], ["DNS başka adrese gidiyor", "mismatch"], ["DNS kaydı yok", "none"], ["Cloudflare proxy açık", "proxied"]].map(([l, k]) =>
          <div key={k} className="ig-card" style={{ padding: 16, flex: "1 1 160px" }}><div className="ig-muted">{l}</div><div style={{ fontSize: 24, fontWeight: 600 }}>{Object.keys(chk).length === sites.length ? cnt(k) : "…"}</div></div>)}
      </div>
      {!dns.server_ip && !dns.error && <div className="bk-banner" data-tone="warn"><span>Bu sunucunun genel IP adresi kayıtlı değil; yalnızca sunucunun kendi genel adresleri karşılaştırılır. Alan adı / DNS sayfasından girin.</span><button className="ig-ghost" onClick={() => h.goto("dns")}>Alan adı / DNS</button></div>}
      {sites.length === 0 ? <div className="ig-card"><EmptyState title="Henüz site yok" description="İlgili siteleri oluşturduğunuzda bu bölümden yönetebilirsiniz." site /></div>
        : <DataTable title="Sitelerin DNS durumu" rows={chkRows} searchText={(r) => r.site.domain} toolbar={<Btn disabled={busy} onClick={loadChk}>Yeniden denetle</Btn>} empty="Eşleşen site yok." columns={chkCols} actions={chkActions} />}
      <Note>Sunucunun kendi DNS çözümleyicisi sorgulanır; yeni değişiklikler TTL süresince eski görünebilir. Yalnızca panelde kayıtlı site alan adları sorgulanır.</Note>
    </>}

    {edit && <Modal title={"DNS kaydını düzenle: " + edit.was.name} onClose={() => !busy && setEdit(null)} footer={<><Btn onClick={() => setEdit(null)}>Vazgeç</Btn><Btn kind="primary" disabled={busy || !!editErr()} onClick={doEdit}>Kaydet</Btn></>}>
      <div className="bk-stack">
        {msg && <div className="bk-banner" data-tone="warn"><span>{msg}</span></div>}
        <Field label="Tür"><select className="ig-field" value={edit.type} onChange={(e) => setEdit({ ...edit, type: e.target.value })}>{TYPES.map((t) => <option key={t} value={t}>{t}</option>)}</select></Field>
        <Field label="Ad"><Txt v={edit.name} set={(v) => setEdit({ ...edit, name: v })} /></Field>
        <Field label="Değer"><Txt v={edit.content} set={(v) => setEdit({ ...edit, content: v })} /></Field>
        {edit.type === "MX" && <Field label="Öncelik"><Txt v={edit.priority} set={(v) => setEdit({ ...edit, priority: v })} /></Field>}
        <Field label="TTL (1 = otomatik, ya da 60-86400 sn)"><Txt v={edit.ttl} set={(v) => setEdit({ ...edit, ttl: v })} /></Field>
        {PROXYABLE.has(edit.type) && <label style={{ display: "flex", gap: 8, alignItems: "center" }}><input type="checkbox" checked={edit.proxied} onChange={(e) => setEdit({ ...edit, proxied: e.target.checked })} />Cloudflare proxy'sinden geçir</label>}
        {editErr() && <Note>{editErr()}</Note>}
        <Note>Şu an: <code>{edit.was.type} {edit.was.name} → {short(edit.was.content)}</code>. Değişiklik denetim kaydına eski ve yeni değerle yazılır.</Note>
      </div>
    </Modal>}
    {del && <Modal title="DNS kaydını sil" onClose={() => !busy && setDel(null)} footer={<><Btn onClick={() => setDel(null)}>Vazgeç</Btn><Btn kind="danger" disabled={busy} onClick={doDel}>Sil</Btn></>}>
      <div className="bk-stack">
        {msg && <div className="bk-banner" data-tone="warn"><span>{msg}</span></div>}
        <p><code>{del.type} {del.name} → {short(del.content)}</code> kaydı Cloudflare'den silinecek. Bu geri alınamaz.</p>
      </div>
    </Modal>}
    {confirmBulk && prev?.results && <Modal title="Kayıtlar eklensin mi?" onClose={() => !busy && setConfirmBulk(false)} footer={<><Btn onClick={() => setConfirmBulk(false)}>Vazgeç</Btn><Btn kind="primary" disabled={busy} onClick={apply}>Ekle</Btn></>}>
      <div className="bk-stack">
        {msg && <div className="bk-banner" data-tone="warn"><span>{msg}</span></div>}
        <p><b>{zoneName}</b> bölgesine {prev.planned} yeni kayıt eklenecek{prev.skipped ? ", " + prev.skipped + " kayıt zaten var olduğu için atlanacak" : ""}. Canlı DNS değişir.</p>
      </div>
    </Modal>}
    {fix && <Modal title={"Bu sunucuya yönlendir: " + fix.domain} onClose={() => !busy && setFix(null)} footer={<><Btn onClick={() => setFix(null)}>Vazgeç</Btn><Btn kind="primary" disabled={busy} onClick={doFix}>Yönlendir</Btn></>}>
      <div className="bk-stack">
        {msg && <div className="bk-banner" data-tone="warn"><span>{msg}</span></div>}
        <p><code>{fix.domain}</code> ve <code>www.{fix.domain}</code> için A/AAAA kaydı <code>{dns.server_ip}</code> adresine yazılır; var olan kayıt güncellenir ve proxy kapatılır.</p>
      </div>
    </Modal>}
  </>;
}
