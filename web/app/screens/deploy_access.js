"use client";
import { EmptyState } from "../../components/ingot/shell/kit";
import { useCallback, useEffect, useRef, useState } from "react";
import { DataTable, Modal, Tabs, Icons as I } from "../../components/ingot/shell/kit";
import { fanOut } from "./shared";

const KINDS = { wordpress: "WordPress", nextjs: "Next.js", node: "Node.js", static: "Statik site" };
const gitable = (s) => s.kind === "nextjs" || s.kind === "node"; // WordPress ve statik için API desteklemez
const KEY_RE = /^(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(256|384|521)) [A-Za-z0-9+/]+={0,3}( \S.*)?$/;
const keyOk = (k) => { const t = k.trim(); return KEY_RE.test(t) && t.split(/\s+/)[1].length >= 40; }; // sunucudaki NormalizePublicKey ile aynı kurallar
const DOC = "docs/site-yonetimi.md";

// Tüm sitelerin SFTP erişimi ve Git dağıtımı. Veri: GET /sites/{id}/sftp ve /sites/{id}/hook fan-out (en fazla 4 eşzamanlı).
// Parola ve secret yalnız bir kez Modal'da gösterilir; state'te tutulur, kopyalanınca ya da kapatılınca silinir.
export default function DeployAccess({ ui, api, sites, me, h }) {
  const { PageHeader, Btn, Note, Pill, Field } = ui;
  const canWrite = me.role !== "viewer";
  const [tab, setTab] = useState("sftp");
  const sf = sites;
  const gt = sites.filter(gitable);
  const unsup = sites.filter((s) => !gitable(s));
  const [sdata, setSdata] = useState({}); // id -> sftp durumu | { error }
  const [hdata, setHdata] = useState({}); // id -> hook durumu | { error }
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState(null);
  const [secret, setSecret] = useState(null); // { title, domain, fields: [{label, value}], copied }
  const [keym, setKeym] = useState(null); // { site, key }
  const [conf, setConf] = useState(null); // { kind: "sftpoff" | "deploy", site }
  const alive = useRef(true);
  const gen = useRef(0);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  const load = useCallback(async () => {
    const my = ++gen.current;
    setSdata({}); setHdata({});
    await fanOut(sites, async (s) => {
      let a, b = null;
      try { a = await api("/sites/" + s.id + "/sftp"); } catch (e) { a = { error: e.message || "hata" }; }
      if (alive.current && gen.current === my) setSdata((d) => ({ ...d, [s.id]: a }));
      if (gitable(s)) {
        try { b = await api("/sites/" + s.id + "/hook"); } catch (e) { b = { error: e.message || "hata" }; }
        if (alive.current && gen.current === my) setHdata((d) => ({ ...d, [s.id]: b }));
      }
    }, 4);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [api, sites]);
  useEffect(() => { load(); }, [load]);
  // Tek sitenin durumunu yeniler (çekmece kapanınca ve yayından sonra).
  const loadOne = useCallback(async (s) => {
    let a, b = null;
    try { a = await api("/sites/" + s.id + "/sftp"); } catch (e) { a = { error: e.message || "hata" }; }
    if (alive.current) setSdata((d) => ({ ...d, [s.id]: a }));
    if (gitable(s)) {
      try { b = await api("/sites/" + s.id + "/hook"); } catch (e) { b = { error: e.message || "hata" }; }
      if (alive.current) setHdata((d) => ({ ...d, [s.id]: b }));
    }
  }, [api]);

  const susp = (s) => s.status === "suspended";
  const origin = typeof window !== "undefined" ? window.location.origin : "";
  const act = async (fn) => { setBusy(true); setMsg(null); try { await fn(); } catch (e) { setMsg(e.message || "hata"); } finally { if (alive.current) setBusy(false); } };
  const keep = (s, r) => { const { password, secret: _x, ...rest } = r; setSdata((d) => ({ ...d, [s.id]: rest })); return password; };

  const sftpCall = (s, path, method, body, onPw) => act(async () => {
    const r = await api("/sites/" + s.id + "/sftp" + path, method, body);
    const pw = keep(s, r);
    if (pw && onPw) setSecret({ title: "SFTP parolası: " + s.domain, domain: s.domain, fields: [{ label: "Kullanıcı adı", value: r.user || "" }, { label: "Parola", value: pw }], copied: false });
  });
  const sftpOn = (s) => sftpCall(s, "", "POST", {}, true);
  const sftpReset = (s) => sftpCall(s, "/password", "POST", {}, true);
  const sftpOff = () => { const s = conf.site; setConf(null); return sftpCall(s, "", "DELETE", undefined, false); };
  const keyDel = (s) => sftpCall(s, "/key", "DELETE");
  const keySave = () => act(async () => {
    const { site, key } = keym;
    const r = await api("/sites/" + site.id + "/sftp/key", "POST", { key: key.trim() });
    keep(site, r);
    setKeym(null);
  });

  const hookOn = (s) => act(async () => {
    const r = await api("/sites/" + s.id + "/hook", "POST", {});
    const sec = r.secret;
    setHdata((d) => ({ ...d, [s.id]: { enabled: !!r.enabled, path: r.path, branch: r.branch } }));
    if (sec) setSecret({ title: "Webhook secret: " + s.domain, domain: s.domain, fields: [{ label: "Payload URL", value: origin + r.path, plain: true }, { label: "Secret", value: sec }], copied: false, warn: true });
  });
  const hookOff = (s) => act(async () => { const r = await api("/sites/" + s.id + "/hook", "DELETE"); setHdata((d) => ({ ...d, [s.id]: { ...d[s.id], enabled: !!r.enabled } })); });
  // Yayın dakikalar sürebilir: onay penceresi bitene dek açık kalır, düğme kilitlenir, hata pencerede görünür.
  const [deployErr, setDeployErr] = useState(null);
  const doDeploy = async () => {
    if (busy) return;
    const s = conf.site;
    setBusy(true); setMsg(null); setDeployErr(null);
    try {
      const r = await api("/sites/" + s.id + "/deploy", "POST", {});
      if (!alive.current) return;
      setConf(null); setDone({ domain: s.domain, steps: r.steps || [] });
      loadOne(s);
    } catch (e) { if (alive.current) setDeployErr(e.message || "yayın başarısız"); }
    finally { if (alive.current) setBusy(false); }
  };
  const [done, setDone] = useState(null);

  const copy = async (text) => { try { await navigator.clipboard.writeText(text); return true; } catch (e) { return false; } };
  const copySecretField = async (f) => {
    const ok = await copy(f.value);
    if (!ok) { setMsg("Panoya kopyalanamadı; değeri elle seçip kopyalayın"); return; }
    // kopyalanan gizli değer state'ten silinir
    setSecret((x) => x && ({ ...x, copied: true, fields: x.fields.map((y) => y === f && !f.plain ? { ...y, value: "", gone: true } : y) }));
  };
  const closeSecret = () => setSecret(null);

  const sLoading = sf.some((s) => !sdata[s.id]);
  const hLoading = gt.some((s) => !hdata[s.id]);
  const sErr = sf.filter((s) => sdata[s.id]?.error).length;
  const hErr = gt.filter((s) => hdata[s.id]?.error).length;
  const noSsh = sf.some((s) => sdata[s.id] && !sdata[s.id].error && sdata[s.id].ssh_installed === false);
  const link = (s) => <button type="button" style={{ background: "none", border: 0, padding: 0, cursor: "pointer", font: "inherit", fontWeight: 600, color: "inherit", textDecoration: "underline", textUnderlineOffset: 3 }} onClick={() => h.open(s)}>{s.domain}</button>;
  const siteCell = (s) => <span>{link(s)} {susp(s) && <Pill tone="warn">askıda: eylemler kapalı</Pill>}</span>;

  const sRows = sf.map((s) => ({ id: String(s.id), site: s, d: sdata[s.id] }));
  const sCols = [
    { key: "site", label: "Site", sort: (r) => r.site.domain, render: (r) => siteCell(r.site) },
    { key: "state", label: "SFTP durumu", render: (r) => !r.d ? "…" : r.d.error ? <span><Pill tone="neg">okunamadı</Pill> <span className="ig-muted">{r.d.error}</span></span> : r.d.enabled ? <Pill tone="pos">açık</Pill> : <Pill>kapalı</Pill> },
    { key: "user", label: "Kullanıcı adı", sort: (r) => r.d?.user || "", render: (r) => r.d && !r.d.error && r.d.enabled && r.d.user ? <code>{r.d.user}</code> : "–" },
    { key: "port", label: "Port", render: (r) => r.d && !r.d.error && r.d.enabled && r.d.port ? r.d.port : "–" },
    { key: "key", label: "Anahtar", render: (r) => !r.d || r.d.error || !r.d.enabled ? "–" : r.d.has_key ? <Pill tone="pos">var</Pill> : <Pill>yok</Pill> },
    { key: "ssh", label: "SSH sunucusu", render: (r) => !r.d || r.d.error ? "–" : r.d.ssh_installed ? <Pill tone="pos">kurulu</Pill> : <Pill tone="warn">kurulu değil</Pill> },
  ];
  const sActions = (r) => {
    const s = r.site, d = r.d;
    const ready = d && !d.error;
    const w = canWrite && !susp(s) && ready;
    return [
      { label: "Aç", icon: I.Play, onClick: () => sftpOn(s), hidden: !w || d.enabled || !d.ssh_installed },
      { label: "Kapat", icon: I.Trash, danger: true, onClick: () => setConf({ kind: "sftpoff", site: s }), hidden: !w || !d.enabled },
      { label: "Parola sıfırla", icon: I.Play, onClick: () => sftpReset(s), hidden: !w || !d.enabled },
      { label: "Anahtar ekle", icon: I.Play, onClick: () => setKeym({ site: s, key: "" }), hidden: !w || !d.enabled },
      { label: "Anahtarı kaldır", icon: I.Trash, danger: true, onClick: () => keyDel(s), hidden: !w || !d.enabled || !d.has_key },
      { label: "Ayrıntı", icon: I.Gauge, onClick: () => h.sftp(s, () => loadOne(s)) },
    ];
  };

  const gRows = gt.map((s) => ({ id: String(s.id), site: s, d: hdata[s.id] }));
  if (unsup.length) gRows.push({ id: "unsup", unsup: true });
  const gCols = [
    { key: "site", label: "Site", sort: (r) => r.site?.domain || "~", render: (r) => r.unsup ? <span className="ig-muted">{unsup.length} site: {unsup.map((s) => s.domain).join(", ")}</span> : siteCell(r.site) },
    { key: "branch", label: "Dal", render: (r) => r.unsup ? "–" : r.d && !r.d.error ? (r.d.branch || r.site.branch || "varsayılan") : r.site.branch || "–" },
    { key: "state", label: "Webhook", render: (r) => r.unsup ? <span className="ig-muted">Git dağıtımı bu türde yok</span> : !r.d ? "…" : r.d.error ? <span><Pill tone="neg">okunamadı</Pill> <span className="ig-muted">{r.d.error}</span></span> : r.d.enabled ? <Pill tone="pos">açık</Pill> : <Pill>kapalı</Pill> },
    { key: "url", label: "Webhook adresi", render: (r) => r.unsup || !r.d || r.d.error || !r.d.enabled ? "–" : <span><code>{origin + r.d.path}</code> <button type="button" className="ig-ghost" onClick={async () => { const ok = await copy(origin + r.d.path); setMsg(ok ? null : "Panoya kopyalanamadı"); }}>Kopyala</button></span> },
  ];
  const gActions = (r) => {
    if (r.unsup) return [];
    const s = r.site, d = r.d, ready = d && !d.error;
    const w = canWrite && !susp(s) && ready;
    return [
      { label: "Etkinleştir", icon: I.Play, onClick: () => hookOn(s), hidden: !w || d.enabled },
      { label: "Kapat", icon: I.Trash, danger: true, onClick: () => hookOff(s), hidden: !w || !d.enabled },
      { label: "Şimdi yayınla", icon: I.Play, onClick: () => { setDeployErr(null); setConf({ kind: "deploy", site: s }); }, hidden: !canWrite || susp(s) },
      { label: "Ayrıntı", icon: I.Gauge, onClick: () => h.hook(s, () => loadOne(s)) },
    ];
  };

  const toolbar = <Btn disabled={busy} onClick={load}>Yenile</Btn>;
  const empty = (text) => <div className="ig-card"><EmptyState title={text} description="Uygun bir site eklediğinizde SFTP ve Git erişimini buradan yönetebilirsiniz." site /></div>;

  return <>
    <PageHeader title="SFTP ve Git dağıtımı" sub="Tüm sitelerin SFTP erişimi ve Git push ile otomatik yayın ayarları tek ekranda." />
    {msg && <div className="bk-banner" data-tone="warn"><span>{msg}</span></div>}
    {!canWrite && <Note>İzleyici olarak yalnızca durumları görürsünüz; parola ve secret değerleri gösterilmez.</Note>}
    <Tabs label="Dağıtım erişimi" value={tab} onChange={setTab} items={[{ id: "sftp", label: "SFTP erişimi" }, { id: "git", label: "Git dağıtımı" }]} />
    {tab === "sftp" && <>
      {noSsh && <div className="bk-banner" data-tone="warn"><span>Sunucuda SSH (openssh-server) kurulu değil; SFTP açılamaz. Kurmak için şunu çalıştırın: <code>apt install openssh-server</code></span></div>}
      {sErr > 0 && <div className="bk-banner" data-tone="warn"><span>Bazı sitelerin SFTP durumu okunamadı</span><button className="ig-ghost" onClick={load}>Yeniden dene</button></div>}
      {sf.length === 0 ? empty("SFTP kullanılabilecek site yok")
        : <DataTable title="SFTP erişimi" rows={sRows} toolbar={toolbar} searchText={(r) => r.site.domain + " " + (r.d?.user || "")} empty="Eşleşen site yok." columns={sCols} actions={sActions} />}
      {!sLoading && <Note>Parola yalnızca açılırken ya da sıfırlanırken bir kez gösterilir; panel saklamaz. Anahtar biçimi: <code>ssh-ed25519 AAAA…</code>, <code>ssh-rsa</code> ya da <code>ecdsa-sha2-nistp256</code>.</Note>}
    </>}
    {tab === "git" && <>
      {hErr > 0 && <div className="bk-banner" data-tone="warn"><span>Bazı sitelerin webhook durumu okunamadı</span><button className="ig-ghost" onClick={load}>Yeniden dene</button></div>}
      {gt.length === 0 ? <>{empty("Git dağıtımı yalnızca Next.js ve Node.js sitelerinde vardır; böyle bir site yok")}
        {unsup.length > 0 && <Note>Bu türde yok: {unsup.map((s) => s.domain + " (" + (KINDS[s.kind] || s.kind) + ")").join(", ")}</Note>}</>
        : <DataTable title="Git dağıtımı" rows={gRows} toolbar={toolbar} searchText={(r) => r.site ? r.site.domain : ""} empty="Eşleşen site yok." columns={gCols} actions={gActions} />}
      {!hLoading && gt.length > 0 && <Note>GitHub'da Content type <b>application/json</b> seçin; GitLab'da Secret token alanına aynı secret'ı yazın. Secret yalnızca etkinleştirirken bir kez gösterilir.</Note>}
    </>}

    {secret && <Modal title={secret.title} onClose={closeSecret} footer={<Btn kind="primary" onClick={closeSecret}>Kapat</Btn>}>
      <div className="bk-stack">
        {secret.warn ? <div className="bk-banner" data-tone="warn"><span>Secret'ı kaydedin, tekrar gösterilmez.</span></div>
          : <div className="bk-banner" data-tone="warn"><span>Parolayı kaydedin, tekrar gösterilmez.</span></div>}
        {secret.fields.map((f) => <Field key={f.label} label={f.label}>
          <div style={{ display: "flex", gap: 8, alignItems: "center" }}>
            {f.gone ? <span className="ig-muted" style={{ flex: 1 }}>Kopyalandı; değer ekrandan silindi</span> : <input className="ig-field" style={{ flex: 1 }} readOnly value={f.value} onFocus={(e) => e.target.select()} />}
            {!f.gone && f.label !== "Kullanıcı adı" && <Btn onClick={() => copySecretField(f)}>Kopyala</Btn>}
          </div>
        </Field>)}
      </div>
    </Modal>}
    {keym && <Modal title={"SFTP anahtarı: " + keym.site.domain} onClose={() => setKeym(null)} footer={<><Btn onClick={() => setKeym(null)}>Vazgeç</Btn>
      <Btn kind="primary" disabled={busy || !keyOk(keym.key)} onClick={keySave}>Anahtarı kaydet</Btn></>}>
      <div className="bk-stack">
        <Field label="Açık anahtar (ssh-ed25519, ssh-rsa ya da ecdsa-sha2-nistp256)"><textarea className="ig-field" rows={4} value={keym.key} onChange={(e) => setKeym({ ...keym, key: e.target.value })} placeholder="ssh-ed25519 AAAAC3Nza… user@host" /></Field>
        {keym.key.trim() && !keyOk(keym.key) && <Note>Biçim hatalı: "ssh-ed25519 BASE64" biçiminde tek satır olmalı.</Note>}
        {msg && <Note>{msg}</Note>}
      </div>
    </Modal>}
    {conf?.kind === "sftpoff" && <Modal title="SFTP'yi kapat" onClose={() => setConf(null)} footer={<><Btn onClick={() => setConf(null)}>Vazgeç</Btn><Btn kind="danger" disabled={busy} onClick={sftpOff}>Kapat</Btn></>}>
      <p><b>{conf.site.domain}</b> için SFTP kapatılsın mı? Parola ve anahtar silinir.</p>
      {msg && <div className="bk-banner" data-tone="warn"><span>{msg}</span></div>}
    </Modal>}
    {conf?.kind === "deploy" && <Modal title="Şimdi yayınla" onClose={() => { if (!busy) { setConf(null); setDeployErr(null); } }} footer={<><Btn disabled={busy} onClick={() => { setConf(null); setDeployErr(null); }}>Vazgeç</Btn><Btn kind="primary" disabled={busy} onClick={doDeploy}>{busy ? "Yayınlanıyor…" : "Yayınla"}</Btn></>}>
      <p><b>{conf.site.domain}</b> depodan çekilip derlenecek ve yeni sürüme geçilecek. Devam edilsin mi?</p>
      {busy && <Note>Yayınlanıyor; birkaç dakika sürebilir. Pencereyi kapatmayın.</Note>}
      {deployErr && <div className="bk-banner" data-tone="warn"><span>{deployErr}</span></div>}
    </Modal>}
    {done && <Modal title={"Yayınlandı: " + done.domain} onClose={() => setDone(null)} footer={<Btn kind="primary" onClick={() => setDone(null)}>Kapat</Btn>}>
      <ul>{done.steps.map((x, i) => <li key={i}>{x}</li>)}</ul>
    </Modal>}
  </>;
}
