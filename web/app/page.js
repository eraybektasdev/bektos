"use client";
import { useEffect, useState, useCallback } from "react";

async function api(path, method = "GET", body) {
  const res = await fetch("/api/v1" + path, {
    method, credentials: "same-origin",
    headers: { ...(body ? { "Content-Type": "application/json" } : {}), ...(method === "DELETE" ? { "X-Requested-With": "bektos" } : {}) },
    body: body ? JSON.stringify(body) : undefined,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) { const e = new Error(data.error || "Hata"); e.needCode = !!data.need_code; throw e; }
  return data;
}

function parseEnv(t) {
  const o = {};
  for (const line of t.split("\n")) { const l = line.trim(); if (!l || l.startsWith("#")) continue; const i = l.indexOf("="); if (i > 0) o[l.slice(0, i).trim()] = l.slice(i + 1).trim(); }
  return o;
}

const KINDS = { wordpress: "WordPress", nextjs: "Next.js", node: "Node.js", static: "Statik site" };

function Auth({ needsSetup, onDone }) {
  const [u, setU] = useState(""); const [p, setP] = useState(""); const [err, setErr] = useState(""); const [code, setCode] = useState(""); const [needCode, setNeedCode] = useState(false);
  const submit = async (e) => { e.preventDefault(); setErr("");
    try { await api(needsSetup ? "/setup" : "/login", "POST", { username: u, password: p, ...(needCode ? { code } : {}) }); onDone(); } catch (x) { if (x.needCode) { setNeedCode(true); } else setErr(x.message); } };
  return (<div className="wrap" style={{ maxWidth: 420 }}><div className="card">
    <h1>bektOS</h1><p className="mut">{needsSetup ? "İlk yönetici hesabını oluşturun." : "Panele giriş yapın."}</p>
    <form onSubmit={submit} className="row" style={{ flexDirection: "column" }}>
      <input placeholder="Kullanıcı adı" value={u} onChange={(e) => setU(e.target.value)} autoComplete="username" />
      <input type="password" placeholder={needsSetup ? "Parola (en az 10 karakter)" : "Parola"} value={p} onChange={(e) => setP(e.target.value)} autoComplete={needsSetup ? "new-password" : "current-password"} />
      {needCode && <input placeholder="Doğrulama kodu (6 hane) veya kurtarma kodu" value={code} onChange={(e) => setCode(e.target.value)} autoComplete="one-time-code" autoFocus />}
      {err && <div className="err">{err}</div>}
      <button>{needsSetup ? "Hesabı oluştur" : "Giriş yap"}</button>
    </form></div></div>);
}

function Dashboard({ user, onLogout }) {
  const [sites, setSites] = useState([]); const [domain, setDomain] = useState(""); const [kind, setKind] = useState("wordpress");
  const [err, setErr] = useState(""); const [steps, setSteps] = useState(null); const [email, setEmail] = useState(""); const [creds, setCreds] = useState(null); const [busy, setBusy] = useState(false); const [repo, setRepo] = useState(""); const [branch, setBranch] = useState("main"); const [envText, setEnvText] = useState(""); const [logs, setLogs] = useState(null); const [deploying, setDeploying] = useState(0); const [report, setReport] = useState(null); const [scanning, setScanning] = useState(0); const [vs, setVs] = useState(null); const [key, setKey] = useState(""); const [vmsg, setVmsg] = useState(""); const [tokens, setTokens] = useState([]); const [tname, setTname] = useState(""); const [tscope, setTscope] = useState("read"); const [newTok, setNewTok] = useState(null); const [sec, setSec] = useState(null); const [secCode, setSecCode] = useState(""); const [secPw, setSecPw] = useState(""); const [pw1, setPw1] = useState(""); const [pw2, setPw2] = useState(""); const [recov, setRecov] = useState(null); const [smsg, setSmsg] = useState(""); const [me, setMe] = useState(user); const [pu, setPu] = useState(null); const [puBusy, setPuBusy] = useState(false); const [cl, setCl] = useState(null); const [clBusy, setClBusy] = useState(false); const [dbi, setDbi] = useState(null); const [dbBusy, setDbBusy] = useState(false); const [fm, setFm] = useState(null); const [edit, setEdit] = useState(null); const [updating, setUpdating] = useState(0); const [bk, setBk] = useState(null); const [bkBusy, setBkBusy] = useState(false); const [rm, setRm] = useState(null); const [rmf, setRmf] = useState({ endpoint: "", region: "", bucket: "", prefix: "", access_key: "", secret_key: "", passphrase: "", keep: 14 }); const [rmMsg, setRmMsg] = useState(""); const [rmBusy, setRmBusy] = useState(false);
  const load = useCallback(() => api("/sites").then(setSites).catch((x) => setErr(x.message)), []);
  const loadVuln = useCallback(() => api("/vuln").then(setVs).catch(() => {}), []);
  useEffect(() => { load(); loadVuln(); }, [load, loadVuln]);
  const loadTokens = useCallback(() => api("/tokens").then(setTokens).catch(() => {}), []);
  useEffect(() => { loadTokens(); }, [loadTokens]);
  const addToken = async (e) => { e.preventDefault(); setErr("");
    try { const r = await api("/tokens", "POST", { name: tname, scope: tscope }); setNewTok(r.token); setTname(""); loadTokens(); } catch (x) { setErr(x.message); } };
  const delToken = async (t) => { if (!confirm(t.name + " token'ı iptal edilsin mi?")) return; await api("/tokens/" + t.id, "DELETE"); loadTokens(); };
  const rmLoad = async () => { try { setRm(await api("/remote")); } catch {} };
  useEffect(() => { rmLoad(); }, []);
  const rmSave = async (e) => { e.preventDefault(); setRmMsg(""); setRmBusy(true); try { setRm(await api("/remote", "PUT", { ...rmf, keep: Number(rmf.keep) || 14 })); setRmf({ ...rmf, secret_key: "", passphrase: "" }); setRmMsg("Bağlantı denendi ve ayarlar kaydedildi."); } catch (x) { setRmMsg(x.message); } setRmBusy(false); };
  const rmTest = async () => { setRmMsg(""); setRmBusy(true); try { await api("/remote/test", "POST", {}); setRmMsg("Bağlantı çalışıyor."); } catch (x) { setRmMsg(x.message); } setRmBusy(false); };
  const rmClear = async () => { if (!confirm("Uzak yedek kapatılsın mı? Uzaktaki mevcut yedekler silinmez, yeni yedekler yüklenmez.")) return; try { await api("/remote", "DELETE"); await rmLoad(); setRmMsg("Kapatıldı."); } catch (x) { setRmMsg(x.message); } };
  const openBackups = async (s) => { setErr(""); try { setBk({ site: s, list: await api("/sites/" + s.id + "/backups") }); } catch (x) { setErr(x.message); } };
  const makeBackup = async () => { setErr(""); setBkBusy(true); try { await api("/sites/" + bk.site.id + "/backups", "POST", {}); await openBackups(bk.site); } catch (x) { setErr(x.message); } setBkBusy(false); };
  const restoreBackup = async (b) => {
    const typed = prompt("Geri yükleme " + bk.site.domain + " sitesinin şu anki dosya ve veritabanının üzerine yazar (öncesinde güvenlik yedeği alınır).\nOnaylamak için alan adını yazın:");
    if (typed === null) return; setErr(""); setBkBusy(true);
    try { const r = await api("/sites/" + bk.site.id + "/backups/" + b.name + "/restore", "POST", { confirm_domain: typed }); setSteps(r.steps); await openBackups(bk.site); } catch (x) { setErr(x.message); } setBkBusy(false); };
  const delBackup = async (b) => { if (!confirm("Bu yedek silinsin mi?")) return; try { await api("/sites/" + bk.site.id + "/backups/" + b.name, "DELETE"); await openBackups(bk.site); } catch (x) { setErr(x.message); } };
  const fmtSize = (n) => n > 1048576 ? (n / 1048576).toFixed(1) + " MB" : Math.max(1, Math.round(n / 1024)) + " KB";
  const refreshMe = () => api("/me").then(setMe).catch(() => {});
  const start2fa = async () => { setSmsg(""); try { setSec(await api("/2fa/setup", "POST", {})); } catch (x) { setSmsg(x.message); } };
  const enable2fa = async () => { setSmsg(""); try { const r = await api("/2fa/enable", "POST", { code: secCode }); setRecov(r.recovery_codes); setSec(null); setSecCode(""); refreshMe(); } catch (x) { setSmsg(x.message); } };
  const disable2fa = async () => { setSmsg(""); try { await api("/2fa/disable", "POST", { password: secPw, code: secCode }); setSecPw(""); setSecCode(""); setSmsg("2FA kapatıldı."); refreshMe(); } catch (x) { setSmsg(x.message); } };
  const changePw = async (e) => { e.preventDefault(); setSmsg(""); if (pw1 !== pw2) { setSmsg("Yeni parolalar aynı değil."); return; }
    try { await api("/password", "POST", { current: secPw, new: pw1, ...(me.totp_enabled ? { code: secCode } : {}) }); setPw1(""); setPw2(""); setSecPw(""); setSecCode(""); setSmsg("Parola değişti; diğer tüm oturumlar kapatıldı."); } catch (x) { setSmsg(x.message); } };
  const updateWP = async (s) => {
    if (!confirm(s.domain + ": WordPress çekirdeği, tüm eklentiler ve temalar güncellensin mi?\nÖnce otomatik yedek alınır; site güncelleme sonrası açılmazsa kendiliğinden eski haline döner. 1-5 dk sürebilir.")) return;
    setErr(""); setSteps(null); setUpdating(s.id);
    try { const r = await api("/sites/" + s.id + "/update", "POST", { target: "all" }); setSteps(r.steps); } catch (x) { setErr(x.message); } setUpdating(0); };
  const dbOpen = async (site) => { setErr(""); try { setDbi({ site, info: await api("/sites/" + site.id + "/db") }); } catch (x) { setErr(x.message); } };
  const dbClean = async (op, what) => {
    if (op !== "optimize" && op !== "transients" && !confirm(what + " kalıcı olarak silinsin mi?\nÖnce otomatik yedek alınır; gerekirse Yedekler'den geri dönebilirsiniz.")) return;
    setErr(""); setSteps(null); setDbBusy(true);
    try { const r = await api("/sites/" + dbi.site.id + "/db/clean", "POST", { op }); setSteps(r.steps); await dbOpen(dbi.site); } catch (x) { setErr(x.message); } setDbBusy(false); };
  const clOpen = async (site, backup = "") => { setErr(""); setCreds(null); try { const list = await api("/sites/" + site.id + "/backups"); setCl({ site, domain: "", staging: true, backup, backups: list }); } catch (x) { setErr(x.message); } };
  const clRun = async () => { setErr(""); setSteps(null); setCreds(null); setClBusy(true);
    try { const r = await api("/sites/" + cl.site.id + "/clone", "POST", { domain: cl.domain, staging: cl.staging, ...(cl.backup ? { backup: cl.backup } : {}) }); setSteps(r.steps); setCreds(r.credentials); setCl(null); load(); } catch (x) { setErr(x.message); } setClBusy(false); };
  const puOpen = (site) => { const others = sites.filter((x) => x.kind === "wordpress" && x.id !== site.id); if (others.length === 0) { setErr("Aktarılacak başka bir WordPress sitesi yok."); return; } setErr(""); setSteps(null); setPu({ site, target: others[0].id, what: "code", confirm: "" }); };
  const puRun = async () => { const t = sites.find((x) => x.id === Number(pu.target)); setErr(""); setSteps(null); setPuBusy(true);
    try { const r = await api("/sites/" + pu.site.id + "/push", "POST", { target_id: Number(pu.target), what: pu.what, confirm_domain: pu.confirm }); setSteps(r.steps); setPu(null); } catch (x) { setErr(x.message); } setPuBusy(false); };
  const joinP = (a, b) => (a === "/" ? "" : a) + "/" + b;
  const fmLoad = async (site, path) => { setErr(""); try { const r = await api("/sites/" + site.id + "/files?path=" + encodeURIComponent(path)); setFm({ site, path: r.path, entries: r.entries }); } catch (x) { setErr(x.message); } };
  const fmUrl = (p) => "/api/v1/sites/" + fm.site.id + "/files/content?path=" + encodeURIComponent(p);
  const b64 = (buf) => { let s = ""; const u = new Uint8Array(buf); for (let i = 0; i < u.length; i += 0x8000) s += String.fromCharCode.apply(null, u.subarray(i, i + 0x8000)); return btoa(s); };
  const fmEdit = async (e) => { setErr(""); const p = joinP(fm.path, e.name);
    if (e.size > 1048576) { setErr("Düzenleyici en fazla 1 MB'lık dosyaları açar; büyük dosyayı indirin."); return; }
    try { const res = await fetch(fmUrl(p), { credentials: "same-origin" }); if (!res.ok) throw new Error((await res.json().catch(() => ({}))).error || "Hata");
      const buf = await res.arrayBuffer(); if (new Uint8Array(buf).includes(0)) throw new Error("Bu bir ikili dosya, düzenlenemez; indirebilirsiniz.");
      setEdit({ path: p, text: new TextDecoder("utf-8", { fatal: true }).decode(buf) }); } catch (x) { setErr(x.name === "TypeError" ? "Dosya UTF-8 metin değil, düzenlenemez." : x.message); } };
  const fmSave = async () => { setErr(""); try { await api("/sites/" + fm.site.id + "/files/content", "PUT", { path: edit.path, data: b64(new TextEncoder().encode(edit.text)) }); setEdit(null); fmLoad(fm.site, fm.path); } catch (x) { setErr(x.message); } };
  const fmUpload = async (ev) => { const f = ev.target.files[0]; ev.target.value = ""; if (!f) return; setErr("");
    if (f.size > 5242880) { setErr("Dosya 5 MB'tan büyük; büyük dosyalar için SFTP kullanın."); return; }
    const p = joinP(fm.path, f.name);
    if (fm.entries.some((e) => e.name === f.name) && !confirm(f.name + " zaten var, üzerine yazılsın mı?")) return;
    try { await api("/sites/" + fm.site.id + "/files/content", "PUT", { path: p, data: b64(await f.arrayBuffer()) }); fmLoad(fm.site, fm.path); } catch (x) { setErr(x.message); } };
  const fmMkdir = async () => { const n = prompt("Yeni klasör adı:"); if (!n) return; try { await api("/sites/" + fm.site.id + "/files/mkdir", "POST", { path: joinP(fm.path, n) }); fmLoad(fm.site, fm.path); } catch (x) { setErr(x.message); } };
  const fmRename = async (e) => { const n = prompt("Yeni ad:", e.name); if (!n || n === e.name) return; try { await api("/sites/" + fm.site.id + "/files/rename", "POST", { path: joinP(fm.path, e.name), to: joinP(fm.path, n) }); fmLoad(fm.site, fm.path); } catch (x) { setErr(x.message); } };
  const fmDelete = async (e) => { if (!confirm(e.name + (e.type === "dir" ? " klasörü ve içindekilerin tümü" : "") + " kalıcı olarak silinsin mi? Geri alınamaz.")) return; try { await api("/sites/" + fm.site.id + "/files?path=" + encodeURIComponent(joinP(fm.path, e.name)), "DELETE"); fmLoad(fm.site, fm.path); } catch (x) { setErr(x.message); } };
  const fmSize = (n) => n > 1048576 ? (n / 1048576).toFixed(1) + " MB" : n > 1024 ? Math.round(n / 1024) + " KB" : n + " B";
  const scan = async (s) => { setErr(""); setScanning(s.id);
    try { setReport(await api("/sites/" + s.id + "/scan", "POST", {})); } catch (x) { setErr(x.message); } setScanning(0); };
  const saveKey = async () => { setVmsg(""); try { await api("/vuln/key", "PUT", { key }); setKey(""); setVmsg("Anahtar kaydedildi."); loadVuln(); } catch (x) { setVmsg(x.message); } };
  const updateVuln = async (source) => { setVmsg(""); try { await api("/vuln/update", "POST", typeof source === "string" ? { source } : {}); loadVuln(); } catch (x) { setVmsg(x.message); } };
  useEffect(() => { if (!vs?.updating) return; const t = setInterval(loadVuln, 3000); return () => clearInterval(t); }, [vs?.updating, loadVuln]);
  const isApp = kind === "nextjs" || kind === "node";
  const deploy = async (s) => { setErr(""); setSteps(null); setDeploying(s.id);
    try { const r = await api("/sites/" + s.id + "/deploy", "POST", {}); setSteps(r.steps); load(); } catch (x) { setErr(x.message); } setDeploying(0); };
  const showLogs = async (s) => { try { const r = await api("/sites/" + s.id + "/logs"); setLogs({ domain: s.domain, text: r.logs }); } catch (x) { setErr(x.message); } };
  const add = async (e) => { e.preventDefault(); setErr(""); setSteps(null); setCreds(null); setBusy(true);
    try { const r = await api("/sites", "POST", { domain, kind, admin_email: email, ...(isApp ? { repo_url: repo, branch, env: parseEnv(envText) } : {}) }); setSteps(r.steps); setCreds(r.credentials || null); setDomain(""); load(); } catch (x) { setErr(x.message); } setBusy(false); };
  const del = async (s) => { if (!confirm(s.domain + " silinsin mi?")) return; try { await api("/sites/" + s.id, "DELETE"); load(); } catch (x) { setErr(x.message); } };
  return (<div className="wrap">
    <div className="top"><h1>bektOS</h1><div className="row"><span className="mut" style={{ alignSelf: "center" }}>{user.username}</span>
      <button className="ghost" onClick={async () => { await api("/logout", "POST", {}); onLogout(); }}>Çıkış</button></div></div>
    <div className="card"><h2>Yeni site ekle</h2>
      <form onSubmit={add} className="row">
        <input placeholder="ornek.com" value={domain} onChange={(e) => setDomain(e.target.value)} />
        <select value={kind} onChange={(e) => setKind(e.target.value)}>{Object.entries(KINDS).map(([k, v]) => <option key={k} value={k}>{v}</option>)}</select>
        {isApp && <><input placeholder="https://github.com/kullanici/proje" value={repo} onChange={(e) => setRepo(e.target.value)} style={{ flexBasis: "100%" }} />
          <input placeholder="dal (main)" value={branch} onChange={(e) => setBranch(e.target.value)} style={{ flex: "0 1 160px" }} />
          <textarea placeholder={"Ortam değişkenleri (isteğe bağlı)\nANAHTAR=değer"} value={envText} onChange={(e) => setEnvText(e.target.value)} rows={3} style={{ flexBasis: "100%", font: "inherit", padding: 9, borderRadius: 8, border: "1px solid var(--line)", background: "var(--card)", color: "var(--fg)" }} /></>}
        {kind === "wordpress" && <input type="email" placeholder="Yönetici e-postası" value={email} onChange={(e) => setEmail(e.target.value)} />}
        <button disabled={busy}>{busy ? "Kuruluyor… (1-5 dk)" : "Ekle"}</button></form>
      {err && <div className="err">{err}</div>}
      {creds && <div className="card" style={{ background: "var(--bg)" }}><b>WordPress giriş bilgileri</b> <span className="mut">(yalnızca bir kez gösterilir, şimdi kaydedin)</span>
        <p><a href={creds.login_url} target="_blank" rel="noreferrer">{creds.login_url}</a>{creds.username && <><br />Kullanıcı: <code>{creds.username}</code><br />Parola: <code>{creds.password}</code></>}
          {creds.staging_password && <><br />Siteyi açarken tarayıcının sorduğu kullanıcı: <code>{creds.staging_user}</code> parola: <code>{creds.staging_password}</code></>}{creds.note && <><br /><span className="mut">{creds.note}</span></>}</p></div>}
      {steps && <ul className="steps">{steps.map((s, i) => <li key={i}>{s}</li>)}</ul>}
      <p className="mut">Alan adınızın A kaydı bu sunucunun IP\u2019sine yönlenmiş olmalı (SSL için).</p></div>
    <div className="card"><h2>Güvenlik veritabanı (bektoswp)</h2>
      <p className="mut">{vs?.loaded ? vs.records + " bilinen zafiyet kaydı yüklü (" + new Date(vs.updated_at).toLocaleString("tr-TR") + ")." : "Henüz yüklü değil: bilinen eklenti/tema açıkları kontrol edilemez."}{" "}
        Veri ücretsiz kaynaklardan (ABD NVD + topluluk kayıtları) derlenir, anahtar gerekmez. İlk indirme birkaç dakika sürer, sonra günde bir otomatik güncellenir.</p>
      <div className="row"><button disabled={vs?.updating} onClick={updateVuln}>{vs?.updating ? "Güncelleniyor… " + (vs.progress || "") : "Veritabanını şimdi güncelle"}</button></div>
      {(vs?.error || vmsg) && <p className="err">{vs?.error || vmsg}</p>}
      <details style={{ marginTop: 12 }}><summary className="mut">İsteğe bağlı: Wordfence kaynağı (ek veri)</summary>
        <p className="mut">Kendi ücretsiz Wordfence API anahtarınız varsa onu da kullanabilirsiniz. Anahtarı kimseyle paylaşmayın.</p>
        <div className="row"><input type="password" placeholder={vs?.key_set ? "Anahtar kayıtlı (değiştirmek için yenisini yazın)" : "Wordfence API anahtarı"} value={key} onChange={(e) => setKey(e.target.value)} autoComplete="off" />
          <button disabled={!key} onClick={saveKey}>Kaydet</button>
          <button className="ghost" disabled={!vs?.key_set || vs?.updating} onClick={() => updateVuln("wordfence")}>Wordfence'ten yükle</button></div></details></div>
    {report && <div className="card"><div className="top" style={{ marginBottom: 8 }}><h2 style={{ margin: 0 }}>Tarama: {report.domain} — puan {report.score}/100</h2><button className="ghost" onClick={() => setReport(null)}>Kapat</button></div>
      <p className="mut">WordPress {report.core} · {report.plugins} eklenti · {report.themes} tema · zafiyet veritabanı: {report.vuln_db === "ok" ? "var" : "yok"}</p>
      {report.findings.length === 0 && <p>Sorun bulunamadı. 🎉</p>}
      {report.findings.map((f, i) => (<div className="site" key={i} style={{ alignItems: "flex-start" }}><div><b>{f.subject}</b><span className="badge" style={f.severity === "critical" || f.severity === "high" ? { color: "var(--err)" } : {}}>{f.severity}</span>{f.cve && <span className="badge">{f.cve}</span>}
        <div>{f.title}</div>{f.fix && <div className="mut">{f.fix}</div>}</div></div>))}</div>}
    <div className="card"><h2>Uzak yedek (sunucu dışına kopya)</h2>
      <p className="mut">Yedekler aynı diskte kalırsa disk giderken onlar da gider. Amazon S3, Cloudflare R2, Backblaze B2, Hetzner, MinIO gibi S3 uyumlu bir depoya otomatik kopya alınır. Parola girerseniz dosyalar yüklenmeden önce şifrelenir; <b>parolayı kaybederseniz yedekler açılamaz</b>. Durum: <b>{rm?.configured ? "açık — " + rm.bucket + (rm.encrypted ? " (şifreli)" : " (şifresiz)") : "kapalı"}</b></p>
      <details><summary className="mut">{rm?.configured ? "Ayarları değiştir" : "Ayarla"}</summary>
        <form onSubmit={rmSave} className="row" style={{ marginTop: 8 }}>
          <input placeholder="Adres (AWS için boş bırakın) https://…" value={rmf.endpoint} onChange={(e) => setRmf({ ...rmf, endpoint: e.target.value })} />
          <input placeholder="Bölge (us-east-1, auto…)" value={rmf.region} onChange={(e) => setRmf({ ...rmf, region: e.target.value })} />
          <input placeholder="Kova (bucket)" value={rmf.bucket} onChange={(e) => setRmf({ ...rmf, bucket: e.target.value })} />
          <input placeholder="Klasör öneki (isteğe bağlı)" value={rmf.prefix} onChange={(e) => setRmf({ ...rmf, prefix: e.target.value })} />
          <input placeholder="Erişim anahtarı" value={rmf.access_key} onChange={(e) => setRmf({ ...rmf, access_key: e.target.value })} autoComplete="off" />
          <input type="password" placeholder={rm?.configured ? "Gizli anahtar (boş = değiştirme)" : "Gizli anahtar"} value={rmf.secret_key} onChange={(e) => setRmf({ ...rmf, secret_key: e.target.value })} autoComplete="new-password" />
          <input type="password" placeholder="Şifreleme parolası (önerilir)" value={rmf.passphrase} onChange={(e) => setRmf({ ...rmf, passphrase: e.target.value })} autoComplete="new-password" />
          <input type="number" min="1" placeholder="Saklanacak yedek sayısı" value={rmf.keep} onChange={(e) => setRmf({ ...rmf, keep: e.target.value })} />
          <button disabled={rmBusy || !rmf.bucket || !rmf.access_key}>{rmBusy ? "Deneniyor…" : "Denemeyle kaydet"}</button></form></details>
      {rm?.configured && <div className="row" style={{ marginTop: 8 }}><button className="ghost" disabled={rmBusy} onClick={rmTest}>Bağlantıyı dene</button><button className="danger" onClick={rmClear}>Kapat</button></div>}
      {rmMsg && <p className="err">{rmMsg}</p>}</div>
    <div className="card"><h2>Hesap güvenliği</h2>
      <p className="mut">İki adımlı doğrulama (2FA): parola çalınsa bile panele girilemez. Google Authenticator, Authy, 1Password gibi bir uygulama gerekir. Durum: <b>{me.totp_enabled ? "açık" : "kapalı"}</b></p>
      {!me.totp_enabled && !sec && <div className="row"><button onClick={start2fa}>2FA'yı kur</button></div>}
      {sec && <div className="card" style={{ background: "var(--bg)" }}><p>Uygulamanızda "anahtar ile ekle" deyip bu anahtarı girin (hesap: {me.username}, zaman tabanlı):</p>
        <p><code style={{ wordBreak: "break-all", fontSize: 16 }}>{sec.secret}</code></p>
        <p className="mut">Ya da bu bağlantıyı bir QR üretecine değil, yalnızca kendi cihazınızdaki uygulamaya verin: <code style={{ wordBreak: "break-all" }}>{sec.uri}</code></p>
        <div className="row"><input placeholder="Uygulamadaki 6 haneli kod" value={secCode} onChange={(e) => setSecCode(e.target.value)} autoComplete="one-time-code" /><button disabled={!secCode} onClick={enable2fa}>Doğrula ve aç</button></div></div>}
      {recov && <div className="card" style={{ background: "var(--bg)" }}><b>Kurtarma kodları</b> <span className="mut">(telefonunuzu kaybederseniz her biri bir kez kullanılır; şimdi güvenli bir yere kaydedin, bir daha gösterilmez)</span>
        <pre style={{ margin: "8px 0" }}>{recov.join("\n")}</pre><button className="ghost" onClick={() => setRecov(null)}>Kaydettim</button></div>}
      <details style={{ marginTop: 12 }}><summary className="mut">Parola değiştir{me.totp_enabled ? " / 2FA'yı kapat" : ""}</summary>
        <form onSubmit={changePw} className="row" style={{ marginTop: 8 }}>
          <input type="password" placeholder="Mevcut parola" value={secPw} onChange={(e) => setSecPw(e.target.value)} autoComplete="current-password" />
          {me.totp_enabled && <input placeholder="2FA veya kurtarma kodu" value={secCode} onChange={(e) => setSecCode(e.target.value)} autoComplete="one-time-code" />}
          <input type="password" placeholder="Yeni parola (en az 10 karakter)" value={pw1} onChange={(e) => setPw1(e.target.value)} autoComplete="new-password" />
          <input type="password" placeholder="Yeni parola (tekrar)" value={pw2} onChange={(e) => setPw2(e.target.value)} autoComplete="new-password" />
          <button disabled={!secPw || !pw1}>Parolayı değiştir</button>
          {me.totp_enabled && <button type="button" className="danger" disabled={!secPw || !secCode} onClick={disable2fa}>2FA'yı kapat</button>}</form></details>
      {smsg && <p className="err">{smsg}</p>}</div>
    <div className="card"><h2>API token'ları (AI ajanlar için)</h2>
      <p className="mut">Claude gibi yapay zekâ ajanları paneli bu token ile yönetebilir. <b>Salt okunur</b> token yalnızca bakar ve tarama yapar; <b>tam yetki</b> site oluşturup silebilir. Token yalnızca bir kez gösterilir.</p>
      <form onSubmit={addToken} className="row"><input placeholder="Token adı (ör. claude)" value={tname} onChange={(e) => setTname(e.target.value)} />
        <select value={tscope} onChange={(e) => setTscope(e.target.value)}><option value="read">Salt okunur</option><option value="full">Tam yetki</option></select><button disabled={!tname}>Oluştur</button></form>
      {newTok && <div className="card" style={{ background: "var(--bg)", marginTop: 12 }}><b>Yeni token (şimdi kopyalayın):</b><p><code style={{ wordBreak: "break-all" }}>{newTok}</code></p>
        <p className="mut">MCP için: <code>BEKTOS_URL=http://127.0.0.1:8443 BEKTOS_TOKEN=… bektos-mcp</code></p><button className="ghost" onClick={() => setNewTok(null)}>Kapat</button></div>}
      {tokens.map((t) => (<div className="site" key={t.id}><div><b>{t.name}</b><span className="badge">{t.scope === "full" ? "tam yetki" : "salt okunur"}</span>
        <span className="mut"> {t.last_used ? "son kullanım " + new Date(t.last_used).toLocaleString("tr-TR") : "hiç kullanılmadı"}</span></div>
        <button className="danger" onClick={() => delToken(t)}>İptal et</button></div>))}</div>
    <div className="card"><h2>Siteleriniz</h2>
      {sites.length === 0 && <p className="mut">Henüz site yok.</p>}
      {sites.map((s) => (<div className="site" key={s.id}><div><b>{s.domain}</b><span className="badge">{KINDS[s.kind]}</span><span className="badge">{s.status}</span></div>
        <div className="row"><button className="ghost" onClick={() => openBackups(s)}>Yedekler</button>{s.kind === "wordpress" && <button className="ghost" onClick={() => { setEdit(null); fmLoad(s, "/"); }}>Dosyalar</button>}{s.kind === "wordpress" && <button className="ghost" onClick={() => dbOpen(s)}>Veritabanı</button>}{s.kind === "wordpress" && <button className="ghost" onClick={() => clOpen(s)}>Klonla</button>}{s.kind === "wordpress" && <button className="ghost" onClick={() => puOpen(s)}>Canlıya aktar</button>}{s.kind === "wordpress" && <button className="ghost" disabled={updating === s.id} onClick={() => updateWP(s)}>{updating === s.id ? "Güncelleniyor…" : "Güncelle"}</button>}{s.kind === "wordpress" && <button className="ghost" disabled={scanning === s.id} onClick={() => scan(s)}>{scanning === s.id ? "Taranıyor…" : "Güvenlik taraması"}</button>}
          {(s.kind === "nextjs" || s.kind === "node") && <>
          <button className="ghost" disabled={deploying === s.id} onClick={() => deploy(s)}>{deploying === s.id ? "Yayınlanıyor…" : "Yeniden yayınla"}</button>
          <button className="ghost" onClick={() => showLogs(s)}>Günlük</button></>}
          <button className="danger" onClick={() => del(s)}>Sil</button></div></div>))}</div>
    {pu && (() => { const t = sites.find((x) => x.id === Number(pu.target)); return <div className="card" style={{ borderColor: "var(--err)" }}><div className="top" style={{ marginBottom: 8 }}><h2 style={{ margin: 0 }}>Canlıya aktar: {pu.site.domain} → {t?.domain}</h2><button className="ghost" onClick={() => setPu(null)}>Kapat</button></div>
      <p className="mut"><b>Bu işlem {t?.domain} sitesini değiştirir.</b> Önce otomatik yedek alınır; aktarım sonrası site açılmazsa kendiliğinden eski haline döner. Yüklemeler (görseller), wp-config.php ve WordPress çekirdeği aktarılmaz.</p>
      <div className="row"><select value={pu.target} onChange={(e) => setPu({ ...pu, target: e.target.value })}>{sites.filter((x) => x.kind === "wordpress" && x.id !== pu.site.id).map((x) => <option key={x.id} value={x.id}>Hedef (canlı): {x.domain}</option>)}</select>
        <select value={pu.what} onChange={(e) => setPu({ ...pu, what: e.target.value })}><option value="code">Yalnızca kod (tema, eklenti)</option><option value="db">Yalnızca veritabanı</option><option value="all">Kod + veritabanı</option></select></div>
      {pu.what !== "code" && <p className="err">Veritabanı aktarımı canlıdaki yazı, sayfa, yorum ve <b>siparişlerin üzerine yazar</b>; kopyadan sonra canlıda oluşan yeni içerik kaybolur (yedekte durur).</p>}
      <div className="row"><input placeholder={"Onay için canlı alan adını yazın: " + t?.domain} value={pu.confirm} onChange={(e) => setPu({ ...pu, confirm: e.target.value })} />
        <button className="danger" disabled={puBusy || pu.confirm.trim().toLowerCase() !== t?.domain} onClick={puRun}>{puBusy ? "Aktarılıyor…" : "Canlıya aktar"}</button></div></div>; })()}
    {cl && <div className="card"><div className="top" style={{ marginBottom: 8 }}><h2 style={{ margin: 0 }}>Klonla: {cl.site.domain}</h2><button className="ghost" onClick={() => setCl(null)}>Kapat</button></div>
      <p className="mut">Siteyi yeni bir alan adına kopyalar (dosyalar + veritabanı; adresler otomatik değişir). Kaynak site değişmez. Yeni alan adının A kaydı bu sunucuya yönlenmiş olmalı. 1-10 dk sürebilir.</p>
      <div className="row"><input placeholder="staging.ornek.com" value={cl.domain} onChange={(e) => setCl({ ...cl, domain: e.target.value })} />
        <select value={cl.backup} onChange={(e) => setCl({ ...cl, backup: e.target.value })}><option value="">Şu anki canlı halinden</option>{cl.backups.map((b) => <option key={b.name} value={b.name}>Yedekten: {new Date(b.created_at).toLocaleString("tr-TR")}</option>)}</select></div>
      <label style={{ display: "block", margin: "10px 0" }}><input type="checkbox" checked={cl.staging} onChange={(e) => setCl({ ...cl, staging: e.target.checked })} /> Test (staging) sitesi: arama motorlarına kapat ve parola koy</label>
      <p className="mut">Yönetici hesapları kaynak siteyle aynı olur. Kopya kendi veritabanını ve parolasını kullanır. <code>wp-config.php</code> panel tarafından yeniden yazılır (özel sabitler taşınmaz). Test sitesinden e-posta gönderen eklentilere dikkat: kopya gerçek müşterilere e-posta atabilir.</p>
      <div className="row"><button disabled={clBusy || !cl.domain} onClick={clRun}>{clBusy ? "Kopyalanıyor…" : "Klonla"}</button></div></div>}
    {dbi && <div className="card"><div className="top" style={{ marginBottom: 8 }}><h2 style={{ margin: 0 }}>Veritabanı: {dbi.site.domain}</h2><button className="ghost" onClick={() => setDbi(null)}>Kapat</button></div>
      <p className="mut">Toplam {fmtSize(dbi.info.size_kb * 1024)} · {dbi.info.tables.length} tablo · veritabanı adı <code>{dbi.info.name}</code>. Ham SQL çalıştırma bilerek yok; aşağıdaki güvenli bakım işlemleri var.</p>
      {[["revisions", "Eski sürümler (revizyon)", dbi.info.revisions, "Yazıların geçmiş sürümleri; sitede görünmez, veritabanını şişirir."],
        ["spam", "Spam yorumlar", dbi.info.spam_comments, ""], ["trash", "Çöpteki yorumlar", dbi.info.trash_comments, ""]].map(([op, label, n, hint]) => (
        <div className="site" key={op}><div><b>{label}</b><span className="badge">{n}</span>{hint && <div className="mut">{hint}</div>}</div>
          <button className="ghost" disabled={dbBusy || n === 0} onClick={() => dbClean(op, n + " " + label.toLowerCase())}>Temizle</button></div>))}
      <div className="site"><div><b>Önbellek kayıtları (transient)</b><span className="badge">{dbi.info.transients}</span><div className="mut">Yalnızca süresi dolmuş olanlar silinir.</div></div>
        <button className="ghost" disabled={dbBusy} onClick={() => dbClean("transients")}>Süresi dolanları sil</button></div>
      <div className="site"><div><b>Autoload boyutu</b><span className="badge" style={dbi.info.autoload_kb > 1000 ? { color: "var(--err)" } : {}}>{dbi.info.autoload_kb} KB</span>
        <div className="mut">Her sayfa açılışında yüklenir; 1000 KB üstü siteyi yavaşlatır (genelde eklenti artıkları). Bunu buradan silmiyoruz; hangi eklentinin yaptığına bakmak gerekir.</div></div></div>
      <div className="row" style={{ marginTop: 8 }}><button disabled={dbBusy} onClick={() => dbClean("optimize")}>{dbBusy ? "Çalışıyor…" : "Tabloları optimize et"}</button></div>
      <details style={{ marginTop: 12 }}><summary className="mut">En büyük tablolar</summary>
        {dbi.info.tables.slice(0, 15).map((t) => (<div className="site" key={t.name}><code>{t.name}</code><span className="mut">{fmtSize(t.size_kb * 1024)} · ~{t.rows} satır</span></div>))}</details></div>}
    {fm && <div className="card"><div className="top" style={{ marginBottom: 8 }}><h2 style={{ margin: 0 }}>Dosyalar: {fm.site.domain}</h2><button className="ghost" onClick={() => { setFm(null); setEdit(null); }}>Kapat</button></div>
      <p className="mut" style={{ wordBreak: "break-all" }}><a href="#" onClick={(e) => { e.preventDefault(); fmLoad(fm.site, "/"); }}>site kökü</a>{fm.path.split("/").filter(Boolean).map((seg, i, a) => <span key={i}> / <a href="#" onClick={(e) => { e.preventDefault(); fmLoad(fm.site, "/" + a.slice(0, i + 1).join("/")); }}>{seg}</a></span>)}</p>
      <div className="row"><button className="ghost" onClick={fmMkdir}>Yeni klasör</button><label className="ghost" style={{ cursor: "pointer", padding: "9px 14px", borderRadius: 8, border: "1px solid var(--line)" }}>Dosya yükle<input type="file" onChange={fmUpload} style={{ display: "none" }} /></label></div>
      {edit ? <div style={{ marginTop: 12 }}><b>{edit.path}</b>
        <textarea value={edit.text} onChange={(e) => setEdit({ ...edit, text: e.target.value })} rows={18} spellCheck={false} style={{ width: "100%", boxSizing: "border-box", font: "13px ui-monospace,monospace", padding: 9, borderRadius: 8, border: "1px solid var(--line)", background: "var(--card)", color: "var(--fg)", marginTop: 6 }} />
        <p className="mut">Kod dosyalarını değiştirmeden önce yedek almanız önerilir; kayıt eski içeriğin üzerine yazar.</p>
        <div className="row"><button onClick={fmSave}>Kaydet</button><button className="ghost" onClick={() => setEdit(null)}>Vazgeç</button></div></div> :
        <div style={{ marginTop: 8 }}>{fm.path !== "/" && <div className="site"><a href="#" onClick={(e) => { e.preventDefault(); fmLoad(fm.site, fm.path.replace(/\/[^/]*$/, "") || "/"); }}>⬆ üst klasör</a></div>}
          {fm.entries.length === 0 && <p className="mut">Klasör boş.</p>}
          {fm.entries.map((e) => (<div className="site" key={e.name}><div>{e.type === "dir" ? <a href="#" onClick={(ev) => { ev.preventDefault(); fmLoad(fm.site, joinP(fm.path, e.name)); }}>📁 {e.name}</a> : <span>{e.type === "link" ? "🔗 " : "📄 "}{e.name}</span>}
            <span className="mut"> {e.type === "dir" ? "" : fmSize(e.size)} · {new Date(e.mod_time * 1000).toLocaleString("tr-TR")}</span></div>
            <div className="row">{e.type === "file" && <><button className="ghost" onClick={() => fmEdit(e)}>Düzenle</button><a className="ghost" style={{ padding: "9px 14px", borderRadius: 8, border: "1px solid var(--line)" }} href={fmUrl(joinP(fm.path, e.name))}>İndir</a></>}
              <button className="ghost" onClick={() => fmRename(e)}>Ad değiştir</button><button className="danger" onClick={() => fmDelete(e)}>Sil</button></div></div>))}</div>}</div>}
    {bk && <div className="card"><div className="top" style={{ marginBottom: 8 }}><h2 style={{ margin: 0 }}>Yedekler: {bk.site.domain}</h2><button className="ghost" onClick={() => setBk(null)}>Kapat</button></div>
      <p className="mut">Her gün otomatik yedek alınır, son 7 yedek saklanır. Yedekler sunucuda <code>/var/backups/bektos</code> altındadır; sunucu diski bozulursa onlar da gider, önemli siteler için kopyayı başka yere de alın.</p>
      <div className="row"><button disabled={bkBusy} onClick={makeBackup}>{bkBusy ? "Çalışıyor…" : "Şimdi yedekle"}</button></div>
      {bk.list.length === 0 && <p className="mut">Henüz yedek yok.</p>}
      {bk.list.map((b) => (<div className="site" key={b.name}><div><b>{new Date(b.created_at).toLocaleString("tr-TR")}</b><span className="badge">{fmtSize(b.size)}</span>{b.local && <span className="badge">sunucuda</span>}{b.remote && <span className="badge">uzakta</span>}</div>
        <div className="row"><button className="ghost" disabled={bkBusy} onClick={() => restoreBackup(b)}>{b.local ? "Geri yükle" : "Uzaktan geri yükle"}</button><button className="danger" disabled={bkBusy} onClick={() => delBackup(b)}>Sil</button></div></div>))}</div>}
    {logs && <div className="card"><div className="top" style={{ marginBottom: 8 }}><h2 style={{ margin: 0 }}>Günlük: {logs.domain}</h2><button className="ghost" onClick={() => setLogs(null)}>Kapat</button></div>
      <pre style={{ margin: 0, maxHeight: 320, overflow: "auto", fontSize: 12, whiteSpace: "pre-wrap" }}>{logs.text || "(boş)"}</pre></div>}
  </div>);
}

export default function Home() {
  const [state, setState] = useState({ loading: true });
  const check = useCallback(async () => {
    try { const user = await api("/me"); setState({ user }); }
    catch { try { const s = await api("/setup"); setState({ needsSetup: s.needs_setup }); } catch { setState({ needsSetup: false, offline: true }); } }
  }, []);
  useEffect(() => { check(); }, [check]);
  if (state.loading) return null;
  if (state.user) return <Dashboard user={state.user} onLogout={check} />;
  return <Auth needsSetup={state.needsSetup} onDone={check} />;
}
