"use client";
import { useEffect, useState } from "react";

// Yeni site sihirbazı: önce tür kartları, sonra o türe özel form. Bileşenler ve api, page.js'ten gelir.
const TYPES = [
  { id: "wordpress", title: "WordPress", desc: "Hazır kurulu WordPress: PHP sürümünü, WordPress sürümünü, dili ve yönetici hesabını siz seçersiniz." },
  { id: "nextjs", title: "Next.js", desc: "Git deposundan derlenir ve yayınlanır. Her yeni push'ta otomatik yayın için webhook açılabilir." },
  { id: "static", title: "Statik site", desc: "HTML/CSS/JS dosyalarınızı yükleyin; PHP ve veritabanı gerekmez. Dosyalar bölümü ya da SFTP ile yönetirsiniz." },
  { id: "node", title: "Node.js", desc: "Herhangi bir Node uygulaması. Git deposundan kurulur, kendi portunda çalışır, otomatik yeniden başlar." },
];

const genPass = () => {
  const c = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789-_";
  const b = new Uint32Array(20); crypto.getRandomValues(b);
  return Array.from(b, (n) => c[n % c.length]).join("");
};

export default function NewSite({ ui, api, parseEnv, kinds, busy, onRun, onCancel, onDone }) {
  const { Card, PageHeader, Btn, Note, Txt, Field, Pill } = ui;
  const [kind, setKind] = useState(null);
  const [opt, setOpt] = useState(null);
  const [f, setF] = useState({ domain: "", title: "", email: "", admin_user: "yonetici", admin_password: "", show: false, php: "", wp: "", locale: "tr_TR", repo: "", branch: "main", env: "" });
  const set = (k, v) => setF((x) => ({ ...x, [k]: v }));
  useEffect(() => { api("/wizard/options").then((o) => { setOpt(o); setF((x) => ({ ...x, php: o.php_default || (o.php && o.php[0]) || "" })); }).catch(() => setOpt({ php: [], wp: [], locales: [] })); }, []); // eslint-disable-line react-hooks/exhaustive-deps
  const isWP = kind === "wordpress", isApp = kind === "nextjs" || kind === "node";
  const domOK = /^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$/i.test(f.domain.trim());
  const ready = kind && domOK && (!isWP || (/^\S+@\S+\.\S+$/.test(f.email) && f.admin_user.trim().length >= 3 && (f.admin_password === "" || f.admin_password.length >= 10))) && (!isApp || f.repo.trim().startsWith("https://"));

  const create = () => onRun("Site kuruluyor… (WordPress için 1-5 dk sürebilir, sayfayı kapatmayın)", async () => {
    const body = { domain: f.domain.trim().toLowerCase(), kind };
    if (isWP) Object.assign(body, { admin_email: f.email.trim(), title: f.title.trim(), admin_user: f.admin_user.trim(), admin_password: f.admin_password, php_version: f.php, wp_version: f.wp, locale: f.locale });
    if (isApp) Object.assign(body, { repo_url: f.repo.trim(), branch: f.branch, env: parseEnv(f.env) });
    const r = await api("/sites", "POST", body);
    onDone(r, { generated: isWP && f.admin_password === "" });
  });

  const typeCard = (t) => (
    <button key={t.id} type="button" onClick={() => setKind(t.id)} aria-pressed={kind === t.id}
      className="ig-card" style={{ textAlign: "left", cursor: "pointer", padding: 16, border: kind === t.id ? "2px solid var(--ig-accent, #111)" : undefined, background: "var(--ig-surface, #fff)" }}>
      <div className="ig-strong" style={{ fontSize: 16, marginBottom: 6 }}>{t.title}</div>
      <Note>{t.desc}</Note>
    </button>
  );

  return <>
    <PageHeader title="Yeni site" sub="Önce türü seçin, sonra ayarları doldurun." actions={<Btn onClick={onCancel}>Vazgeç</Btn>} />
    <Card title="1. Tür"><div className="bk-form">{TYPES.filter((t) => !kinds || kinds.includes(t.id)).map(typeCard)}</div></Card>
    {kind && <Card title={"2. " + TYPES.find((t) => t.id === kind).title + " ayarları"}>
      <div className="bk-stack">
        <Field label="Alan adı"><Txt v={f.domain} set={(v) => set("domain", v)} placeholder="ornek.com" /></Field>
        <Note>Alan adının A kaydı bu sunucunun IP adresine yönlenmiş olmalı; SSL sertifikası otomatik alınır.</Note>
        {isWP && <>
          <Field label="Site başlığı"><Txt v={f.title} set={(v) => set("title", v)} placeholder="Boş bırakırsanız alan adı kullanılır" /></Field>
          <div className="bk-form">
            <Field label="PHP sürümü"><select className="ig-field" value={f.php} onChange={(e) => set("php", e.target.value)}>
              {(opt?.php || []).map((v) => <option key={v} value={v}>PHP {v}{v === opt.php_default ? " (varsayılan)" : ""}</option>)}
              {(!opt || opt.php.length === 0) && <option value="">Sunucu varsayılanı</option>}</select></Field>
            <Field label="WordPress sürümü"><select className="ig-field" value={f.wp} onChange={(e) => set("wp", e.target.value)}>
              <option value="">En son sürüm</option>{(opt?.wp || []).map((v) => <option key={v} value={v}>{v}</option>)}</select></Field>
            <Field label="Site dili"><select className="ig-field" value={f.locale} onChange={(e) => set("locale", e.target.value)}>
              {(opt?.locales || [{ code: "tr_TR", name: "Türkçe" }]).map((l) => <option key={l.code} value={l.code}>{l.name}</option>)}</select></Field>
          </div>
          {opt && opt.php.length < 2 && <Note>Bu sunucuda yalnızca bir PHP sürümü kurulu. Başka sürümler için sunucuya php-fpm paketini kurun (örn. <code>apt install php8.2-fpm php8.2-mysql php8.2-curl php8.2-mbstring php8.2-xml php8.2-gd</code>); kurulunca burada görünür.</Note>}
          <span className="ig-strong">Yönetici hesabı</span>
          <div className="bk-form">
            <Field label="Kullanıcı adı"><Txt v={f.admin_user} set={(v) => set("admin_user", v)} /></Field>
            <Field label="E-posta"><Txt v={f.email} set={(v) => set("email", v)} type="email" placeholder="siz@ornek.com" /></Field>
          </div>
          <Field label="Parola (en az 10 karakter; boş bırakırsanız otomatik üretilir)">
            <div style={{ display: "flex", gap: 8 }}><div style={{ flex: 1 }}><Txt v={f.admin_password} set={(v) => set("admin_password", v)} type={f.show ? "text" : "password"} autoComplete="new-password" /></div>
              <Btn onClick={() => setF((x) => ({ ...x, admin_password: genPass(), show: true }))}>Oluştur</Btn>
              <Btn onClick={() => set("show", !f.show)}>{f.show ? "Gizle" : "Göster"}</Btn></div></Field>
        </>}
        {isApp && <>
          <Field label="Git deposu (https)"><Txt v={f.repo} set={(v) => set("repo", v)} placeholder="https://github.com/kullanici/proje" /></Field>
          <Field label="Dal"><Txt v={f.branch} set={(v) => set("branch", v)} /></Field>
          <Field label="Ortam değişkenleri (isteğe bağlı, satır başına ANAHTAR=değer)"><textarea className="ig-field" rows={4} value={f.env} onChange={(e) => set("env", e.target.value)} /></Field>
        </>}
        <div style={{ display: "flex", gap: 8 }}><Btn kind="primary" disabled={!!busy || !ready} onClick={create}>Siteyi kur</Btn><Btn onClick={onCancel}>Vazgeç</Btn></div>
      </div>
    </Card>}
  </>;
}
