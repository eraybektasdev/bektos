"use client";
import { useState } from "react";
import { Card, KpiCard, PageHeader, Pill, Tabs, Icons as I } from "../components/ingot/shell/kit";
import "./overview.css";

const percent = (used, total) => total > 0 ? Math.min(100, Math.max(0, used / total * 100)) : null;
const number = (value, digits = 0) => Number.isFinite(value) ? value.toLocaleString("tr-TR", { maximumFractionDigits: digits }) : "—";
const size = (bytes) => Number.isFinite(bytes) ? number(bytes / 1073741824, 1) + " GB" : "—";
const kind = { wordpress: "WordPress", nextjs: "Next.js", node: "Node.js", static: "Statik site", php: "PHP uygulaması" };
const active = (s) => ["active", "running", "ok", "ready", "deployed"].includes(String(s.status).toLowerCase());

function Empty({ icon: Icon, title, children, action }) {
  return <div className="bk-overview-empty"><Icon size={25} /><h3>{title}</h3><p>{children}</p>{action}</div>;
}

function ResourceChart({ samples, resource }) {
  const get = (s) => resource === "cpu" ? s.cpu : resource === "memory" ? percent(s.mem_used, s.mem_total) : percent(s.disk_used, s.disk_total);
  const values = (samples || []).map((s) => ({ ts: s.ts, v: get(s) })).filter((s) => Number.isFinite(s.v) && Number.isFinite(s.ts)).sort((a, b) => a.ts - b.ts);
  if (values.length < 2) return <Empty icon={I.ActivityI} title="Henüz yeterli ölçüm yok">Kaynak grafiği, sunucudan ölçümler geldikçe burada görünür.</Empty>;
  const W = 640, H = 172, first = values[0].ts, span = values.at(-1).ts - first || 1;
  const points = values.map((s) => `${((s.ts - first) / span * W).toFixed(2)},${(H - Math.min(100, Math.max(0, s.v)) / 100 * H).toFixed(2)}`).join(" ");
  const time = (ts) => new Date(ts * 1000).toLocaleTimeString("tr-TR", { hour: "2-digit", minute: "2-digit" });
  return <div className="bk-resource-chart"><div className="bk-chart-scale">{[100, 75, 50, 25, 0].map((n) => <span key={n}>{n}%</span>)}</div><div className="bk-chart-plot"><svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" role="img" aria-label={resource === "cpu" ? "İşlemci kullanımı" : resource === "memory" ? "Bellek kullanımı" : "Disk kullanımı"}>
    {[0, 0.25, 0.5, 0.75, 1].map((n) => <line key={n} x1="0" x2={W} y1={n * H} y2={n * H} stroke="var(--ig-line)" strokeDasharray="3 4" />)}
    <polygon points={`0,${H} ${points} ${W},${H}`} fill="var(--ig-accent)" opacity="0.07" />
    <polyline points={points} fill="none" stroke="var(--ig-accent)" strokeWidth="2" vectorEffect="non-scaling-stroke" />
  </svg><div className="bk-chart-times"><span>{time(first)}</span><span>{time(first + span / 2)}</span><span>{time(values.at(-1).ts)}</span></div></div></div>;
}

