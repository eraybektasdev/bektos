"use client";
import { StatCard, EmptyState } from "../../components/ingot/shell/kit";
import { useCallback, useEffect, useRef, useState } from "react";
import { DataTable, Modal, Tabs, Icons as I } from "../../components/ingot/shell/kit";
import { fanOut } from "./shared";

const STATUS = { ok: ["pos", "geçerli"], expiring: ["warn", "yakında bitiyor"], expired: ["neg", "süresi doldu"], pending: ["warn", "bekliyor"] };
const fmtDate = (s) => (s ? new Date(s).toLocaleDateString("tr-TR") : "–");
const validHost = (v) => /^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/.test(v.trim().toLowerCase());

// Alan adları ve SSL: sertifika durumu + yeniden deneme + yönlendirme (takma ad) alan adları.
export default function DomainsSsl({ ui, api, sites, me, h, initialDomain }) {
  const { PageHeader, Btn, Note, Pill, Field, Txt } = ui;
  const admin = me.role === "admin";
  const [tab, setTab] = useState("ssl");
  const [certs, setCerts] = useState(null);
  const [certErr, setCertErr] = useState(null);
  const [aliases, setAliases] = useState({}); // id -> [{alias,to}] | { error }
  const [diag, setDiag] = useState(null); // { dns, fw } | null
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState(null);
  const [ok, setOk] = useState(null);
  const [pick, setPick] = useState("");
  const [alias, setAlias] = useState("");
  const [del, setDel] = useState(null); // { site, alias, typed }
  const [diagFor, setDiagFor] = useState(null);
  const alive = useRef(true);
  const gen = useRef(0);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  const susp = (s) => s.status === "suspended";
  const domainable = sites.filter((s) => s.kind);

  const load = useCallback(async () => {
    const my = ++gen.current;
    setCertErr(null);
    try { const c = await api("/ssl"); if (alive.current && gen.current === my) setCerts(c || []); } catch (e) { if (alive.current && gen.current === my) { setCerts([]); setCertErr(e.message || "hata"); } }
    setAliases({});
    await fanOut(sites, async (s) => {
      let v;
      try { const r = await api("/sites/" + s.id + "/domains"); v = r.aliases || []; } catch (e) { v = { error: e.message || "hata" }; }
      if (alive.current && gen.current === my) setAliases((d) => ({ ...d, [s.id]: v }));
    }, 4);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [api, sites]);
  useEffect(() => { load(); }, [load]);
  useEffect(() => { if (!pick && sites.length) setPick(String(sites[0].id)); }, [sites, pick]);

  const act = async (fn) => { setBusy(true); setMsg(null); setOk(null); try { await fn(); } catch (e) { setMsg(e.message || "hata"); } finally { if (alive.current) setBusy(false); } };
  const aliasList = (s) => (Array.isArray(aliases[s.id]) ? aliases[s.id] : []);
  const owner = (dom) => {
    const base = dom.replace(/^www\./, "");
    return sites.find((s) => s.domain === dom || s.domain === base) || sites.find((s) => aliasList(s).some((a) => a.alias === dom || a.alias === base));
  };
  const isAlias = (dom) => { const s = owner(dom); return !!s && s.domain !== dom && s.domain !== dom.replace(/^www\./, ""); };

  // Sertifika listesine, sertifikası henüz olmayan takma adlar da "bekliyor" olarak eklenir.
  const rows = (certs || []).map((c) => ({ id: c.domain, cert: c, site: owner(c.domain), alias: isAlias(c.domain) }));
  const have = new Set(rows.map((r) => r.id));
  sites.forEach((s) => aliasList(s).forEach((a) => { if (!have.has(a.alias)) { have.add(a.alias); rows.push({ id: a.alias, cert: { domain: a.alias, status: "pending", days_left: 0 }, site: s, alias: true }); } }));
  const count = (st) => rows.filter((r) => r.cert.status === st).length;

  const retry = (r) => act(async () => {
    const out = await api("/sites/" + r.site.id + "/ssl/retry", "POST", r.id === r.site.domain || r.id === "www." + r.site.domain ? {} : { domain: r.id });
    setOk(r.id + ": " + (out.steps || []).join(" · "));
    await load();
  });

  const diagReq = useRef(0);
  const closeDiag = () => { diagReq.current++; setDiagFor(null); setDiag(null); };
  const openDiag = (r) => act(async () => {
    const my = ++diagReq.current;
    setDiag(null);
    setDiagFor(r.id);
    const d = { dns: null, fw: null };
    try {
      const cfg = await api("/dns");
      d.dns = { configured: !!cfg.configured, ip: cfg.server_ip || "", match: null };
      if (cfg.configured && cfg.server_ip) {
        const zones = await api("/dns/zones");
        const z = (zones || []).find((x) => r.id === x.name || r.id.endsWith("." + x.name));
        if (z) {
          const recs = await api("/dns/zones/" + z.id + "/records");
          const a = (recs || []).filter((x) => x.type === "A" && (x.name === r.id || x.name === r.id.replace(/^www\./, "")));
          d.dns.match = a.length ? a.some((x) => x.content === cfg.server_ip) : false;
          d.dns.found = a.length;
        }
      }
    } catch (e) { d.dns = { error: e.message || "hata" }; }
    try {
      const f = await api("/firewall");
      const open = (p) => !f.config?.default_deny || (f.always_open || []).includes(p) || (f.config?.ports || []).includes(p);
      d.fw = { open80: open(80), open443: open(443), active: !!f.active };
    } catch (e) { d.fw = { error: e.message || "okunamadı" }; }
    if (alive.current && diagReq.current === my) setDiag(d);
  });

  const doAdd = () => act(async () => {
    const s = sites.find((x) => String(x.id) === pick);
    const r = await api("/sites/" + s.id + "/domains", "POST", { alias: alias.trim().toLowerCase() });
    setAliases((d) => ({ ...d, [s.id]: r.aliases || [] }));
    setAlias("");
    setOk((r.steps || []).join(" · "));
  });
  const doDel = () => act(async () => {
    const r = await api("/sites/" + del.site.id + "/domains", "DELETE", { alias: del.alias });
    setAliases((d) => ({ ...d, [del.site.id]: r.aliases || [] }));
    setDel(null);
    setOk((r.steps || []).join(" · "));
  });

  const link = (s) => s ? <button type="button" style={{ background: "none", border: 0, padding: 0, cursor: "pointer", font: "inherit", fontWeight: 600, color: "inherit", textDecoration: "underline", textUnderlineOffset: 3 }} onClick={() => h.open(s)}>{s.domain}</button> : <span className="ig-muted">–</span>;
  const pill = (r) => {
    if (r.site && susp(r.site)) return <Pill tone="warn">askıda</Pill>;
    const [tone, label] = STATUS[r.cert.status] || ["", r.cert.status];
    return <Pill tone={tone}>{label}</Pill>;
  };

  const sslCols = [
    { key: "domain", label: "Alan adı", sort: (r) => r.id, render: (r) => <span>{r.id} {r.alias && <Pill>takma ad</Pill>}</span> },
    { key: "issuer", label: "Veren", sort: (r) => r.cert.issuer || "", render: (r) => r.cert.issuer || "–" },
    { key: "end", label: "Bitiş tarihi", sort: (r) => r.cert.not_after || "", render: (r) => fmtDate(r.cert.not_after) },
    { key: "days", label: "Kalan gün", sort: (r) => (r.cert.not_after ? r.cert.days_left : 1e9), render: (r) => (r.cert.not_after ? r.cert.days_left : "–") },
    { key: "status", label: "Durum", sort: (r) => r.cert.status, render: pill },
    { key: "site", label: "Site", sort: (r) => r.site?.domain || "", render: (r) => link(r.site) },
  ];
  const sslActions = (r) => [
    { label: "Yeniden dene / yenile", icon: I.Gauge, onClick: () => retry(r), hidden: !admin || !r.site || susp(r.site), disabled: busy },
    { label: "Teşhis", icon: I.Gauge, onClick: () => openDiag(r), hidden: r.cert.status !== "pending" || !admin },
    { label: "Siteyi yönet", icon: I.Gauge, onClick: () => h.open(r.site), hidden: !r.site },
  ];

  const sel = sites.find((s) => String(s.id) === pick);
  const aRows = [];
  sites.forEach((s) => { const l = aliases[s.id]; if (Array.isArray(l)) l.forEach((a) => aRows.push({ id: s.id + ":" + a.alias, site: s, alias: a.alias })); else if (l?.error) aRows.push({ id: s.id + ":err", site: s, error: l.error }); });
  const aCols = [
    { key: "site", label: "Site", sort: (r) => r.site.domain, render: (r) => <span>{link(r.site)} {susp(r.site) && <Pill tone="warn">askıda</Pill>}</span> },
    { key: "alias", label: "Takma ad", sort: (r) => r.alias || "", render: (r) => r.error ? <span><Pill tone="neg">okunamadı</Pill> <span className="ig-muted">{r.error}</span></span> : <code>{r.alias}</code> },
    { key: "type", label: "Tür", render: (r) => (r.error ? "–" : <Pill>301 kalıcı yönlendirme</Pill>) },
  ];
  const aActions = (r) => [{ label: "Kaldır", icon: I.Gauge, danger: true, onClick: () => setDel({ site: r.site, alias: r.alias, typed: "" }), hidden: !admin || !!r.error || susp(r.site) }];
  const loadingA = sites.some((s) => !aliases[s.id]);
  const check = (v, yes, no) => v === null || v === undefined ? <Pill>bilinmiyor</Pill> : v ? <Pill tone="pos">{yes}</Pill> : <Pill tone="neg">{no}</Pill>;

  return <>
    <PageHeader title="Alan adları ve SSL" sub="Sertifika durumu, yeniden deneme ve yönlendirme (takma ad) alan adları." />
    <Tabs label="Alan adları ve SSL" value={tab} onChange={setTab} items={[{ id: "ssl", label: "SSL sertifikaları" }, { id: "alias", label: "Yönlendirme (takma ad) alan adları" }]} />
    {msg && <div className="bk-banner" data-tone="warn"><span>{msg}</span></div>}
    {ok && <div className="bk-banner" data-tone="pos"><span>{ok}</span></div>}
    {tab === "ssl" && <>
      <div style={{ display: "flex", gap: 12, flexWrap: "wrap", margin: "12px 0" }}>
        {[["Geçerli", "ok"], ["Yakında bitiyor", "expiring"], ["Süresi doldu", "expired"], ["Bekliyor", "pending"]].map(([l, k]) =>
          <div key={k} className="ig-card" style={{ padding: 16, flex: "1 1 160px" }}><div className="ig-muted">{l}</div><div style={{ fontSize: 24, fontWeight: 600 }}>{certs ? count(k) : "…"}</div></div>)}
      </div>
      {certErr && <div className="bk-banner" data-tone="warn"><span>{certErr}</span><button className="ig-ghost" onClick={load}>Yeniden dene</button></div>}
      {certs && rows.length === 0 && !certErr
        ? <div className="ig-card"><EmptyState title="Henüz sertifika yok" description="İlgili kayıtları eklediğinizde burada listelenir." /></div>
        : <DataTable title="Sertifikalar" initialSearch={initialDomain} rows={rows} toolbar={<Btn disabled={busy} onClick={load}>Yenile</Btn>} searchText={(r) => r.id + " " + (r.site?.domain || "")}
            empty="Eşleşen sertifika yok." columns={sslCols} actions={sslActions} />}
      {admin && <Note>Aynı alan adı için "Yeniden dene" 5 dakikada bir kullanılabilir (Let's Encrypt hız sınırı). Elle sertifika yükleme ve wildcard bu sürümde yok.</Note>}
    </>}
    {tab === "alias" && <>
      {admin && <div className="ig-card" style={{ padding: 16, margin: "12px 0" }}><div className="bk-stack">
        <Field label="Site"><select className="ig-field" value={pick} onChange={(e) => setPick(e.target.value)}>{sites.map((s) => <option key={s.id} value={String(s.id)}>{s.domain}</option>)}</select></Field>
        <Field label="Yeni takma ad (bu siteye 301 ile yönlenir)"><Txt v={alias} set={setAlias} placeholder="eski-alan.com" /></Field>
        <div><Btn kind="primary" disabled={busy || !sel || susp(sel) || !validHost(alias)} onClick={doAdd}>Ekle</Btn></div>
        {sel && susp(sel) && <Note>Site askıda; eylemler kapalı.</Note>}
        <Note>Takma adın A kaydı bu sunucunun IP adresine yönlenmelidir.</Note>
      </div></div>}
      {!loadingA && aRows.length === 0
        ? <div className="ig-card"><EmptyState title="Henüz yönlendirme alan adı yok" description="İlgili kayıtları eklediğinizde burada listelenir." /></div>
        : <DataTable title="Takma adlar" rows={aRows} searchText={(r) => r.site.domain + " " + (r.alias || "")} empty="Eşleşen takma ad yok." columns={aCols} actions={aActions} />}
    </>}
    {diagFor && <Modal title={"Sertifika teşhisi: " + diagFor} onClose={closeDiag} footer={<Btn kind="primary" onClick={closeDiag}>Kapat</Btn>}>
      {!diag ? <p>Kontrol ediliyor…</p> : <div className="bk-stack">
        <div><b>A kaydı bu sunucunun IP'sine yönlenmeli</b>{" "}
          {diag.dns?.error ? <Pill tone="neg">okunamadı</Pill> : !diag.dns?.configured ? <Pill>Cloudflare bağlı değil: elle kontrol edin</Pill> : !diag.dns.ip ? <Pill>sunucu IP'si kayıtlı değil</Pill> : check(diag.dns.match, "DNS kaydı eşleşiyor", diag.dns.found === 0 ? "A kaydı yok" : "A kaydı farklı IP'ye gidiyor")}
          {diag.dns?.error && <div className="ig-muted">{diag.dns.error}</div>}</div>
        <div><b>80 ve 443 güvenlik duvarında açık olmalı</b>{" "}
          {diag.fw?.error ? <Pill>{diag.fw.error}</Pill> : check(diag.fw.open80 && diag.fw.open443, "80/443 açık", "80 veya 443 kapalı")}</div>
        <div><b>Let's Encrypt hız sınırı</b> <span className="ig-muted">Çok sayıda başarısız denemeden sonra Let's Encrypt bir süre yeni sertifika vermez; bir saat sonra tekrar deneyin.</span></div>
      </div>}
    </Modal>}
    {del && <Modal title="Takma adı kaldır" onClose={() => setDel(null)} footer={<><Btn onClick={() => setDel(null)}>Vazgeç</Btn><Btn kind="danger" disabled={busy || del.typed !== del.alias} onClick={doDel}>Kaldır</Btn></>}>
      <div className="bk-stack">
        {msg && <div className="bk-banner" data-tone="warn"><span>{msg}</span></div>}
        <p><code>{del.alias}</code> artık {del.site.domain} sitesine yönlenmeyecek.</p>
        <Field label={"Onaylamak için alan adını yazın: " + del.alias}><Txt v={del.typed} set={(v) => setDel({ ...del, typed: v })} /></Field>
      </div>
    </Modal>}
  </>;
}
