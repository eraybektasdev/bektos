"use client";
import { useEffect, useState } from "react";
import { Tabs } from "../components/ingot/shell/kit";

const KB = (n) => (n >= 1048576 ? (n / 1048576).toFixed(1) + " GB" : n >= 1024 ? Math.round(n / 1024) + " MB" : n + " KB");
const when = (v) => new Date(v).toLocaleString("tr-TR");

// Site yönetim ekranı: üstte özet, altta sekmeler. Her kutu mevcut bir işlemi (çekmece/pencere) açar.
export default function SitePage({ ui, api, site, h, onBack, canEdit, busy }) {
  const { Card, PageHeader, Btn, Note, Pill, FieldRow, Switch, Txt } = ui;
  const wp = site.kind === "wordpress", app = site.kind === "nextjs" || site.kind === "node";
  const [tab, setTab] = useState("overview");
  const [d, setD] = useState({});
  const load = () => {
    const g = (p) => api(p).catch(() => null);
    const jobs = [g("/system/usage"), g("/ssl"), g("/sites/" + site.id + "/backups")];
    if (wp) jobs.push(g("/sites/" + site.id + "/wp"), g("/sites/" + site.id + "/php"));
    Promise.all(jobs).then(([us, ssl, bk, wpi, php]) => setD({
      usage: ((us && us.sites) || []).find((x) => x.domain === site.domain), cert: (Array.isArray(ssl) ? ssl : []).find((x) => x.domain === site.domain), backups: Array.isArray(bk) ? bk : [], wp: wpi, wpErr: wp && !wpi, php,
    }));
  };
  const [al, setAl] = useState(null); const [alNew, setAlNew] = useState("");
  const loadAl = () => api("/sites/" + site.id + "/domains").then((r) => setAl(r.aliases || [])).catch(() => setAl([]));
  const alAdd = () => h.run("Yönlendirme ekleniyor…", async () => { const r = await api("/sites/" + site.id + "/domains", "POST", { alias: alNew.trim().toLowerCase() }); setAl(r.aliases || []); setAlNew(""); h.ok((r.steps || []).join(" · ")); });
  const alDel = (a) => confirm(a + " yönlendirmesi kaldırılsın mı?") && h.run("Kaldırılıyor…", async () => { const r = await api("/sites/" + site.id + "/domains", "DELETE", { alias: a }); setAl(r.aliases || []); });
  const [lg, setLg] = useState(null);
  const loadLg = () => { setLg(null); api("/sites/" + site.id + "/logs/site").then(setLg).catch(() => setLg({ access_enabled: false, access: [] })); };
  const [sw, setSw] = useState(null);
  const loadSw = () => { if (wp) api("/sites/" + site.id + "/wp/settings").then(setSw).catch(() => {}); };
  useEffect(() => { setD({}); setSw(null); setAl(null); load(); loadSw(); loadAl(); }, [site.id]); // eslint-disable-line react-hooks/exhaustive-deps

  const url = "https://" + site.domain;
  const wpLogin = () => { const w = window.open("", "_blank"); h.run("WordPress girişi hazırlanıyor…", async () => { try { const r = await api("/sites/" + site.id + "/wp/login", "POST", {}); if (w) w.location.href = r.url; else window.location.href = r.url; } catch (e) { if (w) w.close(); throw e; } }); };
  const setting = (name, value) => h.run("Uygulanıyor…", async () => { const r = await api("/sites/" + site.id + "/wp/setting", "POST", { name, value }); h.ok((r.steps || []).join(" · ")); loadSw(); });
  const item = (kind, action, slug, ask) => { if (ask && !confirm(ask)) return; h.run("Uygulanıyor…", async () => { const r = await api("/sites/" + site.id + "/wp/" + kind, "POST", { action, slug }); h.ok((r.steps || []).join(" · ")); load(); }); };
  const upd = d.wp ? (d.wp.core_update ? 1 : 0) + (d.wp.plugins || []).filter((p) => p.update_version).length + (d.wp.themes || []).filter((p) => p.update_version).length : 0;
  const lastBk = (d.backups || [])[0];

  const Tile = ({ title, desc, label, onClick, tone, hidden }) => hidden ? null : (
    <div className="ig-list-row" style={{ alignItems: "center" }}>
      <div style={{ flex: 1, minWidth: 0 }}><span className="ig-strong">{title}</span><Note>{desc}</Note></div>
      <Btn kind={tone} disabled={!!busy} onClick={onClick}>{label}</Btn>
    </div>);

  useEffect(() => { if (tab === "logs") loadLg(); }, [tab, site.id]); // eslint-disable-line react-hooks/exhaustive-deps
  const tabs = [{ id: "overview", label: "Genel" }, ...(wp ? [{ id: "wp", label: "WordPress", count: upd || undefined }] : []), ...(app ? [{ id: "app", label: "Uygulama" }] : []),
    { id: "domains", label: "Alan adları" }, { id: "logs", label: "Günlükler" }, { id: "data", label: "Dosya ve veri" }, { id: "backups", label: "Yedekler", count: (d.backups || []).length || undefined }, { id: "security", label: "Güvenlik" }, { id: "advanced", label: "Gelişmiş" }];

  const certPill = d.cert ? <Pill tone={d.cert.status === "ok" ? "pos" : d.cert.status === "pending" ? "neutral" : "neg"}>{d.cert.status === "ok" ? "SSL geçerli · " + d.cert.days_left + " gün" : d.cert.status === "pending" ? "SSL bekliyor" : "SSL sorunlu"}</Pill> : null;

  return <>
    <PageHeader title={site.domain} sub={[{ wordpress: "WordPress", nextjs: "Next.js", node: "Node.js", static: "Statik site" }[site.kind] || site.kind, d.php && "PHP " + d.php.version, d.wp && "WordPress " + d.wp.core, site.status].filter(Boolean).join(" · ")}
      actions={<div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}><Btn onClick={onBack}>← Siteler</Btn><a className="ig-btn" href={url} target="_blank" rel="noreferrer">Siteyi aç</a>
        {wp && <Btn kind="primary" disabled={!!busy} onClick={wpLogin}>WordPress paneline gir</Btn>}</div>} />
    <div style={{ marginBottom: 12 }}><Tabs label="Site bölümleri" value={tab} onChange={setTab} items={tabs} /></div>

    {tab === "overview" && <>
      <div className="bk-form">
        <Card title="Durum"><div style={{ display: "flex", gap: 6, flexWrap: "wrap" }}><Pill tone={site.status === "active" ? "pos" : "neutral"}>{site.status}</Pill>{certPill}</div></Card>
        <Card title="Disk"><div style={{ fontSize: 24, fontWeight: 600 }}>{d.usage ? KB(d.usage.disk_kb) : "–"}</div><Note>{d.usage ? "yedekler: " + KB(d.usage.backup_kb) : "ölçüm yok"}</Note></Card>
        <Card title="Bellek / işlemci"><div style={{ fontSize: 24, fontWeight: 600 }}>{d.usage ? KB(d.usage.rss_kb) : "–"}</div><Note>{d.usage ? "%" + d.usage.cpu.toFixed(1) + " işlemci · " + d.usage.procs + " süreç" : "ölçüm yok"}</Note></Card>
        <Card title="Son yedek"><div style={{ fontSize: 16, fontWeight: 600 }}>{lastBk ? when(lastBk.created_at) : "Yok"}</div><Note>{lastBk ? KB(lastBk.size / 1024) : "henüz yedek alınmadı"}</Note></Card>
      </div>
      {wp && d.wp && <Card title="WordPress" action={upd ? <Pill tone="warn">{upd} güncelleme var</Pill> : <Pill tone="pos">güncel</Pill>}>
        <FieldRow label="Sürüm" value={d.wp.core + (d.wp.core_update ? "  →  " + d.wp.core_update + " mevcut" : "")} />
        <FieldRow label="Eklenti / tema" value={(d.wp.plugins || []).length + " eklenti · " + (d.wp.themes || []).length + " tema"} />
        {d.php && <FieldRow label="PHP" value={"PHP " + d.php.version + " · bellek " + (d.php.settings.memory_limit || d.php.defaults.memory_limit) + " · yükleme " + (d.php.settings.upload_max_filesize || d.php.defaults.upload_max_filesize)} />}
        {((d.wp.core_modified || []).length > 0 || (d.wp.uploads_php || []).length > 0) && <div className="bk-banner" data-tone="neg" style={{ marginTop: 8 }}><span>Şüpheli dosyalar var: {(d.wp.core_modified || []).length} değişmiş çekirdek dosyası, {(d.wp.uploads_php || []).length} yüklemelerde PHP dosyası. Güvenlik sekmesinden tarayın.</span></div>}
      </Card>}
      <Card title="Hızlı işlemler">
        <Tile title="Yedek al" desc="Şimdi tam yedek (dosyalar + veritabanı)." label="Yedek al" onClick={() => h.backupNow(site).then(load)} />
        <Tile hidden={!wp} title="Güncelle" desc="Çekirdek, eklentiler ve temalar. Önce yedek alınır; site açılmazsa geri döner." label={upd ? upd + " güncellemeyi kur" : "Güncelle"} onClick={() => h.updateWP(site)} />
        <Tile hidden={!app} title="Yeniden yayınla" desc="Depodan yeni sürümü çekip derler ve yayına alır." label="Yayınla" onClick={() => h.deploy(site)} />
        <Tile title="Dosya yöneticisi" hidden={!wp && site.kind !== "static"} desc="Dosyalara göz atın, düzenleyin, yükleyin." label="Aç" onClick={() => h.files(site)} />
      </Card>
    </>}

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
      </Card>
    </>}

    {tab === "app" && app && <Card title="Uygulama">
      <Tile title="Yeniden yayınla" desc="Depodan çeker, derler, yeni sürüme geçer." label="Yayınla" onClick={() => h.deploy(site)} />
      <Tile title="Günlük" desc="Uygulamanın son çıktıları." label="Günlüğü aç" onClick={() => h.logs(site)} />
      <Tile title="Git webhook" desc="Her push'ta otomatik yayın." label="Ayarla" onClick={() => h.hook(site)} />
    </Card>}

    {tab === "domains" && <>
      <Card title="Ana adres" sub="Sitenin yayın adresi. www ile gelenler otomatik olarak buna yönlenir.">
        <div className="ig-list-row"><a href={url} target="_blank" rel="noreferrer" className="ig-strong" style={{ flex: 1 }}>{site.domain}</a>{certPill}</div>
      </Card>
      <Card title="Yönlendirilen alan adları" sub="Başka alan adlarını bu siteye kalıcı (301) yönlendirin; yol ve parametreler korunur. Eski alan adınız ya da yazım varyantları için kullanın. Alan adının A kaydı bu sunucuya yönlenmeli; SSL otomatik alınır.">
        {al && al.length === 0 && <Note>Henüz yönlendirme yok.</Note>}
        {(al || []).map((a) => <div className="ig-list-row" key={a.alias}><span className="ig-strong" style={{ flex: 1 }}>{a.alias}</span><span>→ {a.to}</span>{canEdit && <Btn disabled={!!busy} onClick={() => alDel(a.alias)}>Kaldır</Btn>}</div>)}
        {canEdit && <div style={{ display: "flex", gap: 8, marginTop: 10 }}><div style={{ flex: 1 }}><Txt v={alNew} set={setAlNew} placeholder="eski-adres.com" /></div><Btn kind="primary" disabled={!!busy || alNew.trim().length < 4} onClick={alAdd}>Yönlendir</Btn></div>}
      </Card>
    </>}

    {tab === "logs" && <>
      <Card title="Son istekler" sub="Bu siteye gelen son 200 istek (en yenisi üstte): zaman, durum kodu, yöntem, adres, IP, boyut." action={<Btn disabled={!!busy} onClick={loadLg}>Yenile</Btn>}>
        {!lg && <Note>Okunuyor…</Note>}
        {lg && !lg.access_enabled && <div className="bk-banner" data-tone="warn"><span>Erişim günlüğü kapalı. Güvenlik duvarı sayfasında “WordPress giriş koruması”nı açınca tüm siteler için günlük tutulur.</span><button className="ig-ghost" onClick={() => h.goto("firewall")}>Güvenlik duvarı</button></div>}
        {lg && lg.access_enabled && lg.access.length === 0 && <Note>Bu site için henüz istek kaydı yok.</Note>}
        {lg && lg.access.length > 0 && <pre className="bk-pre" style={{ maxHeight: 420, overflow: "auto" }}>{lg.access.join("\n")}</pre>}
      </Card>
      {wp && <Card title="WordPress hata ayıklama günlüğü" sub="Site ayarlarından “Hata ayıklama”yı açtığınızda wp-content/debug.log dosyasına yazılan son 200 satır.">
        {lg && !lg.debug && <Note>Günlük boş ya da hata ayıklama kapalı.</Note>}
        {lg && lg.debug && <pre className="bk-pre" style={{ maxHeight: 420, overflow: "auto" }}>{lg.debug}</pre>}
      </Card>}
      {app && <Card title="Uygulama günlüğü"><Btn disabled={!!busy} onClick={() => h.logs(site)}>Uygulama çıktısını aç</Btn></Card>}
    </>}

    {tab === "data" && <Card title="Dosya ve veri">
      <Tile hidden={!wp && site.kind !== "static"} title="Dosya yöneticisi" desc="Tarayıcıdan dosya gezin, düzenleyin, yükleyin, silin." label="Dosyalar" onClick={() => h.files(site)} />
      <Tile hidden={!wp} title="Veritabanı" desc="Boyut, tablolar ve bakım işlemleri (temizlik, onarım)." label="Veritabanı" onClick={() => h.db(site)} />
      <Tile title="SFTP erişimi" desc="FileZilla / WinSCP ile bağlanın; yalnızca dosya aktarımı." label="Ayarla" onClick={() => h.sftp(site)} />
      <Tile title="Zamanlı görevler" desc="Cron: komutları belirli aralıklarla çalıştırın." label="Yönet" onClick={() => h.cron(site)} />
    </Card>}

    {tab === "backups" && <Card title="Yedekler" action={<div style={{ display: "flex", gap: 8 }}><Btn kind="primary" disabled={!!busy} onClick={() => h.backupNow(site).then(load)}>Şimdi yedekle</Btn><Btn disabled={!!busy} onClick={() => h.backups(site)}>Geri yükle / sil</Btn></div>}>
      {(d.backups || []).length === 0 && <Note>Henüz yedek yok.</Note>}
      {(d.backups || []).slice(0, 10).map((b) => <div className="ig-list-row" key={b.name}><span style={{ flex: 1 }}>{when(b.created_at)}</span><span>{KB(b.size / 1024)}</span>{b.local && <Pill>sunucuda</Pill>}{b.remote && <Pill tone="pos">uzakta</Pill>}</div>)}
      <Note>Zamanlanmış otomatik yedek ve uzak depolama (S3) için sol menüden “Yedekleme” sayfasını kullanın.</Note>
    </Card>}

    {tab === "security" && <Card title="Güvenlik">
      <Tile hidden={!wp} title="Zafiyet taraması" desc="Çekirdek, eklenti ve temaları bilinen açıklara karşı kontrol eder." label="Tara" onClick={() => h.scan(site)} />
      <Tile title="Zararlı yazılım taraması" desc="Web shell, gizli kod, yüklemelerde PHP dosyası, çekirdek bütünlüğü. Bulunursa onarım ve karantina önerilir." label="Tara" onClick={() => h.malware(site)} />
      <Tile title="Dizin koruması" desc="Bir adresi kullanıcı adı + parolayla kilitleyin (örn. /wp-admin)." label="Ayarla" onClick={() => h.protect(site)} />
    </Card>}

    {tab === "advanced" && <>
      <Card title="Gelişmiş">
        <Tile hidden={site.kind === "static"} title="Kaynak limitleri" desc="Sitenin sunucuyu tek başına tüketmesini önleyin." label="Ayarla" onClick={() => h.limits(site)} />
        <Tile title="Sil" desc="Siteyi, dosyalarını, veritabanını ve ayarlarını kalıcı olarak siler. Önce yedek almanız önerilir." label="Siteyi sil" tone="danger" onClick={() => h.remove(site)} hidden={!canEdit} />
      </Card>
    </>}
  </>;
}
