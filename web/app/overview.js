"use client";
import { useEffect, useId, useRef, useState } from "react";
import { Drawer, IconBadge, Pill, Icons as I } from "../components/ingot/shell/kit";
import { PAGE_VISUALS } from "../components/ingot/shell/visuals";
import { api } from "./apiclient";
import Checklist from "./checklist";
import { attention, attentionSummary, comparableVersion, otherLogin, resourceUsage, sparkSegments, toolGroups } from "./overview-data.mjs";
import "./overview.css";

const SHOWN = 4;
const gb = (n) => (n / 1073741824).toFixed(1) + " GB";
const when = (v) => new Date(v).toLocaleString("tr-TR", { dateStyle: "short", timeStyle: "short" });
const uptimeText = (s) => s >= 86400 ? Math.floor(s / 86400) + " gün" : s >= 3600 ? Math.floor(s / 3600) + " saat" : Math.max(1, Math.floor(s / 60)) + " dk";
const rangeText = { 1: "son 1 saat", 24: "son 24 saat", 168: "son 7 gün" };
const card = (name) => "ig-card " + name;
const raw = (value) => <span data-no-i18n>{value}</span>; // sunucudan gelen veri çevrilmez

// Yalnız bu ekranın kullandığı okumalar. undefined = okunuyor, null = okunamadı.
function useOverviewReads(rev) {
  const [reads, setReads] = useState({});
  useEffect(() => {
    let alive = true;
    const read = (key, path) => api(path).catch(() => null).then((v) => { if (alive) setReads((old) => ({ ...old, [key]: v })); });
    read("uptime", "/uptime");
    read("system", "/system");
    read("dns", "/dns");
    read("mail", "/mail");
    read("logins", "/me/logins?status=ok&per_page=10");
    read("sessions", "/me/sessions");
    return () => { alive = false; };
  }, [rev]);
  return reads;
}

function Head({ icon, tone, title, children }) {
  return <div className="bk-card-head"><IconBadge icon={icon} tone={tone} size="sm" /><h2>{title}</h2>{children}</div>;
}

// Dikey ölçek her zaman 0..100: küçük değişimler abartılmaz.
function sparkPoint([x, v]) {
  return [(x * 100).toFixed(2), (38 - v * 0.36).toFixed(2)];
}

function SparkPart({ part }) {
  // tek ölçümlük parça da görünsün diye kısa bir çizgiye uzatılır
  const points = (part.length > 1 ? part : [part[0], [part[0][0] + 0.006, part[0][1]]]).map(sparkPoint);
  const line = points.join(" ");
  return <g>
    <polygon points={points[0][0] + ",40 " + line + " " + points.at(-1)[0] + ",40"} />
    <polyline points={line} vectorEffect="non-scaling-stroke" />
  </g>;
}

function Spark({ segments }) {
  if (!segments.length) return null;
  return <svg className="bk-spark" viewBox="0 0 100 40" preserveAspectRatio="none" aria-hidden="true">
    {segments.map((part, i) => <SparkPart key={i} part={part} />)}
  </svg>;
}

function UsageCard({ label, icon, tone, value, level, caption, range, segments, onOpen }) {
  return <button type="button" className={card("bk-use")} data-accent={tone} onClick={onOpen}>
    <span className="bk-use-head"><IconBadge icon={icon} tone={tone} size="sm" /><span>{label}</span><small>{range}</small></span>
    <strong data-tone={level} data-empty={value == null || undefined}>{value == null ? "Ölçüm yok" : "%" + Math.round(value)}</strong>
    <span className="bk-use-note">{caption}</span>
    <Spark segments={segments} />
  </button>;
}

function Usage({ mon, system, onOpen }) {
  const now = Date.now() / 1000;
  const sample = mon?.latest;
  const usage = resourceUsage(sample, now);
  const hours = mon?.hours || 24;
  const card = (key) => ({ range: rangeText[hours], segments: sparkSegments(mon?.samples, key, hours, now), value: usage?.[key], onOpen });
  return <div className="bk-kpis">
    <UsageCard label="İşlemci" icon={I.Gauge} tone="violet" {...card("cpu")}
      caption={usage && <>{system?.cpus ? <>{system.cpus} vCPU · </> : null}<span>1 dk. yük</span> {sample.load1?.toFixed(2)}</>} />
    <UsageCard label="Bellek" icon={I.Layers} tone="blue" {...card("memory")} level={usage?.memory >= 92 ? "warn" : undefined}
      caption={usage && gb(sample.mem_used) + " / " + gb(sample.mem_total)} />
    <UsageCard label="Disk" icon={I.Folder} tone="green" {...card("disk")} level={usage?.disk >= 95 ? "neg" : usage?.disk >= 85 ? "warn" : undefined}
      caption={usage && gb(sample.disk_used) + " / " + gb(sample.disk_total)} />
  </div>;
}

function stoppedFirst(a, b) {
  return Number(a.active) - Number(b.active);
}

