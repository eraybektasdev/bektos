"use client";
import { useCallback, useEffect, useRef, useState } from "react";
import { Card, Modal, Icons as I } from "../../components/ingot/shell/kit";

// Uygulama kataloğu (bkz. docs/uygulama-katalogu.md). Veri: GET /catalog; kurulum: POST /catalog/{id}/install.
// Katalog panelin kodunda sabittir: istemci adres, özet ya da komut göndermez; yalnızca alan adı ve birkaç seçenek.
const HOST_RE = /^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/;
const TITLE_RE = /^[\p{L}\p{N}][\p{L}\p{N} ._-]{0,59}$/u;
const ADMIN_RE = /^[A-Za-z0-9][A-Za-z0-9_.-]{2,31}$/;
const CRED = { login_url: "Adres", setup_url: "Kurulum adresi", username: "Kullanıcı adı", password: "Parola", db_host: "Veritabanı sunucusu", db_name: "Veritabanı adı", db_user: "Veritabanı kullanıcısı", db_password: "Veritabanı parolası" };
const SRC = { archive: "Sabit sürüm + sha256 doğrulamalı arşiv", composer: "Packagist resmi paketi (tam sürüm)", embedded: "Panelde gömülü şablon (ağ erişimi yok)" };

export default function AppCatalog({ ui, api, me, h, run, busy }) {
  const { PageHeader, Btn, Note, Pill, Field, Txt, FieldRow } = ui;
  const [data, setData] = useState(undefined); // undefined: yükleniyor, null: okunamadı
  const [form, setForm] = useState(null); // kurulum penceresi
  const [done, setDone] = useState(null); // kurulum sonucu (parola yalnız burada görünür)
  const [formErr, setFormErr] = useState("");
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  const canInstall = me.role === "admin";

  const load = useCallback(async () => {
    try { const r = await api("/catalog"); if (alive.current) setData(r); } catch (e) { if (alive.current) setData(null); }
  }, [api]);
  useEffect(() => { load(); }, [load]);

  const open = (app) => { setFormErr(""); setForm({ app, domain: "", title: "", php: "", admin: "" }); };
  const err = () => {
    if (!form) return "";
    const d = form.domain.trim().toLowerCase();
    if (!HOST_RE.test(d)) return "Geçerli bir alan adı yazın (örn. bulut.ornek.com).";
    if (form.title.trim() && !TITLE_RE.test(form.title.trim())) return "Başlık harf, rakam, boşluk ve . _ - içermeli (en fazla 60 karakter).";
    if (form.admin.trim() && !ADMIN_RE.test(form.admin.trim())) return "Yönetici adı 3-32 karakter olmalı (harf, rakam, . _ -).";
    return "";
  };
  const install = () => {
    const e = err();
    if (e) { setFormErr(e); return; }
    const app = form.app;
    const body = { domain: form.domain.trim().toLowerCase() };
    if (form.title.trim()) body.title = form.title.trim();
    if (form.php) body.php_version = form.php;
    if (form.admin.trim()) body.admin_user = form.admin.trim();
    setFormErr("");
    run(app.name + " kuruluyor… (indirme ve kurulum dakikalar sürebilir, sayfayı kapatmayın)", async () => {
      const r = await api("/catalog/" + app.id + "/install", "POST", body);
      if (!alive.current) return;
      setForm(null); setDone({ app, ...r }); h.reload(); load();
    });
  };

  const apps = data?.apps || [];
  const blocked = (a) => (a.fit?.blockers || []).length > 0;
  return <>
    <PageHeader title="Uygulama kataloğu" sub="Tek tıkla kurulan, sürümü sabitlenmiş uygulamalar. Her kurulum yeni bir site olarak Siteler listesine eklenir; veritabanı otomatik açılır." actions={<Btn onClick={load}>Yenile</Btn>} />
    <Note>Yalnızca bu listedeki uygulamalar kurulur; serbest adresten indirme yoktur. Arşivler sabit sürüm ve sha256 ile doğrulanır: özet uymazsa sunucuda hiçbir şey kurulmaz. WordPress için Yeni site sihirbazını kullanın.</Note>
    <div className="bk-banner" data-tone="warn"><span>Katalogdan kurulan PHP siteleri (Nextcloud, Matomo, Laravel) için panel yedeği, askıya alma ve dosya yöneticisi henüz yok; verinizi kendiniz yedekleyin.</span></div>
    {data === undefined && <Note>Yükleniyor…</Note>}
    {data === null && <div className="bk-banner" data-tone="warn"><span>Katalog okunamadı.</span><button className="ig-ghost" onClick={load}>Yeniden dene</button></div>}
    {data && !data.host?.known && <Note>Sunucu bilgisi alınamadı (panel ajansız çalışıyor olabilir): uygunluk denetimi kurulum anında yapılır.</Note>}
    <div className="bk-catalog-grid">{apps.map((a) => <Card key={a.id} icon={a.id.includes("nextcloud") ? I.CloudServer : a.id.includes("matomo") ? I.ChartBar : a.site_kind === "static" ? I.Globe : I.Package} tone={a.id.includes("matomo") ? "cyan" : a.site_kind === "static" ? "amber" : "violet"} title={a.name + " " + a.version} sub={a.type}
      action={canInstall ? <Btn kind="primary" disabled={!!busy || blocked(a)} onClick={() => open(a)}>Kur</Btn> : null}>
      <div className="bk-stack">
        <span>{a.description}</span>
        <div style={{ display: "flex", gap: 6, flexWrap: "wrap" }}>
          <Pill>{a.site_kind === "static" ? "Statik site" : "PHP sitesi"}</Pill>
          {a.requires?.php_min && <Pill>{"PHP " + a.requires.php_min + "+"}</Pill>}
          {a.requires?.database && <Pill>Veritabanı otomatik</Pill>}
          {a.requires?.composer && <Pill>Composer</Pill>}
          {!blocked(a) && data?.host?.known && <Pill tone="pos">Bu sunucuya uygun</Pill>}
        </div>
        {blocked(a) && <div className="bk-stack">{a.fit.blockers.map((b) => <Pill key={b} tone="neg">{b}</Pill>)}</div>}
        <details><summary>Kaynak ve gereksinimler</summary>
          <div className="bk-stack" style={{ marginTop: 8 }}>
            <FieldRow label="Kaynak" value={SRC[a.source?.type] || a.source?.type} />
            {a.source?.url && <FieldRow label="Adres" value={<code style={{ wordBreak: "break-all" }}>{a.source.url}</code>} />}
            {a.source?.sha256 && <FieldRow label="sha256" value={<code style={{ wordBreak: "break-all" }}>{a.source.sha256}</code>} />}
            {a.source?.package && <FieldRow label="Paket" value={<code>{a.source.package + " " + a.source.version}</code>} />}
            {a.requires?.php_ext?.length > 0 && <FieldRow label="PHP eklentileri" value={a.requires.php_ext.join(", ")} />}
            {a.requires?.disk_mb > 0 && <FieldRow label="Disk (tahmini)" value={a.requires.disk_mb + " MB"} />}
            {a.homepage && <FieldRow label="Resmi site" value={<a href={a.homepage} target="_blank" rel="noreferrer">{a.homepage}</a>} />}
          </div>
        </details>
        {a.installed?.length > 0 && <div className="bk-stack"><span className="ig-strong">Kurulu</span>
          {a.installed.map((i) => <div key={i.site_id} className="ig-list-row"><button type="button" className="ig-ghost" onClick={() => h.open({ id: i.site_id })}>{i.domain}</button><Pill>{"sürüm " + i.version}</Pill>{i.status === "suspended" && <Pill>askıda</Pill>}</div>)}
        </div>}
      </div>
    </Card>)}</div>

    {form && <Modal title={form.app.name + " kur"} onClose={() => !busy && setForm(null)} footer={<><Btn onClick={() => setForm(null)} disabled={!!busy}>Vazgeç</Btn><Btn kind="primary" disabled={!!busy || !form.domain.trim()} onClick={install}>Kur</Btn></>}>
      <div className="bk-stack">
        <Field label="Alan adı"><Txt v={form.domain} set={(v) => setForm({ ...form, domain: v })} placeholder="bulut.ornek.com" autoFocus /></Field>
        <Note>Alan adının A kaydı bu sunucuyu göstermeli; SSL sertifikası otomatik alınır. Alan adı daha önce eklenmiş bir site olmamalı.</Note>
        <Field label="Başlık / uygulama adı (isteğe bağlı)"><Txt v={form.title} set={(v) => setForm({ ...form, title: v })} placeholder={form.app.name} /></Field>
        {form.app.requires?.php_min && <Field label="PHP sürümü">
          <select className="ig-field" value={form.php} onChange={(e) => setForm({ ...form, php: e.target.value })}>
            <option value="">{"Otomatik seçim" + (form.app.fit?.php_default ? " (PHP " + form.app.fit.php_default + ")" : "")}</option>
            {(form.app.fit?.php_versions || []).map((v) => <option key={v} value={v}>{"PHP " + v}</option>)}
          </select></Field>}
        {form.app.setup === "autoconfig" && <Field label="Yönetici kullanıcı adı (isteğe bağlı)"><Txt v={form.admin} set={(v) => setForm({ ...form, admin: v })} placeholder="admin" /></Field>}
        {formErr && <div className="bk-banner" data-tone="warn"><span>{formErr}</span></div>}
        <span className="ig-strong">Yapılacaklar</span>
        <ul style={{ margin: 0, paddingLeft: 18, color: "var(--ig-muted)", fontSize: 13 }}>{(form.app.plan || []).map((s, i) => <li key={i}>{s}</li>)}</ul>
        {(form.app.notes || []).map((n, i) => <Note key={"n" + i}>{n}</Note>)}
        {(form.app.limits || []).map((n, i) => <Note key={"l" + i}>{"Sınır: " + n}</Note>)}
      </div>
    </Modal>}

    {done && <Modal title={done.app.name + " kuruldu"} onClose={() => setDone(null)} footer={<><Btn onClick={() => { const s = done.site; setDone(null); h.open(s); }}>Siteyi aç</Btn><Btn kind="primary" onClick={() => setDone(null)}>Tamam</Btn></>}>
      <div className="bk-stack">
        <Note>Site Siteler listesine eklendi. Aşağıdaki bilgiler yalnızca bir kez gösterilir, panelde saklanmaz: şimdi kaydedin.</Note>
        {done.credentials && Object.keys(CRED).filter((k) => done.credentials[k]).map((k) => <FieldRow key={k} label={CRED[k]} value={k.endsWith("_url") ? <a href={done.credentials[k]} target="_blank" rel="noreferrer">{done.credentials[k]}</a> : <code>{done.credentials[k]}</code>} />)}
        {done.credentials?.note && <Note>{done.credentials.note}</Note>}
        {(done.notes || []).map((n, i) => <Note key={"n" + i}>{n}</Note>)}
        {(done.limits || []).map((n, i) => <Note key={"l" + i}>{"Sınır: " + n}</Note>)}
        {(done.steps || []).length > 0 && <ul style={{ margin: 0, paddingLeft: 18, color: "var(--ig-muted)", fontSize: 13 }}>{done.steps.map((s, i) => <li key={i}>{s}</li>)}</ul>}
      </div>
    </Modal>}
  </>;
}
