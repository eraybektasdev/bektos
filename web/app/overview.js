"use client";
import { useState } from "react";
import { Pill, Icons as I } from "../components/ingot/shell/kit";
import Checklist from "./checklist";
import { resourceUsage, summarize } from "./overview-data.mjs";
import "./overview.css";

const kinds = {
  wordpress: ["WordPress", I.Layers], nextjs: ["Next.js", I.Package],
  node: ["Node.js", I.Server], static: ["Statik site", I.Globe], php: ["PHP uygulaması", I.Database],
};
const pageSize = 5;

function Notices({ tasks, onNavigate, onSSL }) {
  const [expanded, setExpanded] = useState(false);
  if (!tasks.length) return null;
  return <section className="bk-notices" aria-label="Uyarılar">
    {(expanded ? tasks : tasks.slice(0, 1)).map(task => {
      const Icon = task.domain ? I.Certificate : I.Shield;
      return <button key={task.domain || task.message} data-tone={task.tone}
        onClick={() => task.domain ? onSSL(task.domain) : onNavigate(task.page)}>
        <Icon size={20} />
        <span>{task.domain && <strong data-no-i18n>{task.domain}</strong>} <span>{task.message}</span>
          {task.detail != null && <strong data-no-i18n> · {task.detail}</strong>}</span>
        <b>İncele <I.ChevronRight size={15} /></b>
      </button>;
    })}
    {tasks.length > 1 && <button className="ig-ghost" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
      {expanded ? "Daha az göster" : "Tüm uyarılar"} ({tasks.length}) <I.ChevronDown size={14} />
    </button>}
  </section>;
}

function SiteRow({ row: { site, status, ssl }, onSite, onFiles, onSSL, checking }) {
  const [kind, Icon] = kinds[site.kind] || [site.kind, I.Globe];
  const CertIcon = ssl.tone === "pos" ? I.Lock : ssl.tone === "warn" ? I.Clock : I.Certificate;
  const shortcuts = ["wordpress", "static", "nextjs", "node"].includes(site.kind);
  return <li className="bk-site-row" aria-label={site.domain}>
    <button className="bk-domain" onClick={() => onSite(site.id)}>
      <span className="bk-kind" data-kind={site.kind}><Icon size={19} /></span>
      <span><strong data-no-i18n>{site.domain}</strong><small>{kind}</small></span>
    </button>
    <span className="bk-state"><Pill tone={status.tone}>{status.label}</Pill></span>
    <button className="bk-cert" data-tone={ssl.tone} onClick={() => onSSL(site.domain)}>
      <CertIcon size={15} /><span className="bk-mobile-ssl">SSL</span>{checking ? "Kontrol ediliyor" : ssl.label}
    </button>
    <div className="bk-site-actions" role="group" aria-label={site.domain}>
      {shortcuts && <>
        <button className="ig-ghost" onClick={() => onFiles(site)}><I.Folder size={16} />Dosyalar</button>
        <button className="ig-ghost" onClick={() => onSite(site.id, "backups")}><I.FileShield size={16} />Yedekler</button>
      </>}
      <button className="ig-btn" onClick={() => onSite(site.id)}>Yönet <I.ChevronRight size={14} /></button>
    </div>
  </li>;
}

function SiteList({ rows, sitesLoaded, sitesFailed, onRefresh, refreshing, admin, ...actions }) {
  const [query, setQuery] = useState("");
  const [limit, setLimit] = useState(pageSize);
  const term = query.trim().toLowerCase();
  const filtered = term ? rows.filter(({ site }) => site.domain.toLowerCase().includes(term)) : rows;
  return <section className="ig-card bk-sites">
    <div className="bk-bar">
      <h2>Sitelerim {sitesLoaded && !sitesFailed && <span>{rows.length}</span>}</h2>
      {rows.length > 0 && <label className="bk-search"><I.Search size={16} />
        <input type="search" aria-label="Site ara" placeholder="Site ara…" value={query}
          onChange={e => { setQuery(e.target.value); setLimit(pageSize); }} />
      </label>}
    </div>
    {sitesFailed && <div className="bk-empty" role="status">
      {rows.length ? "Liste güncellenemedi. Önceki veriler gösteriliyor." : "Siteler yüklenemedi."}
      <button className="ig-btn" disabled={refreshing} onClick={onRefresh}>Tekrar dene</button>
    </div>}
    {!sitesLoaded ? <div className="bk-empty">Siteler yükleniyor…</div>
      : !rows.length ? !sitesFailed && <div className="bk-empty"><I.Globe size={26} />
        <strong>Henüz site yok</strong>{admin && <span>Yeni bir site oluşturun veya mevcut sitenizi taşıyın.</span>}</div>
      : !filtered.length ? <div className="bk-empty" role="status">Eşleşen site yok.
        <button className="ig-btn" onClick={() => setQuery("")}>Aramayı temizle</button></div>
      : <>
        <div className="bk-site-row bk-site-head" aria-hidden="true">
          <span>Alan adı</span><span>Durum</span><span>SSL</span><span>İşlemler</span>
        </div>
        <ul>{filtered.slice(0, limit).map(row => <SiteRow key={row.site.id} row={row} {...actions} />)}</ul>
        {filtered.length > pageSize && <div className="bk-more">
          <span>{Math.min(limit, filtered.length)} / {filtered.length}</span>
          <button className="ig-ghost" onClick={() => setLimit(limit < filtered.length ? limit + pageSize : pageSize)}>
            {limit < filtered.length ? "Daha fazla göster" : "Daha az göster"} <I.ChevronDown size={15} />
          </button>
        </div>}
      </>}
  </section>;
}

