"use client";
import { StatCard, EmptyState } from "../../components/ingot/shell/kit";
import { useCallback, useEffect, useRef, useState } from "react";
import { Modal, Tabs } from "../../components/ingot/shell/kit";
import { apiFetch } from "../apiclient";
import { choiceDialog, confirmDialog, promptDialog } from "../dialogs";
import { fmtBytes, fmtKB } from "./shared";

// Veritabanı araçları (WordPress siteleri): tablo bakımı, SQL dökümü indirme/yükleme, kullanıcı-yetki matrisi, uzaktan erişim izin listesi.
// API: GET /sites/{id}/db/tables, POST .../db/maintain, GET .../db/privileges, GET .../db/dump/download, GET|PUT|DELETE .../db/uploads,
// POST .../db/import, GET|POST|DELETE .../db/remote, GET|PUT /system/db-remote (yalnız yönetici). Bkz. docs/veritabani-araclari.md.
// Site sayfası "Dosya ve veri" sekmesi bu ekranı açmadan önce siteyi seçer.

let pendingSite = null;
export const openDbToolsFor = (id) => { pendingSite = Number(id); };

const ADDR_V4 = /^(\d{1,3})(\.\d{1,3}){3}(\/\d{1,2})?$/;
const ADDR_V6 = /^[0-9a-fA-F:]{2,45}$/;
const SQL_NAME = /^[A-Za-z0-9][A-Za-z0-9._-]{0,99}\.(sql|sql\.gz)$/;
const MAINT = {
  check: ["Denetle", "Tabloları hatalara karşı tarar; hiçbir şeyi değiştirmez."],
  analyze: ["Analiz et", "Sorgu planlayıcının kullandığı istatistikleri günceller."],
  optimize: ["Optimize et", "Tabloyu yeniden düzenler ve boş alanı geri kazanır (büyük tablolarda birkaç dakika sürebilir, tablo o sırada kilitlenir)."],
  repair: ["Onar", "Bozuk tablo dosyalarını yeniden yazar; okunamayan satırları silebilir. Önce otomatik yedek alınır."],
};
const GRANT = { all: ["pos", "Tam yetki"], custom: ["warn", "Kısmi yetki"] };

