"use client";
import { useEffect, useState } from "react";
import { Card, IconBadge, Pill, Icons as I } from "../components/ingot/shell/kit";
import { confirmDialog } from "./dialogs";
import "./workflows.css";

const FIELDS = [
  ["memory_limit", "Bellek sınırı", "256M", "PHP işleminin kullanabileceği en fazla bellek."],
  ["max_execution_time", "Çalışma süresi", "120", "Bir isteğin çalışabileceği en uzun süre, saniye."],
  ["max_input_vars", "Girdi değişkeni sınırı", "3000", "Bir istekte işlenebilecek en fazla değişken."],
  ["upload_max_filesize", "Dosya yükleme sınırı", "64M", "Tek bir dosyanın en büyük boyutu."],
  ["post_max_size", "POST boyutu sınırı", "64M", "Form ve dosya yüklemesinin toplam boyutu."],
];
export const phpForm = (d) => ({ version: d.version, ...Object.fromEntries(FIELDS.map(([k]) => [k, d.settings?.[k] == null ? "" : String(d.settings[k])])) });
export function phpFormError(v) {
  for (const k of ["max_execution_time", "max_input_vars"]) if (v[k] && !/^\d+$/.test(v[k].trim())) return "Süre ve değişken sınırı için yalnızca tam sayı girin.";
  const bytes = (s) => { const m = String(s).trim().match(/^(\d+)\s*([KMG])?$/i); return m ? Number(m[1]) * ({ K: 1024, M: 1048576, G: 1073741824 }[m[2]?.toUpperCase()] || 1) : null; };
  const post = bytes(v.post_max_size), upload = bytes(v.upload_max_filesize);
  if (post > 0 && upload > 0 && post < upload) return "POST sınırı, dosya yükleme sınırından küçük olamaz.";
  return "";
}

export function PhpSettingsForm({ ui, data, value, onChange, disabled = false }) {
  const { Field, Txt } = ui;
  const changed = value.version !== data.version;
  const field = ([key, label, placeholder, hint]) => <Field key={key} label={label} hint={<><span>{hint}</span><code>{key}</code><span>Varsayılan: {data.defaults?.[key] ?? "—"}</span></>}><Txt v={value[key] ?? ""} set={(v) => onChange({ ...value, [key]: v })} placeholder={String(data.defaults?.[key] ?? placeholder)} inputMode={key === "max_execution_time" || key === "max_input_vars" ? "numeric" : undefined} disabled={disabled} /></Field>;
  return <div className="bk-stack bk-php-settings">
    <Card title="PHP sürümü" sub="Bu site için kullanılacak kurulu sürümü seçin." icon={I.Hammer} tone="violet" action={<Pill tone="info">Şu an PHP {data.version}</Pill>}>
      <div className="bk-version-grid" role="group" aria-label="PHP sürümü">{(data.installed || []).map((v) => <button type="button" key={v} className="bk-version-choice" aria-pressed={value.version === v} disabled={disabled} onClick={() => onChange({ ...value, version: v })}><span className="bk-version-logo">PHP</span><strong>{v}</strong>{value.version === v ? <I.Check size={17} /> : <span className="bk-radio-mark" />}{v === data.version && <small>Etkin sürüm</small>}</button>)}</div>
      {!data.installed?.length && <p className="ig-card-sub">Kurulu sürüm bilgisi alınamadı.</p>}
      {data.installed?.length === 1 && <p className="ig-card-sub">Başka sürüm kullanmak için önce PHP yöneticisinden yeni bir sürüm kurun.</p>}
      {changed && <div className="bk-banner" data-tone="warn"><I.Refresh size={18} /><span>PHP {data.version} → PHP {value.version}. Uygulamadan önce değişikliği onaylamanız istenir.</span></div>}
    </Card>
    <Card title="Performans ve kaynaklar" sub="Uygulamanın bellek ve çalışma sınırlarını belirleyin." icon={I.Gauge} tone="violet"><div className="bk-form">{FIELDS.slice(0, 3).map(field)}</div></Card>
    <Card title="Dosya yükleme" sub="Form ve dosya boyutlarını birlikte yönetin." icon={I.Folder} tone="blue"><div className="bk-form">{FIELDS.slice(3).map(field)}</div><div className="bk-info-note"><I.FileShield size={18} /><span>POST sınırı, dosya yükleme sınırından küçük olmamalı. Boş bırakılan alanlar PHP varsayılanına döner.</span></div></Card>
    <div className="bk-info-note" data-accent="green"><I.Shield size={18} /><span>Değişiklikten sonra site yanıtı kontrol edilir. Kontrol başarısız olursa önceki yapılandırmaya dönülür.</span></div>
  </div>;
}

