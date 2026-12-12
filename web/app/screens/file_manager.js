"use client";
import { StatCard, EmptyState } from "../../components/ingot/shell/kit";
import { useCallback, useEffect, useRef, useState } from "react";
import { Modal, Tabs } from "../../components/ingot/shell/kit";
import { apiFetch } from "../apiclient";
import { choiceDialog, confirmDialog, promptDialog } from "../dialogs";
import { fmtBytes } from "./shared";

// Dosya yöneticisi (bkz. docs/files.md): gezin, düzenle, yükle/indir, klasör, ad değiştir, izin (chmod), zip / unzip, çöp kutusu.
// WordPress ve statik sitelerde web kökü, Node.js / Next.js sitelerinde yayındaki güncel sürüm. Silinen öğe önce çöp kutusuna gider (30 gün).
// API: GET /sites/{id}/files?path=, GET|PUT .../files/content, POST .../files/{mkdir,rename,chmod,zip,unzip}, DELETE .../files?path=,
//      GET|DELETE .../files/trash, POST .../files/trash/restore. Site sayfası bu ekranı açmadan önce siteyi seçer.

let pendingSite = null;
export const openFileManagerFor = (id) => { pendingSite = Number(id); };

const HAS_FM = ["wordpress", "static", "nextjs", "node"];
const MODE_RE = /^0?[0-7]{3}$/;
const joinP = (a, b) => (a === "/" ? "" : a) + "/" + b;
const b64 = (buf) => { let s = ""; const u = new Uint8Array(buf); for (let i = 0; i < u.length; i += 0x8000) s += String.fromCharCode.apply(null, u.subarray(i, i + 0x8000)); return btoa(s); };
const when = (sec) => (sec ? new Date(sec * 1000).toLocaleString("tr-TR") : "");
const FILE_PRESETS = ["644", "640", "600", "664", "755"];
const DIR_PRESETS = ["755", "750", "700", "775"];

// İstemci ön denetimi (sunucudaki sites.ValidateChmod ile aynı kurallar; asıl doğrulama sunucuda).
export const chmodError = (mode, dir) => {
  const m = mode.trim();
  if (!MODE_RE.test(m)) return "Üç haneli sekizlik sayı yazın (örn. 644 ya da 755).";
  const d = m.slice(-3);
  if (dir && d[0] !== "7") return "Klasörde sahip izni 7 olmalı; yoksa site kendi klasörüne giremez.";
  if (!dir && (Number(d[0]) & 6) !== 6) return "Dosyada sahip izni en az 6 (okuma ve yazma) olmalı.";
  if (Number(d[2]) & 2) return "Herkese yazma izni verilemez; 755 ya da 644 kullanın.";
  return "";
};