// İstemci ön denetimi (hızlı geri bildirim); asıl doğrulama sunucuda ve ajanda yapılır (sites.NormRemoteAddr).
const addrError = (v) => {
  const s = v.trim();
  if (!s) return "Bağlanacak IP adresini ya da CIDR aralığını yazın.";
  if (/[\s%*'"`\\;,]/.test(s)) return "Adres yalnızca IP adresi ya da CIDR olmalı (joker, ad ve boşluk kullanılamaz).";
  if (s.includes(":")) return ADDR_V6.test(s) && !s.includes("/") ? "" : "IPv6 için tek bir adres yazın (aralık yok).";
  if (!ADDR_V4.test(s) || s.split("/")[0].split(".").some((n) => Number(n) > 255)) return "Geçerli bir IPv4 adresi ya da CIDR aralığı yazın (örn. 203.0.113.9 ya da 203.0.113.0/24).";
  const bits = s.includes("/") ? Number(s.split("/")[1]) : 32;
  if (bits < 24 || bits > 32) return "Aralık çok geniş: en geniş /24 (256 adres) olabilir.";
  return "";
};

export default function DbTools({ ui, me, api, sites, h }) {
  const { PageHeader, Btn, Note, Pill, Field, Txt } = ui;
  const admin = me.role === "admin";
  const canWrite = me.role !== "viewer";
  const list = sites.filter((s) => s.kind === "wordpress");
  const [sid, setSid] = useState(() => (pendingSite && list.some((s) => s.id === pendingSite) ? pendingSite : list[0]?.id || 0));
  const [db, setDb] = useState("main"); // "main" ya da ek veritabanının adı
  const [extras, setExtras] = useState([]);
  const [tab, setTab] = useState("tables");
  const [msg, setMsg] = useState(null); // { tone, text, steps? }
  const [busy, setBusy] = useState("");
  const [tables, setTables] = useState(null); // GET db/tables
  const [sel, setSel] = useState({});
  const [maint, setMaint] = useState(null); // { action, results, steps }
  const [priv, setPriv] = useState(null);
  const [uploads, setUploads] = useState(null);
  const [up, setUp] = useState(null); // { name, size } yükleme sürüyor
  const [remote, setRemote] = useState(null); // GET db/remote
  const [server, setServer] = useState(null); // GET /system/db-remote (yalnız yönetici)
  const [addr, setAddr] = useState("");
  const [addrErr, setAddrErr] = useState("");
  const [cred, setCred] = useState(null); // uzak hesap parolası: yalnız bu durumda tutulur, bir kez gösterilir
  const [loadErr, setLoadErr] = useState("");
  const alive = useRef(true);
  const gen = useRef(0);
  const fileRef = useRef(null);
  useEffect(() => { alive.current = true; pendingSite = null; return () => { alive.current = false; }; }, []);
  useEffect(() => { if (list.length && !list.some((s) => s.id === sid)) setSid(pendingSite && list.some((s) => s.id === pendingSite) ? pendingSite : list[0].id); }, [list.length, sid]); // eslint-disable-line react-hooks/exhaustive-deps
  const site = list.find((s) => s.id === sid);
  const susp = site?.status === "suspended";
  const ro = !canWrite || susp;
  const base = "/sites/" + sid + "/db";
  const q = db === "main" ? "" : "?db=" + encodeURIComponent(db);

  const loadTab = useCallback(async () => {
    if (!sid) return;
    const my = ++gen.current;
    const ok = () => alive.current && gen.current === my;
    setLoadErr("");
    try {
      if (tab === "tables") { setTables(null); const r = await api(base + "/tables" + q); if (ok()) { setTables(r); setSel({}); } }
      else if (tab === "dump") { setUploads(null); const r = await api(base + "/uploads"); if (ok()) setUploads(r); }
      else if (tab === "privileges") { setPriv(null); const r = await api(base + "/privileges"); if (ok()) setPriv(r); }
      else if (tab === "remote") {
        setRemote(null);
        const r = await api(base + "/remote");
        if (ok()) setRemote(r);
        if (admin) { const sv = await api("/system/db-remote"); if (ok()) setServer(sv); }
      }
    } catch (e) { if (ok()) setLoadErr(e.message || "hata"); }
  }, [api, sid, tab, db, admin]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { loadTab(); }, [loadTab]);
  // site değişince: ek veritabanı listesi
  useEffect(() => {
    if (!sid) return;
    let live = true;
    setDb("main"); setExtras([]); setMaint(null); setCred(null); setMsg(null);
    api("/sites/" + sid + "/db/extra").then((r) => live && setExtras(r.dbs || [])).catch(() => live && setExtras([]));
    return () => { live = false; };
  }, [api, sid]);
  useEffect(() => { setMaint(null); setCred(null); }, [db, tab]);

  const act = async (what, fn) => { setBusy(what); setMsg(null); try { await fn(); } catch (e) { if (alive.current) setMsg({ tone: "neg", text: e.message || "hata", steps: e.steps }); } finally { if (alive.current) setBusy(""); } };

  // ---- tablo bakımı ----
  const chosen = Object.keys(sel).filter((k) => sel[k]);
  const runMaint = (action) => act("maint", async () => {
    const names = chosen;
    const scope = names.length ? names.length + " seçili tablo" : "tüm tablolar";
    let confirmDomain;
    if (action === "repair") {
      const typed = await promptDialog(site.domain + ": " + scope + " onarılacak. Onarım tablo dosyalarını yeniden yazar ve okunamayan satırları silebilir; önce otomatik bir yedek alınır, olmazsa hiçbir şey değiştirilmez.\nOnaylamak için alan adını yazın:", { title: "Tabloları onar", label: site.domain, expect: site.domain, okLabel: "Onar" });
      if (typed === null) return;
      confirmDomain = typed;
    } else if (action === "optimize" && !(await confirmDialog(site.domain + ": " + scope + " optimize edilecek. Tablolar çalışırken kilitlenebilir; büyük sitelerde birkaç dakika sürebilir. Devam edilsin mi?", { title: "Tabloları optimize et", okLabel: "Optimize et" }))) return;
    const r = await api(base + "/maintain", "POST", { db: db === "main" ? "" : db, action, tables: names, ...(confirmDomain ? { confirm_domain: confirmDomain } : {}) });
    if (!alive.current) return;
    setMaint({ action, results: r.results || [], steps: r.steps || [] });
    const bad = (r.results || []).filter((x) => x.status !== "ok").length;
    setMsg({ tone: bad ? "warn" : "pos", text: site.domain + ": " + MAINT[action][0] + " tamamlandı" + (bad ? "; " + bad + " tabloda sorun bildirildi." : ".") });
    if (action !== "check" && action !== "analyze") { const t = await api(base + "/tables" + q); if (alive.current) setTables(t); }
  });

  // ---- döküm ----
  const upload = (f) => {
    if (!f) return;
    const name = f.name.replace(/[^A-Za-z0-9._-]/g, "_");
    if (!SQL_NAME.test(name)) { setMsg({ tone: "neg", text: "Dosya adı .sql ya da .sql.gz ile bitmeli." }); return; }
    if (f.size === 0) { setMsg({ tone: "neg", text: "Dosya boş." }); return; }
    act("upload", async () => {
      setUp({ name, size: f.size });
      try {
        const res = await apiFetch("/api/v1" + base + "/uploads/" + encodeURIComponent(name), { method: "PUT", headers: { "Content-Type": "application/json" }, body: f });
        const d = await res.json().catch(() => ({})); if (!res.ok) throw new Error(d.error || "Yükleme başarısız");
        if (alive.current) { setMsg({ tone: "pos", text: name + " yüklendi (" + fmtBytes(d.size) + "). Şimdi “İçe aktar” ile veritabanına yükleyebilirsiniz." }); setUploads(await api(base + "/uploads")); }
      } finally { if (alive.current) setUp(null); if (fileRef.current) fileRef.current.value = ""; }
    });
  };
  const importFile = (file) => act("import", async () => {
    const label = db === "main" ? "ana veritabanı" : db;
    const mode = await choiceDialog(file.name + " dökümü " + site.domain + " sitesinin " + label + " veritabanına yüklenecek. Yüklemeden önce otomatik yedek alınır; hata olursa Yedekler'den geri dönebilirsiniz.\nMevcut tablolar ne olsun?", [
      { value: "merge", label: "Koru, dökümü üzerine yükle" }, { value: "wipe", label: "Önce tüm tabloları sil, sonra yükle", danger: true }], { title: "Dökümü içe aktar" });
    if (!mode) return;
    const typed = await promptDialog((mode === "wipe" ? "Veritabanındaki TÜM tablolar silinip döküm yüklenecek." : "Döküm veritabanındaki aynı anahtarlı satırların üzerine yazılabilir.") + " İşlem büyük dosyalarda uzun sürebilir; bu sayfayı kapatmayın.\nOnaylamak için alan adını yazın:", { title: "İçe aktarmayı onayla", label: site.domain, expect: site.domain, okLabel: "İçe aktar" });
    if (typed === null) return;
    setMsg({ tone: "warn", text: "İçe aktarılıyor… (büyük dökümlerde dakikalar sürebilir, sayfayı kapatmayın)" });
    try {
      const r = await api(base + "/import", "POST", { db: db === "main" ? "" : db, file: file.name, wipe: mode === "wipe", confirm_domain: typed });
      if (alive.current) { setMsg({ tone: (r.steps || []).some((s) => s.startsWith("UYARI")) ? "warn" : "pos", text: site.domain + ": döküm yüklendi.", steps: r.steps }); setUploads(await api(base + "/uploads")); }
    } catch (e) { if (alive.current) setMsg({ tone: "neg", text: e.message || "hata", steps: e.steps }); }
  });
  const dropUpload = (f) => act("del", async () => {
    if (!(await confirmDialog(f.name + " sunucudan silinsin mi? Veritabanına yüklenmemiş bir döküm ise yeniden yüklemeniz gerekir.", { danger: true, okLabel: "Sil" }))) return;
    await api(base + "/uploads/" + encodeURIComponent(f.name), "DELETE");
    if (alive.current) setUploads(await api(base + "/uploads"));
  });

  // ---- uzaktan erişim ----
  const addRemote = () => act("remote", async () => {
    const bad = addrError(addr);
    if (bad) { setAddrErr(bad); return; }
    setAddrErr("");
    const r = await api(base + "/remote", "POST", { db: db === "main" ? "" : db, address: addr.trim() });
    if (!alive.current) return;
    setCred({ user: r.user, password: r.password, address: r.address });
    setRemote(r.remote); setAddr("");
  });
  const delRemote = (e) => act("remote", async () => {
    const typed = await promptDialog(e.user + " hesabının " + e.address + " adresinden erişimi kaldırılacak; bu adresten açık bağlantılar kesilir ve parola geçersiz olur.\nOnaylamak için adresi yazın:", { title: "Uzak erişimi kaldır", label: e.address, expect: e.address, okLabel: "Kaldır" });
    if (typed === null) return;
    const r = await api(base + "/remote?db=" + encodeURIComponent(e.db === "main" ? "" : e.db) + "&address=" + encodeURIComponent(e.address) + "&confirm=" + encodeURIComponent(typed), "DELETE");
    if (alive.current) { setRemote(r.remote); setMsg({ tone: "pos", text: e.address + " için uzak erişim kaldırıldı." }); }
  });
  const switchServer = (on) => act("server", async () => {
    const accounts = server?.accounts || 0;
    let drop = false;
    if (!on && accounts > 0) {
      const c = await choiceDialog(accounts + " uzak erişim hesabı var. Kapatmak için hepsinin silinmesi gerekir.", [{ value: "drop", label: "Hesapları sil ve uzaktan erişimi kapat", danger: true }], { title: "Uzaktan erişimi kapat" });
      if (!c) return;
      drop = true;
    }
    const typed = await promptDialog("MariaDB yeniden başlatılacak: birkaç saniye boyunca TÜM sitelerin veritabanı erişilemez olur. " + (on ? "Açıldıktan sonra MariaDB 3306 portunda ağdan bağlantı kabul eder; yalnız site bazında izin verilen adresler bağlanabilir. Güvenlik duvarında 3306'yı ayrıca açmanız gerekir." : "Kapatınca yalnızca bu sunucudan bağlanılabilir.") + "\nOnaylamak için mariadb yazın:", { title: on ? "Uzaktan erişimi aç" : "Uzaktan erişimi kapat", label: "mariadb", expect: "mariadb", okLabel: on ? "Aç" : "Kapat" });
    if (typed === null) return;
    try {
      const r = await api("/system/db-remote", "PUT", { enabled: on, drop_entries: drop, confirm: typed });
      if (alive.current) { setServer(r); setMsg({ tone: "pos", text: on ? "Uzaktan erişim açıldı." : "Uzaktan erişim kapatıldı.", steps: r.steps }); setRemote(await api(base + "/remote")); }
    } catch (e) { if (alive.current) { if (e.message) setMsg({ tone: "neg", text: e.message }); try { setServer(await api("/system/db-remote")); } catch (x) { /* durum okunamadı */ } } }
  });

  // ---- çizimler ----
  const dbOptions = [{ v: "main", l: "Ana veritabanı" }, ...extras.map((d) => ({ v: d.name, l: "Ek: " + d.name }))];
  const msgBox = () => msg && <div className="bk-banner" data-tone={msg.tone} style={{ flexDirection: "column", alignItems: "flex-start" }}>
    <div style={{ display: "flex", gap: 8, width: "100%", alignItems: "center" }}><span style={{ flex: 1 }}>{msg.text}</span><button className="ig-ghost" onClick={() => setMsg(null)}>Kapat</button></div>
    {(msg.steps || []).length > 0 && <ul style={{ margin: "4px 0 0 18px", padding: 0 }}>{msg.steps.map((s, i) => <li key={i}>{s}</li>)}</ul>}
  </div>;

  const tablesTab = () => {
    const rows = tables?.tables || [];
    const all = rows.length > 0 && rows.every((t) => sel[t.name]);
    const free = rows.reduce((n, t) => n + (t.free_kb || 0), 0);
    return <>
      {!tables && !loadErr && <Note>Okunuyor…</Note>}
      {tables && <>
        <div className="ig-muted" style={{ marginBottom: 8 }}><span>{rows.length}</span> <span>tablo</span> · <span>Toplam veri</span> {fmtKB(rows.reduce((n, t) => n + t.data_kb + t.index_kb, 0))} · <span>Geri kazanılabilir boşluk</span> {fmtKB(free)}</div>
        {!ro && <div style={{ display: "flex", gap: 8, flexWrap: "wrap", marginBottom: 8 }}>
          {Object.keys(MAINT).map((a) => <Btn key={a} kind={a === "check" ? "primary" : undefined} disabled={!!busy || rows.length === 0} onClick={() => runMaint(a)} title={MAINT[a][1]}>{MAINT[a][0]}{chosen.length ? " (" + chosen.length + ")" : ""}</Btn>)}
          <span className="ig-muted" style={{ alignSelf: "center" }}>{chosen.length ? <span>Yalnız seçili tablolar işlenir.</span> : <span>Seçim yoksa tüm tablolar işlenir.</span>}</span>
        </div>}
        <div className="ig-table-wrap"><div className="ig-table-scroll"><table className="ig-table">
          <thead><tr>
            {!ro && <th style={{ width: 36 }}><input type="checkbox" aria-label="Tümünü seç" checked={all} onChange={(e) => setSel(e.target.checked ? Object.fromEntries(rows.map((t) => [t.name, true])) : {})} /></th>}
            <th>Tablo</th><th>Motor</th><th>Satır (tahmini)</th><th>Veri</th><th>Dizin</th><th>Boş alan</th></tr></thead>
          <tbody>
            {rows.length === 0 && <tr><td colSpan={7} className="ig-muted">Bu veritabanında tablo yok.</td></tr>}
            {rows.map((t) => <tr key={t.name}>
              {!ro && <td><input type="checkbox" aria-label={t.name} checked={!!sel[t.name]} onChange={(e) => setSel({ ...sel, [t.name]: e.target.checked })} /></td>}
              <td><code>{t.name}</code></td><td>{t.engine || "–"}</td><td>{(t.rows || 0).toLocaleString()}</td><td>{fmtKB(t.data_kb)}</td><td>{fmtKB(t.index_kb)}</td>
              <td>{t.free_kb > 0 ? <Pill tone={t.free_kb > 10240 ? "warn" : undefined}>{fmtKB(t.free_kb)}</Pill> : <span className="ig-muted">–</span>}</td>
            </tr>)}
          </tbody></table></div></div>
        {maint && <div className="ig-card" style={{ padding: 16, marginTop: 12 }}>
          <div className="ig-strong">{MAINT[maint.action][0]}: <span>sonuç</span></div>
          {(maint.steps || []).map((s, i) => <div key={i} className="ig-muted">{s}</div>)}
          <div className="ig-table-wrap" style={{ marginTop: 8 }}><div className="ig-table-scroll"><table className="ig-table">
            <thead><tr><th>Tablo</th><th>Durum</th><th>İleti</th></tr></thead>
            <tbody>{maint.results.map((r) => <tr key={r.table}><td><code>{r.table}</code></td><td><Pill tone={r.status === "ok" ? "pos" : r.status === "warning" ? "warn" : "neg"}>{r.status === "ok" ? "Tamam" : r.status === "warning" ? "Uyarı" : "Hata"}</Pill></td><td>{r.message}</td></tr>)}</tbody>
          </table></div></div>
        </div>}
        <Note>Bakım yalnızca bu veritabanının tablolarında, canlı listeden seçtiğiniz adlarla çalışır; keyfi SQL çalıştırılmaz. Optimize tabloyu kilitleyebilir ve disk alanı gerektirir. Onarım önce otomatik yedek alır.</Note>
      </>}
    </>;
  };

  const dumpTab = () => <>
    <div className="ig-card" style={{ padding: 16 }}><div className="bk-stack">
      <div className="ig-strong">Dökümü indir</div>
      <div className="ig-muted">Seçili veritabanının (<span>{db === "main" ? "ana veritabanı" : db}</span>) sıkıştırılmış SQL dökümü (.sql.gz). Döküm sunucuda geçici olarak hazırlanır, indirme bitince silinir; büyük veritabanlarında hazırlanması birkaç dakika sürebilir.</div>
      {me.role === "viewer" ? <Note>İzleyici rolü döküm indiremez.</Note>
        : <div><a className="ig-btn" href={"/api/v1" + base + "/dump/download" + q} download>SQL dökümünü indir</a></div>}
      <Note>Döküm parola karmaları ve müşteri verisi içerir; güvenli saklayın. API anahtarlarıyla indirilemez, yalnızca oturum açmış tarayıcıyla.</Note>
    </div></div>
    <div className="ig-card" style={{ padding: 16, marginTop: 12 }}><div className="bk-stack">
      <div className="ig-strong">Dökümü yükle</div>
      <div className="ig-muted">.sql ya da .sql.gz dosyası seçin. Dosya diske akıtılarak yüklenir (belleğe alınmaz); en çok {fmtBytes(uploads?.max_bytes || 8 * 1024 ** 3)}. Yükleme veritabanını değiştirmez; “İçe aktar” ayrı bir onayla yapılır.</div>
      {ro ? <Note>{susp ? "Site askıda: önce geri açın." : "İzleyici rolü döküm yükleyemez."}</Note>
        : <div style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center" }}>
          <input ref={fileRef} type="file" accept=".sql,.gz,.sql.gz" disabled={!!busy} onChange={(e) => upload(e.target.files?.[0])} aria-label="Döküm dosyası seç" />
          {up && <span className="ig-muted"><span>Yükleniyor:</span> {up.name} ({fmtBytes(up.size)}) <span>sayfayı kapatmayın</span></span>}
        </div>}
      {!uploads && !loadErr && <Note>Okunuyor…</Note>}
      {uploads && uploads.files.length === 0 && <Note>Bekleyen döküm yok.</Note>}
      {uploads && uploads.files.map((f) => <div className="ig-list-row" key={f.name} style={{ flexWrap: "wrap", gap: 8 }}>
        <div style={{ flex: 1, minWidth: 200 }}><code>{f.name}</code> <span className="ig-muted">· {fmtBytes(f.size)}</span></div>
        {!ro && <><Btn kind="primary" disabled={!!busy} onClick={() => importFile(f)}>İçe aktar</Btn><Btn disabled={!!busy} onClick={() => dropUpload(f)}>Sil</Btn></>}
      </div>)}
      <Note>İçe aktarma, hedef veritabanına yalnızca o veritabanına yetkili geçici bir MariaDB kullanıcısıyla yapılır: döküm başka sitelerin verisine dokunamaz, kullanıcı oluşturamaz. Önce otomatik yedek alınır. Tablo öneki wp-config.php ile uyuşmazsa uyarı verilir. İşlem sürerken sunucudaki diğer yönetim işlemleri sıraya girer.</Note>
    </div></div>
  </>;

  const privTab = () => {
    if (!priv) return !loadErr && <Note>Okunuyor…</Note>;
    const dbs = priv.dbs || [];
    return <>
      <div className="ig-table-wrap"><div className="ig-table-scroll"><table className="ig-table">
        <thead><tr><th>Kullanıcı</th><th>Adres</th>{dbs.map((d) => <th key={d.key}>{d.key === "main" ? "Ana veritabanı" : d.key}</th>)}<th>Uyarılar</th></tr></thead>
        <tbody>
          {(priv.users || []).length === 0 && <tr><td colSpan={3 + dbs.length} className="ig-muted">Bu siteye ait MariaDB kullanıcısı bulunamadı.</td></tr>}
          {(priv.users || []).map((u) => <tr key={u.user + "@" + u.host}>
            <td><code>{u.user}</code></td>
            <td>{u.host}{u.remote && <> <Pill tone="warn">uzak</Pill></>}</td>
            {dbs.map((d) => { const g = u.grants?.[d.key]; return <td key={d.key}>{g ? <span title={(u.privileges?.[d.key] || []).join(", ")}><Pill tone={GRANT[g][0]}>{GRANT[g][1]}</Pill></span> : <span className="ig-muted">–</span>}</td>; })}
            <td>{(u.warnings || []).length === 0 ? <span className="ig-muted">–</span> : u.warnings.map((w) => <div key={w}><Pill tone="warn">{w}</Pill></div>)}</td>
          </tr>)}
        </tbody></table></div></div>
      <Note>Yalnızca bu sitenin MariaDB kullanıcıları gösterilir. “Tam yetki” bu veritabanı üzerindeki tüm yetkiler demektir (sunucu geneli değil). Kısmi yetkinin ayrıntısı rozetin üzerine gelince görünür. Uyarılar beklenmeyen durumları işaretler: başka veritabanına yetki, sunucu geneli yetki, GRANT OPTION ya da uzak adresten erişim. Bu ekran yalnız okur; yetki değiştirmez.</Note>
    </>;
  };

  const remoteTab = () => {
    return <>
      <div className="ig-card" style={{ padding: 16, marginBottom: 12 }}><div className="bk-stack">
        <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
          <span className="ig-strong" style={{ flex: 1 }}>Sunucuda uzaktan erişim</span>
          {remote && <Pill tone={remote.listening ? "warn" : "neutral"}>{remote.listening ? "Açık (3306 ağdan dinleniyor)" : "Kapalı (varsayılan)"}</Pill>}
        </div>
        <div className="ig-muted">Varsayılan olarak MariaDB yalnızca bu sunucudan bağlantı kabul eder. Uzak bir araçtan (örn. TablePlus, DBeaver, başka bir uygulama sunucusu) bağlanmak için yönetici önce sunucu anahtarını açar, sonra siz yalnızca belirli IP adreslerine izin verirsiniz.</div>
        {admin ? <div style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center" }}>
          {server && !server.listening && <Btn kind="primary" disabled={!!busy} onClick={() => switchServer(true)}>Uzaktan erişimi aç</Btn>}
          {server && server.listening && server.managed && <Btn disabled={!!busy} onClick={() => switchServer(false)}>Uzaktan erişimi kapat{server.accounts ? " (" + server.accounts + " hesap)" : ""}</Btn>}
          {server && server.listening && !server.managed && <Note>Ağdan dinleme panelin yapılandırmasından gelmiyor; /etc/mysql altındaki bind-address ayarını elle kapatın.</Note>}
          {server && <span className="ig-muted">{server.accounts || 0} <span>uzak erişim hesabı (tüm siteler)</span></span>}
        </div> : <Note>Sunucu anahtarını yalnızca yönetici açıp kapatabilir.</Note>}
        {remote?.firewall && <div className="bk-banner" data-tone="warn"><span>{remote.firewall}</span><button className="ig-ghost" onClick={() => h.goto("firewall")}>Güvenlik duvarı</button></div>}
      </div></div>
      {!remote && !loadErr && <Note>Okunuyor…</Note>}
      {remote && <>
        <div className="ig-strong" style={{ marginBottom: 6 }}>İzin listesi <span className="ig-muted">({remote.entries.length} / {remote.max})</span></div>
        {remote.entries.length === 0 && <Note>İzinli uzak adres yok: bu sitenin veritabanına yalnızca sunucudan bağlanılabilir.</Note>}
        {remote.entries.map((e) => <div className="ig-list-row" key={e.user + "@" + e.host} style={{ flexWrap: "wrap", gap: 8 }}>
          <div style={{ flex: 1, minWidth: 220 }}><code>{e.address}</code> <span className="ig-muted">· <span>kullanıcı</span> {e.user} · {e.db === "main" ? <span>ana veritabanı</span> : e.db}</span>{!e.managed && <> <Pill tone="warn">panel dışı</Pill></>}</div>
          {!ro && <Btn disabled={!!busy} onClick={() => delRemote(e)}>Kaldır</Btn>}
        </div>)}
        {!ro && <div className="ig-card" style={{ padding: 16, marginTop: 12 }}><div className="bk-stack">
          <div className="ig-strong">Adres ekle</div>
          {!remote.listening && <Note>Sunucuda uzaktan erişim kapalı; önce yönetici açmalı. Kapalıyken adres eklenemez.</Note>}
          {addrErr && <div className="bk-banner" data-tone="neg"><span>{addrErr}</span></div>}
          <div className="bk-form">
            <Field label="Bağlanacak IP adresi ya da CIDR (en geniş /24)"><Txt v={addr} set={(v) => { setAddr(v); setAddrErr(""); }} placeholder="203.0.113.9  ya da  203.0.113.0/24" disabled={!remote.listening} /></Field>
            <Field label="Veritabanı"><select className="ig-field" value={db} onChange={(e) => setDb(e.target.value)} disabled={!remote.listening}>{dbOptions.map((o) => <option key={o.v} value={o.v}>{o.l}</option>)}</select></Field>
          </div>
          <div><Btn kind="primary" disabled={!!busy || !remote.listening || remote.entries.length >= remote.max} onClick={addRemote}>Adresi ekle ve hesap oluştur</Btn></div>
          <Note>Her adres için o adrese özel bir MariaDB hesabı ve rastgele parola oluşturulur; hesap yalnız seçili veritabanına yetkilidir. Parola yalnızca bir kez gösterilir. Host adı, joker (%) ve geniş aralıklar kabul edilmez. Güvenlik duvarında 3306 portunun açık olması gerekir.</Note>
        </div></div>}
      </>}
      {cred && <Modal title="Uzak veritabanı hesabı" onClose={() => setCred(null)} footer={<Btn kind="primary" onClick={() => setCred(null)}>Kaydettim, kapat</Btn>}>
        <div className="bk-stack">
          <div className="bk-banner" data-tone="warn"><span>Bu parola yalnızca şimdi gösterilir ve sunucuda saklanmaz. Kapatmadan önce kopyalayın.</span></div>
          <div className="ig-list-row"><span style={{ flex: 1 }}>Sunucu</span><code>{typeof location !== "undefined" ? location.hostname : ""}</code></div>
          <div className="ig-list-row"><span style={{ flex: 1 }}>Port</span><code>3306</code></div>
          <div className="ig-list-row"><span style={{ flex: 1 }}>Kullanıcı</span><code>{cred.user}</code></div>
          <div className="ig-list-row"><span style={{ flex: 1 }}>Parola</span><code style={{ userSelect: "all" }}>{cred.password}</code></div>
          <div className="ig-list-row"><span style={{ flex: 1 }}>İzinli adres</span><code>{cred.address}</code></div>
          <Note>Sunucu adresi bu panelin adresidir; veritabanı sunucusu farklı bir ad ya da IP altındaysa onu kullanın.</Note>
        </div>
      </Modal>}
    </>;
  };

  const items = [{ id: "tables", label: "Tablolar ve bakım" }, { id: "dump", label: "Döküm indir / yükle" }, { id: "privileges", label: "Kullanıcı yetkileri" }, { id: "remote", label: "Uzaktan erişim" }];

  return <>
    <PageHeader title="Veritabanı araçları" sub="Tablo bakımı (denetle, optimize, onar), SQL dökümü indirme ve yükleme, MariaDB kullanıcı-yetki matrisi ve uzaktan erişim izin listesi. Keyfi SQL çalıştırılmaz; her işlem tiplenmiş ve doğrulanmıştır." />
    {list.length === 0 ? <div className="ig-card"><EmptyState title="Veritabanı kullanan (WordPress) site yok" description="İlgili siteleri oluşturduğunuzda bu bölümden yönetebilirsiniz." site /></div> : <>
      <div style={{ display: "flex", gap: 12, alignItems: "flex-end", flexWrap: "wrap", marginBottom: 12 }}>
        <Field label="Site"><select className="ig-field" value={sid} onChange={(e) => setSid(Number(e.target.value))}>
          {list.map((s) => <option key={s.id} value={s.id}>{s.domain}{s.status === "suspended" ? " (askıda)" : ""}</option>)}</select></Field>
        {tab !== "privileges" && tab !== "remote" && <Field label="Veritabanı"><select className="ig-field" value={db} onChange={(e) => setDb(e.target.value)}>{dbOptions.map((o) => <option key={o.v} value={o.v}>{o.l}</option>)}</select></Field>}
        <Btn disabled={!!busy} onClick={loadTab}>Yenile</Btn>
        <Btn onClick={() => h.goto("db_all")}>Tüm veritabanları</Btn>
      </div>
      {msgBox()}
      {susp && <div className="bk-banner" data-tone="warn"><span>Site askıda: yalnızca okuma yapılabilir. Değiştirmek için önce siteyi geri açın.</span></div>}
      {!canWrite && <Note>İzleyici olarak bilgileri görebilirsiniz; değiştiremezsiniz.</Note>}
      {loadErr && <div className="bk-banner" data-tone="neg"><span>{loadErr}</span><button className="ig-ghost" onClick={loadTab}>Yeniden dene</button></div>}
      <Tabs label="Veritabanı araçları bölümleri" value={tab} onChange={setTab} items={items} />
      <div style={{ marginTop: 12 }}>
        {tab === "tables" && tablesTab()}
        {tab === "dump" && dumpTab()}
        {tab === "privileges" && privTab()}
        {tab === "remote" && remoteTab()}
      </div>
    </>}
  </>;
}