export default function Overview({ me, sites, sitesLoaded, mon, hours, onHours, hm, services, onNavigate, onSite, onImport, onRefresh, refreshing }) {
  const [resource, setResource] = useState("cpu");
  const latest = mon?.latest;
  const memory = latest ? percent(latest.mem_used, latest.mem_total) : null;
  const disk = latest ? percent(latest.disk_used, latest.disk_total) : null;
  const enabled = sites.filter(active).length;
  const suspended = sites.filter((s) => s.status === "suspended").length;
  const certs = Array.isArray(hm?.ssl) ? hm.ssl : null;
  const badCerts = (certs || []).filter((c) => c.status === "expired" || c.status === "expiring" && !String(c.issuer || "").includes("Local"));
  const pending = Array.isArray(hm?.upd?.pending) ? hm.upd.pending.filter((p) => p.security) : null;
  const checks = [
    { label: "Disk kapasitesi", detail: disk == null ? "Ölçüm yok" : <>%{number(disk)} <span>dolu</span></>, tone: disk == null ? "neutral" : disk >= 95 ? "neg" : disk >= 85 ? "warn" : "pos", page: "monitor", icon: I.Database },
    { label: "Bellek kullanımı", detail: memory == null ? "Ölçüm yok" : <>%{number(memory)} <span>kullanım</span></>, tone: memory == null ? "neutral" : memory >= 92 ? "neg" : memory >= 85 ? "warn" : "pos", page: "monitor", icon: I.Gauge },
    { label: "SSL sertifikaları", detail: certs == null ? "Bilgi alınamadı" : !certs.length ? "Sertifika yok" : badCerts.length ? <>{badCerts.length} <span>sorunlu</span></> : "Geçerli", tone: certs?.length ? badCerts.length ? "warn" : "pos" : "neutral", page: "server", icon: I.Lock },
    { label: "Güvenlik güncellemeleri", detail: pending == null ? "Bilgi alınamadı" : pending.length ? <>{pending.length} <span>bekliyor</span></> : "Güncel", tone: pending == null ? "neutral" : pending.length ? "warn" : "pos", page: "server", icon: I.Shield },
  ];
  const issues = checks.filter((c) => c.tone === "warn" || c.tone === "neg").length;
  const full = checks.every((c) => c.tone !== "neutral");
  const audit = Array.isArray(hm?.audit) ? hm.audit : [];
  const quick = [
    ["Yeni site", "WordPress ve uygulamalar", I.Plus, () => onNavigate("newsite"), me.role !== "viewer"],
    ["Site taşı", "Yedekten içe aktar", I.Download, onImport, me.role === "admin"],
    ["E-posta", "Posta kutularını yönet", I.Mail, () => onNavigate("mail"), true],
    ["Alan adları", "DNS kayıtlarını yönet", I.Globe, () => onNavigate("dns"), true],
    ["Yedekleme", "Yedeklerini görüntüle", I.CloudServer, () => onNavigate("backup"), true],
    ["Güvenlik", "Taramaları görüntüle", I.Shield, () => onNavigate("security"), true],
  ].filter((q) => q[4]);
  return <div className="bk-overview">
    <PageHeader title="Genel bakış" sub={<><span data-no-i18n>{me.username}</span><span> · Sunucunuz ve siteleriniz, tek bakışta.</span></>} actions={<><button className="ig-btn" disabled={refreshing} onClick={onRefresh}><I.Refresh size={15} />{refreshing ? "Yenileniyor…" : "Yenile"}</button>{me.role !== "viewer" && <button className="ig-primary" onClick={() => onNavigate("newsite")}><I.Plus size={15} />Yeni site</button>}</>} />
    <div className="bk-overview-kpis">
      <KpiCard icon={I.Globe} label="Toplam site" value={sitesLoaded ? String(sites.length) : "—"} note={sitesLoaded ? <><span className="bk-status-dot" />{enabled} etkin{suspended ? <> · {suspended} <span>askıda</span></> : ""}</> : "Yükleniyor…"} />
      <KpiCard icon={I.ActivityI} label="İşlemci" value={latest ? number(latest.cpu, 1) : "—"} unit={latest ? "%" : undefined} meter={latest?.cpu} note={latest ? <><span>Ortalama yük</span> {number(latest.load1, 2)}</> : "Henüz ölçüm yok"} />
      <KpiCard icon={I.Gauge} label="Bellek" value={memory == null ? "—" : number(memory, 1)} unit={memory == null ? undefined : "%"} meter={memory} note={latest ? `${size(latest.mem_used)} / ${size(latest.mem_total)}` : "Henüz ölçüm yok"} />
      <KpiCard icon={I.Database} label="Depolama" value={disk == null ? "—" : number(disk, 1)} unit={disk == null ? undefined : "%"} meter={disk} note={latest ? `${size(latest.disk_used)} / ${size(latest.disk_total)}` : "Henüz ölçüm yok"} />
    </div>
    <div className="bk-overview-columns">
      <Card title="Kaynak kullanımı" sub="Sunucunun zaman içindeki kaynak tüketimi." action={<Tabs label="Zaman aralığı" value={String(hours)} onChange={(v) => onHours(Number(v))} items={[{ id: "1", label: "1 saat" }, { id: "24", label: "24 saat" }, { id: "168", label: "7 gün" }]} />}>
        <div className="bk-resource-toolbar"><Tabs label="Kaynak türü" value={resource} onChange={setResource} items={[{ id: "cpu", label: "İşlemci" }, { id: "memory", label: "Bellek" }, { id: "disk", label: "Disk" }]} /><span className="bk-resource-updated">{latest ? <><I.Clock size={13} />{new Date(latest.ts * 1000).toLocaleTimeString("tr-TR", { hour: "2-digit", minute: "2-digit" })}</> : <Pill>Ölçüm bekleniyor</Pill>}</span></div>
        <ResourceChart samples={mon?.samples} resource={resource} />
        <div className="bk-chart-caption"><span className="bk-chart-key" />{resource === "cpu" ? "İşlemci kullanımı" : resource === "memory" ? "Bellek kullanımı" : "Disk kullanımı"}<span>Son {hours === 168 ? "7 gün" : `${hours} saat`}</span></div>
      </Card>
      <Card title="Sistem durumu" action={<Pill tone={issues ? "warn" : full ? "pos" : "neutral"}>{issues ? <>{issues} <span>uyarı</span></> : full ? "İyi" : "Kısmi veri"}</Pill>}>
        <div className="bk-health-list">{checks.map((c) => <button key={c.label} className="bk-health-row" onClick={() => onNavigate(c.page)}><c.icon size={17} /><span>{c.label}</span><Pill tone={c.tone}>{c.detail}</Pill><I.ChevronRight size={14} /></button>)}</div>
        <div className="bk-health-footer"><span>{services?.length ? `${services.filter((s) => s.active).length} / ${services.length} servis çalışıyor` : "Servis bilgisi bekleniyor"}</span><button className="ig-ghost" onClick={() => onNavigate("server")}>Ayrıntılar<I.ChevronRight size={14} /></button></div>
      </Card>
    </div>
    <section className="bk-quick-section" aria-label="Hızlı işlemler"><h2>Hızlı işlemler</h2><div className="bk-quick-grid">{quick.map(([title, description, Icon, run]) => <button className="bk-quick-action" key={title} onClick={run}><Icon size={19} /><span><strong>{title}</strong><small>{description}</small></span><I.ChevronRight size={14} /></button>)}</div></section>
    <div className="bk-overview-columns bk-overview-bottom">
      <Card title="Siteleriniz" action={<button className="ig-ghost" onClick={() => onNavigate("sites")}>Tüm siteler<I.ChevronRight size={14} /></button>}>
        {!sitesLoaded ? <Empty icon={I.Clock} title="Siteler yükleniyor">Site bilgileriniz hazırlanıyor.</Empty> : sites.length === 0 ? <Empty icon={I.Globe} title="İlk siteniz için hazırsınız">WordPress, Node.js veya statik sitenizi birkaç adımda kurun.{me.role === "viewer" && " Site eklemek için yöneticinizle iletişime geçin."}</Empty> : <div className="bk-overview-sites">{sites.slice(0, 5).map((s) => <button key={s.id} onClick={() => onSite(s.id)} className="bk-overview-site"><span className="bk-site-icon"><I.Globe size={18} /></span><span className="bk-site-name"><strong data-no-i18n>{s.domain}</strong><small>{kind[s.kind] || s.kind}</small></span><Pill tone={active(s) ? "pos" : s.status === "suspended" ? "warn" : "neutral"}>{active(s) ? "Etkin" : s.status === "suspended" ? "Askıda" : s.status}</Pill><I.ChevronRight size={15} /></button>)}</div>}
        {sitesLoaded && !sites.length && me.role !== "viewer" && <div className="bk-empty-actions"><button className="ig-primary" onClick={() => onNavigate("newsite")}><I.Plus size={15} />Site oluştur</button><button className="ig-btn" onClick={onImport}>Site taşı</button></div>}
      </Card>
      <Card title="Son işlemler" action={<button className="ig-ghost" onClick={() => onNavigate("audit")}>Tümü<I.ChevronRight size={14} /></button>}>
        {!audit.length ? <Empty icon={I.Clock} title={hm ? "Henüz işlem yok" : "İşlemler yükleniyor"}>Paneldeki son işlemler burada listelenir.</Empty> : <ol className="bk-activity">{audit.slice(0, 4).map((a) => <li key={a.id}><span className="bk-activity-icon"><I.Check size={13} /></span><div><strong data-no-i18n>{a.actor}</strong><span className="bk-activity-action">{({ setup: "Panel kurulumu", login: "Panele giriş", logout: "Oturum kapatıldı" })[a.action] || a.action}</span><p data-no-i18n>{a.detail}</p></div><time dateTime={a.at} title={new Date(a.at).toLocaleString("tr-TR")}>{new Date(a.at).toLocaleTimeString("tr-TR", { hour: "2-digit", minute: "2-digit" })}</time></li>)}</ol>}
      </Card>
    </div>
  </div>;
}
