"use client";
import { confirmDialog } from "./dialogs";
import { useEffect, useRef, useState } from "react";
import { freshFor } from "./fresh.mjs";
import { Tabs, IconBadge, Icons as I } from "../components/ingot/shell/kit";
import SitePhpSettings from "./php-settings";
import { subjectVisual } from "../components/ingot/shell/visuals";
import { DNS_STATUS } from "./screens/shared";
import { SiteScanPanel } from "./screens/scan_report";
import { openRedirectsFor } from "./screens/redirects";
import { openIpBlockFor } from "./screens/ipblock";
import { openDbToolsFor } from "./screens/db_tools";
import { openWpToolkitFor } from "./screens/wp_toolkit";
import { openSftpAccountsFor } from "./screens/sftp_accounts";
import { HostsPanel } from "./screens/hosts";

const KB = (n) => (n >= 1048576 ? (n / 1048576).toFixed(1) + " GB" : n >= 1024 ? Math.round(n / 1024) + " MB" : n + " KB");
const when = (v) => new Date(v).toLocaleString("tr-TR");

// Site yönetim ekranı: üstte özet, altta sekmeler. Her kutu mevcut bir işlemi (çekmece/pencere) açar.
export default function SitePage({ ui, api, site, h, onBack, canEdit, canScan = true, busy, bkRev = 0, tab: tabProp, onTab }) {
  const { Card, PageHeader, Btn, Note, Pill, FieldRow, Switch, Txt } = ui;
  const susp = site.status === "suspended";
  const statusLabel = ({ active: "Etkin", running: "Çalışıyor", ready: "Hazır", deployed: "Yayında", suspended: "Askıda" })[site.status] || site.status;
  const wp = site.kind === "wordpress", app = site.kind === "nextjs" || site.kind === "node";
  // Katalogdan kurulan "php" türünde panel yedeği, dosya yöneticisi, zamanlı görevler, kaynak sınırları ve askıya alma yok
  // (API bu türü reddeder; bkz. docs/uygulama-katalogu.md): bu kutucuklar hiç gösterilmez.
  const phpApp = site.kind === "php";
  const [tabLocal, setTabLocal] = useState("overview");
  const [d, setD] = useState({});
  // Site değişince bileşen yeniden bağlanmaz: önceki sitenin gecikmiş yanıtları yeni sitenin durumunu ezmesin.
  const idRef = useRef(site.id); idRef.current = site.id;
  const fresh = (fn) => freshFor(() => idRef.current, site.id, fn);
  const load = () => {
    const g = (p) => api(p).catch(() => null);
    const jobs = [g("/system/usage"), g("/ssl"), phpApp ? Promise.resolve([]) : g("/sites/" + site.id + "/backups")];
    if (wp) jobs.push(g("/sites/" + site.id + "/wp"), g("/sites/" + site.id + "/php"));
    Promise.all(jobs).then(fresh(([us, ssl, bk, wpi, php]) => setD({
      usage: ((us && us.sites) || []).find((x) => x.domain === site.domain), cert: (Array.isArray(ssl) ? ssl : []).find((x) => x.domain === site.domain), backups: Array.isArray(bk) ? bk : [], wp: wpi, wpErr: wp && !wpi, php,
    })));
  };
  const [al, setAl] = useState(null); const [alNew, setAlNew] = useState("");
  const loadAl = () => api("/sites/" + site.id + "/domains").then(fresh((r) => setAl(r.aliases || []))).catch(fresh(() => setAl([])));
  const alAdd = () => h.run("Yönlendirme ekleniyor…", async () => { const r = await api("/sites/" + site.id + "/domains", "POST", { alias: alNew.trim().toLowerCase() }); fresh(() => { setAl(r.aliases || []); setAlNew(""); })(); h.ok((r.steps || []).join(" · ")); });
  const alDel = async (a) => (await confirmDialog(a + " yönlendirmesi kaldırılsın mı?", { danger: true, okLabel: "Kaldır" })) && h.run("Kaldırılıyor…", async () => { const r = await api("/sites/" + site.id + "/domains", "DELETE", { alias: a }); fresh(() => setAl(r.aliases || []))(); });
  const [dc, setDc] = useState(null); // GET /sites/{id}/dns-check | { error }
  const loadDc = () => { const id = site.id; setDc(null); api("/sites/" + id + "/dns-check").then((r) => setDc({ id, ...r })).catch((e) => setDc({ id, error: e.message || "hata" })); };
  const [lg, setLg] = useState(null);
  const loadLg = () => { setLg(null); api("/sites/" + site.id + "/logs/site").then(fresh(setLg)).catch(fresh(() => setLg({ access_enabled: false, access: [] }))); };
  const [sw, setSw] = useState(null);
  const loadSw = () => { if (wp) api("/sites/" + site.id + "/wp/settings").then(fresh(setSw)).catch(() => {}); };
  // Üst bileşen yedek listesini değiştirince (aktarım, klon, geri yükleme, silme) bu sayfanın listesi de yenilenir.
  useEffect(() => { if (!bkRev || phpApp) return; api("/sites/" + site.id + "/backups").then(fresh((bk) => setD((o) => ({ ...o, backups: Array.isArray(bk) ? bk : o.backups })))).catch(() => {}); }, [bkRev]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { setD({}); setSw(null); setAl(null); setDc(null); load(); loadSw(); loadAl(); loadDc(); }, [site.id]); // eslint-disable-line react-hooks/exhaustive-deps

  const url = "https://" + site.domain;
  const wpLogin = () => { const w = window.open("", "_blank"); h.run("WordPress girişi hazırlanıyor…", async () => { try { const r = await api("/sites/" + site.id + "/wp/login", "POST", {}); if (w) w.location.href = r.url; else window.location.href = r.url; } catch (e) { if (w) w.close(); throw e; } }); };
  const setting = (name, value) => h.run("Uygulanıyor…", async () => { const r = await api("/sites/" + site.id + "/wp/setting", "POST", { name, value }); h.ok((r.steps || []).join(" · ")); loadSw(); });
  const item = async (kind, action, slug, ask) => { if (ask && !(await confirmDialog(ask))) return; h.run("Uygulanıyor…", async () => { const r = await api("/sites/" + site.id + "/wp/" + kind, "POST", { action, slug }); h.ok((r.steps || []).join(" · ")); load(); }); };
  const upd = d.wp ? (d.wp.core_update ? 1 : 0) + (d.wp.plugins || []).filter((p) => p.update_version).length + (d.wp.themes || []).filter((p) => p.update_version).length : 0;
  const lastBk = (d.backups || [])[0];

  const Tile = ({ title, desc, label, onClick, tone, hidden, keep }) => {
    if (hidden) return null;
    const v = subjectVisual(title);
    return <button type="button" className="bk-tool" data-accent={tone === "danger" ? "red" : v.tone} disabled={!!busy || (susp && !keep)} onClick={onClick}><IconBadge icon={v.icon} tone={tone === "danger" ? "red" : v.tone} /><span><strong>{title}</strong><small>{desc}</small><span className="bk-tool-label">{label}</span></span><I.ChevronRight size={15} /></button>;
  };

  const tabs = [{ id: "overview", label: "Genel", icon: I.LayoutDashboard }, ...(wp ? [{ id: "wp", label: "WordPress", icon: I.Layers, count: upd || undefined }] : []), ...(app ? [{ id: "app", label: "Uygulama" }] : []),
    ...(wp ? [{ id: "php", label: "PHP ayarları", icon: I.Hammer }] : []), { id: "domains", label: "Alan adları", icon: I.Globe }, { id: "logs", label: "Günlükler", icon: I.FileText }, { id: "data", label: "Dosya ve veri", icon: I.Folder }, ...(phpApp ? [] : [{ id: "backups", label: "Yedekler", icon: I.CloudServer, count: (d.backups || []).length || undefined }]), { id: "security", label: "Güvenlik", icon: I.Shield }, { id: "advanced", label: "Gelişmiş", icon: I.Settings }];
  // Sekme adreste tutulur (#/site/12/domains); bu site türünde olmayan bir sekme adı "Genel"e düşer.
  const tab = tabs.some((t) => t.id === (tabProp || tabLocal)) ? (tabProp || tabLocal) : "overview";
  const setTab = onTab || setTabLocal;
  useEffect(() => { if (tab === "logs") loadLg(); }, [tab, site.id]); // eslint-disable-line react-hooks/exhaustive-deps

  const dcOk = dc && dc.id === site.id ? dc : null;
  const dnsPill = (row) => { const [tone, label, tip] = DNS_STATUS[row.status] || ["", row.status, ""]; return <span title={row.note || tip}><Pill tone={tone || "neutral"}>{label}</Pill></span>; };
  const dnsMain = dcOk && !dcOk.error ? dnsPill({ status: dcOk.status }) : dcOk ? <span title={dcOk.error}><Pill>DNS denetlenemedi</Pill></span> : null;
  const certPill = d.cert ? <Pill tone={d.cert.status === "ok" ? "pos" : d.cert.status === "pending" ? "neutral" : "neg"}>{d.cert.status === "ok" ? "SSL geçerli · " + d.cert.days_left + " gün" : d.cert.status === "pending" ? "SSL bekliyor" : "SSL sorunlu"}</Pill> : null;

  return <div className="bk-site-page bk-stack">
    <PageHeader title={site.domain} sub={[{ wordpress: "WordPress", nextjs: "Next.js", node: "Node.js", static: "Statik site", php: "PHP uygulaması" }[site.kind] || site.kind, d.php && "PHP " + d.php.version, d.wp && "WordPress " + d.wp.core, statusLabel].filter(Boolean).join(" · ")}
      actions={<div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}><Btn onClick={onBack}>← Siteler</Btn><a className="ig-btn" href={url} target="_blank" rel="noreferrer">Siteyi aç</a>
        {wp && <Btn kind="primary" disabled={!!busy} onClick={wpLogin}>WordPress paneline gir</Btn>}</div>} />
    {susp && <Note>Bu site askıda: ziyaretçiler 503 görür; zamanlı görevler ve yedekler durdu. Değiştirmek için önce Gelişmiş sekmesinden geri açın.</Note>}
    <div style={{ marginBottom: 12 }}><Tabs label="Site bölümleri" value={tab} onChange={setTab} items={tabs} /></div>

    {tab === "overview" && <>
      <div className="bk-form">
        <Card title="Durum"><div style={{ display: "flex", gap: 6, flexWrap: "wrap" }}><Pill tone={site.status === "active" ? "pos" : susp ? "warn" : "neutral"}>{statusLabel}</Pill>{certPill}{dnsMain}</div></Card>
        <Card title="Disk"><div style={{ fontSize: 24, fontWeight: 600 }}>{d.usage ? KB(d.usage.disk_kb) : "–"}</div><Note>{d.usage ? "yedekler: " + KB(d.usage.backup_kb) : "ölçüm yok"}</Note></Card>
        <Card title="Bellek / işlemci"><div style={{ fontSize: 24, fontWeight: 600 }}>{d.usage ? KB(d.usage.rss_kb) : "–"}</div><Note>{d.usage ? "%" + d.usage.cpu.toFixed(1) + " işlemci · " + d.usage.procs + " süreç" : "ölçüm yok"}</Note></Card>
        {!phpApp && <Card title="Son yedek"><div style={{ fontSize: 16, fontWeight: 600 }}>{lastBk ? when(lastBk.created_at) : "Yok"}</div><Note>{lastBk ? KB(lastBk.size / 1024) : "henüz yedek alınmadı"}</Note></Card>}
      </div>
      {wp && d.wp && <Card title="WordPress" action={upd ? <Pill tone="warn">{upd} güncelleme var</Pill> : <Pill tone="pos">güncel</Pill>}>
        <FieldRow label="Sürüm" value={d.wp.core + (d.wp.core_update ? "  →  " + d.wp.core_update + " mevcut" : "")} />
        <FieldRow label="Eklenti / tema" value={(d.wp.plugins || []).length + " eklenti · " + (d.wp.themes || []).length + " tema"} />
        {d.php && <FieldRow label="PHP" value={"PHP " + d.php.version + " · bellek " + (d.php.settings.memory_limit || d.php.defaults.memory_limit) + " · yükleme " + (d.php.settings.upload_max_filesize || d.php.defaults.upload_max_filesize)} />}
        {((d.wp.core_modified || []).length > 0 || (d.wp.uploads_php || []).length > 0) && <div className="bk-banner" data-tone="neg" style={{ marginTop: 8 }}><span>Şüpheli dosyalar var: {(d.wp.core_modified || []).length} değişmiş çekirdek dosyası, {(d.wp.uploads_php || []).length} yüklemelerde PHP dosyası. Güvenlik sekmesinden tarayın.</span></div>}
      </Card>}
      <div className="bk-site-tools">
        <Card title="Dosyalar ve veritabanları" icon={I.Folder} tone="blue"><div className="bk-tool-grid">
          <Tile hidden={phpApp} title="Dosya yöneticisi" desc="Dosyalarınızı görüntüleyin ve düzenleyin." label="Dosyaları aç" onClick={() => h.files(site)} />
          <Tile hidden={!wp} title="Veritabanları" desc="Tablolar, bakım ve ek veritabanları." label="Veritabanını yönet" onClick={() => h.db(site)} />
          <Tile title="SFTP erişimi" desc="Dosya aktarımı için bağlantı bilgileri." label="Bağlantıyı yönet" onClick={() => h.sftp(site)} />
          <Tile hidden={phpApp} title="Yedekler" desc="Yedek alın veya eski bir sürüme dönün." label="Yedekleri aç" onClick={() => setTab("backups")} />
        </div></Card>
        <Card title="Geliştirme araçları" icon={I.Hammer} tone="violet"><div className="bk-tool-grid">
          <Tile hidden={!wp} title="PHP ayarları" desc={d.php ? "Etkin sürüm: PHP " + d.php.version : "Sürüm, bellek ve yükleme sınırları."} label="PHP ayarlarını aç" onClick={() => setTab("php")} />
          <Tile hidden={!wp} title="WordPress" desc="Çekirdek, eklenti ve temaları yönetin." label="WordPress'i yönet" onClick={() => setTab("wp")} />
          <Tile hidden={site.kind === "static" || phpApp} title="Zamanlı görevler" desc="Otomatik çalışacak görevler oluşturun." label="Görevleri yönet" onClick={() => h.cron(site)} />
          <Tile title="Günlükler" desc="Erişim ve uygulama kayıtlarını inceleyin." label="Günlükleri aç" onClick={() => setTab("logs")} />
          <Tile hidden={!app} title="Git dağıtımı" desc="Depodan yeni sürümü yayınlayın." label="Yayınla" onClick={() => h.deploy(site)} />
          <Tile hidden={!wp} title="Önbellek (Redis)" desc="WordPress nesne önbelleğini yönetin." label="Önbelleği yönet" onClick={() => h.cache(site)} />
        </div></Card>
        <Card title="Güvenlik ve alan adları" icon={I.Shield} tone="red"><div className="bk-tool-grid">
          <Tile keep title="Alan adları ve SSL" desc="Adresler, DNS ve sertifika durumu." label="Alan adlarını aç" onClick={() => setTab("domains")} />
          <Tile title="Güvenlik taraması" desc="Zafiyetleri ve şüpheli dosyaları kontrol edin." label="Güvenliği aç" onClick={() => setTab("security")} />
          <Tile keep title="IP engeli ve hotlink" desc="Siteye erişimi ve dosya kullanımını yönetin." label="Korumayı aç" onClick={() => { openIpBlockFor(site.id); h.goto("ipblock"); }} />
        </div></Card>
      </div>
    </>}

    {tab === "php" && wp && <SitePhpSettings ui={ui} api={api} site={site} run={h.run} canWrite={canScan} onSaved={load} onBack={() => setTab("overview")} />}

    {tab === "wp" && wp && <>
      <Card title="Sürümler" action={!d.wp ? null : upd ? <Btn kind="primary" disabled={!!busy} onClick={() => h.updateWP(site)}>Hepsini güncelle ({upd})</Btn> : <Pill tone="pos">her şey güncel</Pill>}>
        {!d.wp && <Note>{d.wpErr ? "WordPress bilgisi alınamadı (sunucu ajanına ulaşılamıyor olabilir). Sayfayı yenileyin." : "WordPress bilgisi okunuyor…"}</Note>}
        {d.wp && <>
          <FieldRow label="WordPress çekirdeği" value={d.wp.core + (d.wp.core_update ? "  →  " + d.wp.core_update : "")} />
          {d.php && <FieldRow label="PHP sürümü" value={"PHP " + d.php.version + "  (kurulu: " + d.php.installed.join(", ") + ")"} />}
        </>}
        <Tile title="PHP sürümü ve limitleri" desc="Sürüm değiştirin, bellek / yükleme / çalışma süresi sınırlarını ayarlayın. Site yanıt vermezse otomatik geri alınır." label="PHP ayarları" onClick={() => h.php(site)} />
      </Card>
      {d.wp && <Card title={"Eklentiler (" + (d.wp.plugins || []).length + ")"}>
        {(d.wp.plugins || []).length === 0 && <Note>Eklenti yok.</Note>}
        {(d.wp.plugins || []).map((p) => <div className="ig-list-row" key={p.slug} style={{ flexWrap: "wrap" }}><span className="ig-strong" style={{ flex: 1, minWidth: 140 }}>{p.slug}</span><span>{p.version}</span>{p.update_version && <Pill tone="warn">→ {p.update_version}</Pill>}<Pill tone={p.status === "active" ? "pos" : "neutral"}>{p.status === "active" ? "etkin" : p.status === "inactive" ? "pasif" : p.status}</Pill>
          {p.status === "active" ? <Btn disabled={!!busy} onClick={() => item("plugin", "deactivate", p.slug, p.slug + " pasifleştirilsin mi?")}>Pasifleştir</Btn> : <Btn disabled={!!busy} onClick={() => item("plugin", "activate", p.slug)}>Etkinleştir</Btn>}
          {p.update_version && <Btn disabled={!!busy} onClick={() => item("plugin", "update", p.slug, p.slug + " güncellensin mi? Önce Yedekler sekmesinden yedek almanız önerilir.")}>Güncelle</Btn>}
          <Btn disabled={!!busy} onClick={() => item("plugin", "delete", p.slug, p.slug + " eklentisi kalıcı olarak silinsin mi?")}>Sil</Btn></div>)}
      </Card>}
      {d.wp && <Card title={"Temalar (" + (d.wp.themes || []).length + ")"}>
        {(d.wp.themes || []).map((p) => <div className="ig-list-row" key={p.slug} style={{ flexWrap: "wrap" }}><span className="ig-strong" style={{ flex: 1, minWidth: 140 }}>{p.slug}</span><span>{p.version}</span>{p.update_version && <Pill tone="warn">→ {p.update_version}</Pill>}<Pill tone={p.status === "active" ? "pos" : "neutral"}>{p.status === "active" ? "etkin" : "pasif"}</Pill>
          {p.status !== "active" && <Btn disabled={!!busy} onClick={() => item("theme", "activate", p.slug, p.slug + " teması etkinleştirilsin mi? Sitenin görünümü değişir.")}>Etkinleştir</Btn>}
          {p.update_version && <Btn disabled={!!busy} onClick={() => item("theme", "update", p.slug, p.slug + " güncellensin mi?")}>Güncelle</Btn>}
          {p.status !== "active" && <Btn disabled={!!busy} onClick={() => item("theme", "delete", p.slug, p.slug + " teması silinsin mi?")}>Sil</Btn>}</div>)}
      </Card>}
      <Card title="Site ayarları" sub="WordPress'in sık kullanılan anahtarları. Değişiklik hemen uygulanır.">
        {!sw && <Note>Okunuyor…</Note>}
        {sw && <>
          <div className="ig-list-row"><div style={{ flex: 1 }}><span className="ig-strong">Bakım modu</span><Note>Ziyaretçilere “bakımdayız” sayfası (503) gösterilir; yönetici girişi çalışmaya devam eder.</Note></div><Switch on={sw.maintenance} onChange={(v) => setting("maintenance", v)} label="Bakım modu" /></div>
          <div className="ig-list-row"><div style={{ flex: 1 }}><span className="ig-strong">Arama motorlarında görünsün</span><Note>Kapatırsanız Google gibi arama motorlarından gizlenir (test siteleri için).</Note></div><Switch on={sw.search_visible} onChange={(v) => setting("search_visible", v)} label="Arama motorlarında görünsün" /></div>
          <div className="ig-list-row"><div style={{ flex: 1 }}><span className="ig-strong">Hata ayıklama (debug)</span><Note>Hatalar ziyaretçilere gösterilmez, wp-content/debug.log dosyasına yazılır. İşiniz bitince kapatın.</Note></div><Switch on={sw.debug} onChange={(v) => setting("debug", v)} label="Hata ayıklama" /></div>
        </>}
      </Card>
      <Card title="Araçlar">
        <Tile title="Önbellek (Redis)" desc="Nesne önbelleğiyle sayfaları hızlandırın." label="Aç" onClick={() => h.cache(site)} />
        <Tile title="Klonla / test sitesi" desc="Canlı siteden ya da bir yedekten yeni bir alan adına kopya." label="Klonla" onClick={() => h.clone(site)} />
        <Tile title="Canlıya aktar" desc="Test sitesindeki kodu ve/veya veritabanını canlıya taşıyın (önce hedefin yedeği alınır)." label="Aktar" onClick={() => h.push(site)} />
        <Tile keep title="WordPress Toolkit" desc="Otomatik güncelleme politikası, wordpress.org'dan eklenti/tema kurma, WordPress kullanıcıları (parola sıfırlama, rol) ve arama-değiştirme." label="Aç" onClick={() => { openWpToolkitFor(site.id); h.goto("wp_toolkit"); }} />
      </Card>
    </>}

    {tab === "app" && app && <Card title="Uygulama">
      <Tile title="Yeniden yayınla" desc="Depodan çeker, derler, yeni sürüme geçer." label="Yayınla" onClick={() => h.deploy(site)} />
      <Tile title="Günlük" desc="Uygulamanın son çıktıları." label="Günlüğü aç" onClick={() => h.logs(site)} />
      <Tile title="Git webhook" desc="Her push'ta otomatik yayın." label="Ayarla" onClick={() => h.hook(site)} />
    </Card>}

    {tab === "domains" && <>
      <Card title="Ana adres" sub="Sitenin yayın adresi. www ile gelenler otomatik olarak buna yönlenir.">
        <div className="ig-list-row"><a href={url} target="_blank" rel="noreferrer" className="ig-strong" style={{ flex: 1 }}>{site.domain}</a>{certPill}{dnsMain}</div>
        {dcOk && !dcOk.error && (dcOk.rows || []).filter((x) => x.role === "www").map((x) => <div className="ig-list-row" key={x.domain}><span style={{ flex: 1 }}>{x.domain}</span>{dnsPill(x)}</div>)}
        {dcOk && !dcOk.error && DNS_STATUS[dcOk.status] && dcOk.status !== "ok" && <Note>{DNS_STATUS[dcOk.status][2]}{dcOk.server_ip ? " Sunucu IP adresi: " + dcOk.server_ip + "." : ""}</Note>}
        {dcOk && dcOk.error && <Note>DNS denetlenemedi: {dcOk.error}</Note>}
        <div style={{ marginTop: 8 }}><Btn disabled={!!busy} onClick={loadDc}>DNS'i yeniden denetle</Btn></div>
      </Card>
      <Card title="Yönlendirilen alan adları" sub="Başka alan adlarını bu siteye kalıcı (301) yönlendirin; yol ve parametreler korunur. Eski alan adınız ya da yazım varyantları için kullanın. Alan adının A kaydı bu sunucuya yönlenmeli; SSL otomatik alınır.">
        {al && al.length === 0 && <Note>Henüz yönlendirme yok.</Note>}
        {(al || []).map((a) => <div className="ig-list-row" key={a.alias}><span className="ig-strong" style={{ flex: 1 }}>{a.alias}</span><span>→ {a.to}</span>{dcOk && !dcOk.error && (dcOk.rows || []).filter((x) => x.domain === a.alias).map((x) => <span key="dns">{dnsPill(x)}</span>)}{canEdit && <Btn disabled={!!busy} onClick={() => alDel(a.alias)}>Kaldır</Btn>}</div>)}
        {canEdit && <div style={{ display: "flex", gap: 8, marginTop: 10 }}><div style={{ flex: 1 }}><Txt v={alNew} set={setAlNew} placeholder="eski-adres.com" /></div><Btn kind="primary" disabled={!!busy || alNew.trim().length < 4} onClick={alAdd}>Yönlendir</Btn></div>}
      </Card>
      <Card title="Alt alan adları, park ve ek alan adları" sub="Alt alan adı (blog.ornek.com), park alan adı (aynı içeriği gösterir) ve ek alan adı (ayrı belge köküyle). SSL otomatik alınır; Cloudflare bağlıysa DNS kayıtları da eklenir.">
        <HostsPanel ui={ui} api={api} site={site} canWrite={canScan} admin={canEdit} />
      </Card>
    </>}

    {tab === "logs" && <>
      <Card title="Son istekler" sub="Bu siteye gelen son 200 istek (en yenisi üstte): zaman, durum kodu, yöntem, adres, IP, boyut." action={<Btn disabled={!!busy} onClick={loadLg}>Yenile</Btn>}>
        {!lg && <Note>Okunuyor…</Note>}
        {lg && !lg.access_enabled && <div className="bk-banner" data-tone="warn"><span>Erişim günlüğü kapalı. Güvenlik duvarı sayfasında “WordPress giriş koruması”nı açınca tüm siteler için günlük tutulur.</span><button className="ig-ghost" onClick={() => h.goto("firewall")}>Güvenlik duvarı</button></div>}
        {lg && lg.access_enabled && !(lg.access || []).length && <Note>Bu site için henüz istek kaydı yok.</Note>}
        {lg && (lg.access || []).length > 0 && <pre className="bk-pre" style={{ maxHeight: 420, overflow: "auto" }}>{lg.access.join("\n")}</pre>}
      </Card>
      {wp && <Card title="WordPress hata ayıklama günlüğü" sub="Site ayarlarından “Hata ayıklama”yı açtığınızda wp-content/debug.log dosyasına yazılan son 200 satır.">
        {lg && !lg.debug && <Note>Günlük boş ya da hata ayıklama kapalı.</Note>}
        {lg && lg.debug && <pre className="bk-pre" style={{ maxHeight: 420, overflow: "auto" }}>{lg.debug}</pre>}
      </Card>}
      {app && <Card title="Uygulama günlüğü"><Btn disabled={!!busy} onClick={() => h.logs(site)}>Uygulama çıktısını aç</Btn></Card>}
    </>}

    {tab === "data" && <Card title="Dosya ve veri">
      <Tile hidden={phpApp} title="Dosya yöneticisi" desc="Tarayıcıdan dosya gezin, düzenleyin, yükleyin; zip, izin (chmod) ve çöp kutusu." label="Dosyalar" onClick={() => h.files(site)} />
      <Tile hidden={!wp} title="Veritabanı" desc="Boyut, tablolar ve bakım işlemleri (temizlik, onarım)." label="Veritabanı" onClick={() => h.db(site)} />
      <Tile hidden={!wp} keep title="Veritabanı araçları" desc="SQL dökümü indirin ya da yükleyin, tabloları denetleyin/optimize edin/onarın, kullanıcı yetkilerine bakın, uzaktan erişim izin listesini yönetin." label="Aç" onClick={() => { openDbToolsFor(site.id); h.goto("db_tools"); }} />
      <Tile hidden={!wp} title="Ek veritabanları" desc="Siteniz için ek MariaDB veritabanı ve kullanıcı." label="Yönet" onClick={() => h.extradb(site)} />
      <Tile title="SFTP erişimi" desc="FileZilla / WinSCP ile bağlanın; yalnızca dosya aktarımı." label="Ayarla" onClick={() => h.sftp(site)} />
      <Tile keep title="SFTP hesapları" desc="Yalnızca bir klasöre kilitli, salt okunur ya da kotalı ek SFTP hesapları (tasarımcı, müşteri, dağıtım)." label="Yönet" onClick={() => { openSftpAccountsFor(site.id); h.goto("sftp_accounts"); }} />
      <Tile hidden={phpApp} title="Zamanlı görevler" desc="Cron: komutları belirli aralıklarla çalıştırın." label="Yönet" onClick={() => h.cron(site)} />
    </Card>}

    {tab === "backups" && <Card title="Yedekler" action={<div style={{ display: "flex", gap: 8 }}><Btn kind="primary" disabled={!!busy} onClick={() => h.backupNow(site).then(load)}>Şimdi yedekle</Btn><Btn disabled={!!busy} onClick={() => h.backups(site)}>Geri yükle / sil</Btn></div>}>
      {(d.backups || []).length === 0 && <Note>Henüz yedek yok.</Note>}
      {(d.backups || []).slice(0, 10).map((b) => <div className="ig-list-row" key={b.name}><span style={{ flex: 1 }}>{when(b.created_at)}</span><span>{KB(b.size / 1024)}</span>{b.scope && b.scope !== "all" && <Pill>{b.scope === "db" ? "veritabanı" : "dosyalar"}</Pill>}{b.local && <Pill>sunucuda</Pill>}{b.remote && <Pill tone="pos">uzakta</Pill>}</div>)}
      <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}><Btn onClick={() => h.goto("backup_manager")}>Zamanlama, saklama ve tek dosya geri yükleme</Btn></div>
      <Note>Otomatik yedek zamanlaması, saklama sayısı, yalnız dosya / yalnız veritabanı yedeği ve indirme için “Yedek yöneticisi” sayfasını; uzak depolama (S3) için “Yedekleme” sayfasını kullanın.</Note>
    </Card>}

    {tab === "security" && wp && <SiteScanPanel ui={ui} api={api} site={site} busy={busy} canScan={canScan} />}

    {tab === "security" && <Card title="Güvenlik">
      <Tile title="Zararlı yazılım taraması" desc="Web shell, gizli kod, yüklemelerde PHP dosyası, çekirdek bütünlüğü. Bulunursa onarım ve karantina önerilir." label="Tara" onClick={() => h.malware(site)} />
      <Tile title="Dizin koruması" desc="Bir adresi kullanıcı adı + parolayla kilitleyin (örn. /wp-admin)." label="Ayarla" onClick={() => h.protect(site)} />
      <Tile keep title="IP engeli ve hotlink koruması" desc="Bir IP adresini ya da aralığı engelleyin, siteyi yalnız belirli IP'lere açın, resimlerinizin başka sitelerden kullanılmasını önleyin." label="Aç" onClick={() => { openIpBlockFor(site.id); h.goto("ipblock"); }} />
      <Tile keep title="Yönlendirme, hata sayfaları ve bakım modu" desc="Eski adresleri 301/302 ile yeni adrese yönlendirin, özel 404/503 sayfası koyun ya da siteyi bakım sayfasına alın." label="Aç" onClick={() => { openRedirectsFor(site.id); h.goto("redirects"); }} />
    </Card>}

    {tab === "advanced" && <>
      <Card title="Gelişmiş">
        <Tile hidden={site.kind === "static" || phpApp} title="Kaynak limitleri" desc="Sitenin sunucuyu tek başına tüketmesini önleyin." label="Ayarla" onClick={() => h.limits(site)} />
        <Tile hidden={!canEdit || phpApp} keep title={susp ? "Siteyi geri aç" : "Siteyi askıya al"} desc={susp ? "Site eski haline döner: PHP havuzu / uygulama servisi, zamanlı görevler ve yapılandırma geri gelir." : "Ziyaretçiler 503 “askıya alındı” sayfası görür; PHP/uygulama, zamanlı görevler ve otomatik yedekler durur. Dosyalar ve veritabanı silinmez."} label={susp ? "Geri aç" : "Askıya al"} onClick={() => susp ? h.resume(site) : h.suspend(site)} />
        <Tile keep title="Sil" desc="Siteyi, dosyalarını, veritabanını ve ayarlarını kalıcı olarak siler. Önce yedek almanız önerilir." label="Siteyi sil" tone="danger" onClick={() => h.remove(site)} hidden={!canEdit} />
      </Card>
    </>}
  </div>;
}
