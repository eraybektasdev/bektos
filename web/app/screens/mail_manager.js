"use client";
import { useCallback, useEffect, useRef, useState } from "react";
import { Modal, Tabs } from "../../components/ingot/shell/kit";
import { confirmDialog, promptDialog } from "../dialogs";

// E-posta yönetimi (bkz. docs/eposta-yonetimi.md): kutu kotası ve kullanımı, yönlendirme, otomatik yanıt, oluşturulan parolayla sıfırlama
// ve SPF/DKIM/DMARC/MX/PTR denetimi. Kutu, alan adı ve kurulum "E-posta" sayfasında kalır.
// API: GET /mail, GET /mail/usage, GET /mail/check/{domain}, PUT /mail/boxes/quota, POST /mail/boxes/reset,
//      PUT /mail/forwards, DELETE /mail/forwards/{domain}/{local}, PUT /mail/autoresponders, DELETE /mail/autoresponders/{domain}/{local},
//      POST /mail/dns (eksik kayıtları Cloudflare'e yazar). Değiştiren uçlar yalnız yönetici + tarayıcı oturumuyla çalışır.

const MAX_QUOTA = 1048576;
const MAX_DESTS = 5;
const MAIL_RE = /^[^\s@,;<>"'|\\]{1,64}@[^\s@,;<>"'|\\]{1,190}\.[A-Za-z]{2,63}$/;
const STATUS = { ok: ["pos", "Tamam"], warn: ["warn", "Dikkat"], fail: ["neg", "Sorun"], unknown: ["neutral", "Bilinmiyor"] };
const DAYS = [1, 2, 3, 7, 14, 30];

const fmtSize = (n) => (n < 1024 ? n + " B" : n < 1048576 ? (n / 1024).toFixed(0) + " KB" : n < 1073741824 ? (n / 1048576).toFixed(1) + " MB" : (n / 1073741824).toFixed(2) + " GB");
const splitAddrs = (t) => t.split(/[\s,;]+/).map((x) => x.trim()).filter(Boolean);
const today = () => new Date().toISOString().slice(0, 10);
// Tam metin olarak çevrilir (en.json'da her değer için giriş var); "3 günde bir" parçalardan çevrilince sözcük sırası bozulurdu.
const daysLabel = (d) => (Number(d) === 1 ? "günde bir" : d + " günde bir");

// İstemci ön denetimi (hızlı geri bildirim); asıl doğrulama sunucuda ve ajanda yapılır (sites.ValidMailForwards / ValidMailAuto).
export const quotaError = (v) => (/^\d{1,7}$/.test(String(v).trim()) && Number(v) <= MAX_QUOTA ? "" : "Kota MB cinsinden bir sayı olmalı (0 = sınırsız, en çok " + MAX_QUOTA + ").");
export const destsError = (text, self) => {
  const l = splitAddrs(text).map((x) => x.toLowerCase());
  if (!l.length) return "En az bir hedef adres yazın.";
  if (l.length > MAX_DESTS) return "En fazla " + MAX_DESTS + " hedef adres.";
  const bad = l.find((x) => !MAIL_RE.test(x));
  if (bad) return "Geçersiz adres: " + bad;
  if (new Set(l).size !== l.length) return "Bir adres birden fazla yazılmış.";
  if (l.includes(String(self).toLowerCase())) return "Kutu kendi adresine yönlendirilemez; kopyayı kutuda tutmak için \"Kopyayı kutuda sakla\" seçeneğini açın.";
  return "";
};

export default function MailManager({ ui, me, api }) {
  const { PageHeader, Btn, Note, Pill, Field, Switch } = ui;
  const canWrite = me.role === "admin";
  const [data, setData] = useState(undefined); // undefined: yükleniyor, null: hata
  const [loadErr, setLoadErr] = useState("");
  const [usage, setUsage] = useState(null); // { "ali@alan.com": bayt }
  const [usageBusy, setUsageBusy] = useState(false);
  const [usageErr, setUsageErr] = useState("");
  const [tab, setTab] = useState("boxes");
  const [msg, setMsg] = useState(null); // { tone, text, steps? }
  const [busy, setBusy] = useState("");
  const [cred, setCred] = useState(null); // { address, password, host } yalnız bu durumda tutulur, bir kez gösterilir
  const [fw, setFw] = useState({ box: "", dests: "", keep: true });
  const [au, setAu] = useState({ box: "", subject: "", body: "", until: "", days: 1 });
  const [dom, setDom] = useState("");
  const [chk, setChk] = useState(null); // GET /mail/check/{domain}
  const [chkBusy, setChkBusy] = useState(false);
  const alive = useRef(true);
  const gen = useRef(0);
  const chkGen = useRef(0);
  useEffect(() => { alive.current = true; return () => { alive.current = false; setCred(null); }; }, []);

  const loadUsage = useCallback(async () => {
    setUsageBusy(true); setUsageErr("");
    try {
      const r = await api("/mail/usage");
      if (!alive.current) return;
      const m = {};
      (r.domains || []).forEach((d) => d.boxes.forEach((b) => { m[b.address] = b.used_bytes || 0; }));
      setUsage(m);
    } catch (e) { if (alive.current) { setUsage(null); setUsageErr(e.message || "hata"); } } finally { if (alive.current) setUsageBusy(false); }
  }, [api]);

  const load = useCallback(async () => {
    const my = ++gen.current;
    setLoadErr("");
    try {
      const r = await api("/mail");
      if (!alive.current || gen.current !== my) return;
      setData(r);
      if (r.ready && (r.domains || []).some((d) => d.boxes.length)) loadUsage();
    } catch (e) { if (alive.current && gen.current === my) { setData(null); setLoadErr(e.message || "hata"); } }
  }, [api, loadUsage]);
  useEffect(() => { load(); }, [load]);

  const boxes = (data?.domains || []).flatMap((d) => d.boxes.map((b) => ({ ...b, domain: d.name, local: b.address.split("@")[0] })));
  const domains = (data?.domains || []).map((d) => d.name);
  useEffect(() => { if (domains.length && !domains.includes(dom)) { setDom(domains[0]); setChk(null); } }, [data]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (boxes.length) {
      setFw((f) => (boxes.some((b) => b.address === f.box) ? f : { ...f, box: boxes[0].address }));
      setAu((a) => (boxes.some((b) => b.address === a.box) ? a : { ...a, box: boxes[0].address }));
    }
  }, [data]); // eslint-disable-line react-hooks/exhaustive-deps

  const act = async (key, fn, ok) => {
    setBusy(key); setMsg(null);
    try { const r = await fn(); if (alive.current) { if (ok) setMsg({ tone: "pos", text: ok, steps: r?.steps }); } return r; }
    catch (e) { if (alive.current) setMsg({ tone: "neg", text: e.message || "hata" }); return null; }
    finally { if (alive.current) setBusy(""); }
  };
  const apply = (r) => { if (r && alive.current) setData((d) => ({ ...d, ...r })); };
  const parts = (addr) => { const i = addr.lastIndexOf("@"); return { local: addr.slice(0, i), domain: addr.slice(i + 1) }; };

  const setQuota = async (b) => {
    const v = await promptDialog(b.address + " için kota (MB; 0 = sınırsız):", { title: "Posta kutusu kotası", defaultValue: String(b.quota_mb || 0), okLabel: "Kaydet" });
    if (v == null) return;
    const err = quotaError(v);
    if (err) { setMsg({ tone: "neg", text: err }); return; }
    const r = await act("quota", () => api("/mail/boxes/quota", "PUT", { domain: b.domain, local: b.local, quota_mb: Number(v) }), b.address + ": kota kaydedildi (" + (Number(v) ? Number(v) + " MB" : "sınırsız") + ").");
    apply(r);
  };
  const resetPw = async (b) => {
    if (!(await confirmDialog(b.address + " için parola sıfırlanacak: eski parola geçersiz olur, açık IMAP oturumları kapanır. Yeni rastgele parola yalnızca bir kez gösterilir; kullanıcıya e-posta gönderilmez.", { title: "Parolayı sıfırla", danger: true, okLabel: "Sıfırla" }))) return;
    const r = await act("reset", () => api("/mail/boxes/reset", "POST", { domain: b.domain, local: b.local }));
    if (r && alive.current) { setCred({ address: b.address, password: r.password, host: r.hostname }); setMsg({ tone: "pos", text: b.address + ": parola sıfırlandı." }); }
  };

  const fwErr = fw.box ? destsError(fw.dests, fw.box) : "Kutu seçin.";
  const saveFw = async () => {
    const p = parts(fw.box);
    const r = await act("fwd", () => api("/mail/forwards", "PUT", { ...p, dests: splitAddrs(fw.dests).map((x) => x.toLowerCase()), keep_copy: fw.keep }), fw.box + ": yönlendirme kaydedildi.");
    if (r) { apply(r); setFw((f) => ({ ...f, dests: "" })); }
  };
  const delFw = async (b) => {
    if (!(await confirmDialog(b.address + " yönlendirmesi kaldırılsın mı? Gelen posta yeniden yalnızca kutuya düşer.", { okLabel: "Kaldır" }))) return;
    apply(await act("fwd", () => api("/mail/forwards/" + b.domain + "/" + b.local, "DELETE"), b.address + ": yönlendirme kaldırıldı."));
  };
  const editFw = (b) => { setFw({ box: b.address, dests: b.forward.dests.join("\n"), keep: b.forward.keep_copy }); };

  const auErr = !au.box ? "Kutu seçin." : !au.subject.trim() ? "Konu yazın." : !au.body.trim() ? "İleti metni yazın." : au.until && au.until < today() ? "Bitiş tarihi geçmişte." : "";
  const saveAu = async () => {
    const p = parts(au.box);
    const r = await act("auto", () => api("/mail/autoresponders", "PUT", { ...p, subject: au.subject.trim(), body: au.body, until: au.until, days: Number(au.days) }), au.box + ": otomatik yanıt kaydedildi.");
    if (r) { apply(r); setAu((a) => ({ ...a, subject: "", body: "", until: "" })); }
  };
  const delAu = async (b) => {
    if (!(await confirmDialog(b.address + " otomatik yanıtı kapatılsın mı?", { okLabel: "Kapat" }))) return;
    apply(await act("auto", () => api("/mail/autoresponders/" + b.domain + "/" + b.local, "DELETE"), b.address + ": otomatik yanıt kapatıldı."));
  };
  const editAu = (b) => { setAu({ box: b.address, subject: b.auto.subject, body: b.auto.body, until: b.auto.until || "", days: b.auto.days || 1 }); };

  const runCheck = useCallback(async (d) => {
    if (!d) return;
    const my = ++chkGen.current;
    setChkBusy(true);
    try { const r = await api("/mail/check/" + encodeURIComponent(d)); if (alive.current && chkGen.current === my) setChk({ ...r, err: "" }); }
    catch (e) { if (alive.current && chkGen.current === my) setChk({ domain: d, checks: [], err: e.message || "hata" }); }
    finally { if (alive.current && chkGen.current === my) setChkBusy(false); }
  }, [api]);
  const pushDns = async () => {
    if (!(await confirmDialog(dom + " için eksik MX/SPF/DKIM/DMARC/A kayıtları Cloudflare'e yazılsın mı? Var olan kayıtlara dokunulmaz; bu adda başka bir SPF ya da DMARC varsa ikincisi eklenmez.", { title: "Cloudflare'e yaz", okLabel: "Yaz" }))) return;
    const r = await act("dns", () => api("/mail/dns", "POST", { domain: dom }), "DNS kayıtları işlendi.");
    if (r) { setMsg({ tone: "pos", text: "DNS kayıtları işlendi.", steps: r.steps }); runCheck(dom); }
  };

  const ready = !!data?.ready;
  const withFwd = boxes.filter((b) => b.forward);
  const withAuto = boxes.filter((b) => b.auto);
  const items = [{ id: "boxes", label: "Kutular ve kota", count: boxes.length }, { id: "fwd", label: "Yönlendirme", count: withFwd.length }, { id: "auto", label: "Otomatik yanıt", count: withAuto.length }, { id: "dns", label: "SPF / DKIM / DMARC" }];
  const bar = (b) => {
    const used = usage?.[b.address];
    if (used == null) return null;
    const pctv = b.quota_mb > 0 ? Math.min(100, (used / (b.quota_mb * 1048576)) * 100) : 0;
    return <div style={{ display: "flex", alignItems: "center", gap: 8, minWidth: 180 }}>
      {b.quota_mb > 0 && <div role="progressbar" aria-valuenow={Math.round(pctv)} aria-valuemin={0} aria-valuemax={100} aria-label={b.address + " kota doluluğu"} style={{ flex: 1, height: 6, borderRadius: 3, background: "var(--ig-border, #e5e5e5)", overflow: "hidden" }}>
        <div style={{ width: pctv + "%", height: "100%", background: pctv >= 95 ? "var(--ig-neg, #c0392b)" : pctv >= 80 ? "var(--ig-warn, #d68910)" : "var(--ig-pos, #1e8449)" }} /></div>}
      <span className="ig-muted">{fmtSize(used)}{b.quota_mb > 0 ? " / " + b.quota_mb + " MB" : ""}</span></div>;
  };

  return <>
    <PageHeader title="E-posta yönetimi" sub="Posta kutusu kotası ve kullanımı, yönlendirme, otomatik yanıt, parola sıfırlama ve SPF/DKIM/DMARC denetimi."
      actions={<Btn onClick={() => { setMsg(null); load(); }}>Yenile</Btn>} />
    {data === undefined && <Note>Okunuyor…</Note>}
    {loadErr && <div className="bk-banner" data-tone="neg"><span>{loadErr}</span><button className="ig-ghost" onClick={load}>Yeniden dene</button></div>}
    {data && !ready && <Note>E-posta henüz kurulmadı. Önce soldaki menüden "E-posta" sayfasında kurulumu yapın ve bir alan adı ekleyin.</Note>}
    {ready && <>
      {!canWrite && <Note>İzleyici olarak görebilirsiniz; değiştiremezsiniz.</Note>}
      {msg && <div className="bk-banner" data-tone={msg.tone} role="status"><span>{msg.text}{msg.steps?.length ? " · " + msg.steps.join(" · ") : ""}</span></div>}
      {domains.length === 0 && <Note>Henüz alan adı yok: "E-posta" sayfasından ekleyin.</Note>}
      <Tabs label="E-posta yönetimi bölümleri" value={tab} onChange={(t) => { setTab(t); setMsg(null); }} items={items} />
      <div className="bk-stack" style={{ marginTop: 12 }}>

        {tab === "boxes" && <div className="ig-card" style={{ padding: 16 }}><div className="bk-stack">
          {!data.quota && <div className="bk-banner" data-tone="warn"><span>Dovecot'un kota eklentisi bu sunucuda henüz yapılandırılmamış (eski kurulum). Bir kutunun kotasını kaydettiğinizde ayar otomatik güncellenir ve Dovecot yeniden başlar (açık IMAP oturumları bir an kesilir).</span></div>}
          <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}>
            <span className="ig-strong" style={{ flex: 1 }}>Posta kutuları</span>
            <Btn disabled={usageBusy || !boxes.length} onClick={loadUsage}>{usageBusy ? "Ölçülüyor…" : "Kullanımı yeniden ölç"}</Btn>
          </div>
          {usageErr && <div className="bk-banner" data-tone="warn"><span>{usageErr}</span></div>}
          {boxes.length === 0 && <Note>Henüz posta kutusu yok: "E-posta" sayfasından ekleyin.</Note>}
          {boxes.map((b) => <div className="ig-list-row" key={b.address} style={{ flexWrap: "wrap", gap: 8 }}>
            <code style={{ flex: "1 1 200px" }}>{b.address}</code>
            <Pill tone={b.quota_mb ? "neutral" : ""}>{b.quota_mb ? <>{"kota"}{" " + b.quota_mb + " MB"}</> : "sınırsız"}</Pill>
            {bar(b)}
            {b.forward && <Pill>yönlendirmeli</Pill>}
            {b.auto && <Pill tone={b.auto.expired ? "warn" : "pos"}>{b.auto.expired ? "yanıt süresi doldu" : "otomatik yanıt"}</Pill>}
            {canWrite && <><Btn disabled={!!busy} onClick={() => setQuota(b)}>Kota</Btn><Btn disabled={!!busy} onClick={() => resetPw(b)}>Parolayı sıfırla</Btn></>}
          </div>)}
          <Note>Kullanım, kutunun diskte kapladığı yer olarak ölçülür (yaklaşık). Kota dolunca gelen posta reddedilir (gönderen geri ileti alır) ve istemciler yeni ileti kaydedemez; silme çalışmaya devam eder. Kota değişikliği kutudaki iletileri silmez.</Note>
        </div></div>}

        {tab === "fwd" && <>
          <div className="ig-card" style={{ padding: 16 }}><div className="bk-stack">
            <div className="ig-strong">Yönlendirmeler</div>
            {withFwd.length === 0 && <Note>Yönlendirmesi olan kutu yok.</Note>}
            {withFwd.map((b) => <div className="ig-list-row" key={b.address} style={{ flexWrap: "wrap", gap: 8 }}>
              <div style={{ flex: "1 1 240px" }}><code>{b.address}</code><div className="ig-muted">→ {b.forward.dests.join(", ")}</div></div>
              <Pill tone={b.forward.keep_copy ? "pos" : "neutral"}>{b.forward.keep_copy ? "kopya kutuda" : "kopya tutulmuyor"}</Pill>
              {canWrite && <><Btn disabled={!!busy} onClick={() => editFw(b)}>Düzenle</Btn><Btn disabled={!!busy} onClick={() => delFw(b)}>Kaldır</Btn></>}
            </div>)}
          </div></div>
          {canWrite && boxes.length > 0 && <div className="ig-card" style={{ padding: 16 }}><div className="bk-stack">
            <div className="ig-strong">Yönlendirme ekle ya da değiştir</div>
            <div className="bk-form">
              <Field label="Posta kutusu"><select className="ig-field" value={fw.box} onChange={(e) => setFw({ ...fw, box: e.target.value })}>{boxes.map((b) => <option key={b.address} value={b.address}>{b.address}</option>)}</select></Field>
              <Field label={"Hedef adresler (en çok " + MAX_DESTS + "; satır ya da virgülle)"}><textarea className="ig-field" rows={3} value={fw.dests} onChange={(e) => setFw({ ...fw, dests: e.target.value })} placeholder={"ben@gmail.com\nekip@sirket.com"} /></Field>
            </div>
            <div className="ig-list-row"><span style={{ flex: 1 }}>Kopyayı kutuda sakla</span><Switch on={fw.keep} onChange={(v) => setFw({ ...fw, keep: v })} label="Kopyayı kutuda sakla" /></div>
            {fw.dests.trim() && fwErr && <Note>{fwErr}</Note>}
            {!fw.keep && <div className="bk-banner" data-tone="warn"><span>Kopya tutulmazsa gelen posta yalnızca hedef adreslere gider; kutuda görünmez ve o kutunun otomatik yanıtı çalışmaz.</span></div>}
            <div><Btn kind="primary" disabled={!!busy || !!fwErr} onClick={saveFw}>Yönlendirmeyi kaydet</Btn></div>
            <Note>Bir yönlendirme başka bir yönlendirmeye, takma ada ya da "tümünü yakala" kuralına döngüyle bağlanamaz. Yönlendirilen posta bu sunucudan gelmiş gibi görünür; hedef sağlayıcı SPF/DMARC nedeniyle spam'e atabilir (SRS yok). Hedef adresin gerçekten sizin olduğundan emin olun: yönlendirme gelen postanın tamamını oraya taşır.</Note>
          </div></div>}
        </>}

        {tab === "auto" && <>
          <div className="ig-card" style={{ padding: 16 }}><div className="bk-stack">
            <div className="ig-strong">Otomatik yanıtlar</div>
            {withAuto.length === 0 && <Note>Otomatik yanıtı açık kutu yok.</Note>}
            {withAuto.map((b) => <div className="ig-list-row" key={b.address} style={{ flexWrap: "wrap", gap: 8 }}>
              <div style={{ flex: "1 1 240px" }}><code>{b.address}</code><div className="ig-muted">{b.auto.subject}{b.auto.until ? " · son gün " + b.auto.until : " · kapatılana kadar"}{" · aynı kişiye: "}{daysLabel(b.auto.days)}</div></div>
              {b.auto.expired && <Pill tone="warn">süresi doldu</Pill>}
              {canWrite && <><Btn disabled={!!busy} onClick={() => editAu(b)}>Düzenle</Btn><Btn disabled={!!busy} onClick={() => delAu(b)}>Kapat</Btn></>}
            </div>)}
          </div></div>
          {canWrite && boxes.length > 0 && <div className="ig-card" style={{ padding: 16 }}><div className="bk-stack">
            <div className="ig-strong">Otomatik yanıt ekle ya da değiştir</div>
            {!data.sieve && <div className="bk-banner" data-tone="warn"><span>Otomatik yanıt Dovecot'un Sieve eklentisini (dovecot-sieve paketi) kullanır. İlk kayıtta paket internetten kurulur ve Dovecot yeniden başlar (açık IMAP oturumları bir an kesilir).</span></div>}
            <div className="bk-form">
              <Field label="Posta kutusu"><select className="ig-field" value={au.box} onChange={(e) => setAu({ ...au, box: e.target.value })}>{boxes.map((b) => <option key={b.address} value={b.address}>{b.address}</option>)}</select></Field>
              <Field label="Konu"><input className="ig-field" value={au.subject} maxLength={200} onChange={(e) => setAu({ ...au, subject: e.target.value })} placeholder="Ofis dışındayım" /></Field>
              <Field label="Son gün (boşsa kapatana kadar sürer)"><input className="ig-field" type="date" min={today()} value={au.until} onChange={(e) => setAu({ ...au, until: e.target.value })} /></Field>
              <Field label="Aynı kişiye en çok"><select className="ig-field" value={au.days} onChange={(e) => setAu({ ...au, days: e.target.value })}>{DAYS.map((d) => <option key={d} value={d}>{daysLabel(d)}</option>)}</select></Field>
            </div>
            <Field label="İleti metni"><textarea className="ig-field" rows={5} maxLength={2000} value={au.body} onChange={(e) => setAu({ ...au, body: e.target.value })} placeholder="Merhaba, 5 Ocak'a kadar ofis dışındayım…" /></Field>
            {au.until && au.until < today() && <Note>{auErr}</Note>}
            <div><Btn kind="primary" disabled={!!busy || !!auErr} onClick={saveAu}>Otomatik yanıtı kaydet</Btn></div>
            <Note>Yanıt, gelen her ileti için değil, her gönderene belirtilen aralıkta bir kez gider; toplu posta, posta listesi ve otomatik iletilere yanıt verilmez. Son gün UTC'ye göredir. Kutuya yönlendirme yapılıyor ve kopya tutulmuyorsa posta kutuya ulaşmadığı için yanıt gitmez.</Note>
          </div></div>}
        </>}

        {tab === "dns" && <div className="ig-card" style={{ padding: 16 }}><div className="bk-stack">
          <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}>
            <select className="ig-field" style={{ width: 220 }} aria-label="Alan adı" value={dom} onChange={(e) => { setDom(e.target.value); setChk(null); }}>{domains.map((d) => <option key={d}>{d}</option>)}</select>
            <Btn kind="primary" disabled={chkBusy || !dom} onClick={() => runCheck(dom)}>{chkBusy ? "Denetleniyor…" : "Denetle"}</Btn>
            {canWrite && chk && chk.status && chk.status !== "ok" && <Btn disabled={!!busy} onClick={pushDns}>Eksik kayıtları Cloudflare'e yaz</Btn>}
          </div>
          {!chk && !chkBusy && <Note>"Denetle" bu alan adının DNS'ini sorgular: MX, posta sunucusu adı, SPF, DKIM, DMARC ve ters DNS (PTR).</Note>}
          {chk?.err && <div className="bk-banner" data-tone="neg"><span>{chk.err}</span></div>}
          {chk && !chk.err && <>
            <div className="bk-banner" data-tone={chk.status === "ok" ? "pos" : chk.status === "warn" ? "warn" : "neg"}><span>{chk.domain}: {chk.status === "ok" ? "tüm denetimler tamam" : chk.status === "warn" ? "çalışır ama iyileştirilmeli" : "e-posta düzgün çalışmaz: sorunları giderin"}</span></div>
            {chk.checks.map((c) => <div className="ig-list-row" key={c.id} style={{ flexWrap: "wrap", gap: 8, alignItems: "flex-start" }}>
              <span className="ig-strong" style={{ width: 190 }}>{c.label}</span>
              <Pill tone={STATUS[c.status]?.[0]}>{STATUS[c.status]?.[1] || c.status}</Pill>
              <div style={{ flex: "1 1 280px", minWidth: 0 }}>
                <div>{c.note}</div>
                {c.found?.length > 0 && <div className="ig-muted" style={{ wordBreak: "break-all" }}>Bulunan: {c.found.map((f, i) => <code key={i} style={{ marginRight: 6 }}>{f}</code>)}</div>}
                {c.expected && c.status !== "ok" && <div className="ig-muted" style={{ wordBreak: "break-all" }}>Beklenen: <code>{c.expected}</code></div>}
              </div>
            </div>)}
            <Note>{chk.note}</Note>
          </>}
          <Note>PTR (ters DNS) alan adının DNS'inde değil, sunucuyu veren sağlayıcının panelinde ayarlanır. Cloudflare'e yazma yalnız eksik kayıtları ekler; var olan SPF/DMARC'ı değiştirmez, ikinci bir tane eklemez.</Note>
        </div></div>}

      </div>
    </>}
    {cred && <Modal title="Yeni posta kutusu parolası" onClose={() => setCred(null)} footer={<Btn kind="primary" onClick={() => setCred(null)}>Kaydettim, kapat</Btn>}>
      <div className="bk-stack">
        <div className="bk-banner" data-tone="warn"><span>Bu parola yalnızca şimdi gösterilir ve panelde saklanmaz. Kullanıcıya güvenli bir yolla iletin; kapatmadan önce kopyalayın.</span></div>
        <div className="ig-list-row"><span style={{ flex: 1 }}>Kullanıcı adı</span><code>{cred.address}</code></div>
        <div className="ig-list-row"><span style={{ flex: 1 }}>Parola</span><code style={{ userSelect: "all" }}>{cred.password}</code></div>
        {cred.host && <div className="ig-list-row"><span style={{ flex: 1 }}>Sunucu</span><code>{cred.host}</code></div>}
      </div>
    </Modal>}
  </>;
}