function Services({ services, onOpen }) {
  const down = services?.filter((s) => s.active === false).length;
  const sorted = [...(services || [])].sort(stoppedFirst);
  return <section className={card("bk-svc")} aria-label="Servisler">
    <Head icon={I.ActivityI} tone="violet" title="Servisler">
      {services?.length > 0 && <Pill tone={down ? "neg" : "pos"}>{services.length - down} / {services.length} <span>çalışıyor</span></Pill>}
      <button type="button" className="ig-ghost" onClick={onOpen}>Yönet<I.ChevronRight size={14} /></button>
    </Head>
    {!services?.length ? <p className="bk-card-empty">{services === undefined ? "Okunuyor…" : services === null ? "Servis durumu okunamadı." : "Bilgi yok"}</p>
      : <ul>{sorted.map((s) => <li key={s.name} data-down={s.active === false || undefined}>
        <i aria-hidden="true" /><b data-no-i18n>{s.name}</b>{s.active === false ? <span>Durdu</span> : <span className="bk-sr">çalışıyor</span>}
      </li>)}</ul>}
  </section>;
}

function VersionFact({ version }) {
  const checked = version.check_enabled && version.latest && comparableVersion(version.version);
  return <span className="bk-inline">{raw(version.version)}
    {version.update_available && <Pill tone="warn">Güncelleme var</Pill>}
    {!version.update_available && checked && <Pill tone="pos">Güncel</Pill>}
  </span>;
}

