"use client";
import { useEffect, useMemo, useState, useCallback, useRef } from "react";
import { LangSwitch } from "./i18n";
import { api, apiFetch, onSessionExpired } from "./apiclient";
import { DialogHost, cancelDialogs, confirmDialog, promptDialog, choiceDialog } from "./dialogs";
import { parseHash, buildHash } from "./route.mjs";
import { waitBackupJob } from "./bkjob.mjs";
import NewSite from "./wizard";
import Overview from "./overview";
import { comparableVersion } from "./overview-data.mjs";
import Tools from "./tools";
import { PhpSettingsForm, phpFormError } from "./php-settings";
import SitePage from "./sitepage";
import { SCREENS } from "./screens";
import { ROLE_LABEL, isScoped, safePage, screenAllowed } from "./screens/shared";
import ApiDocsCard from "./screens/apidocs";
import { openFileManagerFor } from "./screens/file_manager";
import { MySessionCards } from "./screens/my_sessions";
import { ScanCenter } from "./screens/scan_report";
import { AppShell, PageHeader, Card, DataTable, Pill, Modal, Drawer, FieldRow, Switch, Tabs, Icons as I, ActionButton, IconBadge, EmptyState, StatCard } from "../components/ingot/shell/kit";

// Yerel/özel ağ adresi mi (webhook sağlayıcısı bu adrese ulaşamaz).
const localHost = (h) => { h = (h || "").toLowerCase().replace(/^\[|\]$/g, ""); return h === "localhost" || h.endsWith(".localhost") || h.endsWith(".local") || h === "::1" || /^(127\.|10\.|192\.168\.|169\.254\.|172\.(1[6-9]|2\d|3[01])\.)/.test(h) || /^(fc|fd|fe80)/.test(h); };

function parseEnv(t) {
  const o = {};
  for (const line of t.split("\n")) { const l = line.trim(); if (!l || l.startsWith("#")) continue; const i = l.indexOf("="); if (i > 0) o[l.slice(0, i).trim()] = l.slice(i + 1).trim(); }
  return o;
}

const KINDS = { wordpress: "WordPress", nextjs: "Next.js", node: "Node.js", static: "Statik site", php: "PHP uygulaması" };
const dt = (v) => new Date(v).toLocaleString("tr-TR");
const fmtSize = (n) => n > 1048576 ? (n / 1048576).toFixed(1) + " MB" : Math.max(1, Math.round(n / 1024)) + " KB";

const Field = ({ label, children, hint, error }) => <label className="ig-label"><span className="ig-field-label">{label}</span>{children}{hint && <span className="ig-field-hint">{hint}</span>}{error && <span className="ig-field-error" role="alert">{error}</span>}</label>;
const Txt = ({ v, set, ...p }) => <input className="ig-field" value={v} onChange={(e) => set(e.target.value)} {...p} />;
const Btn = ActionButton;
const pct = (a, b) => (b ? (a / b) * 100 : 0);
const gb = (n) => (n / 1073741824).toFixed(1) + " GB";
const kbs = (n) => (n >= 1048576 ? (n / 1048576).toFixed(1) + " GB" : n >= 1024 ? Math.round(n / 1024) + " MB" : n + " KB");
// Chart: one filled line, 0..max on the y axis; colours come from the Ingot theme tokens
function Chart({ points, max, label }) {
  if (points.length < 2) return <p className="ig-card-sub" style={{ margin: 0 }}>Henüz yeterli ölçüm yok (dakikada bir alınır).</p>;
  const W = 300, H = 80, n = points.length;
  const xy = points.map((v, i) => [(i / (n - 1)) * W, H - Math.min(1, Math.max(0, v) / max) * (H - 4) - 2]);
  const line = xy.map((p) => p[0].toFixed(1) + "," + p[1].toFixed(1)).join(" ");
  return (<svg viewBox={"0 0 " + W + " " + H} role="img" aria-label={label} style={{ width: "100%", height: 90, display: "block" }} preserveAspectRatio="none">
    <polygon points={"0," + H + " " + line + " " + W + "," + H} fill="var(--ig-chip)" />
    <polyline points={line} fill="none" stroke="var(--ig-accent)" strokeWidth="1.6" vectorEffect="non-scaling-stroke" />
  </svg>);
}

const Note = ({ children }) => <p className="ig-card-sub" style={{ margin: 0 }}>{children}</p>;

function Auth({ needsSetup, tokenRequired, expired, onDone }) {
  const [u, setU] = useState(""); const [p, setP] = useState(""); const [err, setErr] = useState(""); const [code, setCode] = useState(""); const [needCode, setNeedCode] = useState(false); const [stok, setStok] = useState("");
  const submit = async (e) => { e.preventDefault(); setErr("");
    try { await api(needsSetup ? "/setup" : "/login", "POST", { username: u, password: p, ...(needCode ? { code } : {}), ...(needsSetup && tokenRequired ? { setup_token: stok.trim() } : {}) }); onDone(); } catch (x) { if (x.needCode) { setNeedCode(true); } else setErr(x.message); } };
  return (<div className="ig-app" style={{ display: "block" }}><div className="bk-auth"><Card title="bektOS" sub={needsSetup ? "İlk yönetici hesabını oluşturun." : "Panele giriş yapın."}>
    <form onSubmit={submit} className="bk-stack">
      {expired && !err && <div className="bk-banner" data-tone="warn" role="alert">Oturumunuz sona erdi ya da başka yerden kapatıldı. Devam etmek için yeniden giriş yapın; kaldığınız sayfaya döneceksiniz.</div>}
      {needsSetup && tokenRequired && <Field label="Kurulum belirteci" hint="Kurulum betiğinin çıktısında yazılıdır; sunucuda /var/lib/bektos/setup-token dosyasında da bulunur."><Txt v={stok} set={setStok} autoComplete="off" /></Field>}
      <Field label="Kullanıcı adı"><Txt v={u} set={setU} autoComplete="username" /></Field>
      <Field label="Parola"><Txt v={p} set={setP} type="password" placeholder={needsSetup ? "En az 10 karakter" : ""} autoComplete={needsSetup ? "new-password" : "current-password"} /></Field>
      {needCode && <Field label="Doğrulama kodu (6 hane) veya kurtarma kodu"><Txt v={code} set={setCode} autoComplete="one-time-code" autoFocus /></Field>}
      {err && <div className="bk-banner" data-tone="neg">{err}</div>}
      <button className="ig-primary" style={{ justifyContent: "center" }}>{needsSetup ? "Hesabı oluştur" : "Giriş yap"}</button>
    </form></Card></div></div>);
}

