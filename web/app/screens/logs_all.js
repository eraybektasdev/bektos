"use client";
import { StatCard, EmptyState } from "../../components/ingot/shell/kit";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Tabs } from "../../components/ingot/shell/kit";
import { blockIpDialog, openIpBlockFor } from "./ipblock";

const MAX_LINES = 500;
const LINE_RE = /^(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d)\s+(\d{3})\s+(\S+)\s+(\S+)\s+(\S+)\s+(\d+)B$/;
const parseAccess = (l) => { const m = LINE_RE.exec(l); return m ? { status: Number(m[2]), uri: m[4], ip: m[5] } : { status: 0, uri: "", ip: "" }; };
const pathOf = (u) => u.split("?")[0] || "/";
const top = (arr, n = 5) => { const c = {}; arr.forEach((k) => { c[k] = (c[k] || 0) + 1; }); return Object.entries(c).sort((a, b) => b[1] - a[1]).slice(0, n); };

// Tüm siteler için günlük görüntüleyici. Veri: /sites/{id}/logs/site, /sites/{id}/logs, /audit. Süzme ve indirme istemci tarafındadır.
export default function LogsAll({ ui, api, sites, me, h }) {
  const { PageHeader, Btn, Note, Pill, Txt, Switch } = ui;
  const client = me.role === "client";
  const [siteId, setSiteId] = useState(sites[0] ? String(sites[0].id) : "");
  const [tab, setTab] = useState("access");
  const [data, setData] = useState(null); // { access_enabled, access, debug } | { logs } | { audit }
  const [error, setError] = useState(null);
  const [loading, setLoading] = useState(false);
  const [q, setQ] = useState("");
  const [onlyErr, setOnlyErr] = useState(false);
  const [ip, setIp] = useState("");
  const [auto, setAuto] = useState(false);
  const [note, setNote] = useState(null);
  const gen = useRef(0);
  const site = sites.find((s) => String(s.id) === String(siteId));
  const isApp = site && (site.kind === "nextjs" || site.kind === "node");
  const isWP = site && site.kind === "wordpress";
  const tabs = [{ id: "access", label: "Erişim" }, ...(isApp ? [{ id: "app", label: "Uygulama" }] : []), ...(isWP ? [{ id: "debug", label: "WordPress hata ayıklama" }] : []), ...(client ? [] : [{ id: "audit", label: "Panel denetim kaydı" }])];
  const cur = tabs.some((t) => t.id === tab) ? tab : "access";

  useEffect(() => { if (!sites.some((s) => String(s.id) === String(siteId))) setSiteId(sites[0] ? String(sites[0].id) : ""); }, [sites, siteId]);

  const siteRef = site ? String(site.id) : "";
  const domain = site ? site.domain : "";
  const load = useCallback(async (quiet) => {
    if (!siteRef) return;
    const my = ++gen.current;
    if (!quiet) { setLoading(true); setData(null); }
    setError(null);
    try {
      let r;
      if (cur === "audit") r = { audit: await api("/audit?domain=" + encodeURIComponent(domain)) };
      else if (cur === "app") r = { logs: (await api("/sites/" + siteRef + "/logs")).logs || "" };
      else r = await api("/sites/" + siteRef + "/logs/site");
      if (gen.current === my) setData(r);
    } catch (e) { if (gen.current === my) { if (!quiet) setData(null); setError(e.message || "hata"); } }
    finally { if (gen.current === my) setLoading(false); }
  }, [api, siteRef, domain, cur]);
  useEffect(() => { load(false); }, [load]);
  useEffect(() => { if (!auto) return; const t = setInterval(() => load(true), 10000); return () => clearInterval(t); }, [auto, load]);
  useEffect(() => () => { gen.current++; }, []);

  const lines = useMemo(() => {
    if (!data) return [];
    const needle = q.trim().toLowerCase();
    let L;
    if (cur === "access") L = (data.access || []).map((t) => ({ t, ...parseAccess(t) }));
    else if (cur === "debug") L = (data.debug || "").split("\n").filter(Boolean).map((t) => ({ t, status: 0, ip: "" }));
    else if (cur === "app") L = (data.logs || "").split("\n").filter(Boolean).map((t) => ({ t, status: 0, ip: "" }));
    else {
      L = (data.audit || []).map((a) => ({ t: new Date(a.at).toLocaleString() + "  " + a.actor + "  " + a.action + "  " + a.detail, status: 0, ip: "" }));
    }
    if (cur === "access" && onlyErr) L = L.filter((x) => x.status >= 400);
    if (cur === "access" && ip.trim()) L = L.filter((x) => x.ip === ip.trim());
    if (needle) L = L.filter((x) => x.t.toLowerCase().includes(needle));
    return L;
  }, [data, cur, q, onlyErr, ip]);
  // Ekranda en yeni MAX_LINES satır (denetim kaydı zaten yeniden eskiye); indirme/kopyalama tüm süzülmüş satırları içerir.
  const shown = cur === "audit" ? lines.slice(0, MAX_LINES) : lines.slice(-MAX_LINES);
  const shownText = shown.map((x) => x.t).join("\n");
  const text = lines.map((x) => x.t).join("\n");

  const summary = useMemo(() => {
    if (cur !== "access" || !data) return null;
    const all = (data.access || []).map(parseAccess).filter((x) => x.uri);
    const ips = {};
    all.forEach((x) => { if (!x.ip) return; const e = ips[x.ip] || (ips[x.ip] = { ip: x.ip, n: 0, err: 0 }); e.n++; if (x.status >= 400) e.err++; });
    return { hot: top(all.map((x) => pathOf(x.uri))), miss: top(all.filter((x) => x.status === 404).map((x) => pathOf(x.uri))), ips: Object.values(ips).sort((a, b) => b.n - a.n).slice(0, 8) };
  }, [cur, data]);

  const copy = async () => { try { await navigator.clipboard.writeText(text); setNote("Panoya kopyalandı"); } catch (e) { setNote("Kopyalanamadı"); } };
  const download = () => {
    const url = URL.createObjectURL(new Blob([text + "\n"], { type: "text/plain" }));
    const a = document.createElement("a");
    a.href = url; a.download = (site?.domain || "site") + "-" + cur + ".txt";
    document.body.appendChild(a); a.click(); a.remove(); URL.revokeObjectURL(url);
  };

  // IP engelle kısayolu: onay ister, sitenin web sunucusunda engeller (ayrıntı ve geri alma: IP engeli ekranı).
  const canBlock = me.role !== "viewer" && site && site.status !== "suspended";
  const blockIp = async (ip) => {
    setNote(null);
    try {
      const r = await blockIpDialog(api, site, ip);
      if (r) setNote(ip + " engellendi (" + site.domain + "). Kaldırmak için IP engeli ekranını kullanın.");
    } catch (e) { setError(e.message || "hata"); }
  };

  const accessOff = cur === "access" && data && !data.access_enabled;
  const empty = data && !accessOff && lines.length === 0;
  const total = data ? (cur === "access" ? (data.access || []).length : lines.length) : 0;

  return <>
    <PageHeader title="Günlükler" sub="Bir site seçin; erişim, uygulama, WordPress hata ayıklama ve panel denetim günlüklerini arayın, kopyalayın ya da indirin." />
    {sites.length === 0 ? <div className="ig-card"><EmptyState title="Henüz site yok" description="İlgili siteleri oluşturduğunuzda bu bölümden yönetebilirsiniz." site /></div> : <>
      <div style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center", marginBottom: 8 }}>
        <select className="ig-field" aria-label="Site" style={{ maxWidth: 280 }} value={siteId} onChange={(e) => setSiteId(e.target.value)}>
          {sites.map((s) => <option key={s.id} value={String(s.id)}>{s.domain}</option>)}</select>
        <Btn disabled={loading} onClick={() => load(false)}>Yenile</Btn>
        <Btn disabled={!shown.length} onClick={copy}>Panoya kopyala</Btn>
        <Btn disabled={!shown.length} onClick={download}>İndir (.txt)</Btn>
        <label style={{ display: "flex", gap: 6, alignItems: "center" }}><Switch on={auto} onChange={setAuto} label="Otomatik yenile" />Otomatik yenile (10 sn)</label>
      </div>
      <Tabs label="Günlük türü" value={cur} onChange={setTab} items={tabs} />
      <div style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center", margin: "10px 0" }}>
        <div style={{ flex: "1 1 220px" }}><Txt v={q} set={setQ} placeholder="Günlükte ara…" /></div>
        {cur === "access" && <>
          <div style={{ width: 180 }}><Txt v={ip} set={setIp} placeholder="IP'ye göre süz" /></div>
          {canBlock && ip.trim() && <Btn onClick={() => blockIp(ip.trim())}>Bu IP'yi engelle</Btn>}
          {site && <Btn onClick={() => { openIpBlockFor(site.id); h.goto("ipblock"); }}>IP engeli</Btn>}
          <label style={{ display: "flex", gap: 6, alignItems: "center", whiteSpace: "nowrap" }}><input type="checkbox" checked={onlyErr} onChange={(e) => setOnlyErr(e.target.checked)} />Yalnız hatalar (4xx/5xx)</label>
        </>}
        {cur === "audit" && <Pill>{site?.domain}</Pill>}
      </div>
      {note && <Note>{note}</Note>}
      {error && <div className="bk-banner" data-tone="warn"><span>{error}</span><button className="ig-ghost" onClick={() => load(false)}>Yeniden dene</button></div>}
      {loading && !data && <Note>Okunuyor…</Note>}
      {accessOff && <div className="bk-banner" data-tone="warn"><span>Erişim günlüğü Güvenlik duvarı &gt; WordPress giriş koruması açıkken tutulur.</span>{!client && <button className="ig-ghost" onClick={() => h.goto("firewall")}>Güvenlik duvarına git</button>}</div>}
      {empty && <div className="ig-card" style={{ padding: 24, textAlign: "center" }}><p>{cur === "access" && !q && !ip && !onlyErr ? "Henüz istek yok" : cur === "access" ? "Eşleşen satır yok" : "Günlük boş"}</p></div>}
      {data && !accessOff && lines.length > 0 && <>
        <Note>{lines.length} satır{lines.length !== total ? " (süzülmüş, toplam " + total + ")" : ""}.{lines.length > MAX_LINES ? " Ekranda " + (cur === "audit" ? "en yeni " : "son ") + MAX_LINES + " satır var; tamamı için indirin." : ""}</Note>
        <pre className="bk-pre" style={{ maxHeight: 460 }}>{shownText}</pre>
      </>}
      {summary && summary.ips.length > 0 && <div className="ig-card" style={{ padding: 16, marginTop: 12 }}>
        <div className="ig-strong" style={{ marginBottom: 6 }}>En çok istek yapan IP adresleri</div>
        {summary.ips.map((x) => <div className="ig-list-row" key={x.ip} style={{ flexWrap: "wrap", gap: 8 }}>
          <code style={{ flex: 1, minWidth: 140 }}>{x.ip}</code><span>{x.n} istek{x.err > 0 ? ", " + x.err + " hata" : ""}</span>
          <Btn onClick={() => setIp(x.ip)}>Süz</Btn>
          {canBlock && <Btn kind="danger" onClick={() => blockIp(x.ip)}>Engelle</Btn>}
        </div>)}
      </div>}
      {summary && (summary.hot.length > 0 || summary.miss.length > 0) && <div style={{ display: "flex", gap: 12, flexWrap: "wrap", marginTop: 12 }}>
        {[["En çok istek alan yollar", summary.hot], ["404 yolları", summary.miss]].map(([title, list]) => <div className="ig-card" key={title} style={{ padding: 16, flex: "1 1 280px" }}>
          <div className="ig-strong" style={{ marginBottom: 6 }}>{title}</div>
          {list.length === 0 ? <Note>Kayıt yok</Note> : list.map(([p, n]) => <div className="ig-list-row" key={p}><code style={{ flex: 1, wordBreak: "break-all" }}>{p}</code><span>{n}</span></div>)}
        </div>)}
      </div>}
    </>}
  </>;
}