export default function FileManager({ ui, me, api, sites, h }) {
  const { PageHeader, Btn, Note, Pill, Field, Txt } = ui;
  const canWrite = me.role !== "viewer";
  const list = sites.filter((s) => HAS_FM.includes(s.kind));
  const [sid, setSid] = useState(() => (pendingSite && list.some((s) => s.id === pendingSite) ? pendingSite : list[0]?.id || 0));
  const [tab, setTab] = useState("files");
  const [path, setPath] = useState("/");
  const [entries, setEntries] = useState(null); // null: yükleniyor
  const [sel, setSel] = useState([]); // seçili öğe adları
  const [err, setErr] = useState("");
  const [msg, setMsg] = useState(null); // { tone, text }
  const [busy, setBusy] = useState(false);
  const [edit, setEdit] = useState(null); // { path, text }
  const [cm, setCm] = useState(null); // izin penceresi
  const [trash, setTrash] = useState(null); // GET .../files/trash
  const alive = useRef(true);
  const gen = useRef(0);
  const tgen = useRef(0);
  useEffect(() => { alive.current = true; pendingSite = null; return () => { alive.current = false; }; }, []);
  useEffect(() => { if (list.length && !list.some((s) => s.id === sid)) setSid(list[0].id); }, [list.length, sid]); // eslint-disable-line react-hooks/exhaustive-deps
  const site = list.find((s) => s.id === sid);
  const isApp = site && (site.kind === "nextjs" || site.kind === "node");
  const base = "/sites/" + sid + "/files";
  const url = (p) => "/api/v1" + base + "/content?path=" + encodeURIComponent(p);

  const load = useCallback(async (p) => {
    if (!sid) return;
    const my = ++gen.current;
    setEntries(null); setErr(""); setSel([]);
    try {
      const r = await api("/sites/" + sid + "/files?path=" + encodeURIComponent(p));
      if (!alive.current || gen.current !== my) return;
      setPath(r.path); setEntries(r.entries || []);
    } catch (e) { if (alive.current && gen.current === my) { setErr(e.message || "hata"); setEntries([]); } }
  }, [api, sid]);
  const loadTrash = useCallback(async () => {
    if (!sid) return;
    const my = ++tgen.current;
    setTrash(null);
    try { const r = await api("/sites/" + sid + "/files/trash"); if (alive.current && tgen.current === my) setTrash(r); }
    catch (e) { if (alive.current && tgen.current === my) { setTrash({ items: [], keep_days: 30 }); setMsg({ tone: "neg", text: e.message || "hata" }); } }
  }, [api, sid]);
  useEffect(() => { setPath("/"); setEdit(null); setCm(null); setMsg(null); setTab("files"); setTrash(null); load("/"); }, [sid]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { if (tab === "trash") loadTrash(); }, [tab, loadTrash]);

  const act = async (fn) => { setBusy(true); setMsg(null); try { await fn(); } catch (e) { if (alive.current) setMsg({ tone: "neg", text: e.message || "hata" }); } finally { if (alive.current) setBusy(false); } };
  const ok = (text) => setMsg({ tone: "pos", text });
  const picked = (entries || []).filter((e) => sel.includes(e.name));
  const toggle = (n) => setSel((s) => (s.includes(n) ? s.filter((x) => x !== n) : [...s, n]));
  const allOn = entries && entries.length > 0 && sel.length === entries.length;

  // ---- düzenleyici ----
  const openEdit = (e) => act(async () => {
    const p = joinP(path, e.name);
    if (e.size > 1048576) throw new Error("Düzenleyici en fazla 1 MB'lık dosyaları açar; büyük dosyayı indirin.");
    const r = await apiFetch(url(p));
    if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || "Hata");
    const buf = await r.arrayBuffer();
    if (new Uint8Array(buf).includes(0)) throw new Error("Bu bir ikili dosya, düzenlenemez; indirebilirsiniz.");
    try { setEdit({ path: p, text: new TextDecoder("utf-8", { fatal: true }).decode(buf) }); } catch { throw new Error("Dosya UTF-8 metin değil, düzenlenemez."); }
  });
  const saveEdit = () => act(async () => { await api(base + "/content", "PUT", { path: edit.path, data: b64(new TextEncoder().encode(edit.text)) }); setEdit(null); ok("Kaydedildi: " + edit.path); await load(path); });

  // ---- temel işlemler ----
  const upload = (ev) => {
    const files = Array.from(ev.target.files || []); ev.target.value = "";
    if (!files.length) return;
    act(async () => {
      let n = 0;
      for (const f of files) {
        if (f.size > 5242880) { setMsg({ tone: "warn", text: f.name + " 5 MB'tan büyük; büyük dosyalar için SFTP kullanın." }); continue; }
        if ((entries || []).some((e) => e.name === f.name) && !(await confirmDialog(f.name + " zaten var, üzerine yazılsın mı?", { danger: true, okLabel: "Evet, üzerine yaz" }))) continue;
        await api(base + "/content", "PUT", { path: joinP(path, f.name), data: b64(await f.arrayBuffer()) });
        n++;
      }
      if (n) ok(n + " dosya yüklendi.");
      await load(path);
    });
  };
  const mkdir = async () => {
    const n = await promptDialog("Yeni klasör adı:", { title: "Yeni klasör", okLabel: "Oluştur" });
    if (!n) return;
    act(async () => { await api(base + "/mkdir", "POST", { path: joinP(path, n) }); await load(path); });
  };
  const rename = async (e) => {
    const n = await promptDialog("Yeni ad:", { title: "Ad değiştir", defaultValue: e.name, okLabel: "Ad değiştir" });
    if (!n || n === e.name) return;
    act(async () => { await api(base + "/rename", "POST", { path: joinP(path, e.name), to: joinP(path, n) }); await load(path); });
  };
  const toTrash = async () => {
    if (!picked.length) return;
    const what = picked.length === 1 ? picked[0].name + (picked[0].type === "dir" ? " (klasör ve içindekiler)" : "") : picked.length + " öğe";
    if (!(await confirmDialog("Çöp kutusuna taşınsın mı?\n" + what + "\nÇöp kutusundaki öğeler 30 gün içinde geri getirilebilir, sonra kendiliğinden silinir.", { title: "Çöp kutusuna taşı", danger: true, okLabel: "Çöpe taşı" }))) return;
    act(async () => {
      for (const e of picked) await api(base + "?path=" + encodeURIComponent(joinP(path, e.name)), "DELETE");
      ok(picked.length + " öğe çöp kutusuna taşındı.");
      await load(path);
    });
  };

  // ---- zip / unzip ----
  const zip = async () => {
    if (!picked.length) return;
    const def = picked.length === 1 ? picked[0].name.replace(/\.zip$/i, "") + ".zip" : "arsiv.zip";
    const n = await promptDialog("Arşivin adı (.zip ile bitmeli). Seçilen öğeler bu klasörde yeni bir zip dosyasına sıkıştırılır; var olan dosyanın üzerine yazılmaz.", { title: "Zip arşivi oluştur", defaultValue: def, okLabel: "Sıkıştır" });
    if (!n) return;
    if (n.includes("/") || !/\.zip$/i.test(n)) { setMsg({ tone: "neg", text: "Arşiv adı .zip ile bitmeli ve / içermemeli." }); return; }
    act(async () => {
      const r = await api(base + "/zip", "POST", { paths: picked.map((e) => joinP(path, e.name)), to: joinP(path, n) });
      ok(n + " oluşturuldu (" + r.count + " öğe).");
      await load(path);
    });
  };
  const unzip = async () => {
    const z = picked[0];
    const how = await choiceDialog(z.name + " arşivi nereye açılsın?", [
      { value: "here", label: "Bu klasöre", primary: true },
      { value: "new", label: "Yeni klasöre (" + z.name.replace(/\.zip$/i, "") + ")" },
      { value: "over", label: "Bu klasöre, var olanların üzerine yaz", danger: true },
    ], { title: "Zip arşivini aç" });
    if (!how) return;
    const body = { path: joinP(path, z.name) };
    if (how === "new") body.to = joinP(path, z.name.replace(/\.zip$/i, ""));
    if (how === "over") {
      const typed = await promptDialog("Arşivdeki dosyalar, aynı adlı var olan dosyaların üzerine yazılır; eski içerik geri alınamaz. Önce yedek almanız önerilir.\nOnaylamak için alan adını yazın:", { title: "Üzerine yazarak aç", label: site.domain, expect: site.domain, okLabel: "Üzerine yaz" });
      if (typed === null) return;
      body.overwrite = true; body.confirm_domain = typed;
    }
    act(async () => {
      const r = await api(base + "/unzip", "POST", body);
      ok(z.name + " açıldı (" + r.count + " öğe)." + (how === "over" ? "" : " Var olan dosyalara dokunulmadı."));
      await load(path);
    });
  };

  // ---- izinler ----
  const openChmod = () => {
    const e = picked[0];
    const dir = e.type === "dir";
    setCm({ e, dir, mode: e.mode && MODE_RE.test(e.mode) ? e.mode.slice(-3) : dir ? "755" : "644", rec: false, fmode: "644", dmode: "755", err: "" });
  };
  const saveChmod = () => {
    const bad = chmodError(cm.mode, cm.dir && !cm.rec) || (cm.rec && (chmodError(cm.fmode, false) || chmodError(cm.dmode, true)));
    if (bad) { setCm({ ...cm, err: bad }); return; }
    act(async () => {
      try {
        const body = cm.rec ? { path: joinP(path, cm.e.name), mode: cm.fmode.slice(-3), dir_mode: cm.dmode.slice(-3), recursive: true } : { path: joinP(path, cm.e.name), mode: cm.mode.slice(-3) };
        await api(base + "/chmod", "POST", body);
        ok("İzin değişti: " + cm.e.name);
        setCm(null);
        await load(path);
      } catch (e) { setCm((x) => x && { ...x, err: e.message || "hata" }); }
    });
  };

  // ---- çöp kutusu ----
  const restore = (it, to) => act(async () => {
    try {
      const r = await api(base + "/trash/restore", "POST", { id: it.id, ...(to ? { to } : {}) });
      ok("Geri getirildi: " + r.path);
      await loadTrash();
    } catch (e) {
      if (!/başka bir konum/.test(e.message || "")) throw e;
      const t = await promptDialog((e.message || "") + "\n\nGeri getirilecek yeni konum:", { title: "Başka konuma geri getir", defaultValue: it.path.replace(/(\.[^./]*)?$/, " (geri)$1"), okLabel: "Geri getir" });
      if (t) await restore(it, t.trim());
    }
  });
  const purge = async (it) => {
    const typed = await promptDialog("Çöp kutusundan silinecek öğe: " + it.path + "\nKALICI olarak silinecek; geri alınamaz.\nOnaylamak için alan adını yazın:", { title: "Kalıcı sil", label: site.domain, expect: site.domain, okLabel: "Kalıcı sil" });
    if (typed === null) return;
    act(async () => { await api(base + "/trash?id=" + encodeURIComponent(it.id) + "&confirm_domain=" + encodeURIComponent(typed), "DELETE"); ok("Kalıcı olarak silindi: " + it.path); await loadTrash(); });
  };
  const emptyTrash = async () => {
    const typed = await promptDialog("Çöp kutusundaki tüm öğeler (" + trash.items.length + " öğe)\nKALICI olarak silinecek; geri alınamaz.\nOnaylamak için alan adını yazın:", { title: "Çöp kutusunu boşalt", label: site.domain, expect: site.domain, okLabel: "Boşalt" });
    if (typed === null) return;
    act(async () => { await api(base + "/trash?confirm_domain=" + encodeURIComponent(typed), "DELETE"); ok("Çöp kutusu boşaltıldı."); await loadTrash(); });
  };

  const crumbs = path.split("/").filter(Boolean);
  const items = trash?.items || [];

  return <>
    <PageHeader title="Dosya yöneticisi" sub="Sitenin dosyalarına tarayıcıdan göz atın, düzenleyin, yükleyin; izinleri değiştirin, zip'leyin ya da açın. Silinenler önce çöp kutusuna gider." />
    {list.length === 0 ? <div className="ig-card"><EmptyState title="Dosya yöneticisi kullanılabilecek site yok" description="İlgili siteleri oluşturduğunuzda bu bölümden yönetebilirsiniz." site /></div> : <div className="bk-stack">
      <div style={{ display: "flex", gap: 12, alignItems: "flex-end", flexWrap: "wrap" }}>
        <Field label="Site"><select className="ig-field" value={sid} onChange={(e) => setSid(Number(e.target.value))}>
          {list.map((s) => <option key={s.id} value={s.id}>{s.domain}{s.status === "suspended" ? " (askıda)" : ""}</option>)}</select></Field>
        {site && <Btn onClick={() => h.open(site)}>Site sayfası</Btn>}
      </div>
      {msg && <div className="bk-banner" data-tone={msg.tone}><span>{msg.text}</span><button className="ig-ghost" onClick={() => setMsg(null)}>Kapat</button></div>}
      {isApp && <div className="bk-banner" data-tone="info"><span>Bu bir Node.js / Next.js sitesi: burada yayındaki güncel sürümün dosyaları görünür. Yeni bir dağıtım (git'ten) yeni bir sürüm kurar ve buradaki değişiklikler o sürümde olmaz; uygulama dosyaları panelden yeniden başlatılana kadar eski hâliyle çalışabilir. Ortam değişkenleri (.env) bu klasörde değildir.</span></div>}
      {!canWrite && <Note>İzleyici rolü dosyalara bakabilir; değiştiremez.</Note>}
      <Tabs label="Dosya yöneticisi" value={tab} onChange={(t) => { setTab(t); setEdit(null); }} items={[{ id: "files", label: "Dosyalar" }, { id: "trash", label: "Çöp kutusu", count: trash ? items.length : undefined }]} />

      {tab === "files" && (edit ? <div className="bk-stack">
        <span className="ig-strong" style={{ wordBreak: "break-all" }}>{edit.path}</span>
        <textarea className="ig-field" rows={20} spellCheck={false} value={edit.text} onChange={(e) => setEdit({ ...edit, text: e.target.value })} style={{ font: "13px ui-monospace,monospace" }} aria-label="Dosya içeriği" />
        <Note>Kod dosyalarını değiştirmeden önce yedek almanız önerilir; kayıt eski içeriğin üzerine yazar.</Note>
        <div style={{ display: "flex", gap: 8 }}><Btn onClick={() => setEdit(null)}>Vazgeç</Btn><Btn kind="primary" disabled={busy || !canWrite} onClick={saveEdit}>Kaydet</Btn></div>
      </div> : <div className="bk-stack">
        <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
          <span className="bk-crumbs" style={{ flex: 1, minWidth: 200, wordBreak: "break-all" }}><a onClick={() => load("/")}>{isApp ? "güncel sürüm" : "site kökü"}</a>{crumbs.map((seg, i) => <span key={i}> / <a onClick={() => load("/" + crumbs.slice(0, i + 1).join("/"))}>{seg}</a></span>)}</span>
          <Btn disabled={busy || entries === null} onClick={() => load(path)}>Yenile</Btn>
          {canWrite && <>
            <Btn disabled={busy} onClick={mkdir}>Yeni klasör</Btn>
            <label className="ig-btn" style={{ cursor: "pointer" }}>Dosya yükle<input type="file" multiple disabled={busy} onChange={upload} style={{ display: "none" }} /></label>
          </>}
        </div>
        {canWrite && <div style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center" }}>
          <span className="ig-muted">{sel.length ? sel.length + " seçili" : "Öğe seçin"}</span>
          <Btn disabled={busy || sel.length === 0} onClick={zip}>Zip'le</Btn>
          <Btn disabled={busy || picked.length !== 1 || picked[0].type !== "file" || !/\.zip$/i.test(picked[0].name)} onClick={unzip}>Zip'i aç</Btn>
          <Btn disabled={busy || picked.length !== 1 || picked[0].type === "link"} onClick={openChmod}>İzinler</Btn>
          <Btn kind="danger" disabled={busy || sel.length === 0} onClick={toTrash}>Çöpe taşı</Btn>
        </div>}
        {err && <div className="bk-banner" data-tone="neg"><span>{err}</span><button className="ig-ghost" onClick={() => load(path)}>Yeniden dene</button></div>}
        {entries === null && !err && <Note>Okunuyor…</Note>}
        {entries && entries.length === 0 && !err && <Note>Klasör boş.</Note>}
        {path !== "/" && <div className="ig-list-row"><a style={{ cursor: "pointer" }} onClick={() => load(path.replace(/\/[^/]*$/, "") || "/")}>⬆ üst klasör</a></div>}
        {entries && entries.length > 0 && canWrite && <label className="ig-muted" style={{ display: "flex", gap: 8, alignItems: "center" }}><input type="checkbox" checked={allOn} onChange={() => setSel(allOn ? [] : entries.map((e) => e.name))} aria-label="Tümünü seç" /> Tümünü seç</label>}
        {(entries || []).map((e) => <div className="ig-list-row" key={e.name} style={{ flexWrap: "wrap", gap: 8 }}>
          {canWrite && <input type="checkbox" checked={sel.includes(e.name)} onChange={() => toggle(e.name)} aria-label={"Seç: " + e.name} />}
          <div style={{ flex: 1, minWidth: 180, wordBreak: "break-all" }}>
            {e.type === "dir" ? <a style={{ cursor: "pointer" }} className="ig-strong" onClick={() => load(joinP(path, e.name))}>📁 {e.name}</a> : <span className="ig-strong">{e.type === "link" ? "🔗 " : "📄 "}{e.name}</span>}
            <div className="ig-muted" style={{ fontSize: 12 }}>{e.type === "dir" ? "" : fmtBytes(e.size) + " · "}{when(e.mod_time)}</div>
          </div>
          {e.mode && <Pill><code title="Unix izni (chmod)">{e.mode.slice(-3)}</code></Pill>}
          {e.type === "file" && <>{canWrite && <button className="ig-ghost" onClick={() => openEdit(e)}>Düzenle</button>}<a className="ig-ghost" href={url(joinP(path, e.name))}>İndir</a></>}
          {canWrite && <button className="ig-ghost" onClick={() => rename(e)}>Ad değiştir</button>}
        </div>)}
        <Note>wp-config.php (veritabanı parolası) listede görünmez. Dosya başına en fazla 5 MB yüklenir; büyük dosyalar için SFTP kullanın (SFTP hesapları ekranından klasöre kilitli ek hesaplar açabilirsiniz).</Note>
      </div>)}

      {tab === "trash" && <div className="bk-stack">
        <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
          <span className="ig-muted" style={{ flex: 1 }}>{trash ? items.length + " / " + (trash.max || 500) + " öğe · " + trash.keep_days + " günden eski öğeler kendiliğinden silinir" : "Okunuyor…"}</span>
          <Btn disabled={busy || !trash} onClick={loadTrash}>Yenile</Btn>
          {canWrite && <Btn kind="danger" disabled={busy || items.length === 0} onClick={emptyTrash}>Çöp kutusunu boşalt</Btn>}
        </div>
        {trash && items.length === 0 && <Note>Çöp kutusu boş.</Note>}
        {items.map((it) => <div className="ig-list-row" key={it.id} style={{ flexWrap: "wrap", gap: 8 }}>
          <div style={{ flex: 1, minWidth: 200, wordBreak: "break-all" }}>
            <span className="ig-strong">{it.type === "dir" ? "📁 " : it.type === "link" ? "🔗 " : "📄 "}{it.path}</span>
            <div className="ig-muted" style={{ fontSize: 12 }}>{when(it.at)}{it.size ? " · " + fmtBytes(it.size) : ""}</div>
          </div>
          {canWrite && <><Btn disabled={busy} onClick={() => restore(it)}>Geri getir</Btn><Btn kind="danger" disabled={busy} onClick={() => purge(it)}>Kalıcı sil</Btn></>}
        </div>)}
        <Note>Çöp kutusu sitenin web kökünün dışındadır: içindekiler yayınlanmaz ve yedeklere girmez, ama site diskinden yer kaplar.</Note>
      </div>}
    </div>}

    {cm && <Modal title={"İzinler: " + cm.e.name} onClose={() => setCm(null)} footer={<><Btn onClick={() => setCm(null)}>Vazgeç</Btn><Btn kind="primary" disabled={busy} onClick={saveChmod}>Uygula</Btn></>}>
      <div className="bk-stack">
        {cm.err && <div className="bk-banner" data-tone="neg"><span>{cm.err}</span></div>}
        {!cm.rec && <Field label={cm.dir ? "Klasör izni (sekizlik)" : "Dosya izni (sekizlik)"}>
          <Txt v={cm.mode} set={(v) => setCm({ ...cm, mode: v.replace(/[^0-7]/g, "").slice(0, 4), err: "" })} placeholder={cm.dir ? "755" : "644"} autoFocus />
        </Field>}
        {!cm.rec && <div style={{ display: "flex", gap: 6, flexWrap: "wrap" }}>{(cm.dir ? DIR_PRESETS : FILE_PRESETS).map((p) => <Btn key={p} onClick={() => setCm({ ...cm, mode: p, err: "" })}>{p}</Btn>)}</div>}
        {cm.dir && <label style={{ display: "flex", gap: 8, alignItems: "center" }}><input type="checkbox" checked={cm.rec} onChange={(e) => setCm({ ...cm, rec: e.target.checked, err: "" })} /> Klasörün altındaki her şeye uygula</label>}
        {cm.rec && <>
          <Field label="Dosyalara"><Txt v={cm.fmode} set={(v) => setCm({ ...cm, fmode: v.replace(/[^0-7]/g, "").slice(0, 4), err: "" })} placeholder="644" /></Field>
          <Field label="Klasörlere"><Txt v={cm.dmode} set={(v) => setCm({ ...cm, dmode: v.replace(/[^0-7]/g, "").slice(0, 4), err: "" })} placeholder="755" /></Field>
        </>}
        <Note>644 / 755 çoğu site için uygundur. Herkese yazma izni (…2, …3, …6, …7) ve setuid/setgid bitleri verilemez; sahip dosyada en az okuma+yazma, klasörde okuma+yazma+girme (7) iznine sahip kalmalıdır.</Note>
      </div>
    </Modal>}
  </>;
}