function Dashboard({ user, onLogout }) {
  // Sayfa durumu adres çubuğundaki "#/..." ile eşzamanlı tutulur (geri/ileri düğmesi, derin bağlantı, yenileme); bkz. route.mjs.
  const start = useMemo(() => parseHash(location.hash), []);
  const [pageRaw, setPageRaw] = useState(start.page || (isScoped(user.role) ? "sites" : "home"));
  const [siteId, setSiteId] = useState(start.siteId);
  const [sub, setSub] = useState(start.sub); // site sekmesi ya da ayarlar sekmesi
  const [sslFilter, setSslFilter] = useState("");
  const setPage = useCallback((p) => { setPageRaw(p); setSub(""); setSslFilter(""); }, []);
  const page = safePage(pageRaw, user.role); // bilinmeyen/yetkisiz sayfa kimliği home/sites'a düşer
  const [sites, setSites] = useState([]); const [vs, setVs] = useState(null); const [tokens, setTokens] = useState([]); const [rm, setRm] = useState(null); const [me, setMe] = useState(user);
  const [err, setErr] = useState(""); const [okMsg, setOkMsg] = useState(""); const [busyMsg, setBusyMsg] = useState("");
  const [res, setRes] = useState(null); // {title, steps, creds}
  const [sitesLoaded, setSitesLoaded] = useState(false);
  const [sitesFailed, setSitesFailed] = useState(false);
  const [bkRev, setBkRev] = useState(0); const bumpBk = () => setBkRev((n) => n + 1); // site sayfasındaki yedek listesini yenilet
  const [bk, setBk] = useState(null); const [cl, setCl] = useState(null); const [pu, setPu] = useState(null); const [dbi, setDbi] = useState(null); const [logs, setLogs] = useState(null); const [report, setReport] = useState(null);
  const [key, setKey] = useState(""); const [vmsg, setVmsg] = useState("");
  const [cr, setCr] = useState(null); const [crf, setCrf] = useState({ preset: "0 3 * * *", schedule: "", command: "", label: "" }); const [crLog, setCrLog] = useState(null);
  const [fw, setFw] = useState(null); const [fwf, setFwf] = useState({ deny: false, ports: "", blocked: [], egress: false, loPorts: "" }); const [fwIp, setFwIp] = useState(""); const [fwLeft, setFwLeft] = useState(0); const [banIp, setBanIp] = useState(""); const [banJail, setBanJail] = useState("");
  const [dns, setDns] = useState(null); const [dnsTok, setDnsTok] = useState(""); const [dnsIp, setDnsIp] = useState(""); const [zones, setZones] = useState([]); const [zone, setZone] = useState(""); const [recs, setRecs] = useState([]); const [nr, setNr] = useState({ type: "A", name: "", content: "", ttl: 1, priority: 10 }); const [pointDom, setPointDom] = useState("");
  const [ml, setMl] = useState(null); const [mlHost, setMlHost] = useState(""); const [mlDom, setMlDom] = useState(""); const [mlBox, setMlBox] = useState({ domain: "", local: "", password: "" }); const [mlAl, setMlAl] = useState({ domain: "", local: "", dest: "" });
  const [waf, setWaf] = useState(null); const [mal, setMal] = useState(null); const [malJob, setMalJob] = useState(null); // arka planda süren tarama: {domain, id, step}
  const [us, setUs] = useState([]); const [nu, setNu] = useState({ username: "", password: "", email: "", role: "client", sites: [] });
  const [ca, setCa] = useState(null); const [im, setIm] = useState(null);
  const [ex, setEx] = useState(null); const [exName, setExName] = useState(""); const [exPw, setExPw] = useState(null);
  const [sf, setSf] = useState(null); const [sfKey, setSfKey] = useState(""); const [sfPw, setSfPw] = useState("");
  const [nf, setNf] = useState({ items: [], unread: 0 }); // zil: GET /notifications (yönetici ve izleyici)
  const [mon, setMon] = useState(); const [monH, setMonH] = useState(24); const [usage, setUsage] = useState(null);
  const [ph, setPh] = useState(null); const [phf, setPhf] = useState({ version: "", memory_limit: "", upload_max_filesize: "", post_max_size: "", max_execution_time: "", max_input_vars: "" });
  const [rmf, setRmf] = useState({ endpoint: "", region: "", bucket: "", prefix: "", access_key: "", secret_key: "", passphrase: "", clear_passphrase: false, keep: 14 });
  const [sec, setSec] = useState(null); const [secCode, setSecCode] = useState(""); const [secPw, setSecPw] = useState(""); const [pw1, setPw1] = useState(""); const [pw2, setPw2] = useState(""); const [recov, setRecov] = useState(null);

  useEffect(() => { setErr(""); setOkMsg(""); document.querySelector(".ig-content")?.scrollTo(0, 0); }, [page, sub, siteId]); // sayfa değişince eski başarı/hata bildirimi kalmasın
  // Durum -> adres: yeni sayfa geçmişe yeni kayıt ekler (geri düğmesi çalışır); ilk yükleme ve yetkisiz sayfaya düşme kaydı değiştirir.
  const urlFirst = useRef(true);
  useEffect(() => {
    const want = buildHash({ page, siteId: page === "site" ? siteId : null, sub: page === "site" || page === "settings" ? sub : "" });
    if (location.hash !== want) { if (urlFirst.current || pageRaw !== page) history.replaceState(null, "", want); else location.hash = want; }
    urlFirst.current = false;
  }, [page, pageRaw, siteId, sub]);
  // Adres -> durum: geri/ileri düğmesi ya da elle değiştirilen adres.
  useEffect(() => {
    const on = () => { const r = parseHash(location.hash); if (!r.page) return; setPageRaw(r.page); setSslFilter(""); setSiteId(r.siteId); setSub(r.sub); };
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  const sitesRequest = useRef(0);
  const load = useCallback(async () => {
    const id = ++sitesRequest.current;
    try {
      const list = await api("/sites");
      if (id !== sitesRequest.current) return;
      setSites(list || []);
      setSitesFailed(false);
    } catch (e) {
      if (id !== sitesRequest.current) return;
      setErr(e.message);
      setSitesFailed(true);
    }
    setSitesLoaded(true);
  }, []);
  const loadVuln = useCallback(() => api("/vuln").then(setVs).catch(() => {}), []);
  const loadTokens = useCallback(() => api("/tokens").then(setTokens).catch(() => {}), []);
  const rmLoad = useCallback(() => api("/remote").then(setRm).catch(() => {}), []);
  useEffect(() => { load(); if (!isScoped(user.role)) loadVuln(); if (user.role === "admin") loadTokens(); if (!isScoped(user.role)) rmLoad(); }, [load, loadVuln, loadTokens, rmLoad, user.role]);
  useEffect(() => { if (!vs?.updating) return; const t = setInterval(loadVuln, 3000); return () => clearInterval(t); }, [vs?.updating, loadVuln]);

  // run: one place for "busy / error / success" so every action reports the same way
  const run = async (label, fn) => { setErr(""); setOkMsg(""); setBusyMsg(label); try { return await fn(); } catch (x) { setErr(x.message); } finally { setBusyMsg(""); } };
  const wp = (s) => s.kind === "wordpress";
  // katalogdan kurulan "php" sitesi: yedek, dosya yöneticisi, zamanlı görev, kaynak sınırı, askıya alma ve yayınlama yok (API reddeder)
  const phpApp = (s) => s.kind === "php";

  const siteCreated = (r) => { setRes({ title: "Site kuruldu", steps: r.steps, creds: r.credentials || null }); load(); if (r.site) { setSiteId(r.site.id); setPage("site"); } else setPage("sites"); };
  const suspend = async (s) => { if (!(await confirmDialog(s.domain + " askıya alınsın mı? Ziyaretçiler 503 sayfası görür; PHP/uygulama, zamanlı görevler ve otomatik yedekler durur. Veri silinmez.", { okLabel: "Askıya al" }))) return; run("Askıya alınıyor…", async () => { const r = await api("/sites/" + s.id + "/suspend", "POST", {}); load(); setOkMsg((r.steps || []).join(" · ") || "Site askıya alındı."); }); };
  const resume = async (s) => { if (!(await confirmDialog(s.domain + " geri açılsın mı?", { okLabel: "Geri aç" }))) return; run("Geri açılıyor…", async () => { const r = await api("/sites/" + s.id + "/resume", "POST", {}); load(); setOkMsg((r.steps || []).join(" · ") || "Site geri açıldı."); }); };
  const del = async (s) => { const typed = await promptDialog("Site, tüm dosyaları ve veritabanıyla KALICI olarak silinecek; geri alınamaz. Önce yedek almanız önerilir.\nOnaylamak için alan adını yazın:", { title: "Siteyi sil", label: s.domain, expect: s.domain, okLabel: "Siteyi sil" }); if (typed === null) return; run("Siliniyor…", async () => { await api("/sites/" + s.id + "?confirm_domain=" + encodeURIComponent(typed), "DELETE"); load(); setPage("sites"); }); };
  const deploy = (s) => run(s.domain + " yayınlanıyor…", async () => { const r = await api("/sites/" + s.id + "/deploy", "POST", {}); setRes({ title: "Yayınlandı", steps: r.steps }); load(); });
  const showLogs = (s) => run("Günlük okunuyor…", async () => { const r = await api("/sites/" + s.id + "/logs"); setLogs({ domain: s.domain, text: r.logs }); });
  const updateWP = async (s) => { if (!(await confirmDialog(s.domain + ": WordPress çekirdeği, tüm eklentiler ve temalar güncellensin mi?\nÖnce otomatik yedek alınır; site güncelleme sonrası açılmazsa kendiliğinden eski haline döner. 1-5 dk sürebilir.", { okLabel: "Güncelle" }))) return;
    run(s.domain + " güncelleniyor…", async () => { const r = await api("/sites/" + s.id + "/update", "POST", { target: "all" }); setRes({ title: "Güncelleme tamam", steps: r.steps }); }); };
  const scan = (s) => run(s.domain + " taranıyor…", async () => { setReport(await api("/sites/" + s.id + "/scan", "POST", {})); setPage("security"); });

  // backups
  const openBackups = (s) => run("Yedekler okunuyor…", async () => setBk({ site: s, list: await api("/sites/" + s.id + "/backups") }));
  // Yedek ve geri yükleme ajanda arka plan işidir: uzun sürerse POST 202 döner ve sonuç bkWait ile yoklanır (bkjob.mjs).
  const bkWait = (siteId, label, first) => waitBackupJob(siteId, first, { get: (p) => api(p), onStep: (st) => setBusyMsg(st ? label + " (" + st + ")" : label) });
  const makeBackup = () => run("Yedek alınıyor…", async () => { const r = await bkWait(bk.site.id, "Yedek alınıyor…", await api("/sites/" + bk.site.id + "/backups", "POST", {})); if (r.remote_error) setErr("Yedek alındı ama uzağa kopyalanamadı: " + r.remote_error); bumpBk(); await openBackups(bk.site); });
  const restoreBackup = async (b) => { const typed = await promptDialog("Geri yükleme " + bk.site.domain + " sitesinin şu anki dosya ve veritabanının üzerine yazar (öncesinde güvenlik yedeği alınır).\nOnaylamak için alan adını yazın:", { title: "Yedeği geri yükle", label: bk.site.domain, expect: bk.site.domain, okLabel: "Geri yükle" }); if (typed === null) return;
    run("Geri yükleniyor…", async () => { const r = await bkWait(bk.site.id, "Geri yükleniyor…", await api("/sites/" + bk.site.id + "/backups/" + b.name + "/restore", "POST", { confirm_domain: typed })); setRes({ title: "Geri yüklendi", steps: r.steps }); bumpBk(); await openBackups(bk.site); }); };
  const delBackup = async (b) => { if (!(await confirmDialog("Bu yedek silinsin mi?", { danger: true }))) return; run("Siliniyor…", async () => { await api("/sites/" + bk.site.id + "/backups/" + b.name, "DELETE"); bumpBk(); await openBackups(bk.site); }); };

  // istek filtresi + zararlı yazılım taraması
  useEffect(() => { if (page === "security") api("/security").then(setWaf).catch(() => {}); }, [page]); // eslint-disable-line react-hooks/exhaustive-deps
  const wafSet = (on) => run("İstek filtresi ayarlanıyor…", async () => { const r = await api("/security/waf", "POST", { enabled: on }); setWaf(r); setOkMsg(r.steps.join(" · ")); });
  // Tarama ajanda arka plan işidir (saatler sürebilir): POST işi başlatır ya da sürene bağlanır, kısa sürede bitmezse 202 +
  // job.state "running" döner ve sonuç aşağıdaki yoklamayla gelir. Sayfa kapansa da tarama sürer; yeniden "Tara" çalışan işe bağlanır.
  const malScan = (s) => run(s.domain + " taranıyor…", async () => { setMal(null); const r = await api("/sites/" + s.id + "/malware-scan", "POST", {}); if (r.job && r.job.state === "running") setMalJob({ domain: s.domain, id: s.id, step: r.job.step || "" }); else { setMalJob(null); setMal({ ...r, domain: s.domain, id: s.id }); } });
  useEffect(() => {
    if (!malJob) return;
    let alive = true, bad = 0;
    const tm = setInterval(async () => {
      try {
        const r = await api("/sites/" + malJob.id + "/malware-scan"); bad = 0;
        if (!alive) return;
        const st = r.job ? r.job.state : "";
        if (st === "running") setMalJob((c) => (c ? { ...c, step: r.job.step || "" } : c));
        else if (st === "done") { setMalJob(null); setMal({ ...r, domain: malJob.domain, id: malJob.id }); }
        else { setMalJob(null); setErr(st === "failed" ? "Tarama başarısız: " + (r.job.error || "") : "Tarama kaydı bulunamadı (sunucudaki ajan yeniden başlamış olabilir); taramayı yeniden başlatın."); }
      } catch (x) { if (alive && ++bad >= 5) { setMalJob(null); setErr(x.message); } }
    }, 4000);
    return () => { alive = false; clearInterval(tm); };
  }, [malJob?.id]); // eslint-disable-line react-hooks/exhaustive-deps
  const coreFix = async () => (await confirmDialog("WordPress çekirdek dosyaları resmi sürümle yeniden indirilsin mi?\n\nwp-content ve wp-config.php'ye dokunulmaz. Çekirdekte olmaması gereken dosyalar silinmez, karantinaya alınır. Önce yedek almanız önerilir.", { danger: true, okLabel: "Karantinaya al" })) && run("Çekirdek onarılıyor…", async () => { const r = await api("/sites/" + mal.id + "/core-repair", "POST", {}); setOkMsg((r.steps || []).join(" · ")); setMal({ ...mal, core_modified: r.core_modified || [], core_checked: r.core_checked }); });
  const quar = async (f) => (await confirmDialog(f + " dosyası karantinaya alınsın mı?\n\nDosya siteden kaldırılır ve sunucuda yalnızca yönetici erişimli bir klasöre taşınır. WordPress çekirdek dosyası ise site bozulabilir; önce yedek almanız önerilir.", { danger: true, okLabel: "Karantinaya al" })) && run("Karantinaya alınıyor…", async () => { const r = await api("/sites/" + mal.id + "/quarantine", "POST", { path: f }); setOkMsg(r.steps.join(" · ")); setMal({ ...mal, findings: mal.findings.filter((x) => x.file !== f), core_modified: mal.core_modified.filter((x) => x !== f) }); });

  // import (cPanel / generic archive)
  const imOpen = () => run("Yüklenenler okunuyor…", async () => setIm({ files: await api("/import/files"), file: "", domain: "", email: "", up: null }));
  const imUpload = (f) => { if (!f) return; const name = f.name.replace(/[^A-Za-z0-9._-]/g, "_"); run("Yükleniyor: " + f.name + " (büyük dosyalar birkaç dakika sürer)…", async () => {
    const res = await apiFetch("/api/v1/import/files/" + encodeURIComponent(name), { method: "PUT", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: f });
    const d = await res.json().catch(() => ({})); if (!res.ok) throw new Error(d.error || "Yükleme başarısız");
    setIm((m) => ({ ...m, files: [...m.files.filter((x) => x.name !== d.name), d], file: d.name }));
  }); };
  const imRun = () => run("İçe aktarılıyor… (arşiv boyutuna göre 1-20 dk sürebilir)", async () => { const r = await api("/import", "POST", { file: im.file, domain: im.domain.trim(), admin_email: im.email.trim() }); setIm(null); setRes({ title: "Site içe aktarıldı", steps: r.steps, creds: r.credentials }); load(); });

  // cache (Redis)
  const caOpen = (site) => run("Önbellek durumu okunuyor…", async () => setCa({ site, ...(await api("/sites/" + site.id + "/cache")) }));
  const caCall = (label, path, method) => run(label, async () => { const r = await api("/sites/" + ca.site.id + path, method, method === "GET" ? undefined : {}); setCa({ site: ca.site, ...r }); if (r.steps && r.steps.length) setOkMsg(r.steps.join(" · ")); });
  const caOn = () => caCall("Redis kuruluyor ve açılıyor… (birkaç dakika sürebilir)", "/cache", "POST");
  const caOff = () => caCall("Kapatılıyor…", "/cache", "DELETE");
  const caFlush = () => caCall("Önbellek temizleniyor…", "/cache/flush", "POST");

  // sftp
  const sfDone = useRef(null);
  const sfOpen = (site, onClose) => run("SFTP durumu okunuyor…", async () => { sfDone.current = onClose || null; setSfPw(""); setSfKey(""); setSf({ site, ...(await api("/sites/" + site.id + "/sftp")) }); });
  const sfCall = (label, path, method, body) => run(label, async () => { const r = await api("/sites/" + sf.site.id + path, method, body); if (r.password) setSfPw(r.password); setSf({ site: sf.site, ...r }); return r; });
  // additional databases: the password is kept only in this state, shown once, never stored
  const exOpen = (site) => run("Ek veritabanları okunuyor…", async () => { setExPw(null); setExName(""); setEx({ site, ...(await api("/sites/" + site.id + "/db/extra")) }); });
  const exApply = (r) => { setEx((o) => ({ site: o.site, ...r })); };
  const exCreate = () => run("Veritabanı oluşturuluyor…", async () => { const r = await api("/sites/" + ex.site.id + "/db/extra", "POST", { name: exName }); setExPw({ db: r.created.db, user: r.created.user, password: r.password }); setExName(""); exApply(r); });
  const exReset = async (d) => (await confirmDialog("Parola sıfırlansın mı? Eski parola hemen geçersiz olur.", { danger: true, okLabel: "Sıfırla" })) && run("Parola sıfırlanıyor…", async () => { const r = await api("/sites/" + ex.site.id + "/db/extra/" + d.name + "/password", "POST", {}); setExPw({ db: d.db, user: d.user, password: r.password }); exApply(r); });
  const exDelete = async (d) => { const t = await promptDialog("Veritabanı ve kullanıcı kalıcı olarak silinir (yedekten başka dönüş yok).\nOnaylamak için adı yazın: " + d.name, { title: "Veritabanını sil", expect: d.name, okLabel: "Sil", danger: true }); if (t !== d.name) return;
    run("Veritabanı siliniyor…", async () => { const r = await api("/sites/" + ex.site.id + "/db/extra/" + d.name + "?confirm=" + d.name, "DELETE"); setExPw(null); exApply(r); setOkMsg(r.steps.join(" · ")); }); };
  const sfOn = () => sfCall("SFTP açılıyor…", "/sftp", "POST", {});
  const sfOff = async () => (await confirmDialog("SFTP kapatılsın mı? Parola ve anahtar silinir.", { danger: true, okLabel: "Kapat" })) && sfCall("Kapatılıyor…", "/sftp", "DELETE").then(() => setSfPw(""));
  const sfChroot = (on) => sfCall(on ? "Kilitleniyor…" : "Kilit kaldırılıyor…", "/sftp/chroot", on ? "POST" : "DELETE", on ? {} : undefined);
  const sfReset = () => sfCall("Parola yenileniyor…", "/sftp/password", "POST", {});
  const sfSaveKey = () => sfCall("Anahtar kaydediliyor…", "/sftp/key", "POST", { key: sfKey }).then(() => setSfKey(""));
  const sfDelKey = () => sfCall("Anahtar siliniyor…", "/sftp/key", "DELETE");

  // kullanıcılar
  const usLoad = () => api("/users").then(setUs).catch(() => {});
  useEffect(() => { if (page === "users" && me.role === "admin") usLoad(); }, [page]); // eslint-disable-line react-hooks/exhaustive-deps
  const usAdd = () => run("Kullanıcı oluşturuluyor…", async () => { await api("/users", "POST", nu); setNu({ username: "", password: "", email: "", role: nu.role, sites: [] }); await usLoad(); setOkMsg("Kullanıcı oluşturuldu."); });
  const usDel = async (u) => (await confirmDialog(u.username + " silinsin mi? Oturumları hemen kapanır.", { danger: true })) && run("Siliniyor…", async () => { await api("/users/" + u.id, "DELETE"); await usLoad(); });
  const [pk, setPk] = useState([]); const [pkF, setPkF] = useState({ name: "", max_sites: "", php_workers: "", db_connections: "", memory_mb: "", cpu_percent: "" });
  useEffect(() => { if (page === "users" && me.role === "admin") api("/packages").then(setPk).catch(() => {}); }, [page]); // eslint-disable-line react-hooks/exhaustive-deps
  const pkAdd = () => run("Paket kaydediliyor…", async () => { const b = { name: pkF.name }; for (const k of ["max_sites", "php_workers", "db_connections", "memory_mb", "cpu_percent"]) b[k] = Number(pkF[k] || 0); await api("/packages", "POST", b); setPk(await api("/packages")); setPkF({ name: "", max_sites: "", php_workers: "", db_connections: "", memory_mb: "", cpu_percent: "" }); setOkMsg("Paket oluşturuldu."); });
  const pkDel = async (p) => (await confirmDialog(p.name + " paketi silinsin mi?", { danger: true })) && run("Siliniyor…", async () => { await api("/packages/" + p.id, "DELETE"); setPk(await api("/packages")); });
  const usPkg = (u, id) => run("Paket uygulanıyor…", async () => { const r = await api("/users/" + u.id + "/package", "PUT", { package_id: Number(id) }); await usLoad(); setOkMsg(r.notes && r.notes.length ? "Uygulandı, ama: " + r.notes.join(" · ") : "Paket atandı, limitler sitelere uygulandı."); });
  const usImp = async (u) => (await confirmDialog(u.username + " adına oturum açılsın mı? Panel o müşterinin göreceği şekilde açılır; işlem denetim kaydına yazılır.", { okLabel: "Hesaba geç" })) && run("Geçiliyor…", async () => { await api("/users/" + u.id + "/impersonate", "POST", {}); location.reload(); });
  const impStop = () => run("Dönülüyor…", async () => { await api("/impersonate/stop", "POST", {}); location.reload(); });
  const usSites = (u, id, on) => run("Kaydediliyor…", async () => { const next = on ? [...(u.sites || []), id] : (u.sites || []).filter((x) => x !== id); await api("/users/" + u.id + "/sites", "PUT", { sites: next }); await usLoad(); });

  // e-posta
  useEffect(() => { if (page === "mail") api("/mail").then(setMl).catch(() => {}); }, [page]); // eslint-disable-line react-hooks/exhaustive-deps
  const mlCall = (label, path, method, body, ok) => run(label, async () => { const r = await api(path, method, body); setMl(r); setOkMsg(ok || (r.steps || []).join(" · ")); });
  const mlSetup = () => mlCall("E-posta kuruluyor… (paketler inebilir, birkaç dakika sürebilir)", "/mail/setup", "POST", { hostname: mlHost.trim() });
  const mlAddDom = () => mlCall("Alan adı ekleniyor…", "/mail/domains", "POST", { domain: mlDom.trim() }, "Alan adı eklendi. DNS kayıtlarını aşağıdan ekleyin.").then(() => setMlDom(""));
  const mlDelDom = async (d) => (await confirmDialog(d + " alan adı ve TÜM posta kutuları (iletiler dahil) silinsin mi? Bu geri alınamaz.", { danger: true })) && mlCall("Siliniyor…", "/mail/domains/" + d, "DELETE");
  const mlAddBox = () => mlCall("Posta kutusu oluşturuluyor…", "/mail/boxes", "POST", mlBox, "Posta kutusu oluşturuldu.").then(() => setMlBox({ ...mlBox, local: "", password: "" }));
  const mlDelBox = async (a) => { const [l, d] = a.split("@"); return (await confirmDialog(a + " ve içindeki tüm iletiler silinsin mi? Bu geri alınamaz.", { danger: true })) && mlCall("Siliniyor…", "/mail/boxes/" + d + "/" + l, "DELETE"); };
  const mlPass = async (a) => { const [l, d] = a.split("@"); const p = await promptDialog(a + " için yeni parola (en az 10 karakter):", { title: "Parola değiştir", type: "password", minLength: 10, okLabel: "Parola değiştir" }); return p && mlCall("Parola değiştiriliyor…", "/mail/boxes", "PUT", { domain: d, local: l, password: p }); };
  const mlAddAlias = () => mlCall("Takma ad ekleniyor…", "/mail/aliases", "POST", mlAl, "Takma ad eklendi.").then(() => setMlAl({ ...mlAl, local: "", dest: "" }));
  const mlDelAlias = (a) => { const [l, d] = a.split("@"); return mlCall("Siliniyor…", "/mail/aliases/" + d + "/" + l, "DELETE"); };
  const mlWeb = (on) => mlCall(on ? "Webmail kuruluyor… (paketler inebilir)" : "Webmail kapatılıyor…", "/mail/webmail", on ? "POST" : "DELETE", on ? {} : undefined);
  // assistant (user's own LLM key; read-only tools)
  const [as, setAs] = useState(null);
  const [asF, setAsF] = useState({ provider: "anthropic", model: "", base_url: "", key: "" });
  const [chat, setChat] = useState([]);
  const [chatIn, setChatIn] = useState("");
  useEffect(() => { if (page === "assistant" && me.role === "admin") api("/assistant").then((a) => { setAs(a); if (a.provider) setAsF((f) => ({ ...f, provider: a.provider, model: a.model, base_url: a.base_url || "" })); }).catch(() => {}); }, [page]); // eslint-disable-line react-hooks/exhaustive-deps
  const asSave = () => run("Kaydediliyor…", async () => { const a = await api("/assistant", "PUT", asF); setAs(a); setAsF({ ...asF, key: "" }); setOkMsg("Asistan ayarları kaydedildi."); });
  const asClear = async () => (await confirmDialog("Asistan ayarları ve API anahtarı silinsin mi?", { danger: true })) && run("Siliniyor…", async () => { await api("/assistant", "DELETE"); setAs({ configured: false }); setChat([]); });
  const asSend = () => { const q = chatIn.trim(); if (!q) return; const next = [...chat, { role: "user", content: q }]; setChat(next); setChatIn("");
    run("Asistan düşünüyor… (sunucuyu inceliyor olabilir)", async () => { try { const r = await api("/assistant/chat", "POST", { messages: next.map(({ role, content }) => ({ role, content })) }); setChat([...next, { role: "assistant", content: r.reply || "(boş yanıt)", tools: r.tools }]); } catch (e) { setChat([...next, { role: "assistant", content: "Hata: " + e.message, tools: [] }]); } }); };
  const [su, setSu] = useState();
  const [ver, setVer] = useState(null);
  const [ssl, setSsl] = useState();
  const [svc, setSvc] = useState();
  const summaryRequest = useRef(0);
  const loadSummary = useCallback(() => {
    const id = ++summaryRequest.current;
    const read = async (path, save) => {
      save(undefined);
      const result = await api(path).catch(() => null);
      if (id === summaryRequest.current) save(result);
    };
    return Promise.all([read("/ssl", setSsl), read("/updates", setSu), read("/services", setSvc), read("/version", setVer)]);
  }, []);
  useEffect(() => {
    if (page === "home" || page === "server") loadSummary();
  }, [page, loadSummary]);
  const suCall = (label, path) => run(label, async () => { const r = await api(path, "POST", {}); setSu(r); setOkMsg((r.steps || []).join(" · ")); });
  // Adminer
  const [ad, setAd] = useState(null); const [adHost, setAdHost] = useState(""); const [adCred, setAdCred] = useState(null);
  useEffect(() => { if (page === "server" && me.role === "admin") api("/adminer").then(setAd).catch(() => {}); }, [page]); // eslint-disable-line react-hooks/exhaustive-deps
  const adOn = () => run("Adminer kuruluyor… (paket inebilir)", async () => { const r = await api("/adminer", "POST", { host: adHost }); setAdCred(r); setAd({ enabled: true, host: r.host }); });
  const adOff = async () => (await confirmDialog("Adminer kapatılsın mı?", { danger: true, okLabel: "Kapat" })) && run("Kapatılıyor…", async () => { await api("/adminer", "DELETE"); setAd({ enabled: false, host: "" }); setAdCred(null); });
  // resource limits, traffic, services
  const [lm, setLm] = useState(null); const [lmF, setLmF] = useState({});
  const lmOpen = (site) => run("Limitler okunuyor…", async () => { const r = await api("/sites/" + site.id + "/limits"); setLm({ site, ...r }); setLmF({}); });
  const lmSave = () => run("Kaydediliyor…", async () => { const body = {}; for (const k of Object.keys(lmF)) if (lmF[k] !== "") body[k] = Number(lmF[k]); await api("/sites/" + lm.site.id + "/limits", "PUT", body); setOkMsg("Limitler uygulandı."); setLm(null); });
  const [tf, setTf] = useState(null);
  useEffect(() => { if (page === "server") api("/traffic").then(setTf).catch(() => setTf(null)); }, [page]);
  // password-protected paths
  const [pr, setPr] = useState(null); const [prF, setPrF] = useState({ path: "/", user: "", password: "" });
  const prOpen = (site) => run("Korumalı yollar okunuyor…", async () => setPr({ site, ...(await api("/sites/" + site.id + "/protect")) }));
  const prAdd = () => run("Koruma ekleniyor…", async () => { const r = await api("/sites/" + pr.site.id + "/protect", "POST", prF); setPr({ site: pr.site, ...r }); setPrF({ ...prF, password: "" }); setOkMsg("Koruma eklendi."); });
  const prDel = (path) => run("Koruma kaldırılıyor…", async () => { const r = await api("/sites/" + pr.site.id + "/protect?path=" + encodeURIComponent(path), "DELETE"); setPr({ site: pr.site, ...r }); });
  // git webhook
  const [hk, setHk] = useState(null);
  const hkDone = useRef(null);
  const hkOpen = (site, onClose) => run("Webhook durumu okunuyor…", async () => { hkDone.current = onClose || null; setHk({ site, ...(await api("/sites/" + site.id + "/hook")) }); });
  const hkOn = () => run("Webhook açılıyor…", async () => setHk({ site: hk.site, ...(await api("/sites/" + hk.site.id + "/hook", "POST", {})) }));
  const hkOff = () => run("Kapatılıyor…", async () => setHk({ site: hk.site, ...(await api("/sites/" + hk.site.id + "/hook", "DELETE")) }));
  // apps (Docker app store)
  const [ap, setAp] = useState(null);
  const [apDom, setApDom] = useState({});
  useEffect(() => { if (page === "apps") api("/apps").then(setAp).catch(() => {}); }, [page]); // eslint-disable-line react-hooks/exhaustive-deps
  const apCall = (label, path, method, body) => run(label, async () => { const r = await api(path, method, body); setAp(r); setOkMsg((r.steps || []).join(" · ")); return r; });
  const apInstall = (a) => apCall(a.name + " kuruluyor… (görüntü inebilir, birkaç dakika sürebilir)", "/apps", "POST", { app: a.slug, domain: (apDom[a.slug] || "").trim() }).then(async (r) => { if (!r) return; setApDom({ ...apDom, [a.slug]: "" }); if (r.gate_pass) await promptDialog("Uygulama, ilk hesabı siz oluşturana kadar parola kapısının arkasında: tarayıcı kullanıcı adı (bektos) ve aşağıdaki parolayı soracak. Parola yalnızca şimdi gösterilir, kaydedin. Hesabınızı oluşturduktan sonra Uygulamalar sayfasından \"Kapıyı aç\" ile uygulamayı herkese açın.", { title: "Uygulama parola kapısı", label: "Kapı parolası", defaultValue: r.gate_pass, okLabel: "Kaydettim" }); });
  const apGate = async (i) => { if (!(await confirmDialog(i.domain + " için parola kapısı konsun mu? Uygulama, kapıyı kaldırana kadar tarayıcıda kullanıcı adı ve parola soracak; kapı yalnızca ziyaretçileri durdurur, uygulamanın kendi hesaplarına dokunmaz.", { okLabel: "Kapıyı koy" }))) return; const r = await apCall("Kapı kuruluyor…", "/apps/" + i.id + "/gate", "POST", {}); if (r && r.gate_pass) await promptDialog("Uygulama parola kapısına alındı: tarayıcı kullanıcı adı (bektos) ve aşağıdaki parolayı soracak. Parola yalnızca şimdi gösterilir, kaydedin. Uygulamayı yeniden herkese açmak için \"Kapıyı aç\" kullanın.", { title: "Uygulama parola kapısı", label: "Kapı parolası", defaultValue: r.gate_pass, okLabel: "Kaydettim" }); };
  const apOpen = async (i) => { if (!(await confirmDialog(i.domain + " için parola kapısı kaldırılsın mı? Önce uygulamada yönetici hesabınızı oluşturduğunuzdan emin olun; kapı kalkınca site herkese açılır.", { okLabel: "Kapıyı aç" }))) return; return apCall("Kapı kaldırılıyor…", "/apps/" + i.id + "/open", "POST", {}); };
  const apRemove = async (i) => { const c = await choiceDialog(i.domain + " uygulaması kaldırılıyor. Uygulamanın verileri (dosyalar, veritabanı) ne olsun?", [{ value: "keep", label: "Kaldır, veriler saklansın", primary: true }, { value: "purge", label: "Kaldır ve verileri sil", danger: true }], { title: "Uygulamayı kaldır" }); if (!c) return; if (c === "purge" && !(await confirmDialog(i.domain + " uygulamasının TÜM verileri kalıcı olarak silinecek. Bu geri alınamaz.", { danger: true, okLabel: "Verileri de sil" }))) return; return apCall("Kaldırılıyor…", "/apps/" + i.id + (c === "purge" ? "?purge=1" : ""), "DELETE"); };
  const mlDns = (d) => run("DNS kayıtları yazılıyor…", async () => { const r = await api("/mail/dns", "POST", { domain: d }); setOkMsg(r.steps.join(" · ")); });

  // dns
  const dnsLoad = async () => { const d = await api("/dns"); setDns(d); setDnsIp(d.server_ip || ""); if (d.configured) { try { const z = await api("/dns/zones"); setZones(z); if (z.length && !zone) { setZone(z[0].id); setRecs(await api("/dns/zones/" + z[0].id + "/records")); } } catch (x) { setErr(x.message); } } };
  useEffect(() => { if (page === "dns") dnsLoad().catch(() => {}); }, [page]); // eslint-disable-line react-hooks/exhaustive-deps
  const dnsPick = (id) => run("Kayıtlar okunuyor…", async () => { setZone(id); setRecs(await api("/dns/zones/" + id + "/records")); });
  const dnsSave = () => run("Cloudflare doğrulanıyor…", async () => { setDns(await api("/dns", "PUT", { token: dnsTok.trim(), server_ip: dnsIp.trim() })); setDnsTok(""); await dnsLoad(); setOkMsg("Cloudflare bağlandı."); });
  const dnsIpSave = () => run("Kaydediliyor…", async () => { setDns(await api("/dns", "PUT", { server_ip: dnsIp.trim() })); setOkMsg("Sunucu IP adresi kaydedildi."); });
  const dnsOff = () => run("Kaldırılıyor…", async () => { setDns(await api("/dns", "DELETE")); setZones([]); setRecs([]); setZone(""); });
  const dnsAdd = () => run("Kayıt ekleniyor…", async () => { const b = { type: nr.type, name: nr.name.trim(), content: nr.content.trim(), ttl: Number(nr.ttl) || 1 }; if (nr.type === "MX") b.priority = Number(nr.priority); await api("/dns/zones/" + zone + "/records", "POST", b); setRecs(await api("/dns/zones/" + zone + "/records")); setNr({ ...nr, name: "", content: "" }); });
  const dnsDel = (id) => run("Siliniyor…", async () => { await api("/dns/zones/" + zone + "/records/" + id, "DELETE"); setRecs(await api("/dns/zones/" + zone + "/records")); });
  const dnsPoint = () => run("Kayıtlar ayarlanıyor…", async () => { const r = await api("/dns/point", "POST", { domain: pointDom.trim() }); setOkMsg(r.steps.join(" · ")); if (zone) setRecs(await api("/dns/zones/" + zone + "/records")); });

  // bildirimler: üst çubuktaki zil. Sunucudaki kutuyu dakikada bir (ve ekran/ zil bir şeyi değiştirince) yeniler.
  const nfLoad = useCallback(() => { if (isScoped(user.role)) return; api("/notifications?limit=12").then((r) => setNf({ items: r.items, unread: r.unread })).catch(() => {}); }, [user.role]);
  useEffect(() => { nfLoad(); const t = setInterval(nfLoad, 60000); window.addEventListener("bektos:notifications-changed", nfLoad); return () => { clearInterval(t); window.removeEventListener("bektos:notifications-changed", nfLoad); }; }, [nfLoad]);
  const nfRead = (ids) => api("/notifications/read", "POST", ids ? { ids } : { all: true }).then((r) => { setNf((x) => ({ unread: r.unread, items: x.items.map((n) => (!ids || ids.includes(n.id) ? { ...n, read: true } : n)) })); window.dispatchEvent(new Event("bektos:notifications-changed")); }).catch(() => {});
  const nfNotices = nf.items.map((n) => ({ id: n.id, title: n.title, body: n.body || n.site || "", time: new Date(n.at).toLocaleString(), tone: n.level === "crit" ? "neg" : n.level === "warn" ? "warn" : "info", unread: !n.read }));

  // firewall
  const fwSync = (r, keepForm) => { setFw(r); setFwLeft(r.pending ? r.pending_seconds : 0); if (!keepForm) setFwf({ deny: r.config.default_deny, ports: (r.config.ports || []).join(", "), blocked: r.config.blocked || [], egress: !!r.config.egress_log, egressMeta: !!r.config.egress_block_meta, loPorts: (r.config.egress_lo_ports || []).join(", ") }); };
  const fwLoad = () => api("/firewall").then((r) => fwSync(r, !!fwf.dirty)).catch(() => {});
  useEffect(() => { if (page === "firewall") api("/firewall").then((r) => fwSync(r, false)).catch(() => {}); }, [page]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { if (!fw?.pending) return; const t = setInterval(() => setFwLeft((n) => { if (n <= 1) { clearInterval(t); api("/firewall").then((r) => fwSync(r, false)).catch(() => {}); return 0; } return n - 1; }), 1000); return () => clearInterval(t); }, [fw?.pending]); // eslint-disable-line react-hooks/exhaustive-deps
  const fwPorts = () => fwf.ports.split(/[\s,]+/).filter(Boolean).map(Number);
  const fwApply = (blocked) => run("Güvenlik duvarı uygulanıyor…", async () => { const r = await api("/firewall", "PUT", { default_deny: fwf.deny, ports: fwPorts(), blocked: blocked || fwf.blocked, egress_log: !!fw?.config.egress_log, egress_block_meta: !!fw?.config.egress_block_meta, egress_block_local: !!fw?.config.egress_block_local, egress_lo_ports: fw?.config.egress_lo_ports || [] }); fwSync(r, false); if (r.steps?.length) setOkMsg(r.steps.join(" · ")); });
  // measurement mode is applied on its own, from the SAVED settings, so unsaved edits in the strict-mode form are not applied by accident
  const fwEgress = (patch) => run("Çıkış ayarı uygulanıyor…", async () => { const c = fw.config; const r = await api("/firewall", "PUT", { default_deny: c.default_deny, ports: c.ports || [], blocked: c.blocked || [], egress_log: !!c.egress_log, egress_block_meta: !!c.egress_block_meta, egress_block_local: !!c.egress_block_local, egress_lo_ports: c.egress_lo_ports || [], ...patch }); fwSync(r, true); setOkMsg(r.steps?.join(" · ") || "Tamam."); });
  const fwConfirm = () => run("Onaylanıyor…", async () => { fwSync(await api("/firewall/confirm", "POST", {}), false); setOkMsg("Güvenlik duvarı ayarı onaylandı."); });
  const fwCancel = () => run("Geri alınıyor…", async () => { fwSync(await api("/firewall/cancel", "POST", {}), false); setOkMsg("Önceki ayara dönüldü."); });
  const fwBlock = () => { const ip = fwIp.trim(); if (!ip) return; setFwIp(""); fwApply([...new Set([...fwf.blocked, ip])]); };
  const fwUnblock = (ip) => fwApply(fwf.blocked.filter((x) => x !== ip));
  const jailAct = (jail, ip, action) => run("fail2ban…", async () => { fwSync(await api("/firewall/jail", "POST", { jail, ip, action }), true); setBanIp(""); });
  const wpLoginSet = (on) => run("Giriş koruması ayarlanıyor…", async () => { const r = await api("/firewall/wplogin", "POST", { enabled: on }); fwSync(r, true); setOkMsg(r.steps.join(" · ")); });

  // monitoring
  const loadMon = useCallback((h) => api("/system/metrics?hours=" + h).then(setMon).catch(() => setMon(null)), []);
  useEffect(() => { if (isScoped(user.role)) return; loadMon(monH); const t = setInterval(() => loadMon(monH), 60000); return () => clearInterval(t); }, [loadMon, monH, user.role]);
  const loadUsage = (fresh) => run("Site kullanımı ölçülüyor…", async () => setUsage(await api("/system/usage" + (fresh ? "?fresh=1" : ""))));
  useEffect(() => { if (page === "monitor" && !usage) loadUsage(false); }, [page]); // eslint-disable-line react-hooks/exhaustive-deps

  // php
  const phSync = (r, site) => { setPh({ site, ...r }); setPhf({ version: r.version, memory_limit: r.settings.memory_limit || "", upload_max_filesize: r.settings.upload_max_filesize || "", post_max_size: r.settings.post_max_size || "", max_execution_time: r.settings.max_execution_time || "", max_input_vars: r.settings.max_input_vars || "" }); };
  const phOpen = (s) => run("PHP ayarları okunuyor…", async () => phSync(await api("/sites/" + s.id + "/php"), s));
  const phSave = async () => { if (phf.version !== ph.version && !(await confirmDialog("PHP " + ph.version + " → " + phf.version + " sürümüne geçilsin mi?\nÖnce yapılandırma denenir; site yanıt vermezse kendiliğinden eski sürüme dönülür. Eklentiniz yeni sürümle uyumlu olmayabilir.", { okLabel: "Sürümü değiştir" }))) return;
    run("PHP ayarları uygulanıyor…", async () => { const n = (v) => Number(v) || 0; const r = await api("/sites/" + ph.site.id + "/php", "PUT", { version: phf.version, settings: { memory_limit: phf.memory_limit, upload_max_filesize: phf.upload_max_filesize, post_max_size: phf.post_max_size, max_execution_time: n(phf.max_execution_time), max_input_vars: n(phf.max_input_vars) } }); phSync(r, ph.site); setOkMsg(r.steps.join(" · ")); }); };

  // cron
  const crOpen = (s) => run("Görevler okunuyor…", async () => { setCrLog(null); setCr({ site: s, ...(await api("/sites/" + s.id + "/cron")) }); });
  const crAdd = () => run("Görev ekleniyor…", async () => { const sch = crf.preset === "custom" ? crf.schedule : crf.preset; const r = await api("/sites/" + cr.site.id + "/cron", "POST", { schedule: sch, command: crf.command, label: crf.label }); setCr({ site: cr.site, ...r }); setCrf({ ...crf, command: "", label: "" }); });
  const crDel = async (j) => { if (!(await confirmDialog("Bu görev silinsin mi?", { danger: true }))) return; run("Siliniyor…", async () => { const r = await api("/sites/" + cr.site.id + "/cron/" + j.id, "DELETE"); setCr({ site: cr.site, ...r }); }); };
  const crWP = (on) => run("WordPress cron ayarı değişiyor…", async () => { const r = await api("/sites/" + cr.site.id + "/cron/wp", "POST", { enabled: on }); setCr({ site: cr.site, ...r }); });
  const crShowLog = () => run("Günlük okunuyor…", async () => { const r = await api("/sites/" + cr.site.id + "/cron/log"); setCrLog(r.log || "(boş)"); });

  // remote storage
  const rmSave = async () => { if (rmf.clear_passphrase && !(await confirmDialog("Şifreleme kapatılsın mı? Yeni yedekler şifresiz yüklenir; uzaktaki mevcut şifreli kopyalar parola olmadan açılamaz.", { danger: true, okLabel: "Şifrelemeyi kapat" }))) return; run("Bağlantı deneniyor…", async () => { setRm(await api("/remote", "PUT", { ...rmf, keep: Number(rmf.keep) || 14 })); setRmf({ ...rmf, secret_key: "", passphrase: "", clear_passphrase: false }); setOkMsg("Bağlantı denendi ve ayarlar kaydedildi."); }); };
  const rmTest = () => run("Bağlantı deneniyor…", async () => { await api("/remote/test", "POST", {}); setOkMsg("Bağlantı çalışıyor."); });
  const rmClear = async () => { if (!(await confirmDialog("Uzak yedek kapatılsın mı? Uzaktaki mevcut yedekler silinmez, yeni yedekler yüklenmez.", { danger: true, okLabel: "Kapat" }))) return; run("Kapatılıyor…", async () => { await api("/remote", "DELETE"); await rmLoad(); setOkMsg("Uzak yedek kapatıldı."); }); };

  // database
  const dbOpen = (site) => run("Veritabanı okunuyor…", async () => setDbi({ site, info: await api("/sites/" + site.id + "/db") }));
  const dbClean = async (op, what) => { if (op !== "optimize" && op !== "transients" && !(await confirmDialog(what + " kalıcı olarak silinsin mi?\nÖnce otomatik yedek alınır; gerekirse Yedekler'den geri dönebilirsiniz.", { danger: true }))) return;
    run("Veritabanı temizleniyor…", async () => { const r = await api("/sites/" + dbi.site.id + "/db/clean", "POST", { op }); setOkMsg(r.steps.join(" · ")); await dbOpen(dbi.site); }); };

  // clone / push
  const clOpen = (site) => run("Yedekler okunuyor…", async () => setCl({ site, domain: "", staging: true, backup: "", backups: await api("/sites/" + site.id + "/backups") }));
  const clRun = () => run("Kopyalanıyor… (1-10 dk sürebilir)", async () => { const r = await api("/sites/" + cl.site.id + "/clone", "POST", { domain: cl.domain, staging: cl.staging, ...(cl.backup ? { backup: cl.backup } : {}) }); setCl(null); setRes({ title: "Klon hazır", steps: r.steps, creds: r.credentials }); bumpBk(); load(); });
  const puOpen = (site) => { const others = sites.filter((x) => wp(x) && x.id !== site.id); if (!others.length) { setErr("Aktarılacak başka bir WordPress sitesi yok."); return; } setPu({ site, target: others[0].id, what: "code", confirm: "" }); };
  const puTarget = pu && sites.find((x) => x.id === Number(pu.target));
  const puRun = () => run("Aktarılıyor…", async () => { const r = await api("/sites/" + pu.site.id + "/push", "POST", { target_id: Number(pu.target), what: pu.what, confirm_domain: pu.confirm }); setPu(null); setRes({ title: "Canlıya aktarıldı", steps: r.steps }); bumpBk(); });


  // security: vulnerability DB, account, tokens
  const saveKey = () => { setVmsg(""); api("/vuln/key", "PUT", { key }).then(() => { setKey(""); setVmsg("Anahtar kaydedildi."); loadVuln(); }).catch((x) => setVmsg(x.message)); };
  const updateVuln = (source) => { setVmsg(""); api("/vuln/update", "POST", typeof source === "string" ? { source } : {}).then(loadVuln).catch((x) => setVmsg(x.message)); };
  const refreshMe = () => api("/me").then(setMe).catch(() => {});
  useEffect(() => { const on = () => { api("/me").then(setMe).catch(() => {}); }; window.addEventListener("bektos:me-changed", on); return () => window.removeEventListener("bektos:me-changed", on); }, []); // bayi markası değişince üst köşe hemen güncellenir
  const start2fa = () => run("Hazırlanıyor…", async () => setSec(await api("/2fa/setup", "POST", {})));
  const enable2fa = () => run("Doğrulanıyor…", async () => { const r = await api("/2fa/enable", "POST", { code: secCode }); setRecov(r.recovery_codes); setSec(null); setSecCode(""); refreshMe(); });
  const disable2fa = () => run("Kapatılıyor…", async () => { await api("/2fa/disable", "POST", { password: secPw, code: secCode }); setSecPw(""); setSecCode(""); setOkMsg("2FA kapatıldı."); refreshMe(); });
  const changePw = () => { if (pw1 !== pw2) { setErr("Yeni parolalar aynı değil."); return; }
    run("Parola değişiyor…", async () => { await api("/password", "POST", { current: secPw, new: pw1, ...(me.totp_enabled ? { code: secCode } : {}) }); setPw1(""); setPw2(""); setSecPw(""); setSecCode(""); setOkMsg("Parola değişti; diğer tüm oturumlar kapatıldı."); }); };

  const nav0 = [
    { id: "home", label: "Anasayfa", icon: I.LayoutDashboard, group: "Genel", keywords: "ana sayfa özet dashboard" },
    { id: "tools", label: "Araç dizini", icon: I.Search, group: "Genel", keywords: "araçlar tüm araçlar dizin liste ara" },
    { id: "sites", label: "Siteler", icon: I.Server, badge: sites.length, group: "Web", keywords: "site wordpress web alan adı" },
    { id: "apps", label: "Uygulamalar", icon: I.Puzzle, group: "Web", keywords: "uygulama node nextjs next.js" },
    { id: "dns", label: "Alan adı / DNS", icon: I.Globe, group: "Web", keywords: "dns cloudflare kayıt" },
    { id: "mail", label: "E-posta", icon: I.Mail, group: "Web", keywords: "eposta e-posta mail posta kutusu webmail" },
    { id: "backup", label: "Yedekleme", icon: I.CloudServer, group: "Web", keywords: "yedek yedekleme geri yükle" },
    { id: "security", label: "Güvenlik", icon: I.Shield, group: "Güvenlik", keywords: "güvenlik tarama zafiyet zararlı malware 2fa" },
    { id: "firewall", label: "Güvenlik duvarı", icon: I.FileShield, group: "Güvenlik", keywords: "güvenlik duvarı waf fail2ban nftables" },
    { id: "server", label: "Sunucu", icon: I.Gauge, group: "Sunucu", keywords: "sunucu servis güncelleme sistem" },
    { id: "monitor", label: "İzleme", icon: I.ActivityI, group: "Sunucu", keywords: "izleme cpu bellek disk metrik" },
    { id: "users", label: "Kullanıcılar", icon: I.Users, group: "Hesap", keywords: "kullanıcı müşteri rol izleyici" },
    { id: "assistant", label: "Asistan", icon: I.Robot, group: "Hesap", keywords: "asistan yapay zeka ai" },
    { id: "settings", label: "Ayarlar", icon: I.Settings, group: "Hesap", keywords: "ayarlar hesap parola 2fa iki adımlı api token bildirim webhook" },
  ];
  Object.entries(SCREENS).forEach(([id, s]) => { const it = { id, secondary: true, label: (s.roleLabels && s.roleLabels[me.role]) || s.label, icon: s.icon, group: s.group, roles: s.roles, keywords: s.keywords }; const at = s.after ? nav0.findIndex((n) => n.id === s.after) : -1; if (at >= 0) nav0.splice(at + 1, 0, it); else nav0.push(it); });
  // clients see only their sites; viewers everything but user management; admins everything
  const nav = nav0.filter((n) => me.role === "admin" || (me.role === "viewer" && n.id !== "users" && n.id !== "assistant" && (!SCREENS[n.id] || (n.roles || []).includes("viewer"))) || (isScoped(me.role) && (n.id === "sites" || n.id === "settings" || (SCREENS[n.id] && screenAllowed(n.id, me.role)))));
  const footer = [{ id: "settings", label: "Ayarlar", icon: I.Settings }];
  useEffect(() => { // sekme başlığı: geri/ileri geçmişinde ve açık sekmeler arasında hangi sayfa olduğu anlaşılsın
    const label = page === "site" ? sites.find((x) => x.id === siteId)?.domain : page === "newsite" ? "Yeni site" : nav0.find((n) => n.id === page)?.label;
    document.title = (label ? label + " · " : "") + (me.brand?.name || "bektOS");
  }, [page, siteId, sites, me.brand?.name]); // eslint-disable-line react-hooks/exhaustive-deps
  const statusTone = (s) => (["active", "running", "ok", "ready", "deployed"].includes(String(s).toLowerCase()) ? "pos" : String(s).toLowerCase() === "suspended" ? "warn" : "neutral");

  const siteActions = (s) => [
    { label: "Yedekler", icon: I.Download, onClick: () => openBackups(s), hidden: phpApp(s) },
    { label: "Dosyalar", icon: I.FileText, onClick: () => { openFileManagerFor(s.id); setPage("file_manager"); }, hidden: phpApp(s) },
    { label: "Veritabanı", icon: I.Database, onClick: () => dbOpen(s), hidden: !wp(s) },
    { label: "Klonla", icon: I.LayoutGrid, onClick: () => clOpen(s), hidden: !wp(s) || me.role === "reseller" },
    { label: "Canlıya aktar", icon: I.ArrowUp, onClick: () => puOpen(s), hidden: !wp(s) || me.role === "reseller" },
    { label: "Güncelle", icon: I.Refresh, onClick: () => updateWP(s), hidden: !wp(s) },
    { label: "Güvenlik taraması", icon: I.Bug, onClick: () => scan(s), hidden: !wp(s) },
    { label: "Yeniden yayınla", icon: I.Play, onClick: () => deploy(s), hidden: wp(s) || s.kind === "static" || phpApp(s) },
    { label: "Günlük", icon: I.FileText, onClick: () => showLogs(s), hidden: wp(s) || s.kind === "static" || phpApp(s) },
    { label: "PHP ayarları", icon: I.Gauge, onClick: () => phOpen(s), hidden: !wp(s) },
    { label: "Önbellek (Redis)", icon: I.Gauge, onClick: () => caOpen(s), hidden: !wp(s) },
    { label: "Kaynak limitleri", icon: I.Gauge, onClick: () => lmOpen(s), hidden: s.kind === "static" || phpApp(s) },
    { label: "Dizin koruması", icon: I.Shield, onClick: () => prOpen(s) },
    { label: "Git webhook", icon: I.Play, onClick: () => hkOpen(s), hidden: wp(s) || s.kind === "static" || phpApp(s) },
    { label: "SFTP erişimi", icon: I.Download, onClick: () => sfOpen(s), hidden: s.kind === "static" },
    { label: "Zamanlı görevler", icon: I.Clock, onClick: () => crOpen(s), hidden: s.kind === "static" || phpApp(s) },
    { label: "Askıya al", icon: I.Clock, onClick: () => suspend(s), hidden: me.role !== "admin" || s.status === "suspended" || phpApp(s) },
    { label: "Geri aç", icon: I.Play, onClick: () => resume(s), hidden: me.role !== "admin" || s.status !== "suspended" },
    { label: "Sil", icon: I.Trash, onClick: () => del(s), danger: true },
  ];

  const ui = { Card, PageHeader, Btn, Note, Txt, Field, Pill, FieldRow, Switch, IconBadge, EmptyState, StatCard };
  const siteH = {
    run, ok: setOkMsg, goto: setPage, open: (s) => { setSiteId(Number(s.id)); setPage("site"); }, siteActions, suspend, resume, reload: load,
    backupNow: (s) => run("Yedek alınıyor…", async () => { const r = await bkWait(s.id, "Yedek alınıyor…", await api("/sites/" + s.id + "/backups", "POST", {})); if (r.remote_error) setErr("Yedek alındı ama uzağa kopyalanamadı: " + r.remote_error); else setOkMsg("Yedek alındı."); }),
    updateWP, deploy, scan, del,
    backups: openBackups, db: dbOpen, clone: clOpen, push: puOpen, php: (s) => { setSiteId(Number(s.id)); setPage("site"); setSub("php"); }, cache: caOpen, limits: lmOpen, protect: prOpen, hook: hkOpen, sftp: sfOpen, extradb: exOpen, cron: crOpen, logs: showLogs,
    files: (s) => { openFileManagerFor(s.id); setPage("file_manager"); },
    malware: (s) => { malScan(s); setPage("security"); }, remove: del,
  };

  return (
    <AppShell brand={me.brand?.name || "bektOS"} brandLogo={me.brand?.logo_url || undefined} workspace={me.brand?.name || "bektOS"} layout="panel" screen={page} canCreateSite={me.role === "admin" || me.role === "reseller"} nav={nav.filter((n) => n.id !== "settings")} footer={footer} page={page === "site" || page === "newsite" ? "sites" : page} onNavigate={setPage} user={{ name: me.username, email: ROLE_LABEL[me.role] || me.role, initials: me.username.slice(0, 2).toUpperCase() }}
      notifications={nfNotices} notifyFeed={isScoped(me.role) ? undefined : { unread: nf.unread, onRead: (id) => nfRead([id]), onReadAll: () => nfRead(null), onViewAll: () => setPage("notifications") }}
      onSignOut={async () => { await api("/logout", "POST", {}); onLogout(); }}
      commands={[
        ...(me.role === "admin" || me.role === "reseller" ? [{ id: "new", label: "Yeni site ekle", icon: I.Plus, run: () => setPage("newsite") }] : []),
        ...sites.map((x) => ({ id: "site-" + x.id, label: x.domain, icon: I.Server, run: () => { setSiteId(Number(x.id)); setPage("site"); } })),
      ]}>
      {(mon?.alerts || []).map((a) => <div key={a.kind} className="bk-banner" data-tone={a.level === "crit" ? "neg" : "warn"}><span className="bk-banner-content"><I.Shield size={18} />{a.message}</span><button className="ig-ghost" onClick={() => setPage("monitor")}>İzleme</button></div>)}
      {busyMsg && <div className="bk-banner" data-tone="info"><span className="bk-banner-content"><I.Refresh size={18} />{busyMsg}</span></div>}
      {err && <div className="bk-banner" data-tone="neg"><span className="bk-banner-content" role="alert"><I.X size={18} />{err}</span><button className="ig-ghost" onClick={() => setErr("")}>Kapat</button></div>}
      {me.impersonating && <div className="bk-banner" data-tone="warn"><span>{me.username} hesabını yönetici olarak görüntülüyorsunuz.</span><button className="ig-ghost" onClick={impStop}>Yönetici hesabıma dön</button></div>}
      {okMsg && <div className="bk-banner" data-tone="pos"><span className="bk-banner-content" role="status"><I.Check size={18} />{okMsg}</span><button className="ig-ghost" onClick={() => setOkMsg("")}>Kapat</button></div>}

      {page === "sites" && <>
        <PageHeader title="Siteler" sub="Sitelerinizi, uygulamalarınızı ve yayın durumlarını tek yerden yönetin." actions={me.role === "client" ? undefined : <div style={{ display: "flex", gap: 8 }}>{me.role !== "reseller" && <Btn onClick={imOpen}>İçe aktar</Btn>}<button className="ig-primary" onClick={() => setPage("newsite")}><I.Plus size={15} />Yeni site</button></div>} />
        <div className="bk-summary-strip"><StatCard label="Toplam site" value={sites.length} icon={I.Globe} tone="orange" /><StatCard label="Etkin siteler" value={sites.filter((s) => statusTone(s.status) === "pos").length} icon={I.Check} tone="green" /><StatCard label="WordPress" value={sites.filter(wp).length} icon={I.Layers} tone="blue" /><StatCard label="Askıdaki siteler" value={sites.filter((s) => s.status === "suspended").length} icon={I.Pause} tone="amber" /></div>
        <DataTable title="Siteleriniz" rows={sites.map((s) => ({ ...s, id: String(s.id) }))}
          tabs={{ label: "Tür", value: (s) => KINDS[s.kind] || s.kind, options: [...new Set(sites.map((s) => KINDS[s.kind] || s.kind))] }}
          searchText={(s) => s.domain} empty="Henüz site yok. “Yeni site” ile başlayın."
          columns={[{ key: "domain", label: "Alan adı", sort: (s) => s.domain, render: (s) => <button type="button" className="ig-link" style={{ background: "none", border: 0, padding: 0, cursor: "pointer", font: "inherit", fontWeight: 600, color: "inherit", textDecoration: "underline", textUnderlineOffset: 3 }} onClick={() => { setSiteId(Number(s.id)); setPage("site"); }}>{s.domain}</button> },
            { key: "kind", label: "Tür", render: (s) => <Pill>{KINDS[s.kind] || s.kind}</Pill> },
            { key: "status", label: "Durum", render: (s) => <Pill tone={statusTone(s.status)}>{s.status === "suspended" ? "askıda" : s.status}</Pill> }]}
          actions={(s) => siteActions(sites.find((x) => String(x.id) === s.id))} />
      </>}

      {page === "newsite" && <NewSite ui={ui} api={api} parseEnv={parseEnv} kinds={me.role === "reseller" ? ["wordpress", "static"] : undefined} busy={busyMsg} onRun={run} onCancel={() => setPage("sites")} onDone={siteCreated} />}

      {page === "site" && (() => { const cur = sites.find((x) => x.id === siteId); return cur ? <SitePage ui={ui} api={api} site={cur} tab={sub} onTab={setSub} bkRev={bkRev} busy={busyMsg} canEdit={me.role === "admin"} canScan={me.role !== "viewer"} onBack={() => setPage("sites")} h={siteH} /> : !sitesLoaded ? <Note>Okunuyor…</Note> : <><PageHeader title="Site bulunamadı" sub="Adres eski olabilir ya da bu siteye erişiminiz yok." actions={<Btn onClick={() => setPage("sites")}>← Siteler</Btn>} /></>; })()}

      {page === "security" && <>
        <PageHeader title="Güvenlik" sub="Bilinen eklenti ve tema açıklarını sitelerinizde arayın." />
        <Card title="Zafiyet veritabanı (bektoswp)" action={<Pill tone={vs?.loaded ? "pos" : "warn"}>{vs?.loaded ? vs.records + " kayıt" : "yüklü değil"}</Pill>}
          sub="Veri ücretsiz kaynaklardan (ABD NVD + topluluk kayıtları) derlenir, anahtar gerekmez. İlk indirme birkaç dakika sürer, sonra günde bir otomatik güncellenir.">
          <div className="bk-stack">
            {vs?.loaded && <Note>Son güncelleme: {dt(vs.updated_at)}</Note>}
            <div><Btn kind="primary" disabled={vs?.updating} onClick={() => updateVuln()}>{vs?.updating ? "Güncelleniyor… " + (vs.progress || "") : "Veritabanını şimdi güncelle"}</Btn></div>
            {(vs?.error || vmsg) && <div className="bk-banner" data-tone="neg">{vs?.error || vmsg}</div>}
            <details><summary className="ig-muted" style={{ cursor: "pointer" }}>İsteğe bağlı: Wordfence kaynağı (ek veri)</summary>
              <div className="bk-stack" style={{ marginTop: 10 }}><Note>Kendi ücretsiz Wordfence API anahtarınız varsa onu da kullanabilirsiniz. Anahtarı kimseyle paylaşmayın.</Note>
                <Txt v={key} set={setKey} type="password" placeholder={vs?.key_set ? "Anahtar kayıtlı (değiştirmek için yenisini yazın)" : "Wordfence API anahtarı"} autoComplete="off" />
                <div style={{ display: "flex", gap: 8 }}><Btn kind="primary" disabled={!key} onClick={saveKey}>Kaydet</Btn><Btn disabled={!vs?.key_set || vs?.updating} onClick={() => updateVuln("wordfence")}>Wordfence'ten yükle</Btn></div></div></details>
          </div>
        </Card>
        <ScanCenter ui={ui} api={api} sites={sites} canScan={me.role === "admin"} busy={busyMsg} fresh={report} onShown={() => setReport(null)} />
        <Card title="İstek filtresi (temel WAF)" action={<Pill tone={waf?.waf ? "pos" : "neutral"}>{waf?.waf ? "açık" : "kapalı"}</Pill>}
          sub="Tüm sitelerde yol gezintisi (../), SQL enjeksiyonu (union select), <script> ve /etc/passwd denemelerini ve sqlmap/nikto/wpscan gibi tarayıcıları 403 ile durdurur. Tam bir WAF değildir; tanınmış saldırı denemelerini eler. Nadiren meşru bir isteği engelleyebilir; sorun olursa kapatın.">
          <Switch on={!!waf?.waf} onChange={wafSet} label="İstek filtresi" />
        </Card>
        <Card title="Zararlı yazılım taraması" sub="Sitelerin PHP dosyalarında web shell, kodlanmış eval, gizli spam bağlantıları ve yükleme klasöründeki PHP dosyalarını arar; WordPress çekirdeğini resmî sürümle karşılaştırır; ClamAV kuruluysa onu da çalıştırır.">
          {sites.filter((s) => wp(s) || s.kind === "node" || s.kind === "nextjs").length === 0 && <Note>Taranacak site yok.</Note>}
          {sites.filter((s) => wp(s) || s.kind === "node" || s.kind === "nextjs").map((s) => (<div className="ig-list-row" key={s.id}><span className="ig-strong" style={{ flex: 1 }}>{s.domain}</span><Btn disabled={!!busyMsg || (!!malJob && malJob.id !== s.id)} onClick={() => malScan(s)}>Tara</Btn></div>))}
          {malJob && <Note>{malJob.domain + " taranıyor… " + (malJob.step ? "(" + malJob.step + ") " : "")}Büyük sitelerde saatler sürebilir; sayfayı kapatsanız da tarama sunucuda sürer ve bulgu çıkarsa bildirim gelir. Sonucu görmek için bu sayfada bekleyin ya da sonra o site için "Tara"ya yeniden basın: çalışan taramaya bağlanır.</Note>}
        </Card>
        {mal && <Card title={"Tarama sonucu: " + mal.domain} action={<Pill tone={mal.findings.length || mal.core_modified.length ? "neg" : "pos"}>{mal.findings.length + mal.core_modified.length} bulgu</Pill>}
          sub={"Çekirdek karşılaştırması: " + (mal.core_checked ? "yapıldı" : "yapılamadı (WordPress değilse ya da ağ yoksa)") + " · ClamAV: " + (mal.clamav === "skipped" ? "kurulu değil" : mal.clamav === "clean" ? "temiz" : mal.clamav === "error" ? "hata (tarama tamamlanamadı)" : "bulgu var")}>
          {mal.incomplete && <Note>Tarama tamamlanamadı (zaman aşımı ya da araç hatası): aşağıdaki sonuç eksik olabilir, "bulgu yok" temiz anlamına gelmez. Tekrar deneyin ya da sunucuda ClamAV imza veritabanını denetleyin.</Note>}
          {mal.findings.length === 0 && mal.core_modified.length === 0 && !mal.incomplete && <Note>Şüpheli bir şey bulunamadı. Bu, sitenin temiz olduğunun garantisi değildir.</Note>}
          {mal.truncated && <Note>Çok fazla bulgu var; ilk 200'ü gösteriliyor.</Note>}
          {mal.findings.map((f, i) => <div className="ig-list-row" key={"f" + i} style={{ alignItems: "flex-start" }}><div style={{ flex: 1, minWidth: 0 }}><code style={{ wordBreak: "break-all" }}>{f.file}{f.line ? ":" + f.line : ""}</code> <Pill tone={f.severity === "medium" ? "warn" : "neg"}>{f.rule}</Pill>{f.snippet && <Note>{f.snippet}</Note>}</div><Btn disabled={!!busyMsg} onClick={() => quar(f.file)}>Karantinaya al</Btn></div>)}
          {mal.core_modified.map((f) => <div className="ig-list-row" key={"c" + f}><div style={{ flex: 1 }}><code>{f}</code> <Pill tone="neg">çekirdek dosyası değişmiş ya da fazladan</Pill></div><Btn disabled={!!busyMsg} onClick={() => quar(f)}>Karantinaya al</Btn></div>)}
          {mal.core_modified.length > 0 && <div style={{ marginTop: 8 }}><Btn kind="primary" disabled={!!busyMsg} onClick={coreFix}>Çekirdeği onar (yeniden indir)</Btn></div>}
        </Card>}
      </>}

      {page === "backup" && <>
        <PageHeader title="Yedekleme" sub="Zamanlaması olmayan siteler her gün yedeklenir (son 7 yedek saklanır). Site başına zamanlama, saklama sayısı, kapsam, tek dosya geri yükleme ve indirme için “Yedek yöneticisi”ni kullanın." actions={<Btn kind="primary" onClick={() => setPage("backup_manager")}>Yedek yöneticisi</Btn>} />
        <Card title="Uzak yedek (sunucu dışına kopya)" action={<Pill tone={rm?.configured ? "pos" : "neutral"}>{rm?.configured ? "açık" + (rm.encrypted ? " · şifreli" : " · şifresiz") : "kapalı"}</Pill>}
          sub="Yedekler aynı diskte kalırsa disk giderken onlar da gider. Amazon S3, Cloudflare R2, Backblaze B2, Hetzner, MinIO gibi S3 uyumlu bir depoya otomatik kopya alınır. Parola girerseniz dosyalar yüklenmeden önce şifrelenir; parolayı kaybederseniz yedekler açılamaz.">
          <div className="bk-stack">
            {rm?.configured && <FieldRow label="Kova" value={rm.bucket + (rm.prefix ? " / " + rm.prefix : "")} />}
            <div className="bk-form">
              <Field label="Adres (AWS için boş bırakın)"><Txt v={rmf.endpoint} set={(v) => setRmf({ ...rmf, endpoint: v })} placeholder="https://…" /></Field>
              <Field label="Bölge"><Txt v={rmf.region} set={(v) => setRmf({ ...rmf, region: v })} placeholder="us-east-1, auto…" /></Field>
              <Field label="Kova (bucket)"><Txt v={rmf.bucket} set={(v) => setRmf({ ...rmf, bucket: v })} /></Field>
              <Field label="Klasör öneki (isteğe bağlı)"><Txt v={rmf.prefix} set={(v) => setRmf({ ...rmf, prefix: v })} /></Field>
              <Field label="Erişim anahtarı"><Txt v={rmf.access_key} set={(v) => setRmf({ ...rmf, access_key: v })} autoComplete="off" /></Field>
              <Field label="Gizli anahtar"><Txt v={rmf.secret_key} set={(v) => setRmf({ ...rmf, secret_key: v })} type="password" placeholder={rm?.configured ? "Boş = değiştirme" : ""} autoComplete="new-password" /></Field>
              <Field label="Şifreleme parolası (önerilir)"><Txt v={rmf.passphrase} set={(v) => setRmf({ ...rmf, passphrase: v, clear_passphrase: v ? false : rmf.clear_passphrase })} type="password" placeholder={rm?.encrypted ? "Boş = mevcut parolayı koru" : ""} autoComplete="new-password" /></Field>
              {rm?.configured && rm.encrypted && <label style={{ display: "flex", gap: 8, alignItems: "center" }}><input type="checkbox" checked={rmf.clear_passphrase} onChange={(e) => setRmf({ ...rmf, clear_passphrase: e.target.checked, passphrase: e.target.checked ? "" : rmf.passphrase })} />Şifrelemeyi kapat (yeni yedekler şifresiz yüklenir)</label>}
              <Field label="Saklanacak yedek sayısı"><Txt v={rmf.keep} set={(v) => setRmf({ ...rmf, keep: v })} type="number" min="1" /></Field>
            </div>
            <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
              <Btn kind="primary" disabled={!!busyMsg || !rmf.bucket || !rmf.access_key} onClick={rmSave}>Denemeyle kaydet</Btn>
              {rm?.configured && <><Btn disabled={!!busyMsg} onClick={rmTest}>Bağlantıyı dene</Btn><Btn kind="danger" onClick={rmClear}>Kapat</Btn></>}
            </div>
          </div>
        </Card>
      </>}

      {page === "users" && me.role === "admin" && <>
        <PageHeader title="Kullanıcılar" sub="Müşteri ya da ekip arkadaşlarınız için hesap açın. Müşteri yalnızca kendisine verdiğiniz siteleri görür ve yönetir." actions={<Btn onClick={() => setPage("user_access")}>Erişim, oturumlar ve giriş geçmişi</Btn>} />
        <Card title="Roller" sub="Yönetici: her şey. İzleyici: her şeyi görür, hiçbir şeyi değiştiremez (dosya içeriklerini göremez). Müşteri: yalnızca atanan sitelerin yedek, dosya, veritabanı, PHP, zamanlı görev işlemleri; site oluşturamaz/silemez, sunucu ayarlarına giremez." />
        <Card title="Yeni kullanıcı">
          <div className="bk-stack">
            <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
              <div style={{ flex: "1 1 160px" }}><Txt v={nu.username} set={(v) => setNu({ ...nu, username: v })} placeholder="kullanıcı adı" /></div>
              <div style={{ flex: "1 1 180px" }}><Txt v={nu.password} set={(v) => setNu({ ...nu, password: v })} type="password" placeholder="parola (en az 10)" autoComplete="new-password" /></div>
              <div style={{ flex: "1 1 200px" }}><Txt v={nu.email} set={(v) => setNu({ ...nu, email: v })} type="email" placeholder="e-posta (isteğe bağlı)" autoComplete="off" /></div>
              <select className="ig-field" style={{ width: 160 }} value={nu.role} onChange={(e) => setNu({ ...nu, role: e.target.value })}><option value="client">Müşteri</option><option value="viewer">İzleyici</option><option value="admin">Yönetici</option></select>
            </div>
            {nu.role === "client" && <div><Note>Erişebileceği siteler:</Note>{sites.map((s) => <label key={s.id} style={{ display: "flex", gap: 8, alignItems: "center" }}><input type="checkbox" checked={nu.sites.includes(s.id)} onChange={(e) => setNu({ ...nu, sites: e.target.checked ? [...nu.sites, s.id] : nu.sites.filter((x) => x !== s.id) })} />{s.domain}</label>)}</div>}
            <div><Btn kind="primary" disabled={!!busyMsg || nu.username.trim().length < 3 || nu.password.length < 10} onClick={usAdd}>Oluştur</Btn></div>
          </div>
        </Card>
        <Card title="Paketler" sub="Müşterilere atanan hosting planları: izin verilen site sayısı ve her siteye uygulanan kaynak limitleri. 0 ya da boş = sınırsız / değiştirme.">
          {pk.length === 0 && <Note>Paket yok.</Note>}
          {pk.map((p) => <div className="ig-list-row" key={p.id}><span className="ig-strong" style={{ flex: 1 }}>{p.name}</span><span>{p.max_sites || "∞"} site · {p.php_workers || "–"} PHP işçisi · {p.db_connections || "–"} DB bağlantısı · {p.memory_mb || "–"} MB · %{p.cpu_percent || "–"} işlemci</span><Btn disabled={!!busyMsg} onClick={() => pkDel(p)}>Sil</Btn></div>)}
          <div style={{ display: "flex", gap: 8, flexWrap: "wrap", marginTop: 10 }}>
            {[["name", "paket adı", "1 1 140px"], ["max_sites", "site sayısı", "0 1 100px"], ["php_workers", "PHP işçisi", "0 1 100px"], ["db_connections", "DB bağlantısı", "0 1 110px"], ["memory_mb", "bellek MB", "0 1 100px"], ["cpu_percent", "işlemci %", "0 1 100px"]].map(([k, ph, fl]) => <div key={k} style={{ flex: fl }}><Txt v={pkF[k]} set={(v) => setPkF({ ...pkF, [k]: v })} placeholder={ph} /></div>)}
            <Btn kind="primary" disabled={!!busyMsg || pkF.name.trim().length < 2} onClick={pkAdd}>Paket ekle</Btn>
          </div>
        </Card>
        <Card title="Hesaplar">
          {us.map((u) => <div key={u.id} className="bk-stack" style={{ borderTop: "1px solid var(--ig-border, #e5e5e5)", padding: "10px 0" }}>
            <div style={{ display: "flex", gap: 8, alignItems: "center" }}><span className="ig-strong" style={{ flex: 1 }}>{u.username}{u.email && <span className="ig-muted"> · {u.email}</span>}</span><Pill tone={u.role === "admin" ? "pos" : "neutral"}>{u.role === "admin" ? "yönetici" : u.role === "viewer" ? "izleyici" : u.role === "reseller" ? "bayi" : "müşteri"}</Pill>{u.disabled && <Pill tone="warn">askıda</Pill>}{u.totp_enabled && <Pill>2FA</Pill>}{u.role === "client" && !u.disabled && <Btn disabled={!!busyMsg} onClick={() => usImp(u)}>Müşteri olarak gir</Btn>}{u.id !== me.id && <Btn disabled={!!busyMsg} onClick={() => usDel(u)}>Sil</Btn>}</div>
            {u.role === "client" && pk.length > 0 && <div style={{ display: "flex", gap: 8, alignItems: "center" }}><Note>Paket:</Note><select className="ig-field" style={{ width: 220 }} value={u.package_id || 0} disabled={!!busyMsg} onChange={(e) => usPkg(u, e.target.value)}><option value={0}>Paket yok</option>{pk.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}</select></div>}
            {u.role === "client" && <div style={{ display: "flex", gap: 14, flexWrap: "wrap" }}>{sites.map((s) => <label key={s.id} style={{ display: "flex", gap: 6, alignItems: "center" }}><input type="checkbox" disabled={!!busyMsg} checked={(u.sites || []).includes(s.id)} onChange={(e) => usSites(u, s.id, e.target.checked)} />{s.domain}</label>)}{sites.length === 0 && <Note>Site yok.</Note>}</div>}
          </div>)}
        </Card>
      </>}

      {page === "assistant" && me.role === "admin" && <>
        <PageHeader title="Asistan" sub="Sunucunuz ve siteleriniz hakkında soru sorun: “Hangi sitem yavaş?”, “Son yedekler sağlam mı?”. Asistan yalnızca okur, hiçbir değişiklik yapmaz." actions={<Pill tone={as?.configured ? "pos" : "neutral"}>{as?.configured ? as.model : "ayarlanmadı"}</Pill>} />
        <Card title="Yapay zekâ bağlantısı" sub="Kendi API anahtarınızı kullanırsınız; panel ücretsiz kalır, kullanım ücretini sağlayıcınız keser. Sorduğunuz sorular ve araçların döndürdüğü site bilgileri (alan adları, günlük satırları, tarama sonuçları) bu sağlayıcıya gönderilir.">
          <div className="bk-stack">
            <Field label="Sağlayıcı"><select className="ig-field" value={asF.provider} onChange={(e) => setAsF({ ...asF, provider: e.target.value })}><option value="anthropic">Anthropic (Claude)</option><option value="openai">OpenAI uyumlu</option></select></Field>
            <Field label="Model"><Txt v={asF.model} set={(v) => setAsF({ ...asF, model: v })} placeholder={asF.provider === "anthropic" ? "claude-sonnet-5-5" : "gpt-4o-mini"} /></Field>
            <Field label="Adres (isteğe bağlı)"><Txt v={asF.base_url} set={(v) => setAsF({ ...asF, base_url: v })} placeholder={asF.provider === "anthropic" ? "https://api.anthropic.com" : "https://api.openai.com/v1"} /></Field>
            <Field label="API anahtarı"><Txt v={asF.key} set={(v) => setAsF({ ...asF, key: v })} placeholder={as?.configured ? "Anahtar kayıtlı (değiştirmek için yenisini yazın)" : "sk-…"} /></Field>
            <div style={{ display: "flex", gap: 8 }}><Btn kind="primary" disabled={!!busyMsg || !asF.model.trim() || (!as?.configured && !asF.key.trim())} onClick={asSave}>Kaydet</Btn>{as?.configured && <Btn disabled={!!busyMsg} onClick={asClear}>Bağlantıyı kaldır</Btn>}</div>
            <Note>Adres https olmalı ve sunucunuzun iç ağını göstermemeli; yerel modeller (Ollama gibi) bu yüzden desteklenmez.</Note>
          </div>
        </Card>
        {as?.configured && <Card title="Sohbet">
          <div className="bk-stack">
            {chat.length === 0 && <Note>Örnek: “Sitelerimin durumu nasıl?”, “Disk ne kadar dolu?”, “example.com’un son tarama sonucu ne diyor?”</Note>}
            {chat.map((m, i) => <div key={i} className="ig-list-row" style={{ alignItems: "flex-start" }}><Pill tone={m.role === "user" ? "neutral" : "pos"}>{m.role === "user" ? "Siz" : "Asistan"}</Pill><div style={{ flex: 1, whiteSpace: "pre-wrap" }}>{m.content}{m.tools && m.tools.length > 0 && <Note>İncelenen: {[...new Set(m.tools)].join(", ")}</Note>}</div></div>)}
            <div style={{ display: "flex", gap: 8 }}><Txt v={chatIn} set={setChatIn} placeholder="Sorunuzu yazın…" onKeyDown={(e) => e.key === "Enter" && asSend()} /><Btn kind="primary" disabled={!!busyMsg || !chatIn.trim()} onClick={asSend}>Gönder</Btn>{chat.length > 0 && <Btn disabled={!!busyMsg} onClick={() => setChat([])}>Temizle</Btn>}</div>
            <Note>Asistan yanılabilir; önemli bir işlem yapmadan önce söylediklerini panelde kontrol edin.</Note>
          </div>
        </Card>}
      </>}

      {page === "home" && <Overview me={me} sites={sites} sitesLoaded={sitesLoaded} sitesFailed={sitesFailed}
        mon={mon} certs={ssl} updates={su} services={svc} version={ver} onNavigate={setPage}
        tools={nav.filter((n) => n.id !== "tools" && n.id !== "home")}
        onSite={(id, tab = "") => { setSiteId(Number(id)); setPage("site"); setSub(tab); }}
        onSSL={(domain) => { setPage("domains_ssl"); setSslFilter(domain); }}
        onImport={() => { setPage("sites"); imOpen(); }} refreshing={!!busyMsg}
        onRefresh={() => run("Yenileniyor…", () => Promise.all([load(), loadMon(monH), loadSummary()]))} />}

      {page === "tools" && <Tools items={nav.filter((n) => n.id !== "tools" && n.id !== "home" && n.id !== "settings")} onOpen={setPage} />}

      {page === "server" && <>
        <PageHeader title="Sunucu" sub="İşletim sistemi güvenlik güncellemeleri ve SSL sertifikalarının durumu." />
        {me.role === "admin" && ver && <Card title="Panel sürümü" sub="Panel kendini güncellemez; yeni sürüm çıktığında burada bildirir. Güncelleme sunucuda yapılır.">
          <div className="bk-stack">
            <div className="ig-list-row"><span style={{ flex: 1 }}>Kurulu sürüm</span><code data-no-i18n>{ver.version}</code></div>
            {ver.latest && <div className="ig-list-row"><span style={{ flex: 1 }}>Son yayımlanan sürüm</span><code data-no-i18n>{ver.latest}</code>{comparableVersion(ver.version) && <Pill tone={ver.update_available ? "warn" : "pos"}>{ver.update_available ? "yeni sürüm var" : "güncel"}</Pill>}</div>}
            {ver.update_available && <div className="bk-banner" data-tone="warn"><span>Yeni bir bektOS sürümü yayımlandı. Güncellemeden önce sürüm notlarını okuyun; güncelleme sunucuda install/update.sh ile yapılır (adımlar docs/update.md içinde).</span></div>}
            {ver.update_available && ver.release_url && <div><a className="ig-btn" href={ver.release_url} target="_blank" rel="noreferrer">Sürüm notlarını aç</a></div>}
            {!ver.check_enabled && <Note>Yeni sürüm denetimi kapalı (ya da bu bir geliştirme derlemesi). Açmak için paneld'yi -update-check ile başlatın.</Note>}
            {ver.check_enabled && ver.error && !ver.latest && <Note>Son sürüm bilgisi şu an alınamadı; panel saatte bir yeniden dener.</Note>}
          </div>
        </Card>}
        <Card title="Güvenlik güncellemeleri" sub="Yalnızca güvenlik yamaları kurulur; diğer paket güncellemelerine dokunulmaz. Listeyi yenilemek paket depolarına bağlanır.">
          {su && <div className="bk-stack">
            {su.reboot_required && <div className="bk-banner" data-tone="warn"><span>Bazı güncellemeler sunucu yeniden başlatılana kadar etkin olmaz. Uygun bir zamanda sunucuyu yeniden başlatın.</span></div>}
            <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}>
              <Pill tone={su.pending.some((p) => p.security) ? "neg" : "pos"}>{su.pending.filter((p) => p.security).length} güvenlik · {su.pending.filter((p) => !p.security).length} diğer</Pill>
              <Btn disabled={!!busyMsg} onClick={() => suCall("Paket listeleri yenileniyor…", "/updates/check")}>Listeyi yenile</Btn>
              <Btn kind="primary" disabled={!!busyMsg || !su.pending.some((p) => p.security)} onClick={async () => (await confirmDialog("Bekleyen güvenlik güncellemeleri kurulsun mu? Bazı servisler kısa süre yeniden başlayabilir.", { okLabel: "Kur" })) && suCall("Güvenlik güncellemeleri kuruluyor… (birkaç dakika sürebilir)", "/updates/apply")}>Güvenlik güncellemelerini kur</Btn>
            </div>
            {su.pending.length === 0 && <Note>Bekleyen güncelleme yok (ya da liste henüz yenilenmedi).</Note>}
            {su.pending.slice(0, 50).map((p) => <div className="ig-list-row" key={p.name}><code style={{ flex: 1 }}>{p.name}</code><span>{p.from} → {p.to}</span><Pill tone={p.security ? "neg" : "neutral"}>{p.security ? "güvenlik" : "normal"}</Pill></div>)}
          </div>}
        </Card>
        {me.role === "admin" && <Card title="Adminer (veritabanı yönetimi)" sub="Tarayıcıdan tabloları görün, düzenleyin, dışa aktarın. Ayrı bir adreste ve parola korumalı açılır; içeride bir sitenin veritabanı kullanıcısıyla giriş yapılır (wp-config.php içinde yazar).">
          {ad && ad.enabled ? <div className="bk-stack">
            <div className="ig-list-row"><span style={{ flex: 1 }}>Adres: <a href={"https://" + ad.host} target="_blank" rel="noreferrer">{ad.host}</a></span><Pill tone="pos">açık</Pill><Btn disabled={!!busyMsg} onClick={adOff}>Kapat</Btn></div>
            {adCred && <><Field label="Kullanıcı adı (tarayıcı sorusu)"><Txt v={adCred.user} set={() => {}} readOnly /></Field><Field label="Parola (yalnızca şimdi gösterilir, kaydedin)"><Txt v={adCred.password} set={() => {}} readOnly /></Field></>}
            {!adCred && <Note>Parola gizlidir. Kaybettiyseniz kapatıp yeniden açın.</Note>}
          </div> : <div className="bk-stack">
            <Field label="Adres (alan adının A kaydı bu sunucuya yönlenmeli)"><Txt v={adHost} set={setAdHost} placeholder="db.alanadiniz.com" /></Field>
            <div><Btn kind="primary" disabled={!!busyMsg || adHost.trim().length < 4} onClick={adOn}>Adminer'i aç</Btn></div>
          </div>}
        </Card>}
        <Card title="Servisler" sub="Sitelerin dayandığı sistem servisleri.">
          {(svc || []).map((x) => <div className="ig-list-row" key={x.name}><code style={{ flex: 1 }}>{x.name}</code><Pill tone={x.active ? "pos" : "neg"}>{x.active ? "çalışıyor" : "durdu"}</Pill></div>)}
          {svc && svc.length === 0 && <Note>Servis bilgisi yok.</Note>}
        </Card>
        <Card title="Trafik (son günler)" sub="Caddy erişim günlüğünden hesaplanır.">
          {tf && !tf.enabled && <Note>{tf.note || "Erişim günlüğü kapalı."}</Note>}
          {tf && tf.enabled && tf.sites.length === 0 && <Note>Henüz istek yok.</Note>}
          {tf && tf.enabled && tf.sites.map((x) => <div className="ig-list-row" key={x.domain}><span className="ig-strong" style={{ flex: 1 }}>{x.domain}</span><span>{x.requests} istek · {(x.bytes / 1048576).toFixed(1)} MB</span><Pill tone={x.errors ? "warn" : "pos"}>{x.errors} hata</Pill></div>)}
        </Card>
        <Card title="SSL sertifikaları" sub="Sertifikalar Caddy tarafından Let's Encrypt'ten otomatik alınır ve süresi dolmadan yenilenir.">
          {ssl && ssl.length === 0 && <Note>Henüz site yok.</Note>}
          {(ssl || []).map((c) => <div className="ig-list-row" key={c.domain}><span className="ig-strong" style={{ flex: 1 }}>{c.domain}</span>
            {c.status === "pending" ? <Note>Sertifika alınamadı ya da bekleniyor: alan adının A kaydı bu sunucuya yönlenmiş olmalı.</Note> : <span>{c.issuer} · {c.days_left} gün kaldı</span>}
            <Pill tone={c.status === "ok" ? "pos" : c.status === "pending" ? "neutral" : "neg"}>{c.status === "ok" ? "geçerli" : c.status === "expiring" ? "yakında bitiyor" : c.status === "expired" ? "süresi doldu" : "bekliyor"}</Pill></div>)}
        </Card>
      </>}

      {page === "apps" && <>
        <PageHeader title="Uygulamalar" sub="Hazır uygulamaları kendi alan adınızda tek tıkla kurun. Her biri kendi Docker konteynerinde çalışır; yalnızca Caddy üzerinden (SSL ile) erişilir." />
        {ap && !ap.docker_installed && <div className="bk-banner" data-tone="warn"><span>Docker bu sunucuda kurulu değil; ilk kurulumda otomatik indirilir (docker.io paketi).</span></div>}
        {ap && ap.installed.length > 0 && <Card title="Kurulu uygulamalar">
          {ap.installed.map((i) => <div className="ig-list-row" key={i.id}><div style={{ flex: 1 }}><span className="ig-strong">{(ap.catalog.find((c) => c.slug === i.app) || {}).name || i.app}</span> <a href={"https://" + i.domain} target="_blank" rel="noreferrer">{i.domain}</a>{!i.hardened && <Note>Bu uygulama eski bir sürümle kuruldu: kurulumda parola kapısı yoktu ve konteynerin yetkileri kısıtlı olmayabilir. Yönetici hesabını henüz siz oluşturmadıysanız "Kapıyı koy" ile siteyi önce kapatın. Konteyner yetkilerini yenilemek için uygulamayı kaldırıp (veriyi koruyarak) yeniden kurun.</Note>}</div>
            <Pill tone={i.running ? "pos" : "neutral"}>{i.running ? "çalışıyor" : "durdu"}</Pill>
            {i.gated && <Pill tone="warn">parola kapısında</Pill>}
            {!i.hardened && <Pill tone="warn">eski kurulum</Pill>}
            {i.gated && <Btn disabled={!!busyMsg} onClick={() => apOpen(i)}>Kapıyı aç</Btn>}
            {!i.gated && <Btn disabled={!!busyMsg} onClick={() => apGate(i)}>Kapıyı koy</Btn>}
            <Btn disabled={!!busyMsg} onClick={() => apCall(i.running ? "Durduruluyor…" : "Başlatılıyor…", "/apps/" + i.id + (i.running ? "/stop" : "/start"), "POST", {})}>{i.running ? "Durdur" : "Başlat"}</Btn>
            <Btn disabled={!!busyMsg} onClick={() => apRemove(i)}>Kaldır</Btn></div>)}
        </Card>}
        <Card title="Mağaza" sub="Alan adı bu sunucunun IP adresine yönlenmiş olmalı; kurulum sırasında Caddy sertifikayı kendisi alır.">
          {(ap?.catalog || []).map((a) => <div className="ig-list-row" key={a.slug}><div style={{ flex: 1 }}><span className="ig-strong">{a.name}</span><Note>{a.description}</Note></div>
            <Txt v={apDom[a.slug] || ""} set={(v) => setApDom({ ...apDom, [a.slug]: v })} placeholder="uygulama.alan.com" />
            <Btn kind="primary" disabled={!!busyMsg || !(apDom[a.slug] || "").trim()} onClick={() => apInstall(a)}>Kur</Btn></div>)}
        </Card>
      </>}

      {page === "mail" && <>
        <PageHeader title="E-posta" sub="Kendi alan adınızla posta kutuları: Postfix + Dovecot (IMAP), DKIM imzalı. Telefonunuzdan ya da Thunderbird/Outlook'tan bağlanın." actions={<Pill tone={ml?.ready ? "pos" : "neutral"}>{ml?.ready ? ml.hostname : "kurulmadı"}</Pill>} />
        {ml && !ml.ready && <Card title="Kurulum" sub="Posta sunucusunun adı (örn. mail.alan.com) bu sunucunun IP adresine yönlenmeli; Caddy bu ad için sertifika alır. Kurulum postfix, dovecot ve opendkim paketlerini indirir.">
          <div style={{ display: "flex", gap: 8 }}><Txt v={mlHost} set={setMlHost} placeholder="mail.alan.com" /><Btn kind="primary" disabled={!!busyMsg || !mlHost.trim()} onClick={mlSetup}>E-postayı kur</Btn></div>
        </Card>}
        {ml?.ready && <>
          {ml.tls === "selfsigned" && <div className="bk-banner" data-tone="warn"><span>Geçici (kendinden imzalı) sertifika kullanılıyor; e-posta istemcileri uyarı verir. {ml.hostname} adı bu sunucuya yönlendikten sonra kurulumu yeniden çalıştırın.</span></div>}
          <div className="bk-banner" data-tone="warn"><span>Sunucuda sıkı güvenlik duvarı modu açıksa <b>{ml.ports.join(", ")}</b> portlarını Güvenlik duvarı sayfasından açın. Birçok bulut sağlayıcı 25. portu varsayılan olarak kapatır ve ters DNS (PTR) kaydını sizden ister; aksi hâlde giden postalar spam'e düşer.</span></div>
          <Card title="Webmail" sub="Tarayıcıdan e-posta okuyup gönderin (Roundcube). Posta sunucusunun kendi adresinde yayınlanır.">
            <div className="ig-list-row"><div style={{ flex: 1 }}><span className="ig-strong">Roundcube webmail</span>{ml.webmail && <Note>Adres: <a href={"https://" + ml.hostname} target="_blank" rel="noreferrer">https://{ml.hostname}</a>. Kullanıcı adı olarak tam e-posta adresini yazın.</Note>}</div>
              <Switch on={!!ml.webmail} onChange={mlWeb} label="Webmail" /></div>
          </Card>
          <Card title="Alan adları" sub="Gelen posta için DNS'e MX, SPF, DKIM ve DMARC kayıtları gerekir. Cloudflare bağlıysa tek tıkla yazılır.">
            <div className="bk-stack">
              <div style={{ display: "flex", gap: 8 }}><Txt v={mlDom} set={setMlDom} placeholder="alan.com" /><Btn kind="primary" disabled={!!busyMsg || !mlDom.trim()} onClick={mlAddDom}>Alan adı ekle</Btn></div>
              {ml.domains.length === 0 && <Note>Henüz alan adı yok.</Note>}
              {ml.domains.map((d) => <div key={d.name} className="bk-stack" style={{ borderTop: "1px solid var(--ig-border, #e5e5e5)", paddingTop: 12 }}>
                <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}><span className="ig-strong" style={{ flex: 1 }}>{d.name}</span><Btn disabled={!!busyMsg} onClick={() => mlDns(d.name)}>DNS kayıtlarını Cloudflare'e yaz</Btn><Btn disabled={!!busyMsg} onClick={() => mlDelDom(d.name)}>Sil</Btn></div>
                {d.boxes.map((b) => <div className="ig-list-row" key={b.address}><code style={{ flex: 1 }}>{b.address}</code><Btn disabled={!!busyMsg} onClick={() => mlPass(b.address)}>Parola</Btn><Btn disabled={!!busyMsg} onClick={() => mlDelBox(b.address)}>Sil</Btn></div>)}
                {d.aliases.map((a) => <div className="ig-list-row" key={a.address}><code style={{ flex: 1 }}>{a.address} → {a.dest}</code><Pill>takma ad</Pill><Btn disabled={!!busyMsg} onClick={() => mlDelAlias(a.address)}>Sil</Btn></div>)}
                <details><summary>Gerekli DNS kayıtları</summary><div className="bk-stack" style={{ marginTop: 8 }}>{d.records.map((r, i) => <div key={i}><Pill>{r.type}</Pill> <code>{r.name}</code> → <code style={{ wordBreak: "break-all" }}>{r.priority != null ? r.priority + " " : ""}{r.content || "(sunucu IP adresi)"}</code><Note>{r.note}</Note></div>)}</div></details>
              </div>)}
            </div>
          </Card>
          {ml.domains.length > 0 && <>
            <Card title="Posta kutusu ekle" sub="Parola en az 10 karakter. İstemci ayarı: sunucu = posta sunucusu adı, IMAP 993 (SSL/TLS), SMTP 587 (STARTTLS), kullanıcı adı = tam adres.">
              <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
                <select className="ig-field" style={{ width: 200 }} value={mlBox.domain || ml.domains[0].name} onChange={(e) => setMlBox({ ...mlBox, domain: e.target.value })}>{ml.domains.map((d) => <option key={d.name}>{d.name}</option>)}</select>
                <div style={{ flex: "1 1 140px" }}><Txt v={mlBox.local} set={(v) => setMlBox({ ...mlBox, local: v })} placeholder="ad (ali)" /></div>
                <div style={{ flex: "1 1 180px" }}><Txt v={mlBox.password} set={(v) => setMlBox({ ...mlBox, password: v })} placeholder="parola" type="password" /></div>
                <Btn kind="primary" disabled={!!busyMsg || !mlBox.local.trim() || mlBox.password.length < 10} onClick={() => { if (!mlBox.domain) mlBox.domain = ml.domains[0].name; mlAddBox(); }}>Oluştur</Btn></div>
            </Card>
            <Card title="Takma ad ekle" sub="info@alan.com gibi bir adrese gelen postayı başka bir adrese yönlendirir.">
              <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
                <select className="ig-field" style={{ width: 200 }} value={mlAl.domain || ml.domains[0].name} onChange={(e) => setMlAl({ ...mlAl, domain: e.target.value })}>{ml.domains.map((d) => <option key={d.name}>{d.name}</option>)}</select>
                <div style={{ flex: "1 1 140px" }}><Txt v={mlAl.local} set={(v) => setMlAl({ ...mlAl, local: v })} placeholder="ad (info) ya da * = tümünü yakala" /></div>
                <div style={{ flex: "1 1 200px" }}><Txt v={mlAl.dest} set={(v) => setMlAl({ ...mlAl, dest: v })} placeholder="hedef adres" /></div>
                <Btn kind="primary" disabled={!!busyMsg || !mlAl.local.trim() || !mlAl.dest.trim()} onClick={() => { if (!mlAl.domain) mlAl.domain = ml.domains[0].name; mlAddAlias(); }}>Ekle</Btn></div>
            </Card>
          </>}
        </>}
      </>}

      {page === "dns" && <>
        <PageHeader title="Alan adı / DNS" sub="Cloudflare hesabınızdaki DNS kayıtlarını buradan yönetin; bir alan adını tek tıkla bu sunucuya yönlendirin." actions={<Pill tone={dns?.configured ? "pos" : "neutral"}>{dns?.configured ? "Cloudflare bağlı" : "bağlı değil"}</Pill>} />
        <Card title="Bağlantı" sub="Cloudflare'de 'Zone → DNS → Edit' izinli bir API anahtarı oluşturun (dash.cloudflare.com → Profil → API Tokens). Anahtar kaydedildikten sonra bir daha gösterilmez.">
          <div className="bk-stack">
            <Field label={dns?.configured ? "Yeni API anahtarı (değiştirmek için)" : "Cloudflare API anahtarı"}><Txt v={dnsTok} set={setDnsTok} placeholder="••••••••" /></Field>
            <Field label="Bu sunucunun genel IP adresi"><Txt v={dnsIp} set={setDnsIp} placeholder="203.0.113.5" /></Field>
            <div style={{ display: "flex", gap: 8 }}>
              {dnsTok.trim() ? <Btn kind="primary" disabled={!!busyMsg} onClick={dnsSave}>Doğrula ve kaydet</Btn> : <Btn kind="primary" disabled={!!busyMsg || !dns?.configured || !dnsIp.trim()} onClick={dnsIpSave}>IP'yi kaydet</Btn>}
              {dns?.configured && <Btn disabled={!!busyMsg} onClick={dnsOff}>Bağlantıyı kaldır</Btn>}</div>
          </div>
        </Card>
        {dns?.configured && <>
          <Card title="Alan adını bu sunucuya yönlendir" sub="alan.com ve www.alan.com için A kaydı yazar (Cloudflare proxy'si kapalı, böylece SSL otomatik alınır).">
            <div style={{ display: "flex", gap: 8 }}><Txt v={pointDom} set={setPointDom} placeholder="alan.com" /><Btn kind="primary" disabled={!!busyMsg || !pointDom.trim() || !dns.server_ip} onClick={dnsPoint}>Yönlendir</Btn></div>
            {!dns.server_ip && <Note>Önce sunucu IP adresini kaydedin.</Note>}
          </Card>
          <Card title="DNS kayıtları">
            <div className="bk-stack">
              <select className="ig-field" value={zone} onChange={(e) => dnsPick(e.target.value)}>{zones.map((z) => <option key={z.id} value={z.id}>{z.name}</option>)}</select>
              {recs.length === 0 && <Note>Kayıt yok.</Note>}
              {recs.map((r) => <div className="ig-list-row" key={r.id}><Pill>{r.type}</Pill><code style={{ flex: 1, overflow: "hidden", textOverflow: "ellipsis" }}>{r.name} → {r.content}</code>{r.proxied && <Pill tone="warn">proxy</Pill>}<Btn disabled={!!busyMsg} onClick={async () => (await confirmDialog(r.name + " kaydı silinsin mi?", { danger: true })) && dnsDel(r.id)}>Sil</Btn></div>)}
              <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
                <select className="ig-field" style={{ width: 100 }} value={nr.type} onChange={(e) => setNr({ ...nr, type: e.target.value })}>{["A", "AAAA", "CNAME", "TXT", "MX", "CAA"].map((t) => <option key={t}>{t}</option>)}</select>
                <div style={{ flex: "1 1 140px" }}><Txt v={nr.name} set={(v) => setNr({ ...nr, name: v })} placeholder="ad (blog.alan.com)" /></div>
                <div style={{ flex: "2 1 200px" }}><Txt v={nr.content} set={(v) => setNr({ ...nr, content: v })} placeholder="değer" /></div>
                {nr.type === "MX" && <div style={{ width: 80 }}><Txt v={String(nr.priority)} set={(v) => setNr({ ...nr, priority: v })} placeholder="öncelik" /></div>}
                <Btn kind="primary" disabled={!!busyMsg || !nr.name.trim() || !nr.content.trim()} onClick={dnsAdd}>Ekle</Btn></div>
            </div>
          </Card>
        </>}
      </>}

      {page === "firewall" && <>
        <PageHeader title="Güvenlik duvarı" sub="IP engelleme, katı mod (yalnızca gerekli portlar açık) ve kaba kuvvet koruması." actions={<Pill tone={fw?.active ? "pos" : "neutral"}>{fw?.active ? "kurallar yüklü" : "kapalı"}</Pill>} />
        {fw && !fw.nft_installed && <div className="bk-banner" data-tone="warn"><span>nftables kurulu değil; kurmak için sunucuda <code>apt install nftables</code> çalıştırın.</span></div>}
        {fw?.pending && <div className="bk-banner" data-tone="warn" style={{ flexWrap: "wrap" }}><span><b>{fwLeft} sn</b> içinde onaylamazsanız eski ayara dönülür. Bu sayfayı görebiliyorsanız bağlantınız kesilmedi demektir.</span>
          <span style={{ display: "flex", gap: 8 }}><Btn kind="primary" disabled={!!busyMsg} onClick={fwConfirm}>Onayla</Btn><Btn disabled={!!busyMsg} onClick={fwCancel}>Geri al</Btn></span></div>}
        <Card title="Katı mod" action={<Pill tone={fw?.config.default_deny ? "pos" : "neutral"}>{fw?.config.default_deny ? "açık" : "kapalı"}</Pill>}
          sub="Açıkken dışarıdan yalnızca aşağıdaki portlara bağlanılabilir; diğer her şey düşürülür. Değişiklik 90 saniyelik onay süresiyle uygulanır: bağlantınızı keserse kendiliğinden geri alınır.">
          <div className="bk-stack">
            <FieldRow label="Her zaman açık" value={(fw?.always_open || []).join(", ") || "—"} />
            <Note>SSH (sshd'nin dinlediği portlar), 80/443 (web, HTTP/3 dahil) ve bu panel doğrudan dışarı açıksa onun portu hiçbir zaman kapatılmaz.</Note>
            <Field label="Ek açık portlar (virgülle)"><Txt v={fwf.ports} set={(v) => setFwf({ ...fwf, ports: v, dirty: true })} placeholder="3306, 25, 587" /></Field>
            <label style={{ display: "flex", gap: 8, alignItems: "center" }}><input type="checkbox" checked={fwf.deny} onChange={(e) => setFwf({ ...fwf, deny: e.target.checked, dirty: true })} />Katı modu aç</label>
            <div><Btn kind="primary" disabled={!!busyMsg || fw?.pending || !fw?.nft_installed} onClick={() => fwApply()}>Uygula</Btn></div>
          </div>
        </Card>
        <Card title="Çıkış ölçümü" action={<Pill tone={fw?.config.egress_log || fw?.config.egress_block_meta || fw?.config.egress_block_local ? "pos" : "neutral"}>{fw?.config.egress_log || fw?.config.egress_block_meta || fw?.config.egress_block_local ? "açık" : "kapalı"}</Pill>}
          sub="Site kullanıcılarının sunucudan dışarı çıkan trafiğini yalnızca sayar ve günlüğe yazar; hiçbir şeyi engellemez. Başka sitelerin yerel portlarına, özel ağlara ve e-posta portlarına giden bağlantıları gösterir. Yeni bir site en geç bir dakika içinde ölçülmeye başlar.">
          <div className="bk-stack">
            <div className="ig-list-row"><div style={{ flex: 1 }}><span className="ig-strong">Çıkış ölçümü</span></div>
              <Switch on={!!fw?.config.egress_log} onChange={(on) => fwEgress({ egress_log: on })} label="Çıkış ölçümü" /></div>
            <div className="ig-list-row"><div style={{ flex: 1 }}><span className="ig-strong">Bulut meta veri adresini engelle</span><Note>Site kodunun 169.254.169.254 (bulut sağlayıcısının sunucu bilgisi hizmeti) adresine bağlanması reddedilir. Yönetici ve sistem hizmetleri etkilenmez. Sitelerin bu adrese gitmesi gerekmez.</Note></div>
              <Switch on={!!fw?.config.egress_block_meta} onChange={(on) => fwEgress({ egress_block_meta: on })} label="Bulut meta veri adresini engelle" /></div>
            <div className="ig-list-row"><div style={{ flex: 1 }}><span className="ig-strong">Yerel bağlantıları sınırla (siteler arası yalıtım)</span><Note>Site kodunun bu sunucudaki diğer hizmetlere (başka sitelerin uygulamaları, panel) bağlanması reddedilir. İzin verilenler: web (80/443), DNS, MariaDB (3306), Redis (6379), sitenin kendi uygulama portu ve aşağıdaki ek portlar. Önce "Çıkış ölçümü"nü açıp sayaçlara bakmanız önerilir.</Note></div>
              <Switch on={!!fw?.config.egress_block_local} onChange={(on) => fwEgress({ egress_block_local: on })} label="Yerel bağlantıları sınırla" /></div>
            <Field label="Ek izinli yerel portlar (virgülle)"><Txt v={fwf.loPorts} set={(v) => setFwf({ ...fwf, loPorts: v, dirty: true })} placeholder="9200, 11211" /></Field>
            <div><Btn disabled={!!busyMsg || fw?.pending} onClick={() => fwEgress({ egress_lo_ports: fwf.loPorts.split(/[\s,]+/).filter(Boolean).map(Number) })}>Ek portları kaydet</Btn></div>
            {fw?.config.egress_block_local && <FieldRow label="Engellenen yerel bağlantı" value={String(fw.egress_counts?.egr_lo_blocked ?? 0)} />}
            {fw?.config.egress_block_meta && <FieldRow label="Engellenen meta veri bağlantısı" value={String(fw.egress_counts?.egr_meta_blocked ?? 0)} />}
            {fw?.config.egress_log && Object.entries({ egr_lo_other: "Yerel başka port (diğer siteler, panel)", egr_lo_db: "Yerel veritabanı ve Redis", egr_lo_dns: "Yerel DNS", egr_private: "Özel ağlar ve meta veri adresi", egr_smtp: "E-posta portları (25/465/587)" })
              .map(([k, l]) => <FieldRow key={k} label={l} value={String(fw.egress_counts?.[k] ?? 0)} />)}
            {fw?.config.egress_log && <Note>Paket sayıları kurallar yeniden uygulanınca sıfırlanır. Hangi kullanıcının hangi porta bağlandığını görmek için sunucuda kernel günlüğüne bakın: bektos-egress öneki.</Note>}
          </div>
        </Card>
        <Card title="Engellenen adresler" sub="Katı mod kapalıyken de çalışır. IP ya da aralık girin (203.0.113.7, 198.51.100.0/24). Bağlandığınız adres engellenemez.">
          <div className="bk-stack">
            <div style={{ display: "flex", gap: 8 }}><Txt v={fwIp} set={setFwIp} placeholder="203.0.113.7" /><Btn kind="primary" disabled={!!busyMsg || !fwIp.trim() || fw?.pending || !fw?.nft_installed} onClick={fwBlock}>Engelle</Btn></div>
            {fwf.blocked.length === 0 && <Note>Engellenen adres yok.</Note>}
            {fwf.blocked.map((ip) => <div className="ig-list-row" key={ip}><code style={{ flex: 1 }}>{ip}</code><Btn disabled={!!busyMsg || fw?.pending} onClick={() => fwUnblock(ip)}>Kaldır</Btn></div>)}
          </div>
        </Card>
        <Card title="fail2ban (otomatik engelleme)" action={<Pill tone={fw?.fail2ban_installed ? "pos" : "warn"}>{fw?.fail2ban_installed ? "kurulu" : "kurulu değil"}</Pill>}
          sub="Tekrar tekrar başarısız giriş deneyen adresleri geçici olarak engeller (SSH için hazır gelir).">
          {!fw?.fail2ban_installed && <Note>Kurmak için sunucuda <code>apt install fail2ban</code> çalıştırın.</Note>}
          {fw?.fail2ban_installed && <div className="bk-stack">
            <div className="ig-list-row"><div style={{ flex: 1 }}><span className="ig-strong">WordPress giriş koruması</span><Note>wp-login.php'ye 10 dakikada 8 başarısız giriş → 1 saat engel. Siteler erişim günlüğü tutar (/var/log/caddy). Yeni siteler otomatik dahil edilir.</Note></div>
              <Switch on={!!fw.wp_login_protection} onChange={wpLoginSet} label="WordPress giriş koruması" /></div>
            {fw.jails.length === 0 && <Note>Etkin koruma (jail) yok.</Note>}
            {fw.jails.map((j) => <div key={j.name} className="bk-stack"><div><span className="ig-strong">{j.name}</span> <Pill tone={j.banned.length ? "warn" : "neutral"}>{j.banned.length} engelli</Pill> <Pill>toplam {j.total_banned}</Pill></div>
              {j.banned.map((ip) => <div className="ig-list-row" key={ip}><code style={{ flex: 1 }}>{ip}</code><Btn disabled={!!busyMsg} onClick={() => jailAct(j.name, ip, "unban")}>Engeli kaldır</Btn></div>)}</div>)}
            {fw.jails.length > 0 && <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
              <select className="ig-field" style={{ width: 200 }} value={banJail || fw.jails[0].name} onChange={(e) => setBanJail(e.target.value)}>{fw.jails.map((j) => <option key={j.name} value={j.name}>{j.name}</option>)}</select>
              <div style={{ flex: "1 1 160px" }}><Txt v={banIp} set={setBanIp} placeholder="Elle engellenecek IP" /></div>
              <Btn disabled={!!busyMsg || !banIp} onClick={() => jailAct(banJail || fw.jails[0].name, banIp.trim(), "ban")}>Engelle</Btn></div>}
          </div>}
        </Card>
      </>}

      {page === "monitor" && <>
        <PageHeader title="İzleme" sub="Sunucu kaynakları dakikada bir ölçülür, 7 gün saklanır." actions={<div style={{ display: "flex", gap: 6 }}>
          {[[1, "1 saat"], [24, "24 saat"], [168, "7 gün"]].map(([h, l]) => <button key={h} className={monH === h ? "ig-primary" : "ig-btn"} onClick={() => setMonH(h)}>{l}</button>)}</div>} />
        {!mon?.latest && <Card title="Ölçüm yok"><Note>Henüz ölçüm alınmadı. Panel açıldıktan bir dakika sonra burada görünür (yalnızca Linux sunucularda çalışır).</Note></Card>}
        {mon?.latest && <div className="bk-form">
          <Card title="İşlemci" action={<Pill tone={mon.latest.cpu > 85 ? "neg" : mon.latest.cpu > 60 ? "warn" : "pos"}>%{mon.latest.cpu.toFixed(0)}</Pill>}><Chart points={mon.samples.map((x) => x.cpu)} max={100} label="İşlemci kullanımı" /></Card>
          <Card title="Bellek" sub={gb(mon.latest.mem_used) + " / " + gb(mon.latest.mem_total)} action={<Pill tone={pct(mon.latest.mem_used, mon.latest.mem_total) > 92 ? "neg" : pct(mon.latest.mem_used, mon.latest.mem_total) > 75 ? "warn" : "pos"}>%{pct(mon.latest.mem_used, mon.latest.mem_total).toFixed(0)}</Pill>}>
            <Chart points={mon.samples.map((x) => pct(x.mem_used, x.mem_total))} max={100} label="Bellek kullanımı" /></Card>
          <Card title="Disk" sub={gb(mon.latest.disk_used) + " / " + gb(mon.latest.disk_total)} action={<Pill tone={pct(mon.latest.disk_used, mon.latest.disk_total) >= 95 ? "neg" : pct(mon.latest.disk_used, mon.latest.disk_total) >= 85 ? "warn" : "pos"}>%{pct(mon.latest.disk_used, mon.latest.disk_total).toFixed(0)}</Pill>}>
            <Chart points={mon.samples.map((x) => pct(x.disk_used, x.disk_total))} max={100} label="Disk kullanımı" /></Card>
          <Card title="Yük (1 dk)" sub="İşlemci çekirdeği başına 1.0 civarı tam doluluktur" action={<Pill>{mon.latest.load1.toFixed(2)}</Pill>}>
            <Chart points={mon.samples.map((x) => x.load1)} max={Math.max(2, ...mon.samples.map((x) => x.load1))} label="Sistem yükü" /></Card>
        </div>}
        <DataTable title="Site başına kullanım" rows={(usage?.sites || []).map((u) => ({ ...u, id: u.domain }))} searchText={(u) => u.domain}
          empty="Henüz site yok ya da ölçülmedi."
          toolbar={<>{usage && <span className="ig-card-sub" style={{ margin: 0 }}>{dt(usage.at * 1000)}</span>}<button className="ig-btn" disabled={!!busyMsg} onClick={() => loadUsage(true)}>Yenile</button></>}
          columns={[{ key: "domain", label: "Alan adı", sort: (u) => u.domain, render: (u) => <span className="ig-strong">{u.domain}</span> },
            { key: "disk", label: "Dosyalar", sort: (u) => u.disk_kb, render: (u) => kbs(u.disk_kb) },
            { key: "bk", label: "Yedekler", sort: (u) => u.backup_kb, render: (u) => kbs(u.backup_kb) },
            { key: "rss", label: "Bellek (çalışan)", sort: (u) => u.rss_kb, render: (u) => u.procs ? kbs(u.rss_kb) : "—" },
            { key: "cpu", label: "İşlemci", sort: (u) => u.cpu, render: (u) => u.procs ? "%" + u.cpu.toFixed(1) : "—" },
            { key: "procs", label: "Süreç", render: (u) => u.procs }]} />
        <Note>Dosya ve yedek boyutları sitenin klasöründen ölçülür (5 dakika önbellekli; büyük sitelerde ölçüm birkaç saniye sürebilir). İşlemci yüzdesi her sürecin ömrü boyunca ortalamasıdır, anlık değil. PHP siteleri yalnızca istek işlenirken süreç taşır; boşta "—" görünür.</Note>
      </>}

      {SCREENS[page] && screenAllowed(page, me.role) && (() => { const C = SCREENS[page].Component; return <C initialDomain={page === "domains_ssl" ? sslFilter : ""} ui={ui} api={api} sites={sites} me={me.role === "reseller" && !SCREENS[page].rawRole ? { ...me, role: "client" } : me} h={siteH} busy={busyMsg} run={run} />; })()}

      {page === "settings" && (() => {
        // Ayarlar sekmeleri adreste tutulur (#/settings/api); rolün göremediği bir sekme adı "Güvenlik"e düşer.
        const tabs = [{ id: "security", label: "Güvenlik" }, { id: "sessions", label: "Oturumlar" }, ...(!isScoped(me.role) ? [{ id: "notifications", label: "Bildirimler" }] : []), { id: "api", label: me.role === "admin" ? "API ve entegrasyon" : "API ve sistem" }];
        const tab = tabs.some((t) => t.id === sub) ? sub : "security";
        return <>
        <PageHeader title="Ayarlar" sub={"Oturum: " + me.username} />
        <div className="ig-tabs-scroll"><Tabs label="Ayar bölümleri" value={tab} onChange={setSub} items={tabs} /></div>
        {tab === "notifications" && !isScoped(me.role) && <Card title="Bildirimler" sub="Webhook ve e-posta kanalları, hangi olayın nereye gideceği ve sessiz saatler artık Bildirimler sayfasında.">
          <div><Btn kind="primary" onClick={() => setPage("notifications")}>Bildirimler sayfasını aç</Btn></div>
        </Card>}
        {tab === "sessions" && <MySessionCards ui={ui} api={api} />}
        {tab === "security" && <Card title="Hesap güvenliği" action={<Pill tone={me.totp_enabled ? "pos" : "warn"}>2FA {me.totp_enabled ? "açık" : "kapalı"}</Pill>}
          sub="İki adımlı doğrulama (2FA): parola çalınsa bile panele girilemez. Google Authenticator, Authy, 1Password gibi bir uygulama gerekir.">
          <div className="bk-stack">
            {!me.totp_enabled && !sec && <div><Btn kind="primary" onClick={start2fa}>2FA'yı kur</Btn></div>}
            {sec && <div className="bk-stack"><Note>Uygulamanızda “anahtar ile ekle” deyip bu anahtarı girin (hesap: {me.username}, zaman tabanlı):</Note>
              <code style={{ fontSize: 16 }}>{sec.secret}</code>
              <Note>Ya da bu bağlantıyı yalnızca kendi cihazınızdaki uygulamaya verin: <code>{sec.uri}</code></Note>
              <div style={{ display: "flex", gap: 8 }}><Txt v={secCode} set={setSecCode} placeholder="Uygulamadaki 6 haneli kod" autoComplete="one-time-code" /><Btn kind="primary" disabled={!secCode} onClick={enable2fa}>Doğrula ve aç</Btn></div></div>}
            {recov && <div className="bk-stack"><span className="ig-strong">Kurtarma kodları</span><Note>Telefonunuzu kaybederseniz her biri bir kez kullanılır; şimdi güvenli bir yere kaydedin, bir daha gösterilmez.</Note>
              <pre className="bk-pre">{recov.join("\n")}</pre><div><Btn onClick={() => setRecov(null)}>Kaydettim</Btn></div></div>}
            <details><summary className="ig-muted" style={{ cursor: "pointer" }}>Parola değiştir{me.totp_enabled ? " / 2FA'yı kapat" : ""}</summary>
              <div className="bk-form" style={{ marginTop: 10 }}>
                <Field label="Mevcut parola"><Txt v={secPw} set={setSecPw} type="password" autoComplete="current-password" /></Field>
                {me.totp_enabled && <Field label="2FA veya kurtarma kodu"><Txt v={secCode} set={setSecCode} autoComplete="one-time-code" /></Field>}
                <Field label="Yeni parola (en az 10 karakter)"><Txt v={pw1} set={setPw1} type="password" autoComplete="new-password" /></Field>
                <Field label="Yeni parola (tekrar)"><Txt v={pw2} set={setPw2} type="password" autoComplete="new-password" /></Field>
              </div>
              <div style={{ display: "flex", gap: 8, marginTop: 10 }}><Btn kind="primary" disabled={!secPw || !pw1} onClick={changePw}>Parolayı değiştir</Btn>
                {me.totp_enabled && <Btn kind="danger" disabled={!secPw || !secCode} onClick={disable2fa}>2FA'yı kapat</Btn>}</div></details>
          </div>
        </Card>}
        {tab === "api" && me.role === "admin" && <Card title="API anahtarları (AI ajanlar için)" sub="Claude gibi yapay zekâ ajanları ve betikler paneli bir API anahtarıyla yönetir. Kapsam, kaynak bazında izin matrisi, site kısıtı, son kullanma tarihi ve IP kısıtı ayrı ekranda yönetilir.">
          <div className="bk-stack">
            <Note>{tokens.length} anahtar{tokens.some((t) => t.expired) ? " · " + tokens.filter((t) => t.expired).length + " tanesinin süresi dolmuş" : ""}{tokens.some((t) => t.scope === "full" && !t.expires_at && !(t.allowed_ips || []).length) ? " · süresiz ve IP kısıtsız tam yetkili anahtar var" : ""}</Note>
            <div><Btn kind="primary" onClick={() => setPage("api_tokens")}>API anahtarlarını yönet</Btn></div>
          </div>
        </Card>}
        {tab === "api" && <ApiDocsCard role={isScoped(me.role) ? "client" : me.role} />}
      </>; })()}


      {res && <Modal title={res.title} onClose={() => setRes(null)} footer={<Btn kind="primary" onClick={() => setRes(null)}>Tamam</Btn>}>
        <div className="bk-stack">
          {res.creds && <div className="bk-stack"><span className="ig-strong">Giriş bilgileri</span><Note>Yalnızca bir kez gösterilir, şimdi kaydedin.</Note>
            <div><a href={res.creds.login_url} target="_blank" rel="noreferrer">{res.creds.login_url}</a></div>
            {res.creds.username && <FieldRow label="Kullanıcı / Parola" value={<><code>{res.creds.username}</code> <code>{res.creds.password}</code></>} />}
            {res.creds.staging_password && <FieldRow label="Test sitesi tarayıcı girişi" value={<><code>{res.creds.staging_user}</code> <code>{res.creds.staging_password}</code></>} />}
            {res.creds.note && <Note>{res.creds.note}</Note>}</div>}
          {res.steps && <ul style={{ margin: 0, paddingLeft: 18, color: "var(--ig-muted)", fontSize: 13 }}>{res.steps.map((s, i) => <li key={i}>{s}</li>)}</ul>}
        </div>
      </Modal>}

      {logs && <Modal title={"Günlük: " + logs.domain} onClose={() => setLogs(null)} footer={<Btn onClick={() => setLogs(null)}>Kapat</Btn>}><pre className="bk-pre">{logs.text || "(boş)"}</pre></Modal>}

      {im && <Modal title="Başka sunucudan site içe aktar" onClose={() => setIm(null)} footer={<><Btn onClick={() => setIm(null)}>Vazgeç</Btn><Btn kind="primary" disabled={!!busyMsg || !im.file || !im.domain.trim() || !im.email.trim()} onClick={imRun}>İçe aktar</Btn></>}>
        <div className="bk-stack">
          <Note>cPanel, DirectAdmin, Plesk, Hestia tam yedeği (cpmove-….tar.gz, .tar.zst, .tar…) veya içinde WordPress klasörü ve tek bir .sql dosyası olan .tar.gz / .zip arşivi. Yalnızca WordPress siteleri. Site yeni bir kullanıcı, veritabanı ve parolayla kurulur; adresler yeni alan adına çevrilir. Başarısız olursa yeni site geri alınır.</Note>
          <Field label="Arşiv dosyası"><input type="file" accept=".gz,.tgz,.tar,.zip,.zst,.tzst,.bz2,.tbz2,.xz,.txz" disabled={!!busyMsg} onChange={(e) => imUpload(e.target.files[0])} /></Field>
          {im.files.length > 0 && <Field label="Yüklenmiş dosya"><select className="ig-field" value={im.file} onChange={(e) => setIm({ ...im, file: e.target.value })}><option value="">Seçin…</option>{im.files.map((f) => <option key={f.name} value={f.name}>{f.name} ({Math.round(f.size / 1048576)} MB)</option>)}</select></Field>}
          <Field label="Yeni alan adı"><Txt v={im.domain} set={(v) => setIm({ ...im, domain: v })} placeholder="ornek.com" /></Field>
          <Field label="Yönetici e-postası"><Txt v={im.email} set={(v) => setIm({ ...im, email: v })} placeholder="ben@ornek.com" /></Field>
          <Note>wp-config.php yeniden yazılır (özel sabitler ve çoklu site taşınmaz); site yöneticileri ve içerik veritabanından gelir. Alan adının A kaydı bu sunucuya yönlenmiş olmalı.</Note>
        </div>
      </Modal>}

      {cl && <Modal title={"Klonla: " + cl.site.domain} onClose={() => setCl(null)} footer={<><Btn onClick={() => setCl(null)}>Vazgeç</Btn><Btn kind="primary" disabled={!!busyMsg || !cl.domain} onClick={clRun}>Klonla</Btn></>}>
        <div className="bk-stack">
          <Note>Siteyi yeni bir alan adına kopyalar (dosyalar + veritabanı; adresler otomatik değişir). Kaynak site değişmez. Yeni alan adının A kaydı bu sunucuya yönlenmiş olmalı. 1-10 dk sürebilir.</Note>
          <Field label="Yeni alan adı"><Txt v={cl.domain} set={(v) => setCl({ ...cl, domain: v })} placeholder="staging.ornek.com" /></Field>
          <Field label="Kaynak"><select className="ig-field" value={cl.backup} onChange={(e) => setCl({ ...cl, backup: e.target.value })}><option value="">Şu anki canlı halinden</option>{cl.backups.map((b) => <option key={b.name} value={b.name}>Yedekten: {dt(b.created_at)}</option>)}</select></Field>
          <label style={{ display: "flex", gap: 8, alignItems: "center" }}><input type="checkbox" checked={cl.staging} onChange={(e) => setCl({ ...cl, staging: e.target.checked })} />Test (staging) sitesi: arama motorlarına kapat ve parola koy</label>
          <Note>Yönetici hesapları kaynak siteyle aynı olur. Kopya kendi veritabanını ve parolasını kullanır. wp-config.php panel tarafından yeniden yazılır (özel sabitler taşınmaz). Test sitesinden e-posta gönderen eklentilere dikkat: kopya gerçek müşterilere e-posta atabilir.</Note>
        </div>
      </Modal>}

      {pu && <Modal title={"Canlıya aktar: " + pu.site.domain + " → " + puTarget?.domain} onClose={() => setPu(null)}
        footer={<><Btn onClick={() => setPu(null)}>Vazgeç</Btn><Btn kind="danger" disabled={!!busyMsg || pu.confirm.trim().toLowerCase() !== puTarget?.domain} onClick={puRun}>Canlıya aktar</Btn></>}>
        <div className="bk-stack">
          <div className="bk-banner" data-tone="neg">Bu işlem {puTarget?.domain} sitesini değiştirir. Önce otomatik yedek alınır; aktarım sonrası site açılmazsa kendiliğinden eski haline döner. Yüklemeler (görseller), wp-config.php ve WordPress çekirdeği aktarılmaz.</div>
          <Field label="Hedef (canlı)"><select className="ig-field" value={pu.target} onChange={(e) => setPu({ ...pu, target: e.target.value })}>{sites.filter((x) => wp(x) && x.id !== pu.site.id).map((x) => <option key={x.id} value={x.id}>{x.domain}</option>)}</select></Field>
          <Field label="Ne aktarılsın?"><select className="ig-field" value={pu.what} onChange={(e) => setPu({ ...pu, what: e.target.value })}><option value="code">Yalnızca kod (tema, eklenti)</option><option value="db">Yalnızca veritabanı</option><option value="all">Kod + veritabanı</option></select></Field>
          {pu.what !== "code" && <Note>Veritabanı aktarımı canlıdaki yazı, sayfa, yorum ve siparişlerin üzerine yazar; kopyadan sonra canlıda oluşan yeni içerik kaybolur (yedekte durur).</Note>}
          <Field label={"Onay için canlı alan adını yazın: " + puTarget?.domain}><Txt v={pu.confirm} set={(v) => setPu({ ...pu, confirm: v })} /></Field>
        </div>
      </Modal>}

      {bk && <Drawer title={"Yedekler: " + bk.site.domain} sub="Zamanlama, saklama sayısı ve tek dosya geri yükleme için Yedek yöneticisi sayfasını kullanın." onClose={() => setBk(null)}
        footer={<Btn kind="primary" disabled={!!busyMsg} onClick={makeBackup}>Şimdi yedekle</Btn>}>
        {bk.list.length === 0 && <Note>Henüz yedek yok.</Note>}
        {bk.list.map((b) => (<div className="ig-list-row" key={b.name} style={{ flexWrap: "wrap" }}><div style={{ flex: 1, minWidth: 180 }}><span className="ig-strong">{dt(b.created_at)}</span><div style={{ display: "flex", gap: 6, marginTop: 4 }}><Pill>{{ files: "Dosyalar", db: "Veritabanı" }[b.scope] || "Tam"}</Pill><Pill>{fmtSize(b.size)}</Pill>{b.local && <Pill tone="info">sunucuda</Pill>}{b.remote && <Pill tone="pos">uzakta</Pill>}</div></div>
          {me.role !== "viewer" && b.local && <a className="ig-btn" href={"/api/v1/sites/" + bk.site.id + "/backups/" + b.name + "/download"} download>İndir</a>}
          <Btn disabled={!!busyMsg} onClick={() => restoreBackup(b)}>{b.local ? "Geri yükle" : "Uzaktan geri yükle"}</Btn><Btn kind="danger" disabled={!!busyMsg} onClick={() => delBackup(b)}>Sil</Btn></div>))}
      </Drawer>}

      {ph && <Drawer title={"PHP ayarları: " + ph.site.domain} sub={"Şu an PHP " + ph.version + ". Boş bırakılan alan PHP varsayılanını kullanır."} onClose={() => setPh(null)}
        footer={<Btn kind="primary" disabled={!!busyMsg || !!phpFormError(phf)} onClick={phSave}>Uygula</Btn>}>
        <PhpSettingsForm ui={ui} data={ph} value={phf} onChange={setPhf} disabled={!!busyMsg} />
        {phpFormError(phf) && <div className="bk-banner" data-tone="neg" role="alert">{phpFormError(phf)}</div>}
      </Drawer>}

      {ca && <Drawer title={"Önbellek: " + ca.site.domain} sub="Sık kullanılan veritabanı sonuçlarını bellekte tutar; WordPress belirgin biçimde hızlanır." onClose={() => setCa(null)}>
        <div className="bk-stack">
          <div className="ig-list-row"><div style={{ flex: 1 }}><span className="ig-strong">Redis nesne önbelleği</span><Note>Açınca gerekirse Redis kurulur, bu siteye özel bir Redis kullanıcısı oluşturulur ve eklenti etkinleştirilir. Site yalnızca kendi anahtarlarına erişebilir.</Note></div>
            <Switch on={!!ca.enabled} onChange={(on) => on ? caOn() : caOff()} label="Redis önbelleği" /></div>
          {ca.enabled && <>
            <div><Pill>{ca.connected ? "Bağlı" : "Bağlantı yok"}</Pill></div>
            <div><Btn disabled={!!busyMsg} onClick={caFlush}>Önbelleği temizle</Btn></div>
          </>}
          {!ca.redis_installed && !ca.enabled && <Note>Redis bu sunucuda henüz kurulu değil; açtığınızda otomatik kurulacak.</Note>}
        </div>
      </Drawer>}

      {lm && <Drawer title={"Kaynak limitleri: " + lm.site.domain} sub="Bir sitenin sunucuyu tek başına tüketmesini önleyin. Boş bırakılan alan değişmez." onClose={() => setLm(null)}>
        <div className="bk-stack">
          {lm.kind === "wordpress" ? <>
            <Field label={"Eşzamanlı PHP işçisi (şu an " + (lm.max_children || "?") + ", 1–64)"}><Txt v={lmF.max_children ?? ""} set={(v) => setLmF({ ...lmF, max_children: v })} placeholder="örn. 8" /></Field>
            <Field label={"Eşzamanlı veritabanı bağlantısı (şu an " + (lm.db_connections || "sınırsız") + ", 1–200)"}><Txt v={lmF.db_connections ?? ""} set={(v) => setLmF({ ...lmF, db_connections: v })} placeholder="örn. 30" /></Field>
          </> : <>
            <Field label={"Bellek üst sınırı MB (şu an " + (lm.memory_mb || "sınırsız") + ", 128–65536)"}><Txt v={lmF.memory_mb ?? ""} set={(v) => setLmF({ ...lmF, memory_mb: v })} placeholder="örn. 512" /></Field>
            <Field label={"İşlemci % (100 = 1 çekirdek; şu an " + (lm.cpu_percent || "sınırsız") + ")"}><Txt v={lmF.cpu_percent ?? ""} set={(v) => setLmF({ ...lmF, cpu_percent: v })} placeholder="örn. 100" /></Field>
            <Field label={"Disk G/Ç ağırlığı (şu an " + (lm.io_weight || 100) + ", 1–10000)"}><Txt v={lmF.io_weight ?? ""} set={(v) => setLmF({ ...lmF, io_weight: v })} placeholder="100" /></Field>
          </>}
          <div><Btn kind="primary" disabled={!!busyMsg || Object.values(lmF).every((v) => v === "")} onClick={lmSave}>Uygula</Btn></div>
          <Note>Çok düşük bir değer siteyi yavaşlatır ya da hata verdirir. PHP ayarı doğrulanır, hata olursa geri alınır.</Note>
        </div>
      </Drawer>}

      {pr && <Drawer title={"Dizin koruması: " + pr.site.domain} sub="Bir adresi kullanıcı adı ve parolayla kilitleyin (örn. /private ya da /wp-admin). Tüm site için / yazın." onClose={() => { setPr(null); setPrF({ path: "/", user: "", password: "" }); }}>
        <div className="bk-stack">
          {pr.rules.length === 0 && <Note>Korumalı yol yok.</Note>}
          {pr.rules.map((r) => <div className="ig-list-row" key={r.path}><code style={{ flex: 1 }}>{r.path}</code><Pill>{r.user}</Pill><Btn disabled={!!busyMsg} onClick={() => prDel(r.path)}>Kaldır</Btn></div>)}
          <Field label="Yol"><Txt v={prF.path} set={(v) => setPrF({ ...prF, path: v })} placeholder="/private" /></Field>
          <Field label="Kullanıcı adı"><Txt v={prF.user} set={(v) => setPrF({ ...prF, user: v })} /></Field>
          <Field label="Parola (en az 8 karakter)"><Txt type="password" v={prF.password} set={(v) => setPrF({ ...prF, password: v })} /></Field>
          <div><Btn kind="primary" disabled={!!busyMsg || !prF.path || !prF.user || prF.password.length < 8} onClick={prAdd}>Koru</Btn></div>
          <Note>Aynı yolu yeniden eklerseniz eski parola değişir. WordPress'te /wp-admin'i korumak, ön yüzde admin-ajax.php kullanan eklentileri bozabilir.</Note>
        </div>
      </Drawer>}

      {hk && <Drawer title={"Git webhook: " + hk.site.domain} sub="Depoya her push yapıldığında site otomatik yeniden yayınlanır." onClose={() => { setHk(null); const f = hkDone.current; hkDone.current = null; if (f) f(); }}>
        <div className="bk-stack">
          <div className="ig-list-row"><div style={{ flex: 1 }}><span className="ig-strong">Otomatik yayın</span><Note>{hk.branch ? "Yalnızca sitede ayarlı " + hk.branch + " dalına yapılan push'lar yayın başlatır." : "Sitede dal ayarlı olmadığı için her dala yapılan push yayın başlatır."}</Note></div>
            <Switch on={!!hk.enabled} onChange={(on) => on ? hkOn() : hkOff()} label="Otomatik yayın" /></div>
          {hk.enabled && <>
            <Field label="Payload URL"><Txt v={(typeof window !== "undefined" ? location.origin : "") + hk.path} set={() => {}} readOnly /></Field>
            {typeof window !== "undefined" && localHost(location.hostname) && <Note>Bu adres yerel ya da özel bir ağ adresi; GitHub ona ulaşamaz. Webhook için panelin herkese açık adresini kullanın.</Note>}
            {hk.secret ? <Field label="Secret (yalnızca şimdi gösterilir, kaydedin)"><Txt v={hk.secret} set={() => {}} readOnly /></Field> : <Note>Secret gizlidir. Kaybettiyseniz kapatıp yeniden açın.</Note>}
            <Note>GitHub: Settings → Webhooks → Add webhook; Content type <b>application/json</b>, yukarıdaki URL ve Secret. GitLab: Secret token alanına aynı değeri yazın.</Note>
          </>}
        </div>
      </Drawer>}

      {sf && <Drawer title={"SFTP erişimi: " + sf.site.domain} sub="FileZilla, Cyberduck ya da WinSCP ile dosya yükleyin. Yalnızca dosya aktarımı: terminal ve tünel yok." onClose={() => { setSf(null); setSfPw(""); const f = sfDone.current; sfDone.current = null; if (f) f(); }}>
        {!sf.ssh_installed && <div className="bk-banner" data-tone="warn"><span>Sunucuda SSH (openssh-server) kurulu değil; kurmak için <code>apt install openssh-server</code> çalıştırın.</span></div>}
        <div className="bk-stack">
          <div className="ig-list-row"><div style={{ flex: 1 }}><span className="ig-strong">SFTP</span><Note>Açıkken bu siteye özel bir kullanıcı adı ve parola oluşturulur.</Note></div>
            <Switch on={!!sf.enabled} onChange={(on) => on ? sfOn() : sfOff()} label="SFTP" /></div>
          {sf.enabled && <>
            <FieldRow label="Sunucu" value={window.location.hostname} />
            <FieldRow label="Bağlantı noktası" value={String(sf.port)} />
            <FieldRow label="Protokol" value="SFTP (SSH)" />
            <FieldRow label="Kullanıcı adı" value={sf.user} />
            {sfPw ? <div className="bk-banner" data-tone="warn" style={{ flexDirection: "column", alignItems: "flex-start" }}><span>Parola (yalnızca şimdi gösterilir, kaydedin):</span><code style={{ fontSize: 16, userSelect: "all" }}>{sfPw}</code></div>
              : <Note>Parola gösterilmez. Unuttuysanız yenileyin (eskisi geçersiz olur).</Note>}
            <div><Btn disabled={!!busyMsg} onClick={sfReset}>Parolayı yenile</Btn></div>
            <div className="ig-list-row"><div style={{ flex: 1 }}><span className="ig-strong">Yalnızca site klasörünü göster</span>
              <Note>Açıkken oturum sunucunun diğer dosyalarını (yapılandırma, geçici klasörler, süreç listesi) görmez ve sitenizin klasöründe başlar. Mutlak yollu sembolik bağlar (Node.js sitelerindeki <code>current</code> gibi) bu görünümde kırık görünür. Sonraki bağlantıdan itibaren geçerlidir.</Note></div>
              <Switch on={!!sf.chroot} onChange={sfChroot} label="Yalnızca site klasörünü göster" /></div>
            <Field label={sf.has_key ? "SSH anahtarı kayıtlı (değiştirmek için yenisini yapıştırın)" : "İsteğe bağlı: SSH ortak anahtarı (.pub dosyasının içeriği)"}><Txt v={sfKey} set={setSfKey} placeholder="ssh-ed25519 AAAA… ben@laptop" /></Field>
            <div style={{ display: "flex", gap: 8 }}><Btn disabled={!!busyMsg || !sfKey.trim()} onClick={sfSaveKey}>Anahtarı kaydet</Btn>{sf.has_key && <Btn disabled={!!busyMsg} onClick={sfDelKey}>Anahtarı sil</Btn>}</div>
          </>}
        </div>
      </Drawer>}

      {ex && <Drawer title={"Ek veritabanları: " + ex.site.domain} sub={"Siteniz için ek MariaDB veritabanı ve kullanıcı (en çok " + ex.max + "). Sunucu: localhost, bağlantı noktası 3306; uzaktan erişim yok."} onClose={() => { setEx(null); setExPw(null); setExName(""); }}>
        <div className="bk-stack">
          {exPw && <div className="bk-banner" data-tone="warn" style={{ flexDirection: "column", alignItems: "flex-start" }}><span>Bu parolayı şimdi kopyalayın, bir daha gösterilmez.</span>
            <span>Veritabanı ve kullanıcı: <code style={{ userSelect: "all" }}>{exPw.db}</code></span><code style={{ fontSize: 16, userSelect: "all" }}>{exPw.password}</code></div>}
          {ex.dbs.length === 0 && <Note>Henüz ek veritabanı yok.</Note>}
          {ex.dbs.map((d) => <div className="ig-list-row" key={d.db}><div style={{ flex: 1 }}><span className="ig-strong">{d.db}</span><Note>{fmtSize(d.size_kb * 1024) + " · " + d.tables + " tablo"}</Note></div>
            <Btn disabled={!!busyMsg} onClick={() => exReset(d)}>Parolayı sıfırla</Btn><Btn kind="danger" disabled={!!busyMsg} onClick={() => exDelete(d)}>Sil</Btn></div>)}
          {ex.dbs.length < ex.max && <Field label={"Yeni veritabanı adı (önek: " + ex.prefix + ")"}><Txt v={exName} set={(v) => setExName(v.replace(/[^a-z0-9]/g, "").slice(0, 16))} placeholder="magaza" /></Field>}
          {ex.dbs.length < ex.max && <div><Btn kind="primary" disabled={!!busyMsg || !/^[a-z][a-z0-9]{0,15}$/.test(exName)} onClick={exCreate}>Oluştur</Btn></div>}
          <Note>Ad küçük harf ve rakamdan oluşur; veritabanı ve kullanıcı aynı adı taşır ve yalnızca kendi veritabanına erişir. Mevcut parola saklanmaz; kaybolursa sıfırlayın. Ana WordPress veritabanı buradan silinemez. Ek veritabanları yedeğe girer ama klonlama ve canlıya aktarmaya dahil edilmez.</Note>
        </div>
      </Drawer>}

      {cr && <Drawer title={"Zamanlı görevler: " + cr.site.domain} sub="Komutlar yalnızca bu sitenin kendi kullanıcısıyla, site klasöründe çalışır. Çıktı cron.log dosyasına yazılır." onClose={() => setCr(null)}
        footer={<Btn onClick={crShowLog}>Çıktıyı göster</Btn>}>
        {cr.site.kind === "wordpress" && <div className="ig-list-row"><div style={{ flex: 1 }}><span className="ig-strong">WordPress'in kendi zamanlayıcısı yerine gerçek cron</span>
          <Note>WordPress görevleri normalde sayfa ziyaretiyle tetikler: trafik azsa gecikir, çoksa yük bindirir. Açınca 5 dakikada bir sunucu cron'u çalıştırır.</Note></div>
          <Switch on={cr.wpcron} onChange={crWP} label="Gerçek cron" /></div>}
        {cr.jobs.length === 0 && <Note>Henüz zamanlı görev yok.</Note>}
        {cr.jobs.map((j) => (<div className="ig-list-row" key={j.id}><div style={{ flex: 1, minWidth: 0 }}>{j.label && <div className="ig-strong">{j.label}</div>}<Pill>{j.schedule}</Pill><div style={{ marginTop: 4 }}><code>{j.command}</code></div></div>
          {j.id !== "wpcron" && <Btn kind="danger" disabled={!!busyMsg} onClick={() => crDel(j)}>Sil</Btn>}</div>))}
        <div className="bk-stack" style={{ paddingTop: 6 }}><span className="ig-strong">Yeni görev</span>
          <Field label="Ne zaman?"><select className="ig-field" value={crf.preset} onChange={(e) => setCrf({ ...crf, preset: e.target.value })}>
            <option value="*/5 * * * *">Her 5 dakikada</option><option value="0 * * * *">Her saat başı</option><option value="0 3 * * *">Her gün 03:00</option><option value="0 3 * * 0">Her pazar 03:00</option><option value="custom">Özel…</option></select></Field>
          {crf.preset === "custom" && <Field label="Zamanlama (dakika saat gün ay haftanın-günü)"><Txt v={crf.schedule} set={(v) => setCrf({ ...crf, schedule: v })} placeholder="*/10 * * * *" /></Field>}
          <Field label="Komut"><Txt v={crf.command} set={(v) => setCrf({ ...crf, command: v })} placeholder={cr.site.kind === "wordpress" ? "wp post list --post_status=draft" : "node scripts/temizle.js"} /></Field>
          <Field label="Etiket (isteğe bağlı)"><Txt v={crf.label} set={(v) => setCrf({ ...crf, label: v })} /></Field>
          <div><Btn kind="primary" disabled={!!busyMsg || !crf.command || (crf.preset === "custom" && !crf.schedule)} onClick={crAdd}>Görevi ekle</Btn></div></div>
        {crLog !== null && <pre className="bk-pre">{crLog}</pre>}
      </Drawer>}

      {dbi && <Drawer title={"Veritabanı: " + dbi.site.domain} sub={"Toplam " + fmtSize(dbi.info.size_kb * 1024) + " · " + dbi.info.tables.length + " tablo · " + dbi.info.name + ". Ham SQL çalıştırma bilerek yok."} onClose={() => setDbi(null)}
        footer={<Btn kind="primary" disabled={!!busyMsg} onClick={() => dbClean("optimize")}>Tabloları optimize et</Btn>}>
        {[["revisions", "Eski sürümler (revizyon)", dbi.info.revisions, "Yazıların geçmiş sürümleri; sitede görünmez, veritabanını şişirir."], ["spam", "Spam yorumlar", dbi.info.spam_comments, ""], ["trash", "Çöpteki yorumlar", dbi.info.trash_comments, ""]].map(([op, label, n, hint]) => (
          <div className="ig-list-row" key={op}><div style={{ flex: 1 }}><span className="ig-strong">{label}</span> <Pill>{n}</Pill>{hint && <Note>{hint}</Note>}</div><Btn disabled={!!busyMsg || n === 0} onClick={() => dbClean(op, n + " " + label.toLowerCase())}>Temizle</Btn></div>))}
        <div className="ig-list-row"><div style={{ flex: 1 }}><span className="ig-strong">Önbellek kayıtları (transient)</span> <Pill>{dbi.info.transients}</Pill><Note>Yalnızca süresi dolmuş olanlar silinir.</Note></div><Btn disabled={!!busyMsg} onClick={() => dbClean("transients")}>Süresi dolanları sil</Btn></div>
        <div className="ig-list-row"><div style={{ flex: 1 }}><span className="ig-strong">Autoload boyutu</span> <Pill tone={dbi.info.autoload_kb > 1000 ? "neg" : "neutral"}>{dbi.info.autoload_kb} KB</Pill>
          <Note>Her sayfa açılışında yüklenir; 1000 KB üstü siteyi yavaşlatır (genelde eklenti artıkları). Bunu buradan silmiyoruz; hangi eklentinin yaptığına bakmak gerekir.</Note></div></div>
        <details><summary className="ig-muted" style={{ cursor: "pointer" }}>En büyük tablolar</summary>
          {dbi.info.tables.slice(0, 15).map((t) => <FieldRow key={t.name} label={t.name} value={fmtSize(t.size_kb * 1024) + " · ~" + t.rows + " satır"} />)}</details>
      </Drawer>}

    </AppShell>
  );
}

export default function Home() {
  const [state, setState] = useState({ loading: true });
  const authed = useRef(false); // giriş yapılmış mı (oturum düşmesi yalnızca bu durumda bildirilir)
  const check = useCallback(async () => {
    try { const user = await api("/me"); authed.current = true; setState({ user }); }
    catch { authed.current = false; try { const s = await api("/setup"); setState({ needsSetup: s.needs_setup, tokenRequired: !!s.token_required }); } catch { setState({ needsSetup: false, offline: true }); } }
  }, []);
  useEffect(() => { check(); }, [check]);
  // Herhangi bir istek 401 dönerse (süre doldu, oturum başka yerden kapatıldı, parola değişti) giriş ekranına dön.
  // Adres çubuğundaki sayfa korunur: yeniden girişten sonra kullanıcı kaldığı yere döner.
  useEffect(() => onSessionExpired(() => { if (!authed.current) return; authed.current = false; cancelDialogs(); setState({ needsSetup: false, expired: true }); }), []);
  // Sekmeye geri dönüldüğünde oturumu sessizce doğrula (arka planda düşmüş olabilir).
  useEffect(() => {
    const on = () => { if (document.visibilityState === "visible" && authed.current) api("/me").catch(() => {}); };
    document.addEventListener("visibilitychange", on);
    return () => document.removeEventListener("visibilitychange", on);
  }, []);
  const logout = () => { authed.current = false; check(); };
  const body = state.loading ? null : state.user ? <Dashboard user={state.user} onLogout={logout} /> : <Auth needsSetup={state.needsSetup} tokenRequired={state.tokenRequired} expired={state.expired} onDone={check} />;
  // Pencere sarmalayıcısı .ig-app: tema değişkenleri (--ig-*) ve sıfırlamalar bu sınıfa bağlı; display: contents düzeni etkilemez.
  return <>{body}<div className="ig-app" style={{ display: "contents" }}><DialogHost /></div><LangSwitch /></>;
}