export default function SitePhpSettings({ ui, api, site, run, canWrite, onSaved, onBack }) {
  const { Btn, EmptyState } = ui;
  const [data, setData] = useState(null), [value, setValue] = useState(null), [error, setError] = useState(""), [saving, setSaving] = useState(false);
  const load = async () => { setError(""); try { const d = await api("/sites/" + site.id + "/php"); setData(d); setValue(phpForm(d)); } catch (e) { setError(e.message); } };
  useEffect(() => { load(); }, [site.id]); // eslint-disable-line react-hooks/exhaustive-deps
  const dirty = data && value && JSON.stringify(value) !== JSON.stringify(phpForm(data));
  const invalid = value ? phpFormError(value) : "";
  const save = async () => {
    if (!dirty || invalid || !canWrite || saving) return;
    if (value.version !== data.version && !(await confirmDialog("PHP " + data.version + " → " + value.version + " sürümüne geçilsin mi?\nÖnce yapılandırma denenir; site yanıt vermezse kendiliğinden eski sürüme dönülür.", { okLabel: "Sürümü değiştir" }))) return;
    setSaving(true);
    try { await run("PHP ayarları uygulanıyor…", async () => { const settings = {}; FIELDS.forEach(([k]) => { settings[k] = k === "max_execution_time" || k === "max_input_vars" ? Number(value[k]) || 0 : value[k]; }); const d = await api("/sites/" + site.id + "/php", "PUT", { version: value.version, settings }); setData(d); setValue(phpForm(d)); onSaved?.(); }); } finally { setSaving(false); }
  };
  if (!data || !value) return <Card title="PHP ayarları" icon={I.Hammer} tone="violet"><EmptyState icon={I.Hammer} tone="violet" title={error ? "PHP bilgileri alınamadı" : "PHP bilgileri yükleniyor"} description={error || "Sunucudan sürüm ve sınır bilgileri alınıyor."} action={error ? <Btn onClick={load}>Yeniden dene</Btn> : undefined} /></Card>;
  return <div className="bk-workflow-layout"><div className="bk-workflow-main"><PhpSettingsForm ui={ui} data={data} value={value} onChange={setValue} disabled={!canWrite || saving || site.status === "suspended"} />{invalid && <div className="bk-banner" data-tone="neg" role="alert">{invalid}</div>}<div className="bk-settings-savebar"><span>{dirty ? "Kaydedilmemiş değişiklikler var" : "Ayarlar güncel"}</span><Btn disabled={saving} onClick={onBack}>Geri</Btn>{canWrite && <Btn kind="primary" disabled={!dirty || !!invalid || saving || site.status === "suspended"} onClick={save}>{saving ? "Uygulanıyor…" : "Değişiklikleri uygula"}</Btn>}</div></div><aside className="bk-workflow-aside"><Card title="Çalışma ortamı" icon={I.Server} tone="violet"><div className="bk-php-summary"><IconBadge icon={I.Hammer} tone="violet" size="lg" /><strong>PHP {data.version}</strong><Pill tone="pos">Etkin sürüm</Pill></div><div className="bk-wizard-summary"><span>Site</span><strong data-no-i18n>{site.domain}</strong><span>Kurulu sürümler</span><strong>{(data.installed || []).join(" · ")}</strong></div></Card><div className="bk-workflow-tip"><I.Support size={19} /><div><strong>Uyumluluğu kontrol edin</strong><p>Sürüm değiştirmeden önce uygulamanızın ve eklentilerinizin hedef PHP sürümünü desteklediğinden emin olun.</p></div></div></aside></div>;
}