function ServerFacts({ reads, version, sites, sitesLoaded, sitesFailed }) {
  const { system, dns, mail } = reads;
  const other = otherLogin(reads.logins, reads.sessions);
  const reading = system === undefined || !sitesLoaded;
  const facts = [
    system?.hostname && ["Sunucu adı", raw(system.hostname)],
    dns?.server_ip && ["IP adresi", raw(dns.server_ip)],
    version?.version && ["bektOS", <VersionFact key="v" version={version} />],
    Number.isFinite(system?.panel_uptime_seconds) && ["Panel çalışma süresi", uptimeText(system.panel_uptime_seconds)],
    sitesLoaded && !sitesFailed && ["Siteler", sites.length],
    mail?.installed && ["Posta kutuları", (mail.domains || []).reduce((n, d) => n + (d.boxes?.length || 0), 0)],
    other && ["Diğer son giriş", raw(when(other.at))],
    other?.ip && ["Giriş IP'si", raw(other.ip)],
  ].filter(Boolean);
  return <section className={card("bk-srv")} aria-label="Sunucu bilgisi">
    <Head icon={I.Server} tone="violet" title="Sunucu" />
    {facts.length ? <dl>{facts.map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl> : <p className="bk-card-empty">{reading ? "Okunuyor…" : "Sunucu bilgisi okunamadı."}</p>}
  </section>;
}

function Row({ item, onGo, refreshing }) {
  const text = useId(); // düğme adı genel ("Siteyi aç"); hangi satır olduğunu açıklaması söyler
  const Icon = I[item.icon] || I.Shield;
  const data = item.raw ? { "data-no-i18n": true } : {};
  return <li data-tone={item.tone}>
    <span className="bk-pi"><Icon size={16} /></span>
    <span className="bk-pt">
      <strong id={text}>{item.subject && <span data-no-i18n>{item.subject} </span>}{item.count != null && <span data-no-i18n>{item.count} </span>}<span>{item.message}</span></strong>
      {item.detail && <small {...data}>{item.detail}</small>}
    </span>
    <button type="button" className="ig-btn" aria-describedby={text} disabled={item.to.retry && refreshing} onClick={() => onGo(item.to)}>{item.action}</button>
  </li>;
}

// Yan paneldeki bölümler; boş olan gösterilmez.
function grouped(items) {
  const of = (...tones) => items.filter((i) => tones.includes(i.tone));
  return [["Sorunlar", of("neg", "warn")], ["Denetlenemeyen", of("off")], ["Bilgi", of("info")]].filter(([, list]) => list.length);
}

function Attention({ items, summary, onGo, onAll, refreshing, anchor }) {
  if (!items.length) return null;
  const more = SHOWN < items.length;
  return <section className={card("bk-attn")} ref={anchor} tabIndex={-1} aria-label="Dikkat isteyenler">
    <Head icon={I.Bell} tone="red" title="Dikkat isteyenler">
      {summary.problems > 0 && <Pill tone="neg">{summary.problems} <span>sorun</span></Pill>}
      {summary.failed > 0 && <Pill>{summary.failed} <span>denetim yapılamadı</span></Pill>}
    </Head>
    <ul>{items.slice(0, SHOWN).map((item) => <Row key={item.key} item={item} onGo={onGo} refreshing={refreshing} />)}</ul>
    {more && <button type="button" className="bk-all" onClick={onAll}><span>Tümünü gör</span> ({items.length})<I.ChevronRight size={14} /></button>}
  </section>;
}

// .bk-overview bir boyut kabıdır; bazı tarayıcılar içindeki sabit konumlu paneli ona göre yerleştirir.
// Bu yüzden panel onun dışında çizilir.
function AllAttention({ items, onGo, onClose, refreshing }) {
  return <Drawer title="Dikkat isteyenler" onClose={onClose}>
    <div className="bk-attn-all">{grouped(items).map(([label, list]) => <section key={label}>
      <h3><span>{label}</span> ({list.length})</h3>
      <ul>{list.map((item) => <Row key={item.key} item={item} onGo={onGo} refreshing={refreshing} />)}</ul>
    </section>)}</div>
  </Drawer>;
}

function ToolGrid({ tools, onOpen }) {
  return <>
    <h2 className="bk-tools-title">Tüm araçlar</h2>
    <nav className={card("bk-grid")} aria-label="Tüm araçlar">
      {toolGroups(tools).map(([group, list]) => <div className="bk-group" key={group}>
        <h3>{group}</h3>
        <ul>{list.map((tool) => <li key={tool.id}><button type="button" onClick={() => onOpen(tool.id)}>
          <IconBadge icon={tool.icon} tone={PAGE_VISUALS[tool.id]?.tone || "orange"} size="sm" /><span>{tool.label}</span>
        </button></li>)}</ul>
      </div>)}
    </nav>
  </>;
}

export default function Overview({ me, sites, sitesLoaded, sitesFailed, mon, certs, updates, services, version, tools,
  onNavigate, onSite, onSSL, onImport, onRefresh, refreshing }) {
  const admin = me.role === "admin";
  const [rev, setRev] = useState(0);
  const [showAll, setShowAll] = useState(false);
  const reads = useOverviewReads(rev);
  const list = useRef(null);
  const items = attention({ sites, sitesFailed, mon, certs, services, updates, uptime: reads.uptime, version: admin ? version : null });
  const loading = !sitesLoaded || [mon, certs, services, updates, reads.uptime].includes(undefined);
  const summary = attentionSummary(items, { loading });
  const refresh = () => { setRev((n) => n + 1); onRefresh(); };
  const go = (to) => {
    if (to.ssl) onSSL(to.ssl);
    else if (to.site) onSite(to.site);
    else if (to.retry) refresh();
    else onNavigate(to.page);
  };
  const jump = () => { list.current?.scrollIntoView({ block: "start" }); list.current?.focus({ preventScroll: true }); };
  const empty = sitesLoaded && !sitesFailed && !sites.length;

  return <><div className="bk-overview">
    <header className="bk-bar">
      <div className="bk-title">
        <h1 className="ig-title">Genel bakış</h1>
        {summary.problems || summary.failed ? <button type="button" className="bk-summary" onClick={jump}>
          {summary.problems > 0 && <>{summary.problems} <span>sorun var</span></>}
          {summary.problems > 0 && summary.failed > 0 && " · "}
          {summary.failed > 0 && <>{summary.failed} <span>denetim yapılamadı</span></>} ↓
        </button> : <span className="bk-summary">{summary.loading ? "Denetleniyor…" : mon?.alerts?.length ? "" : "Sorun görünmüyor"}</span>}
      </div>
      <div className="ig-actions">
        <button type="button" className="ig-btn" aria-label="Yenile" title="Yenile" onClick={refresh} disabled={refreshing}><I.Refresh size={17} /></button>
        {admin && <button type="button" className="ig-primary" onClick={() => onNavigate("newsite")}><I.Plus size={17} />Yeni site</button>}
      </div>
    </header>

    <Usage mon={mon} system={reads.system} onOpen={() => onNavigate("monitor")} />
    <div className="bk-state">
      <Services services={services} onOpen={() => onNavigate("server")} />
      <ServerFacts reads={reads} version={version} sites={sites} sitesLoaded={sitesLoaded} sitesFailed={sitesFailed} />
    </div>

    {empty && <section className={card("bk-first")}>
      <div><strong>Henüz site yok</strong>{admin && <span>Yeni bir site oluşturun veya mevcut sitenizi taşıyın.</span>}</div>
      {admin && <div className="ig-actions">
        <button type="button" className="ig-btn" onClick={onImport}><I.Download size={16} />Site taşı</button>
        <button type="button" className="ig-primary" onClick={() => onNavigate("newsite")}><I.Plus size={16} />Yeni site</button>
      </div>}
    </section>}

    <Attention items={items} summary={summary} onGo={go} onAll={() => setShowAll(true)} refreshing={refreshing} anchor={list} />
    {admin && sitesLoaded && !sitesFailed && <Checklist site={sites.find((s) => s.status !== "suspended")} certs={certs} onNavigate={onNavigate} onSite={onSite} />}

    <ToolGrid tools={admin ? [...tools, { id: "import", label: "Site taşı", icon: I.Download }] : tools}
      onOpen={(id) => id === "import" ? onImport() : onNavigate(id)} />
  </div>
  {showAll && <AllAttention items={items} refreshing={refreshing} onClose={() => setShowAll(false)} onGo={(to) => { setShowAll(false); go(to); }} />}
  </>;
}
