"use client";
import { useEffect, useState } from "react";
import { IconBadge, FieldRow, Icons as I } from "../components/ingot/shell/kit";
import "./workflows.css";

const TYPES = [
  { id: "wordpress", title: "WordPress", desc: "Blog, kurumsal site veya mağaza. WordPress ve veritabanı birlikte kurulur.", icon: I.Layers, tone: "blue", tag: "İçerik yönetimi" },
  { id: "nextjs", title: "Next.js", desc: "Git deponuzdaki Next.js uygulamasını derleyip yayınlayın.", icon: I.Bolt, tone: "violet", tag: "Web uygulaması" },
  { id: "static", title: "Statik site", desc: "HTML, CSS ve JavaScript dosyalarınızı yayınlayın.", icon: I.Globe, tone: "cyan", tag: "HTML / CSS / JS" },
  { id: "node", title: "Node.js", desc: "Node.js uygulamanız için yönetilen bir çalışma ortamı.", icon: I.Package, tone: "green", tag: "Sunucu uygulaması" },
];
const STEPS = [["Site türü", "Ne oluşturacağız?"], ["Yapılandırma", "Alan adı ve uygulama"], ["Kontrol ve kurulum", "Ayarları son kez gözden geçirin"]];
const genPass = () => { const c = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789-_"; const b = new Uint32Array(20); crypto.getRandomValues(b); return Array.from(b, (n) => c[n % c.length]).join(""); };

export default function NewSite({ ui, api, parseEnv, kinds, busy, onRun, onCancel, onDone }) {
  const { Card, PageHeader, Btn, Pill, Field, Txt } = ui;
  const [step, setStep] = useState(0);
  const [kind, setKind] = useState(null);
  const [opt, setOpt] = useState(null);
  const [optionsError, setOptionsError] = useState(false);
  const [touched, setTouched] = useState({});
  const [submitting, setSubmitting] = useState(false);
  const [f, setF] = useState({ domain: "", title: "", email: "", admin_user: "yonetici", admin_password: "", show: false, php: "", wp: "", locale: "tr_TR", repo: "", branch: "main", env: "" });
  const set = (k, v) => setF((x) => ({ ...x, [k]: v }));
  useEffect(() => { let live = true; api("/wizard/options").then((o) => { if (!live) return; setOpt(o); setF((x) => ({ ...x, php: o.php_default || o.php?.[0] || "" })); }).catch(() => { if (live) { setOptionsError(true); setOpt({ php: [], wp: [], locales: [] }); } }); return () => { live = false; }; }, []); // eslint-disable-line react-hooks/exhaustive-deps
  const isWP = kind === "wordpress", isApp = kind === "nextjs" || kind === "node";
  const selected = TYPES.find((t) => t.id === kind);
  const errors = {
    domain: /^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$/i.test(f.domain.trim()) ? "" : "Geçerli bir alan adı girin. Örnek: ornek.com",
    email: !isWP || /^\S+@\S+\.\S+$/.test(f.email.trim()) ? "" : "Geçerli bir e-posta adresi girin.",
    admin_user: !isWP || f.admin_user.trim().length >= 3 ? "" : "Kullanıcı adı en az 3 karakter olmalı.",
    admin_password: !isWP || !f.admin_password || f.admin_password.length >= 10 ? "" : "Parola en az 10 karakter olmalı.",
    repo: !isApp || f.repo.trim().startsWith("https://") ? "" : "HTTPS ile başlayan bir Git depo adresi girin.",
  };
  const ready = kind && !Object.values(errors).some(Boolean);
  const working = !!busy || submitting;
  const next = () => { if (step === 0 && kind) setStep(1); else if (step === 1) { setTouched(Object.fromEntries(Object.keys(errors).map((k) => [k, true]))); if (ready) setStep(2); } };
  const create = async () => {
    if (!ready || working) return;
    setSubmitting(true);
    try { await onRun("Site kuruluyor… (WordPress için 1-5 dk sürebilir, sayfayı kapatmayın)", async () => {
      const body = { domain: f.domain.trim().toLowerCase(), kind };
      if (isWP) Object.assign(body, { admin_email: f.email.trim(), title: f.title.trim(), admin_user: f.admin_user.trim(), admin_password: f.admin_password, php_version: f.php, wp_version: f.wp, locale: f.locale });
      if (isApp) Object.assign(body, { repo_url: f.repo.trim(), branch: f.branch, env: parseEnv(f.env) });
      const r = await api("/sites", "POST", body); onDone(r, { generated: isWP && f.admin_password === "" });
    }); } finally { setSubmitting(false); }
  };
  const input = (key, label, props = {}, hint) => <Field label={label} hint={hint} error={touched[key] && errors[key]}><Txt v={f[key]} set={(v) => set(key, v)} onBlur={() => setTouched((t) => ({ ...t, [key]: true }))} aria-invalid={!!(touched[key] && errors[key])} disabled={working} {...props} /></Field>;
  const footer = <div className="bk-wizard-footer"><Btn disabled={working} onClick={step === 0 ? onCancel : () => setStep(step - 1)}>{step === 0 ? "Vazgeç" : "Geri"}</Btn><div>{step < 2 ? <Btn kind="primary" icon={I.ChevronRight} disabled={working || (step === 0 && !kind)} onClick={next}>Devam et</Btn> : <Btn kind="primary" icon={working ? I.Refresh : I.Plus} disabled={working || !ready} onClick={create}>{working ? "Kurulum sürüyor…" : "Siteyi kur"}</Btn>}</div></div>;
  return <>
    <PageHeader title="Yeni site oluştur" sub="Site türünü seçin, ayarlarınızı tamamlayın ve yayınlamaya başlayın." actions={<Btn disabled={working} onClick={onCancel}>Vazgeç</Btn>} />
    <ol className="bk-stepper" aria-label="Site kurulum adımları">{STEPS.map(([label, desc], i) => <li key={label} data-state={step === i ? "current" : i < step ? "done" : "next"} aria-current={step === i ? "step" : undefined}><button type="button" disabled={i >= step || working} onClick={() => setStep(i)}><span className="bk-step-number">{i < step ? <I.Check size={16} /> : i + 1}</span><span><strong>{label}</strong><small>{desc}</small></span></button>{i < 2 && <I.ChevronRight size={17} />}</li>)}</ol>
    <div className="bk-workflow-layout"><div className="bk-workflow-main">
      {step === 0 && <Card title="Nasıl bir site oluşturmak istiyorsunuz?" sub="Seçiminize göre yalnızca ihtiyacınız olan ayarları göstereceğiz." icon={I.LayoutGrid} tone="orange"><div className="bk-type-grid" role="group" aria-label="Site türü">{TYPES.filter((t) => !kinds || kinds.includes(t.id)).map((t) => <button key={t.id} type="button" className="bk-type-card" data-accent={t.tone} aria-pressed={kind === t.id} onClick={() => setKind(t.id)}><div className="bk-type-top"><IconBadge icon={t.icon} tone={t.tone} size="lg" /><span className="bk-radio-mark">{kind === t.id && <I.Check size={12} />}</span></div><strong>{t.title}</strong><p>{t.desc}</p><span className="bk-type-tag">{t.tag}</span></button>)}</div>{footer}</Card>}
      {step === 1 && <>
        <Card title="Site bilgileri" sub="Sitenizin internetteki adresini tanımlayın." icon={I.Globe} tone="cyan"><div className="bk-stack">{input("domain", "Alan adı", { placeholder: "ornek.com", autoCapitalize: "none", autoCorrect: "off", spellCheck: false }, "https:// veya www yazmadan alan adını girin.")}{isWP && input("title", "Site başlığı", { placeholder: "Örneğin: İşletmem" }, "İsteğe bağlı. Boş bırakırsanız alan adı kullanılır.")}<div className="bk-info-note"><I.Certificate size={18} /><span>Alan adınızı bu sunucuya yönlendirdiğinizde SSL sertifikası otomatik alınır.</span></div></div></Card>
        {isWP && <><Card title="WordPress yapılandırması" icon={I.Layers} tone="blue"><div className="bk-form"><Field label="PHP sürümü"><select className="ig-field" value={f.php} disabled={working} onChange={(e) => set("php", e.target.value)}>{(opt?.php || []).map((v) => <option key={v} value={v}>PHP {v}{v === opt.php_default ? " (varsayılan)" : ""}</option>)}{!opt?.php?.length && <option value="">Sunucu varsayılanı</option>}</select></Field><Field label="WordPress sürümü"><select className="ig-field" value={f.wp} disabled={working} onChange={(e) => set("wp", e.target.value)}><option value="">En son sürüm</option>{(opt?.wp || []).map((v) => <option key={v} value={v}>{v}</option>)}</select></Field><Field label="Site dili"><select className="ig-field" value={f.locale} disabled={working} onChange={(e) => set("locale", e.target.value)}>{(opt?.locales?.length ? opt.locales : [{ code: "tr_TR", name: "Türkçe" }]).map((l) => <option key={l.code} value={l.code}>{l.name}</option>)}</select></Field></div>{optionsError && <div className="bk-info-note"><I.Server size={17} /><span>Sürüm seçenekleri alınamadı. Sunucu varsayılanları kullanılacak.</span></div>}</Card>
        <Card title="WordPress yönetici hesabı" sub="Bu hesap, oluşturduğunuz WordPress sitesine giriş yapmak içindir." icon={I.Users} tone="violet"><div className="bk-stack"><div className="bk-form">{input("admin_user", "Kullanıcı adı", { autoComplete: "off" })}{input("email", "E-posta", { type: "email", placeholder: "siz@ornek.com", autoComplete: "email" })}</div><Field label="Yönetici parolası" hint="En az 10 karakter. Boş bırakırsanız güçlü bir parola otomatik üretilir." error={touched.admin_password && errors.admin_password}><div className="bk-password-row"><Txt v={f.admin_password} set={(v) => set("admin_password", v)} type={f.show ? "text" : "password"} disabled={working} autoComplete="new-password" aria-invalid={!!(touched.admin_password && errors.admin_password)} onBlur={() => setTouched((v) => ({ ...v, admin_password: true }))} /><Btn disabled={working} onClick={() => setF((x) => ({ ...x, admin_password: genPass(), show: false }))}>Oluştur</Btn><button type="button" className="ig-icon-btn" aria-label={f.show ? "Parolayı gizle" : "Parolayı göster"} disabled={working} onClick={() => set("show", !f.show)}><I.Eye size={17} /></button></div></Field></div></Card></>}
        {isApp && <Card title="Git bağlantısı" sub="Uygulamanın kaynak kodunu ve çalışma ayarlarını tanımlayın." icon={I.Route} tone="violet"><div className="bk-stack">{input("repo", "Git deposu (HTTPS)", { placeholder: "https://github.com/kullanici/proje", type: "url", spellCheck: false })}{input("branch", "Dal", { placeholder: "main" })}<Field label="Ortam değişkenleri" hint="İsteğe bağlı. Her satıra ANAHTAR=değer biçiminde bir değişken yazın."><textarea className="ig-field bk-code-input" rows={5} value={f.env} disabled={working} spellCheck={false} onChange={(e) => set("env", e.target.value)} placeholder="NODE_ENV=production" /></Field></div></Card>}
        {!isWP && !isApp && <Card title="Yayınlamaya hazır" icon={I.Folder} tone="blue"><div className="bk-info-note"><I.Folder size={19} /><span>Site oluşturulduktan sonra Dosya yöneticisi veya SFTP ile dosyalarınızı yükleyebilirsiniz.</span></div></Card>}
        {footer}
      </>}
      {step === 2 && <Card title="Kurulum öncesi son kontrol" sub="Her şey doğruysa sitenizi oluşturmaya başlayabilirsiniz." icon={I.Check} tone="green"><div className="bk-review-domain"><IconBadge icon={selected.icon} tone={selected.tone} size="lg" /><div><strong data-no-i18n>{f.domain.trim().toLowerCase()}</strong><Pill>{selected.title}</Pill></div></div><FieldRow label="Site türü" value={selected.title} />{isWP && <><FieldRow label="Site başlığı" value={f.title.trim() || f.domain.trim()} /><FieldRow label="PHP sürümü" value={f.php ? `PHP ${f.php}` : "Sunucu varsayılanı"} /><FieldRow label="WordPress sürümü" value={f.wp || "En son sürüm"} /><FieldRow label="Site dili" value={(opt?.locales || []).find((l) => l.code === f.locale)?.name || f.locale} /><FieldRow label="Yönetici" value={f.admin_user} /><FieldRow label="E-posta" value={f.email} /><FieldRow label="Parola" value={f.admin_password ? "Belirlendi" : "Otomatik üretilecek"} /></>}{isApp && <><FieldRow label="Git deposu" value={f.repo} /><FieldRow label="Dal" value={f.branch || "main"} /><FieldRow label="Ortam değişkenleri" value={String(Object.keys(parseEnv(f.env)).length)} /></>}<div className="bk-info-note"><I.Lock size={18} /><span>Üretilen giriş bilgileri kurulum tamamlandığında yalnızca bir kez gösterilir.</span></div>{working && <div className="bk-banner" data-tone="info" role="status"><I.Refresh size={18} />Kurulum sürüyor. Bu işlem birkaç dakika sürebilir.</div>}{footer}</Card>}
    </div><aside className="bk-workflow-aside"><Card title="Kurulum özeti" icon={I.FileText} tone="orange"><div className="bk-wizard-summary"><span>Site türü</span><strong>{selected?.title || "Henüz seçilmedi"}</strong><span>Alan adı</span><strong data-no-i18n>{f.domain.trim() || "—"}</strong>{isWP && <><span>PHP sürümü</span><strong>{f.php ? `PHP ${f.php}` : "Sunucu varsayılanı"}</strong></>}</div><div className="bk-summary-check"><I.Certificate size={16} /><span>Otomatik SSL</span></div><div className="bk-summary-check"><I.Lock size={16} /><span>Siteye özel erişim</span></div>{isWP && <div className="bk-summary-check"><I.Database size={16} /><span>WordPress veritabanı</span></div>}</Card><div className="bk-workflow-tip"><I.Support size={19} /><div><strong>Sonradan değiştirebilirsiniz</strong><p>Site ayarlarınızı kurulumdan sonra site yönetim ekranından düzenleyebilirsiniz.</p></div></div></aside></div>
  </>;
}
