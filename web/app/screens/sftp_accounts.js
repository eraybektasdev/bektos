"use client";
import { StatCard, EmptyState } from "../../components/ingot/shell/kit";
import { useCallback, useEffect, useRef, useState } from "react";
import { Modal } from "../../components/ingot/shell/kit";
import { confirmDialog, promptDialog } from "../dialogs";
import { fmtKB } from "./shared";

// Site başına çoklu SFTP hesabı (bkz. docs/sftp.md): her hesap sitenin tek bir klasörüne kilitlidir (chroot),
// kendi parolası ve/veya SSH anahtarı vardır, salt okunur olabilir ve kotası olabilir. Ana SFTP girişi (SFTP ve Git dağıtımı ekranı) aynen durur.
// API: GET|POST /sites/{id}/sftp/accounts, PUT|DELETE .../accounts/{name}?confirm=<ad>, POST .../accounts/{name}/password,
//      POST|DELETE .../accounts/{name}/key. Yazma işlemleri yalnız tarayıcı oturumuyla yapılır; parola yanıtta bir kez görünür.

let pendingSite = null;
export const openSftpAccountsFor = (id) => { pendingSite = Number(id); };

const KINDS = ["wordpress", "static", "nextjs", "node"];
const NAME_RE = /^[a-z][a-z0-9]{1,11}$/;
const DIR_SEG = /^[A-Za-z0-9][A-Za-z0-9._-]*$/;
const KEY_RE = /^(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(256|384|521)|sk-ssh-ed25519@openssh\.com|sk-ecdsa-sha2-nistp256@openssh\.com) [A-Za-z0-9+/=]+( .*)?$/;

// İstemci ön denetimi (sunucudaki sites.ValidateSFTP* ile aynı kurallar; asıl doğrulama sunucuda ve ajanda).
export const nameError = (n) => (NAME_RE.test(n) ? "" : "Hesap adı 2-12 karakter olmalı: küçük harf ve rakam, harfle başlar (örn. deploy, tasarimci).");
export const dirError = (d) => {
  if (!d || d.length > 200 || d.startsWith("/") || /[\\\r\n]/.test(d)) return "Klasör, site klasörüne göre göreli olmalı (örn. public ya da public/wp-content/uploads).";
  for (const s of d.split("/")) if (s === ".." || !DIR_SEG.test(s)) return "Klasör yolunda geçersiz bölüm: " + (s || "(boş)") + " (gizli klasörler ve özel karakterler kullanılamaz).";
  return "";
};
export const keyError = (k) => (KEY_RE.test(k.trim().split("\n")[0].trim()) && !k.trim().includes("\n") ? "" : "Tek satırlık bir SSH genel anahtarı yapıştırın (ssh-ed25519 AAAA… ya da ssh-rsa AAAA…).");
export const quotaError = (q) => (q === "" || (/^\d+$/.test(q) && Number(q) <= 1048576) ? "" : "Kota MB cinsinden bir sayı olmalı (boş ya da 0: sınırsız).");

