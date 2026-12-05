"use client";
import { useEffect, useState, useCallback } from "react";

async function api(path, method = "GET", body) {
  const res = await fetch("/api/v1" + path, {
    method, credentials: "same-origin",
    headers: { ...(body ? { "Content-Type": "application/json" } : {}), ...(method === "DELETE" ? { "X-Requested-With": "bektos" } : {}) },
    body: body ? JSON.stringify(body) : undefined,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || "Hata");
  return data;
}

function parseEnv(t) {
  const o = {};
  for (const line of t.split("\n")) { const l = line.trim(); if (!l || l.startsWith("#")) continue; const i = l.indexOf("="); if (i > 0) o[l.slice(0, i).trim()] = l.slice(i + 1).trim(); }
  return o;
}

const KINDS = { wordpress: "WordPress", nextjs: "Next.js", node: "Node.js", static: "Statik site" };

function Auth({ needsSetup, onDone }) {
  const [u, setU] = useState(""); const [p, setP] = useState(""); const [err, setErr] = useState("");
  const submit = async (e) => { e.preventDefault(); setErr("");
    try { await api(needsSetup ? "/setup" : "/login", "POST", { username: u, password: p }); onDone(); } catch (x) { setErr(x.message); } };
  return (<div className="wrap" style={{ maxWidth: 420 }}><div className="card">
    <h1>bektOS</h1><p className="mut">{needsSetup ? "İlk yönetici hesabını oluşturun." : "Panele giriş yapın."}</p>
    <form onSubmit={submit} className="row" style={{ flexDirection: "column" }}>
      <input placeholder="Kullanıcı adı" value={u} onChange={(e) => setU(e.target.value)} autoComplete="username" />
      <input type="password" placeholder={needsSetup ? "Parola (en az 10 karakter)" : "Parola"} value={p} onChange={(e) => setP(e.target.value)} autoComplete={needsSetup ? "new-password" : "current-password"} />
      {err && <div className="err">{err}</div>}
      <button>{needsSetup ? "Hesabı oluştur" : "Giriş yap"}</button>
    </form></div></div>);
}

function Dashboard({ user, onLogout }) {
  const [sites, setSites] = useState([]); const [domain, setDomain] = useState(""); const [kind, setKind] = useState("wordpress");
  const [err, setErr] = useState(""); const [steps, setSteps] = useState(null); const [email, setEmail] = useState(""); const [creds, setCreds] = useState(null); const [busy, setBusy] = useState(false); const [repo, setRepo] = useState(""); const [branch, setBranch] = useState("main"); const [envText, setEnvText] = useState(""); const [logs, setLogs] = useState(null); const [deploying, setDeploying] = useState(0); const [report, setReport] = useState(null); const [scanning, setScanning] = useState(0); const [vs, setVs] = useState(null); const [key, setKey] = useState(""); const [vmsg, setVmsg] = useState(""); const [tokens, setTokens] = useState([]); const [tname, setTname] = useState(""); const [tscope, setTscope] = useState("read"); const [newTok, setNewTok] = useState(null); const [bk, setBk] = useState(null); const [bkBusy, setBkBusy] = useState(false);
  const load = useCallback(() => api("/sites").then(setSites).catch((x) => setErr(x.message)), []);
  const loadVuln = useCallback(() => api("/vuln").then(setVs).catch(() => {}), []);
  useEffect(() => { load(); loadVuln(); }, [load, loadVuln]);
  const loadTokens = useCallback(() => api("/tokens").then(setTokens).catch(() => {}), []);
  useEffect(() => { loadTokens(); }, [loadTokens]);
  const addToken = async (e) => { e.preventDefault(); setErr("");
    try { const r = await api("/tokens", "POST", { name: tname, scope: tscope }); setNewTok(r.token); setTname(""); loadTokens(); } catch (x) { setErr(x.message); } };
  const delToken = async (t) => { if (!confirm(t.name + " token'ı iptal edilsin mi?")) return; await api("/tokens/" + t.id, "DELETE"); loadTokens(); };
  const openBackups = async (s) => { setErr(""); try { setBk({ site: s, list: await api("/sites/" + s.id + "/backups") }); } catch (x) { setErr(x.message); } };
  const makeBackup = async () => { setErr(""); setBkBusy(true); try { await api("/sites/" + bk.site.id + "/backups", "POST", {}); await openBackups(bk.site); } catch (x) { setErr(x.message); } setBkBusy(false); };
  const restoreBackup = async (b) => {
    const typed = prompt("Geri yükleme " + bk.site.domain + " sitesinin şu anki dosya ve veritabanının üzerine yazar (öncesinde güvenlik yedeği alınır).\nOnaylamak için alan adını yazın:");
    if (typed === null) return; setErr(""); setBkBusy(true);
    try { const r = await api("/sites/" + bk.site.id + "/backups/" + b.name + "/restore", "POST", { confirm_domain: typed }); setSteps(r.steps); await openBackups(bk.site); } catch (x) { setErr(x.message); } setBkBusy(false); };
  const delBackup = async (b) => { if (!confirm("Bu yedek silinsin mi?")) return; try { await api("/sites/" + bk.site.id + "/backups/" + b.name, "DELETE"); await openBackups(bk.site); } catch (x) { setErr(x.message); } };
  const fmtSize = (n) => n > 1048576 ? (n / 1048576).toFixed(1) + " MB" : Math.max(1, Math.round(n / 1024)) + " KB";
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
        <p><a href={creds.login_url} target="_blank" rel="noreferrer">{creds.login_url}</a><br />Kullanıcı: <code>{creds.username}</code><br />Parola: <code>{creds.password}</code></p></div>}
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
        <div className="row"><button className="ghost" onClick={() => openBackups(s)}>Yedekler</button>{s.kind === "wordpress" && <button className="ghost" disabled={scanning === s.id} onClick={() => scan(s)}>{scanning === s.id ? "Taranıyor…" : "Güvenlik taraması"}</button>}
          {(s.kind === "nextjs" || s.kind === "node") && <>
          <button className="ghost" disabled={deploying === s.id} onClick={() => deploy(s)}>{deploying === s.id ? "Yayınlanıyor…" : "Yeniden yayınla"}</button>
          <button className="ghost" onClick={() => showLogs(s)}>Günlük</button></>}
          <button className="danger" onClick={() => del(s)}>Sil</button></div></div>))}</div>
    {bk && <div className="card"><div className="top" style={{ marginBottom: 8 }}><h2 style={{ margin: 0 }}>Yedekler: {bk.site.domain}</h2><button className="ghost" onClick={() => setBk(null)}>Kapat</button></div>
      <p className="mut">Her gün otomatik yedek alınır, son 7 yedek saklanır. Yedekler sunucuda <code>/var/backups/bektos</code> altındadır; sunucu diski bozulursa onlar da gider, önemli siteler için kopyayı başka yere de alın.</p>
      <div className="row"><button disabled={bkBusy} onClick={makeBackup}>{bkBusy ? "Çalışıyor…" : "Şimdi yedekle"}</button></div>
      {bk.list.length === 0 && <p className="mut">Henüz yedek yok.</p>}
      {bk.list.map((b) => (<div className="site" key={b.name}><div><b>{new Date(b.created_at).toLocaleString("tr-TR")}</b><span className="badge">{fmtSize(b.size)}</span></div>
        <div className="row"><button className="ghost" disabled={bkBusy} onClick={() => restoreBackup(b)}>Geri yükle</button><button className="danger" disabled={bkBusy} onClick={() => delBackup(b)}>Sil</button></div></div>))}</div>}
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