function Resources({ sample, services, onNavigate }) {
  const usage = resourceUsage(sample, Date.now() / 1000);
  const running = services?.filter(s => s.active === true).length;
  const meters = [["İşlemci", usage?.cpu], ["Bellek", usage?.memory], ["Disk", usage?.disk]];
  return <section className="ig-card bk-resources">
    <div className="bk-bar"><h2>Sunucu durumu</h2>
      <button className="ig-ghost" onClick={() => onNavigate("monitor")}><I.ActivityI size={16} />İzleme<I.ChevronRight size={14} /></button>
    </div>
    <div className="bk-usage">
      {meters.map(([label, value]) => (
        <div key={label}><span>{label}</span><strong>{value == null ? "Ölçüm yok" : "%" + Math.round(value)}</strong>
          <div className="ig-meter"><span style={{ width: Math.min(100, Math.max(0, value || 0)) + "%" }} /></div>
        </div>
      ))}
      <button onClick={() => onNavigate("server")}><I.Server size={20} />
        <span>Servisler<strong>{services?.length ? <>{running} / {services.length} <span>çalışıyor</span></> : "Bilgi yok"}</strong></span>
        <I.ChevronRight size={16} />
      </button>
    </div>
  </section>;
}

export default function Overview({ me, sites, sitesLoaded, sitesFailed, mon, certs, updates, services, version,
  onNavigate, onSite, onFiles, onSSL, onImport, onRefresh, refreshing }) {
  const admin = me.role === "admin";
  const { tasks, rows } = summarize(sites, certs, services, updates, admin ? version : null);
  return <div className="bk-overview">
    <header className="bk-bar">
      <h1 className="ig-title">Genel bakış</h1>
      <div className="ig-actions">
        <button className="ig-btn" aria-label="Yenile" title="Yenile" onClick={onRefresh} disabled={refreshing}><I.Refresh size={17} /></button>
        {admin && <button className="ig-primary" onClick={() => onNavigate("newsite")}><I.Plus size={17} />Yeni site</button>}
      </div>
    </header>
    <Notices tasks={tasks} onNavigate={onNavigate} onSSL={onSSL} />
    {admin && sitesLoaded && !sitesFailed && <Checklist site={sites.find(s => s.status !== "suspended")} certs={certs} onNavigate={onNavigate} onSite={onSite} />}
    <SiteList rows={rows} sitesLoaded={sitesLoaded} sitesFailed={sitesFailed} admin={admin}
      checking={certs === undefined} onRefresh={onRefresh} refreshing={refreshing} onFiles={onFiles} onSite={onSite} onSSL={onSSL} />
    <Resources sample={mon?.latest} services={services} onNavigate={onNavigate} />
    <nav className="bk-links" aria-label="Hızlı işlemler">
      {admin && <button className="ig-ghost" onClick={onImport}><I.Download size={16} />Site taşı</button>}
      <button className="ig-ghost" onClick={() => onNavigate("mail")}><I.Mail size={16} />E-posta</button>
      <button className="ig-ghost" onClick={() => onNavigate("dns")}><I.Globe size={16} />DNS</button>
      <button className="ig-ghost" onClick={() => onNavigate("audit")}><I.Clock size={16} />Son işlemler</button>
    </nav>
  </div>;
}