export default function SftpAccounts({ ui, me, api, sites, h }) {
  const { PageHeader, Btn, Note, Pill, Field, Txt, Switch } = ui;
  const canWrite = me.role !== "viewer";
  const list = sites.filter((s) => KINDS.includes(s.kind));
  const [sid, setSid] = useState(() => (pendingSite && list.some((s) => s.id === pendingSite) ? pendingSite : list[0]?.id || 0));
  const [data, setData] = useState(null); // GET .../sftp/accounts
  const [loadErr, setLoadErr] = useState("");
  const [msg, setMsg] = useState(null);
  const [busy, setBusy] = useState(false);
  const [form, setForm] = useState(null); // ekleme / düzenleme penceresi
  const [key, setKey] = useState(null); // { name, text, err }
  const [secret, setSecret] = useState(null); // { user, password } (tek seferlik)
  const alive = useRef(true);
  const gen = useRef(0);
  useEffect(() => { alive.current = true; pendingSite = null; return () => { alive.current = false; }; }, []);
  useEffect(() => { if (list.length && !list.some((s) => s.id === sid)) setSid(list[0].id); }, [list.length, sid]); // eslint-disable-line react-hooks/exhaustive-deps
  const site = list.find((s) => s.id === sid);
  const suspended = site?.status === "suspended";
  const base = "/sites/" + sid + "/sftp/accounts";

  const load = useCallback(async () => {
    if (!sid) return;
    const my = ++gen.current;
    setData(null); setLoadErr("");
    try { const r = await api("/sites/" + sid + "/sftp/accounts"); if (alive.current && gen.current === my) setData(r); }
    catch (e) { if (alive.current && gen.current === my) setLoadErr(e.message || "hata"); }
  }, [api, sid]);
  useEffect(() => { setForm(null); setKey(null); setSecret(null); setMsg(null); load(); }, [sid]); // eslint-disable-line react-hooks/exhaustive-deps

  const act = async (fn) => { setBusy(true); setMsg(null); try { await fn(); } catch (e) { if (alive.current) setMsg({ tone: "neg", text: e.message || "hata" }); } finally { if (alive.current) setBusy(false); } };
  const ok = (text) => setMsg({ tone: "pos", text });
  const accs = data?.accounts || [];
  const host = typeof window !== "undefined" ? window.location.hostname : "";

  const openAdd = () => setForm({ add: true, name: "", dir: data?.dirs?.includes("public") ? "public" : "", auth: "password", key: "", ro: false, quota: "", err: "" });
  const openEdit = (a) => setForm({ add: false, name: a.name, dir: a.dir, ro: a.read_only, quota: a.quota_mb ? String(a.quota_mb) : "", err: "" });
  const save = () => {
    const f = form;
    const bad = (f.add && nameError(f.name)) || dirError(f.dir) || quotaError(f.quota) || (f.add && f.auth !== "password" && keyError(f.key));
    if (bad) { setForm({ ...f, err: bad }); return; }
    const quota = f.quota === "" ? 0 : Number(f.quota);
    act(async () => {
      try {
        if (f.add) {
          const r = await api(base, "POST", { name: f.name, dir: f.dir, auth: f.auth, key: f.auth === "password" ? "" : f.key.trim(), read_only: f.ro, quota_mb: quota });
          setForm(null);
          if (r.password) setSecret({ user: r.account?.user || "", password: r.password });
          ok(f.name + " hesabı oluşturuldu.");
        } else {
          await api(base + "/" + f.name, "PUT", { dir: f.dir, read_only: f.ro, quota_mb: quota });
          setForm(null);
          ok(f.name + " hesabı güncellendi.");
        }
        await load();
      } catch (e) { setForm((x) => x && { ...x, err: e.message || "hata" }); }
    });
  };
  const resetPw = async (a) => {
    if (!(await confirmDialog(a.user + " hesabının parolası yenilensin mi?\nEski parola hemen geçersiz olur; açık oturumlar kapanır.", { title: "Parolayı yenile", okLabel: "Yenile" }))) return;
    act(async () => { const r = await api(base + "/" + a.name + "/password", "POST", {}); setSecret({ user: a.user, password: r.password }); await load(); });
  };
  const saveKey = () => {
    const bad = keyError(key.text);
    if (bad) { setKey({ ...key, err: bad }); return; }
    act(async () => {
      try { await api(base + "/" + key.name + "/key", "POST", { key: key.text.trim() }); ok("Anahtar kaydedildi: " + key.name); setKey(null); await load(); }
      catch (e) { setKey((x) => x && { ...x, err: e.message || "hata" }); }
    });
  };
  const clearKey = async (a) => {
    if (!(await confirmDialog(a.user + " hesabının SSH anahtarı silinsin mi?" + (a.has_password ? "" : "\nHesabın parolası yok; anahtar silinince giriş yapılamaz."), { title: "Anahtarı sil", danger: true, okLabel: "Anahtarı sil" }))) return;
    act(async () => { await api(base + "/" + a.name + "/key", "DELETE"); ok("Anahtar silindi."); await load(); });
  };
  const del = async (a) => {
    const typed = await promptDialog(a.user + " hesabı silinecek: parola ve anahtar geçersiz olur, açık oturumlar kapanır. Sitenin dosyalarına dokunulmaz.\nOnaylamak için hesap adını yazın:", { title: "SFTP hesabını sil", label: a.name, expect: a.name, okLabel: "Sil" });
    if (typed === null) return;
    act(async () => { await api(base + "/" + a.name + "?confirm=" + encodeURIComponent(typed), "DELETE"); ok(a.name + " hesabı silindi."); await load(); });
  };
  const copy = async (text) => { try { await navigator.clipboard.writeText(text); ok("Panoya kopyalandı."); } catch { setMsg({ tone: "warn", text: "Kopyalanamadı; değeri elle seçip kopyalayın." }); } };

  return <>
    <PageHeader title="SFTP hesapları" sub="Sitenin yalnızca bir klasörüne kilitli, kendi parolası ya da anahtarı olan, isterse salt okunur ve kotalı ek SFTP hesapları." />
    {list.length === 0 ? <div className="ig-card"><EmptyState title="SFTP hesabı açılabilecek site yok" description="İlgili siteleri oluşturduğunuzda bu bölümden yönetebilirsiniz." site /></div> : <div className="bk-stack">
      <div style={{ display: "flex", gap: 12, alignItems: "flex-end", flexWrap: "wrap" }}>
        <Field label="Site"><select className="ig-field" value={sid} onChange={(e) => setSid(Number(e.target.value))}>
          {list.map((s) => <option key={s.id} value={s.id}>{s.domain}{s.status === "suspended" ? " (askıda)" : ""}</option>)}</select></Field>
        <Btn disabled={busy || data === null} onClick={load}>Yenile</Btn>
        {canWrite && <Btn kind="primary" disabled={busy || suspended || !data || !data.ssh_installed || accs.length >= (data?.max || 10)} onClick={openAdd}>Hesap ekle</Btn>}
      </div>
      {msg && <div className="bk-banner" data-tone={msg.tone}><span>{msg.text}</span><button className="ig-ghost" onClick={() => setMsg(null)}>Kapat</button></div>}
      {suspended && <div className="bk-banner" data-tone="warn"><span>Site askıda: hesaplar giriş yapamaz. Hesap eklemek ve değiştirmek için siteyi geri açın; kapatmak ve silmek serbest.</span><button className="ig-ghost" onClick={() => h.open(site)}>Site sayfası</button></div>}
      {site && (site.kind === "nextjs" || site.kind === "node") && <Note>Node.js / Next.js sitelerinde “current” kısayolu seçilemez: hesap belirli bir sürüm klasörüne (releases/…) kilitlenir ve yeni bir dağıtımdan sonra eski sürümü görmeye devam eder; sürekli erişim için WordPress ya da statik site kullanın.</Note>}
      {!canWrite && <Note>İzleyici rolü hesapları görebilir; değiştiremez.</Note>}
      {loadErr && <div className="bk-banner" data-tone="neg"><span>{loadErr}</span><button className="ig-ghost" onClick={load}>Yeniden dene</button></div>}
      {data === null && !loadErr && <Note>Okunuyor…</Note>}
      {data && !data.ssh_installed && <div className="bk-banner" data-tone="warn"><span>Sunucuda SSH (openssh-server) kurulu değil; hesaplar kullanılamaz. Sunucuda “apt install openssh-server” çalıştırın.</span></div>}
      {data && data.ssh_installed && accs.length === 0 && !loadErr && <Note>Bu sitede ek SFTP hesabı yok. “Hesap ekle” ile bir klasöre kilitli hesap açın (örn. tasarımcı için yalnızca public/wp-content/themes).</Note>}
      {accs.map((a) => <div className="ig-card" key={a.name} style={{ padding: 16 }}>
        <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}>
          <span className="ig-strong">{a.name}</span>
          <code style={{ wordBreak: "break-all" }}>{a.user}</code>
          <Pill>{"/" + a.dir}</Pill>
          {a.read_only && <Pill tone="warn">salt okunur</Pill>}
          {a.has_password && <Pill>parola</Pill>}
          {a.has_key && <Pill>anahtar</Pill>}
          {!a.has_password && !a.has_key && <Pill tone="neg">giriş yöntemi yok</Pill>}
          {!a.mounted && <Pill tone="neg">klasör bağlı değil</Pill>}
          {a.over_quota && <Pill tone="neg">kota doldu: yazma kapalı</Pill>}
        </div>
        <div className="ig-muted" style={{ fontSize: 13, marginTop: 6 }}>
          {a.quota_mb ? "Kota " + fmtKB(a.quota_mb * 1024) + (a.used_kb >= 0 ? " · kullanılan " + fmtKB(a.used_kb) : " · kullanım ölçülemedi") : "Kota yok (sınırsız)"}
          {a.created ? " · oluşturuldu " + a.created : ""}
        </div>
        {canWrite && <div style={{ display: "flex", gap: 8, flexWrap: "wrap", marginTop: 10 }}>
          <Btn disabled={busy || suspended} onClick={() => openEdit(a)}>Düzenle</Btn>
          <Btn disabled={busy || suspended} onClick={() => resetPw(a)}>{a.has_password ? "Parolayı yenile" : "Parola oluştur"}</Btn>
          <Btn disabled={busy || suspended} onClick={() => setKey({ name: a.name, text: "", err: "" })}>{a.has_key ? "Anahtarı değiştir" : "Anahtar ekle"}</Btn>
          {a.has_key && <Btn disabled={busy} onClick={() => clearKey(a)}>Anahtarı sil</Btn>}
          <Btn kind="danger" disabled={busy} onClick={() => del(a)}>Sil</Btn>
        </div>}
      </div>)}
      {data && data.ssh_installed && <Note>Bağlantı: sunucu {host} · port {data.port} · kullanıcı adı olarak tablodaki oturum adını (örn. {accs[0]?.user || "<site>_<ad>"}) yazın. Hesap yalnızca kendi klasörünü görür; kota sınırı birkaç dakikada bir denetlenir, aşılırsa yazma kapanır, silmek serbest kalır. Hesaplar sitenin sistem kullanıcısı olarak yazar; dosya sahipliği buna göre görünür.</Note>}
    </div>}

    {form && <Modal title={form.add ? "SFTP hesabı ekle" : "SFTP hesabını düzenle: " + form.name} onClose={() => setForm(null)} footer={<><Btn onClick={() => setForm(null)}>Vazgeç</Btn><Btn kind="primary" disabled={busy} onClick={save}>{form.add ? "Oluştur" : "Kaydet"}</Btn></>}>
      <div className="bk-stack">
        {form.err && <div className="bk-banner" data-tone="neg"><span>{form.err}</span></div>}
        {form.add && <Field label="Hesap adı"><Txt v={form.name} set={(v) => setForm({ ...form, name: v.toLowerCase(), err: "" })} placeholder="deploy" autoFocus /></Field>}
        <Field label="Kilitlenecek klasör (site klasörüne göre)">
          <Txt v={form.dir} set={(v) => setForm({ ...form, dir: v, err: "" })} placeholder="public" list="sftpx-dirs" />
          <datalist id="sftpx-dirs">{(data?.dirs || []).map((d) => <option key={d} value={d} />)}</datalist>
        </Field>
        {form.add && <Field label="Giriş yöntemi"><select className="ig-field" value={form.auth} onChange={(e) => setForm({ ...form, auth: e.target.value, err: "" })}>
          <option value="password">Parola (otomatik üretilir, bir kez gösterilir)</option><option value="key">SSH anahtarı</option><option value="both">Parola ve SSH anahtarı</option></select></Field>}
        {form.add && form.auth !== "password" && <Field label="SSH genel anahtarı"><textarea className="ig-field" rows={3} spellCheck={false} value={form.key} onChange={(e) => setForm({ ...form, key: e.target.value, err: "" })} placeholder="ssh-ed25519 AAAA… yorum" style={{ font: "12px ui-monospace,monospace" }} /></Field>}
        <label style={{ display: "flex", gap: 8, alignItems: "center" }}><Switch on={form.ro} onChange={(v) => setForm({ ...form, ro: v })} label="Salt okunur" /> Salt okunur (yalnızca indirebilir)</label>
        <Field label="Kota (MB, boş ya da 0: sınırsız)"><Txt v={form.quota} set={(v) => setForm({ ...form, quota: v.replace(/[^0-9]/g, "").slice(0, 7), err: "" })} placeholder="500" /></Field>
        <Note>Hesap yalnızca bu klasörü ve altını görür; üstüne çıkamaz. Gizli klasörler (.env, .trash) seçilemez. Klasörü sonradan değiştirmek açık oturumları kapatır.</Note>
      </div>
    </Modal>}

    {key && <Modal title={"SSH anahtarı: " + key.name} onClose={() => setKey(null)} footer={<><Btn onClick={() => setKey(null)}>Vazgeç</Btn><Btn kind="primary" disabled={busy} onClick={saveKey}>Kaydet</Btn></>}>
      <div className="bk-stack">
        {key.err && <div className="bk-banner" data-tone="neg"><span>{key.err}</span></div>}
        <Field label="SSH genel anahtarı"><textarea className="ig-field" rows={4} spellCheck={false} value={key.text} onChange={(e) => setKey({ ...key, text: e.target.value, err: "" })} placeholder="ssh-ed25519 AAAA… yorum" style={{ font: "12px ui-monospace,monospace" }} autoFocus /></Field>
        <Note>Yalnızca genel anahtar (.pub) yapıştırın; özel anahtarınızı kimseyle paylaşmayın. Yeni anahtar eskisinin yerine geçer.</Note>
      </div>
    </Modal>}

    {secret && <Modal title="Hesap parolası" onClose={() => setSecret(null)} footer={<Btn kind="primary" onClick={() => setSecret(null)}>Kapat</Btn>}>
      <div className="bk-stack">
        <div className="bk-banner" data-tone="warn"><span>Bu parola yalnızca şimdi gösterilir ve sunucuda düz metin olarak saklanmaz. Kapatmadan önce kopyalayın.</span></div>
        <div><div className="ig-label">Kullanıcı adı</div><div style={{ display: "flex", gap: 8, alignItems: "center" }}><code style={{ flex: 1, wordBreak: "break-all" }}>{secret.user}</code><Btn onClick={() => copy(secret.user)}>Kopyala</Btn></div></div>
        <div><div className="ig-label">Parola</div><div style={{ display: "flex", gap: 8, alignItems: "center" }}><code style={{ flex: 1, wordBreak: "break-all" }}>{secret.password}</code><Btn onClick={() => copy(secret.password)}>Kopyala</Btn></div></div>
        <Note>Sunucu {host} · port {data?.port || 22}</Note>
      </div>
    </Modal>}
  </>;
}
