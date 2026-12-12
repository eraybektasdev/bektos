"use client";
import { StatCard, EmptyState } from "../../components/ingot/shell/kit";
import { useCallback, useEffect, useRef, useState } from "react";
import { Modal, Tabs } from "../../components/ingot/shell/kit";
import { confirmDialog, promptDialog } from "../dialogs";

// Site yönlendirmeleri: yola dayalı 301/302 kuralları, özel hata sayfaları ve bakım modu.
// API: GET /sites/{id}/redirects, PUT|DELETE .../redirects/rules, PUT|DELETE .../redirects/pages/{kod}, PUT .../redirects/maintenance.
// Site sayfasındaki kutu bu ekranı açmadan önce siteyi seçer (openRedirectsFor).

let pendingSite = null;
export const openRedirectsFor = (id) => { pendingSite = Number(id); };

const PAGES = {
  403: ["Erişim engellendi", "İzin verilmeyen adres"],
  404: ["Sayfa bulunamadı", "Olmayan dosya ya da adres"],
  500: ["Sunucu hatası", "Beklenmeyen hata"],
  502: ["Geçici bağlantı sorunu", "Uygulama ya da PHP yanıt vermiyor"],
  503: ["Hizmet kullanılamıyor", "Geçici olarak kullanılamıyor"],
};
const RETRY = [[300, "5 dakika"], [900, "15 dakika"], [1800, "30 dakika"], [3600, "1 saat"], [10800, "3 saat"], [21600, "6 saat"], [86400, "1 gün"]];
const FROM_RE = /^\/[A-Za-z0-9._~/-]{0,199}$/;
const TO_RE = /^[A-Za-z0-9._~/%?#&=+:@,;-]{1,500}$/;
const MAX_KB = 64; // sites.MaxErrorPageBytes
const parseAllow = (t) => t.split(/[\s,]+/).map((x) => x.trim()).filter(Boolean);

// İstemci ön denetimi (hızlı geri bildirim); asıl doğrulama sunucuda ve ajanda yapılır.
const ruleError = (f) => {
  const from = f.from.trim(), to = f.to.trim();
  if (!FROM_RE.test(from) || from.includes("..") || from.includes("//")) return "Kaynak yol / ile başlamalı (örn. /eski-sayfa); joker, .., // ve sorgu dizesi kullanılamaz.";
  if (!TO_RE.test(to) || to.includes("..") || to.startsWith("//")) return "Hedef / ile başlayan bir yol ya da http(s):// ile başlayan tam adres olmalı; boşluk, tırnak ve süslü parantez içeremez.";
  if (!to.startsWith("/") && !/^https?:\/\/[^/?#]+/.test(to)) return "Hedef / ile başlayan bir yol ya da http(s):// ile başlayan tam adres olmalı.";
  if (f.prefix && f.keep && /[?#]/.test(to)) return "“Alt yolu hedefe ekle” seçiliyken hedef ? ya da # içeremez.";
  return "";
};

export default function Redirects({ ui, me, api, sites, h }) {
  const { PageHeader, Btn, Note, Pill, Field, Txt, Switch } = ui;
  const canWrite = me.role !== "viewer";
  const list = sites.filter((s) => s.kind);
  const [sid, setSid] = useState(() => (pendingSite && list.some((s) => s.id === pendingSite) ? pendingSite : list[0]?.id || 0));
  const [tab, setTab] = useState("rules");
  const [cfg, setCfg] = useState(null); // GET /sites/{id}/redirects
  const [loadErr, setLoadErr] = useState("");
  const [msg, setMsg] = useState(null); // { tone, text }
  const [busy, setBusy] = useState(false);
  const [rule, setRule] = useState(null); // kural penceresi
  const [pg, setPg] = useState(null); // { code, html, err }
  const [mf, setMf] = useState(null); // bakım formu
  const alive = useRef(true);
  const gen = useRef(0);
  useEffect(() => { alive.current = true; pendingSite = null; return () => { alive.current = false; }; }, []);
  useEffect(() => { if (list.length && !list.some((s) => s.id === sid)) setSid(pendingSite && list.some((s) => s.id === pendingSite) ? pendingSite : list[0].id); }, [list.length, sid]); // eslint-disable-line react-hooks/exhaustive-deps
  const site = list.find((s) => s.id === sid);
  const susp = site?.status === "suspended";
  const ro = !canWrite || susp;

  const fill = (c) => {
    const m = c.maintenance || {};
    setCfg(c);
    setMf({ title: m.title || "", message: m.message || "", style: m.style || "light", retry: m.retry_after || 3600, allow: (m.allow || []).join("\n") });
  };
  const load = useCallback(async () => {
    if (!sid) return;
    const my = ++gen.current;
    setCfg(null); setLoadErr(""); setMf(null);
    try { const c = await api("/sites/" + sid + "/redirects"); if (alive.current && gen.current === my) fill(c); }
    catch (e) { if (alive.current && gen.current === my) setLoadErr(e.message || "hata"); }
  }, [api, sid]);
  useEffect(() => { load(); }, [load]);

  const act = async (fn) => { setBusy(true); setMsg(null); try { await fn(); } catch (e) { if (alive.current) setMsg({ tone: "neg", text: e.message || "hata" }); } finally { if (alive.current) setBusy(false); } };
  const done = (r, text) => { fill(r.config); setMsg({ tone: "pos", text: site.domain + ": " + text + ((r.steps || []).length > 1 ? " · " + r.steps[r.steps.length - 1] : "") }); };
  const base = "/sites/" + sid + "/redirects";

  // ---- yönlendirme kuralları ----
  const newRule = () => setRule({ edit: false, from: "", to: "", code: 301, prefix: false, keep: false, err: "" });
  const editRule = (r) => setRule({ edit: true, from: r.from, to: r.to, code: r.code, prefix: !!r.prefix, keep: !!r.keep_rest, err: "" });
  const saveRule = () => {
    const bad = ruleError(rule);
    if (bad) { setRule({ ...rule, err: bad }); return; }
    act(async () => {
      const body = { from: rule.from.trim(), to: rule.to.trim(), code: Number(rule.code), prefix: rule.prefix, keep_rest: rule.prefix && rule.keep };
      if (body.prefix && body.from.replace(/\/+$/, "") === "") {
        const typed = await promptDialog("Bu kural sitenin TÜM adreslerini başka yere yönlendirir; site artık kendi içeriğini göstermez (panel etkilenmez).\nOnaylamak için alan adını yazın:", { title: "Tüm siteyi yönlendir", label: site.domain, expect: site.domain, okLabel: "Evet, yönlendir" });
        if (typed === null) return;
        body.confirm_domain = typed;
      }
      try { done(await api(base + "/rules", "PUT", body), "yönlendirme kaydedildi."); setRule(null); }
      catch (e) { setRule((x) => x && { ...x, err: e.message || "hata" }); }
    });
  };
  const delRule = (r) => act(async () => {
    if (!(await confirmDialog(r.from + " yönlendirmesi silinsin mi? Ziyaretçiler bu adreste yeniden sitenin kendi içeriğini görür.", { danger: true, okLabel: "Sil" }))) return;
    done(await api(base + "/rules?from=" + encodeURIComponent(r.from), "DELETE"), "yönlendirme silindi.");
  });

  // ---- özel hata sayfaları ----
  const pageOf = (code) => (cfg?.pages || []).find((p) => p.code === code);
  const editPage = (code) => setPg({ code, html: pageOf(code)?.html ?? cfg.defaults[String(code)] ?? "", custom: !!pageOf(code), err: "" });
  const kb = (s) => new Blob([s]).size;
  const savePage = () => {
    if (!pg.html.trim()) { setPg({ ...pg, err: "Sayfa içeriği boş olamaz." }); return; }
    if (kb(pg.html) > MAX_KB * 1024) { setPg({ ...pg, err: "Sayfa en fazla " + MAX_KB + " KB olabilir." }); return; }
    act(async () => {
      try { done(await api(base + "/pages/" + pg.code, "PUT", { html: pg.html }), pg.code + " sayfası kaydedildi."); setPg(null); }
      catch (e) { setPg((x) => x && { ...x, err: e.message || "hata" }); }
    });
  };
  const delPage = (code) => act(async () => {
    if (!(await confirmDialog(code + " için özel sayfa silinsin mi? Ziyaretçiler web sunucusunun varsayılan (boş) yanıtını görür.", { danger: true, okLabel: "Sil" }))) return;
    done(await api(base + "/pages/" + code, "DELETE"), code + " sayfası silindi.");
  });

  // ---- bakım modu ----
  const mbody = () => ({ title: mf.title, message: mf.message, style: mf.style, retry_after: Number(mf.retry), allow: parseAllow(mf.allow) });
  const on = !!cfg?.maintenance?.enabled;
  const saveMaint = () => act(async () => {
    // Açıkken ayar değiştirmek yeni bir kapatma değildir: alan adı onayı zaten verilmişti.
    done(await api(base + "/maintenance", "PUT", { ...mbody(), enabled: on, ...(on ? { confirm_domain: site.domain } : {}) }), on ? "bakım sayfası güncellendi." : "bakım ayarları kaydedildi (mod kapalı).");
  });
  const turnOn = () => act(async () => {
    const typed = await promptDialog("Bakım modu açılınca ziyaretçiler (izinli IP adresleri hariç) " + site.domain + " yerine bakım sayfasını görür; site yanıtları 503 döner. Panel etkilenmez.\nOnaylamak için alan adını yazın:", { title: "Bakım modunu aç", label: site.domain, expect: site.domain, okLabel: "Bakıma al" });
    if (typed === null) return;
    done(await api(base + "/maintenance", "PUT", { ...mbody(), enabled: true, confirm_domain: typed }), "bakım modu açıldı.");
  });
  const turnOff = () => act(async () => { done(await api(base + "/maintenance", "PUT", { enabled: false }), "bakım modu kapatıldı, site yeniden yayında."); });
  const addMyIp = () => { const ip = cfg?.client_ip; if (ip && !parseAllow(mf.allow).includes(ip)) setMf({ ...mf, allow: (mf.allow.trim() ? mf.allow.trim() + "\n" : "") + ip }); };
  const retryOpts = RETRY.some(([n]) => n === Number(mf?.retry)) ? RETRY : [...RETRY, [Number(mf?.retry), mf?.retry + " saniye"]];
  const lim = cfg?.limits || {};

  const rules = cfg?.rules || [];
  const rulesLabel = (r) => <span><code>{r.from}</code>{r.prefix && <span className="ig-muted"> (ve altındaki her adres)</span>}<span className="ig-muted"> → </span><code style={{ wordBreak: "break-all" }}>{r.to}</code></span>;
  const items = [{ id: "rules", label: "Yönlendirmeler", count: rules.length || undefined }, { id: "pages", label: "Hata sayfaları", count: (cfg?.pages || []).length || undefined }, { id: "maint", label: on ? "Bakım modu (açık)" : "Bakım modu" }];

  return <>
    <PageHeader title="Yönlendirmeler ve bakım" sub="Adrese göre 301/302 yönlendirme, özel 403/404/500/502/503 sayfaları ve bakım sayfası. Her değişiklik Caddy'de doğrulanır; geçersizse otomatik geri alınır." />
    {list.length === 0 ? <div className="ig-card"><EmptyState title="Henüz site yok" description="İlgili siteleri oluşturduğunuzda bu bölümden yönetebilirsiniz." site /></div> : <>
      <div style={{ display: "flex", gap: 12, alignItems: "flex-end", flexWrap: "wrap", marginBottom: 12 }}>
        <Field label="Site"><select className="ig-field" value={sid} onChange={(e) => { setSid(Number(e.target.value)); setMsg(null); }}>
          {list.map((s) => <option key={s.id} value={s.id}>{s.domain}{s.status === "suspended" ? " (askıda)" : ""}</option>)}</select></Field>
        <Btn disabled={busy || !cfg} onClick={load}>Yenile</Btn>
        {site && <Btn onClick={() => h.open(site)}>Site sayfası</Btn>}
      </div>
      {msg && <div className="bk-banner" data-tone={msg.tone}><span>{msg.text}</span><button className="ig-ghost" onClick={() => setMsg(null)}>Kapat</button></div>}
      {susp && <div className="bk-banner" data-tone="warn"><span>Site askıda: ayarlar yalnızca okunur. Değiştirmek için önce siteyi geri açın.</span></div>}
      {!canWrite && <Note>İzleyici olarak ayarları görebilirsiniz; değiştiremezsiniz.</Note>}
      {loadErr && <div className="bk-banner" data-tone="neg"><span>{loadErr}</span><button className="ig-ghost" onClick={load}>Yeniden dene</button></div>}
      {!cfg && !loadErr && <Note>Okunuyor…</Note>}
      {cfg && <>
        {on && <div className="bk-banner" data-tone="warn"><span>Bakım modu AÇIK: {site.domain} ziyaretçilere bakım sayfasını (503) gösteriyor.</span>{!ro && <button className="ig-ghost" onClick={turnOff}>Bakımı kapat</button>}</div>}
        <Tabs label="Yönlendirme bölümleri" value={tab} onChange={setTab} items={items} />
        <div className="bk-stack" style={{ marginTop: 12 }}>
          {tab === "rules" && <>
            <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
              <span className="ig-muted" style={{ flex: 1 }}>{rules.length} / {lim.rules} kural</span>
              {!ro && <Btn kind="primary" disabled={busy || rules.length >= lim.rules} onClick={newRule}>Yönlendirme ekle</Btn>}
            </div>
            {rules.length === 0 && <Note>Henüz yönlendirme kuralı yok.</Note>}
            {rules.map((r) => <div className="ig-list-row" key={r.from} style={{ flexWrap: "wrap", gap: 8 }}>
              <div style={{ flex: 1, minWidth: 220 }}>{rulesLabel(r)}
                <div style={{ display: "flex", gap: 6, marginTop: 4, flexWrap: "wrap" }}><Pill tone={r.code === 301 ? "info" : "warn"}>{r.code === 301 ? "Kalıcı (301)" : "Geçici (302)"}</Pill>{r.keep_rest && <Pill>alt yol hedefe eklenir</Pill>}</div></div>
              {!ro && <Btn disabled={busy} onClick={() => editRule(r)}>Düzenle</Btn>}
              {!ro && <Btn kind="danger" disabled={busy} onClick={() => delRule(r)}>Sil</Btn>}
            </div>)}
            <Note>Kural sırası önemli değildir: önce tam eşleşen adresler, sonra en uzun yol önekleri uygulanır. Büyük/küçük harf ayrımı yapılmaz. Sorgu dizesi (?a=b) hedefe taşınmaz. 301 tarayıcı ve arama motorlarında önbelleğe alınır; denemek için önce 302 kullanın. Bakım modu açıkken yönlendirmeler çalışmaz.</Note>
          </>}

          {tab === "pages" && <>
            {cfg.codes.map((code) => {
              const cur = pageOf(code);
              return <div className="ig-list-row" key={code} style={{ flexWrap: "wrap", gap: 8 }}>
                <div style={{ flex: 1, minWidth: 220 }}><span className="ig-strong">{code} · {PAGES[code][0]}</span><Note>{PAGES[code][1]}</Note></div>
                <Pill tone={cur ? "pos" : "neutral"}>{cur ? "özel sayfa var" : "varsayılan"}</Pill>
                <Btn disabled={busy} onClick={() => editPage(code)}>{ro ? "Görüntüle" : cur ? "Düzenle" : "Özel sayfa oluştur"}</Btn>
                {cur && !ro && <Btn kind="danger" disabled={busy} onClick={() => delPage(code)}>Sil</Btn>}
              </div>;
            })}
            <Note>Özel sayfa, durum kodu korunarak gösterilir (arama motorları 404'ü 404 olarak görür). Web sunucusunun ürettiği hatalar içindir: olmayan dosya, çalışmayan uygulama ya da PHP (502/503). WordPress ve uygulamaların kendi ürettiği hata sayfaları (örn. WordPress temasının 404 sayfası) kendi kodlarıyla gösterilir, bu ayarla değişmez. Sayfa tek başına çalışmalıdır: görsel ve stil için satır içi stil ya da tam adres kullanın.</Note>
          </>}

          {tab === "maint" && mf && <>
            <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
              <Pill tone={on ? "warn" : "neutral"}>{on ? "Açık: ziyaretçiler bakım sayfasını görüyor" : "Kapalı: site normal yayında"}</Pill>
              <span style={{ flex: 1 }} />
              {!ro && !on && <Btn kind="primary" disabled={busy} onClick={turnOn}>Bakım modunu aç</Btn>}
              {!ro && on && <Btn kind="primary" disabled={busy} onClick={turnOff}>Bakım modunu kapat</Btn>}
            </div>
            <Field label={"Başlık (en fazla " + lim.title + " karakter)"}><Txt v={mf.title} set={(v) => setMf({ ...mf, title: v })} disabled={ro} maxLength={lim.title} /></Field>
            <Field label={"İleti (en fazla " + lim.message + " karakter; satır sonu yeni paragraf olur)"}><textarea className="ig-field" rows={3} value={mf.message} disabled={ro} maxLength={lim.message} onChange={(e) => setMf({ ...mf, message: e.target.value })} /></Field>
            <div className="bk-form">
              <Field label="Sayfa görünümü"><select className="ig-field" value={mf.style} disabled={ro} onChange={(e) => setMf({ ...mf, style: e.target.value })}><option value="light">Açık tema</option><option value="dark">Koyu tema</option></select></Field>
              <Field label="Ziyaretçiye “şu kadar sonra yeniden deneyin” (Retry-After)"><select className="ig-field" value={mf.retry} disabled={ro} onChange={(e) => setMf({ ...mf, retry: Number(e.target.value) })}>
                {retryOpts.map(([n, l]) => <option key={n} value={n}>{l}</option>)}</select></Field>
            </div>
            <Field label={"Bakım sırasında siteyi görebilecek IP adresleri (satır başına bir IP ya da CIDR, en fazla " + lim.allow + ")"}>
              <textarea className="ig-field" rows={3} value={mf.allow} disabled={ro} spellCheck={false} placeholder={"203.0.113.7\n198.51.100.0/24"} onChange={(e) => setMf({ ...mf, allow: e.target.value })} /></Field>
            {!ro && cfg.client_ip && <div><Btn disabled={busy || parseAllow(mf.allow).includes(cfg.client_ip)} onClick={addMyIp}>Bu bilgisayarın IP adresini ekle ({cfg.client_ip})</Btn></div>}
            {!ro && <div><Btn kind={on ? "primary" : ""} disabled={busy} onClick={saveMaint}>{on ? "Bakım sayfasını güncelle" : "Ayarları kaydet (mod kapalı kalır)"}</Btn></div>}
            <Field label="Kayıtlı bakım sayfasının önizlemesi">
              <iframe title="Bakım sayfası önizlemesi" sandbox="" srcDoc={cfg.maintenance_preview} style={{ width: "100%", height: 260, border: "1px solid var(--ig-border, #ddd)", borderRadius: 10, background: "#fff" }} /></Field>
            <Note>İzinli IP adresleri bakım sırasında siteyi normal görür; kendi adresinizi eklemezseniz siz de bakım sayfasını görürsünüz. Alan adının kendisi görünür, panel (bu sayfa) etkilenmez. Sayfa 503 durum kodu ve Retry-After ile döner; arama motorları bakımı geçici sayar. Uptime izleme planlı bakımı kesinti saymaz. İleti ve başlık düz metindir ({ } ve ` kullanılamaz).</Note>
          </>}
        </div>
      </>}
    </>}

    {rule && <Modal title={rule.edit ? "Yönlendirmeyi düzenle" : "Yönlendirme ekle"} onClose={() => setRule(null)} footer={<><Btn onClick={() => setRule(null)}>Vazgeç</Btn><Btn kind="primary" disabled={busy} onClick={saveRule}>Kaydet</Btn></>}>
      <div className="bk-stack">
        {rule.err && <div className="bk-banner" data-tone="neg"><span>{rule.err}</span></div>}
        <Field label="Kaynak yol (bu sitedeki adres)"><Txt v={rule.from} set={(v) => setRule({ ...rule, from: v })} placeholder="/eski-sayfa" disabled={rule.edit} autoFocus={!rule.edit} /></Field>
        <Field label="Hedef (yol ya da tam adres)"><Txt v={rule.to} set={(v) => setRule({ ...rule, to: v })} placeholder="/yeni-sayfa  ya da  https://ornek.com/sayfa" autoFocus={rule.edit} /></Field>
        <Field label="Yönlendirme türü"><select className="ig-field" value={rule.code} onChange={(e) => setRule({ ...rule, code: Number(e.target.value) })}>
          <option value={301}>Kalıcı (301): adres sonsuza dek taşındı</option><option value={302}>Geçici (302): kısa süreliğine başka yerde</option></select></Field>
        <div className="ig-list-row"><span style={{ flex: 1 }}>Bu yolun altındaki her adresi de yönlendir (ör. /blog ve /blog/yazi)</span><Switch on={rule.prefix} onChange={(v) => setRule({ ...rule, prefix: v, keep: v ? rule.keep : false })} label="Altındaki adresler" /></div>
        {rule.prefix && <div className="ig-list-row"><span style={{ flex: 1 }}>Alt yolu hedefe ekle (/blog/yazi → hedef/yazi)</span><Switch on={rule.keep} onChange={(v) => setRule({ ...rule, keep: v })} label="Alt yolu ekle" /></div>}
        <Note>Aynı kaynak yol için tek kural olabilir; var olanı kaydetmek onu değiştirir. Birbirine dönen yönlendirmeler (A → B → A) kaydedilmez.</Note>
      </div>
    </Modal>}

    {pg && <Modal title={pg.code + " · " + PAGES[pg.code][0]} onClose={() => setPg(null)} footer={<><Btn onClick={() => setPg(null)}>{ro ? "Kapat" : "Vazgeç"}</Btn>{!ro && <Btn kind="primary" disabled={busy} onClick={savePage}>Kaydet</Btn>}</>}>
      <div className="bk-stack">
        {pg.err && <div className="bk-banner" data-tone="neg"><span>{pg.err}</span></div>}
        <Field label="Sayfa (HTML)"><textarea className="ig-field" rows={11} spellCheck={false} value={pg.html} disabled={ro} style={{ font: "13px ui-monospace,monospace" }} onChange={(e) => setPg({ ...pg, html: e.target.value })} /></Field>
        <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}>
          <span className="ig-muted" style={{ flex: 1 }}>{Math.max(1, Math.round(kb(pg.html) / 1024))} / {MAX_KB} KB</span>
          {!ro && <Btn disabled={busy} onClick={async () => { if (!pg.custom && pg.html === cfg.defaults[String(pg.code)]) return; if (await confirmDialog("Düzenlemeleriniz varsayılan şablonla değiştirilsin mi?", { okLabel: "Şablonu yükle" })) setPg({ ...pg, html: cfg.defaults[String(pg.code)], err: "" }); }}>Varsayılan şablonu yükle</Btn>}
        </div>
        <Field label="Önizleme">
          <iframe title="Sayfa önizlemesi" sandbox="" srcDoc={pg.html} style={{ width: "100%", height: 220, border: "1px solid var(--ig-border, #ddd)", borderRadius: 10, background: "#fff" }} /></Field>
      </div>
    </Modal>}
  </>;
}
