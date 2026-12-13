"use client";
import { StatCard, EmptyState } from "../../components/ingot/shell/kit";
import { useCallback, useEffect, useRef, useState } from "react";
import { Modal, Tabs } from "../../components/ingot/shell/kit";
import { confirmDialog, promptDialog } from "../dialogs";
import { withDomainConfirm as withConfirm } from "./ipblock";

// WordPress Toolkit: güncelleme politikası (tek site ve toplu), wordpress.org'da eklenti/tema arama ve kurma, WordPress kullanıcıları
// (liste, parola sıfırlama, rol), arama-değiştirme (staging). Bkz. docs/wp-toolkit.md.
// API: GET|PUT /sites/{id}/wp/update-policy, POST .../update-policy/run, GET|PUT /wp/update-policy (toplu, yönetici),
// GET .../wp/search, POST .../wp/install, GET .../wp/users, POST .../wp/users/{uid}/password|role, POST .../wp/searchreplace.
// Site sayfasındaki kutu bu ekranı açmadan önce siteyi seçer (openWpToolkitFor).

let pendingSite = null;
export const openWpToolkitFor = (id) => { pendingSite = Number(id); };

const CORE = { off: "Dokunma", minor: "Yalnız küçük sürümler (önerilen)", all: "Her yeni sürüm (büyük sürüm dahil)" };
const DAYS = ["Pazar", "Pazartesi", "Salı", "Çarşamba", "Perşembe", "Cuma", "Cumartesi"];
const STATUS = { ok: ["pos", "güncellendi"], nothing: ["neutral", "güncelleme yoktu"], failed: ["neg", "başarısız"], skipped: ["warn", "atlandı"] };
const pad = (n) => String(n).padStart(2, "0");
const never = (t) => !t || String(t).startsWith("0001") || new Date(t).getFullYear() < 2000;
const fmt = (t) => (never(t) ? "—" : new Date(t).toLocaleString("tr-TR"));
const stars = (r) => (Math.round((r || 0) / 2) / 10).toFixed(1) + " / 5";
const ROLE_TR = { administrator: "Yönetici", editor: "Editör", author: "Yazar", contributor: "Katkıcı", subscriber: "Abone", shop_manager: "Mağaza yöneticisi", customer: "Müşteri" };
const SLUG_RE = /^[a-z0-9][a-z0-9-]{0,99}$/;
const MIN_SEARCH = 4;

const policyText = (p) => !p.enabled ? "Kapalı" : [p.core === "off" ? "" : p.core === "minor" ? "çekirdek (küçük)" : "çekirdek (tümü)", p.plugins ? "eklentiler" : "", p.themes ? "temalar" : ""].filter(Boolean).join(", ") +
  " · " + (p.freq === "weekly" ? DAYS[p.weekday] + " " : "her gün ") + pad(p.hour) + ":00 UTC";

export default function WpToolkit({ ui, me, api, sites, h }) {
  const { PageHeader, Btn, Note, Pill, Field, Txt, Switch } = ui;
  const admin = me.role === "admin";
  const canWrite = me.role !== "viewer";
  const list = sites.filter((s) => s.kind === "wordpress");
  const [sid, setSid] = useState(() => (pendingSite && list.some((s) => s.id === pendingSite) ? pendingSite : list[0]?.id || 0));
  const [tab, setTab] = useState("policy");
  const [msg, setMsg] = useState(null); // { tone, text, steps? }
  const [busy, setBusy] = useState("");
  const [loadErr, setLoadErr] = useState("");
  // politika
  const [pol, setPol] = useState(null); // GET update-policy
  const [pf, setPf] = useState(null); // form
  const [bulk, setBulk] = useState(null); // GET /wp/update-policy
  const [pick, setPick] = useState({});
  // arama / kurma
  const [kind, setKind] = useState("plugin");
  const [q, setQ] = useState("");
  const [found, setFound] = useState(null); // { items, has_more, page, query, kind }
  // kullanıcılar
  const [users, setUsers] = useState(null);
  const [cred, setCred] = useState(null); // yeni parola: yalnız bu durumda tutulur, bir kez gösterilir
  const [roleFor, setRoleFor] = useState(null);
  const [newRole, setNewRole] = useState("");
  // arama-değiştirme
  const [pairs, setPairs] = useState([{ search: "", replace: "" }]);
  const [precise, setPrecise] = useState(true);
  const [prev, setPrev] = useState(null); // { key, report }
  const [srcSite, setSrcSite] = useState("");
  const alive = useRef(true);
  const gen = useRef(0);
  useEffect(() => { alive.current = true; pendingSite = null; return () => { alive.current = false; }; }, []);
  useEffect(() => { if (list.length && !list.some((s) => s.id === sid)) setSid(pendingSite && list.some((s) => s.id === pendingSite) ? pendingSite : list[0].id); }, [list.length, sid]); // eslint-disable-line react-hooks/exhaustive-deps
  const site = list.find((s) => s.id === sid);
  const susp = site?.status === "suspended";
  const ro = !canWrite || susp;
  const base = "/sites/" + sid + "/wp";

  const fillPol = (p) => { setPol(p); setPf({ enabled: !!p.enabled, core: p.core || "minor", plugins: !!p.plugins, themes: !!p.themes, freq: p.freq || "daily", hour: String(p.hour ?? 4), weekday: String(p.weekday ?? 1) }); };
  const loadBulk = useCallback(async () => {
    if (me.role === "client") return;
    try { const r = await api("/wp/update-policy"); if (alive.current) setBulk(r.sites || []); } catch { if (alive.current) setBulk([]); }
  }, [api, me.role]);
  const loadTab = useCallback(async () => {
    if (!sid) return;
    const my = ++gen.current;
    const ok = () => alive.current && gen.current === my;
    setLoadErr("");
    try {
      if (tab === "policy") { setPol(null); setPf(null); const r = await api(base + "/update-policy"); if (ok()) fillPol(r); loadBulk(); }
      else if (tab === "users") { setUsers(null); const r = await api(base + "/users"); if (ok()) setUsers(r); }
    } catch (e) { if (ok()) setLoadErr(e.message || "hata"); }
  }, [api, sid, tab, loadBulk]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { loadTab(); }, [loadTab]);
  useEffect(() => { setMsg(null); setFound(null); setUsers(null); setCred(null); setRoleFor(null); setPrev(null); setPairs([{ search: "", replace: "" }]); setSrcSite(""); }, [sid]);

  const act = async (what, fn) => { setBusy(what); setMsg(null); try { await fn(); } catch (e) { if (alive.current) setMsg({ tone: "neg", text: e.message || "hata", steps: e.steps }); } finally { if (alive.current) setBusy(""); } };

  // ---- güncelleme politikası ----
  const polBody = () => ({ enabled: pf.enabled, core: pf.core, plugins: pf.plugins, themes: pf.themes, freq: pf.freq, hour: Number(pf.hour), weekday: Number(pf.weekday) });
  const polErr = !pf ? "" : !/^\d+$/.test(pf.hour) || Number(pf.hour) > 23 ? "Saat 0 ile 23 arasında olmalı (UTC)." : pf.enabled && pf.core === "off" && !pf.plugins && !pf.themes ? "Açık bir politika çekirdek, eklenti ya da temalardan en az birini güncellemeli." : "";
  const savePol = () => act("policy", async () => {
    if (polErr) { setMsg({ tone: "neg", text: polErr }); return; }
    const r = await withConfirm(site, (c) => api(base + "/update-policy", "PUT", { ...polBody(), ...(c ? { confirm_domain: c } : {}) }));
    if (!r || !alive.current) return;
    fillPol(r); loadBulk();
    setMsg({ tone: "pos", text: site.domain + ": güncelleme politikası " + (r.enabled ? "kaydedildi." : "kapatıldı.") });
  });
  const runPol = () => act("run", async () => {
    if (!(await confirmDialog(site.domain + " için kayıtlı politika şimdi çalıştırılsın mı?\nÖnce tam yedek alınır, güncellemeler uygulanır; site yüklenmezse yedekten geri yüklenir. Bekleyen güncelleme yoksa hiçbir şey yapılmaz.", { title: "Politikayı şimdi çalıştır", okLabel: "Çalıştır" }))) return;
    try {
      const r = await api(base + "/update-policy/run", "POST", {});
      if (alive.current) setMsg({ tone: "pos", text: site.domain + ": " + (r.nothing ? "bekleyen güncelleme yok." : "güncellendi."), steps: r.steps });
    } finally { if (alive.current) { loadTab(); } }
  });
  const chosen = Object.keys(pick).filter((k) => pick[k]).map(Number);
  const applyBulk = () => act("bulk", async () => {
    if (polErr) { setMsg({ tone: "neg", text: polErr }); return; }
    if (!chosen.length) { setMsg({ tone: "neg", text: "Önce tablodan site seçin." }); return; }
    let confirm;
    if (pf.enabled && pf.core === "all") {
      const t = await promptDialog(chosen.length + " sitede çekirdeğin büyük sürümleri de otomatik güncellenecek; eklenti/tema uyumsuzluğu siteleri bozabilir (bozulursa yedekten geri yüklenir).\nOnaylamak için major yazın:", { title: "Büyük sürüm politikası", label: "major", expect: "major", okLabel: "Uygula" });
      if (t === null) return;
      confirm = t;
    } else if (!(await confirmDialog(chosen.length + " siteye şu politika yazılacak: " + policyText(polBody()) + ".", { title: "Toplu politika", okLabel: "Uygula" }))) return;
    const r = await api("/wp/update-policy", "PUT", { site_ids: chosen, ...polBody(), ...(confirm ? { confirm } : {}) });
    if (!alive.current) return;
    setPick({}); loadBulk(); loadTab();
    setMsg({ tone: (r.skipped || []).length ? "warn" : "pos", text: (r.applied || []).length + " siteye uygulandı" + ((r.skipped || []).length ? "; atlananlar: " + r.skipped.join(", ") : ".") });
  });

  // ---- eklenti / tema arama ----
  const qErr = q.trim().length > 0 && q.trim().length < 2 ? "En az 2 karakter yazın." : q.trim().startsWith("-") ? "Arama sözcüğü - ile başlayamaz." : "";
  const search = (page, append) => act("search", async () => {
    if (!q.trim() || qErr) { if (!q.trim()) setMsg({ tone: "neg", text: "Aranacak sözcüğü yazın." }); return; }
    const r = await api(base + "/search?type=" + kind + "&q=" + encodeURIComponent(q.trim()) + "&page=" + page);
    if (!alive.current) return;
    setFound((f) => ({ items: append && f ? [...f.items, ...r.items] : r.items, has_more: r.has_more, page: r.page, query: q.trim(), kind }));
    if (!r.items.length && !append) setMsg({ tone: "warn", text: "wordpress.org'da sonuç bulunamadı." });
  });
  const install = (it, activate) => act("install:" + it.slug, async () => {
    if (!SLUG_RE.test(it.slug)) { setMsg({ tone: "neg", text: "Geçersiz ad." }); return; }
    const noun = kind === "plugin" ? "eklentisi" : "teması";
    if (!(await confirmDialog(site.domain + " sitesine wordpress.org'dan “" + it.name + "” " + noun + " kurulacak" + (activate ? " ve etkinleştirilecek" : "") + "." + (activate && kind === "theme" ? "\nSitenin görünümü değişir." : "") + "\nEtkinleştirme siteyi bozarsa otomatik geri alınır.", { title: "Kur", okLabel: activate ? "Kur ve etkinleştir" : "Kur" }))) return;
    const r = await api(base + "/install", "POST", { type: kind, slug: it.slug, activate });
    if (!alive.current) return;
    setFound((f) => f && { ...f, items: f.items.map((x) => x.slug === it.slug ? { ...x, installed: true, status: activate ? "active" : "inactive" } : x) });
    setMsg({ tone: "pos", text: site.domain + ": " + it.name + " kuruldu" + (activate ? " ve etkinleştirildi." : "."), steps: r.steps });
  });

  // ---- kullanıcılar ----
  const resetPw = (u) => act("pw:" + u.id, async () => {
    const typed = await promptDialog(u.login + " kullanıcısının parolası sıfırlanacak: eski parola geçersiz olur, açık oturumları kapanır. Yeni rastgele parola yalnızca bir kez gösterilir; kullanıcıya e-posta gönderilmez.\nOnaylamak için alan adını yazın:", { title: "Parolayı sıfırla", label: site.domain, expect: site.domain, okLabel: "Sıfırla", danger: true });
    if (typed === null) return;
    const r = await api(base + "/users/" + u.id + "/password", "POST", { confirm_domain: typed });
    if (alive.current) { setCred({ login: r.login || u.login, password: r.password, site: site.domain }); setMsg({ tone: "pos", text: u.login + ": parola sıfırlandı." }); }
  });
  const setRole = () => act("role", async () => {
    const u = roleFor;
    if (!newRole) return;
    const r = await withConfirm(site, (c) => api(base + "/users/" + u.id + "/role", "POST", { role: newRole, ...(c ? { confirm_domain: c } : {}) }));
    if (!r || !alive.current) return;
    setRoleFor(null);
    setMsg({ tone: "pos", text: u.login + ": rol " + (ROLE_TR[newRole] || newRole) + " yapıldı." });
    setUsers(await api(base + "/users"));
  });

  // ---- arama-değiştirme ----
  const pairKey = JSON.stringify([pairs, precise]);
  const pairErr = (() => {
    const seen = new Set();
    for (const p of pairs) {
      if (p.search.length < MIN_SEARCH) return "Aranan metin en az " + MIN_SEARCH + " karakter olmalı.";
      if (p.search.startsWith("-") || p.replace.startsWith("-")) return "Metinler - ile başlayamaz.";
      if (/[\u0000-\u001f\u007f]/.test(p.search + p.replace)) return "Metinler satır sonu ya da denetim karakteri içeremez.";
      if (p.search === p.replace) return "Aranan ve yeni metin aynı.";
      if (seen.has(p.search)) return "Aynı metin iki kez aranamaz.";
      seen.add(p.search);
      if (site && p.search.toLowerCase().includes(site.domain.toLowerCase()) && !p.replace.toLowerCase().includes(site.domain.toLowerCase())) return "Sitenin kendi alan adı başka bir adresle değiştirilemez; kopya için siteyi klonlayıp orada değiştirin.";
    }
    return "";
  })();
  const fillFrom = (id) => {
    setSrcSite(id);
    const s = list.find((x) => String(x.id) === String(id));
    if (!s || !site) return;
    setPairs([{ search: "https://" + s.domain, replace: "https://" + site.domain }, { search: "http://" + s.domain, replace: "https://" + site.domain }, { search: "//" + s.domain, replace: "//" + site.domain }]);
    setPrev(null);
  };
  const preview = () => act("preview", async () => {
    if (pairErr) { setMsg({ tone: "neg", text: pairErr }); return; }
    const r = await api(base + "/searchreplace", "POST", { pairs, precise, dry_run: true });
    if (alive.current) { setPrev({ key: pairKey, report: r.replace }); setMsg(null); }
  });
  const apply = () => act("apply", async () => {
    if (pairErr || !prev || prev.key !== pairKey) { setMsg({ tone: "neg", text: "Önce aynı ayarlarla önizleme yapın." }); return; }
    const typed = await promptDialog(site.domain + " veritabanında " + prev.report.total + " yer kalıcı olarak değiştirilecek (" + pairs.length + " çift). Önce tam yedek alınır; site yüklenmezse yedekten geri yüklenir.\nOnaylamak için alan adını yazın:", { title: "Arama-değiştirmeyi uygula", label: site.domain, expect: site.domain, okLabel: "Uygula", danger: true });
    if (typed === null) return;
    const r = await api(base + "/searchreplace", "POST", { pairs, precise, confirm_domain: typed });
    if (alive.current) { setPrev(null); setMsg({ tone: "pos", text: site.domain + ": " + (r.replace ? r.replace.total : 0) + " yerde değiştirildi.", steps: r.steps }); }
  });

  const items = [{ id: "policy", label: "Güncelleme politikası" }, { id: "extensions", label: "Eklenti ve tema kur" }, { id: "users", label: "WordPress kullanıcıları" }, { id: "replace", label: "Arama-değiştirme" }];
  const rows = (found?.items || []);
  const roles = users?.roles || [];

  return <>
    <PageHeader title="WordPress Toolkit" sub="Otomatik güncelleme politikası, wordpress.org'dan eklenti/tema arama ve kurma, WordPress kullanıcı yönetimi ve staging için serialize güvenli arama-değiştirme. Her değiştiren işlem sunucuda doğrulanır; riskli olanlar yedek alır ve site bozulursa geri yükler." />
    {list.length === 0 ? <div className="ig-card"><EmptyState title="Henüz WordPress sitesi yok" description="İlgili siteleri oluşturduğunuzda bu bölümden yönetebilirsiniz." site /></div> : <>
      <div style={{ display: "flex", gap: 12, alignItems: "flex-end", flexWrap: "wrap", marginBottom: 12 }}>
        <Field label="Site"><select className="ig-field" value={sid} onChange={(e) => setSid(Number(e.target.value))}>
          {list.map((s) => <option key={s.id} value={s.id}>{s.domain}{s.status === "suspended" ? " (askıda)" : ""}</option>)}</select></Field>
        {site && <Btn onClick={() => h.open(site)}>Siteyi yönet</Btn>}
      </div>
      {msg && <div className="bk-banner" data-tone={msg.tone}><span>{msg.text}{(msg.steps || []).length > 0 && " · " + msg.steps[msg.steps.length - 1]}</span><button className="ig-ghost" onClick={() => setMsg(null)}>Kapat</button></div>}
      {susp && <div className="bk-banner" data-tone="warn"><span>Site askıda: değiştiren işlemler kapalı, okuma çalışır. Değiştirmek için önce siteyi geri açın.</span></div>}
      {!canWrite && <Note>İzleyici olarak görebilirsiniz; değiştiremezsiniz.</Note>}
      {loadErr && <div className="bk-banner" data-tone="neg"><span>{loadErr}</span><button className="ig-ghost" onClick={loadTab}>Yeniden dene</button></div>}
      <Tabs label="WordPress Toolkit bölümleri" value={tab} onChange={(t) => { setTab(t); setMsg(null); }} items={items} />
      <div className="bk-stack" style={{ marginTop: 12 }}>

        {tab === "policy" && <>
          {!pf && !loadErr && <Note>Okunuyor…</Note>}
          {pf && <div className="ig-card" style={{ padding: 16 }}><div className="bk-stack">
            <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
              <span className="ig-strong" style={{ flex: 1 }}>{site.domain}: otomatik güncelleme</span>
              <Pill tone={pol?.enabled ? "pos" : "neutral"}>{pol?.enabled ? "Açık" : "Kapalı"}</Pill>
              <Switch on={pf.enabled} onChange={(v) => !ro && setPf({ ...pf, enabled: v })} label="Otomatik güncelleme" />
            </div>
            <div className="bk-form">
              <Field label="WordPress çekirdeği"><select className="ig-field" value={pf.core} disabled={ro} onChange={(e) => setPf({ ...pf, core: e.target.value })}>
                {Object.entries(CORE).map(([k, v]) => <option key={k} value={k}>{v}</option>)}</select></Field>
              <Field label="Sıklık"><select className="ig-field" value={pf.freq} disabled={ro} onChange={(e) => setPf({ ...pf, freq: e.target.value })}>
                <option value="daily">Her gün</option><option value="weekly">Haftada bir</option></select></Field>
              {pf.freq === "weekly" && <Field label="Gün"><select className="ig-field" value={pf.weekday} disabled={ro} onChange={(e) => setPf({ ...pf, weekday: e.target.value })}>
                {DAYS.map((d, i) => <option key={d} value={i}>{d}</option>)}</select></Field>}
              <Field label="Saat (UTC, 0-23)"><Txt v={pf.hour} set={(v) => setPf({ ...pf, hour: v })} type="number" min="0" max="23" disabled={ro} /></Field>
            </div>
            <div className="ig-list-row"><span style={{ flex: 1 }}>Eklentileri de güncelle</span><Switch on={pf.plugins} onChange={(v) => !ro && setPf({ ...pf, plugins: v })} label="Eklentileri güncelle" /></div>
            <div className="ig-list-row"><span style={{ flex: 1 }}>Temaları da güncelle</span><Switch on={pf.themes} onChange={(v) => !ro && setPf({ ...pf, themes: v })} label="Temaları güncelle" /></div>
            {polErr && <Note>{polErr}</Note>}
            {pf.enabled && pf.core === "all" && <div className="bk-banner" data-tone="warn"><span>Büyük sürümler eklenti/tema uyumsuzluğuyla siteyi bozabilir; bozulursa yedekten geri yüklenir ama o sürede site kesinti yaşar. Kaydederken alan adı onayı istenir.</span></div>}
            {!ro && <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
              <Btn kind="primary" disabled={!!busy || !!polErr} onClick={savePol}>Politikayı kaydet</Btn>
              {pol?.configured && <Btn disabled={!!busy} onClick={runPol}>Şimdi çalıştır</Btn>}
            </div>}
            <div className="ig-muted">
              {pol?.configured ? <>Son çalışma: {fmt(pol.last_run)}{pol.last_status && STATUS[pol.last_status] && <> <Pill tone={STATUS[pol.last_status][0]}>{STATUS[pol.last_status][1]}</Pill></>}{pol.last_msg && <> · {pol.last_msg}</>}{pol.next_run && <> · Sonraki: {fmt(pol.next_run)}</>}</> : "Bu site için henüz bir politika kaydedilmedi; hiçbir şey otomatik güncellenmiyor."}
            </div>
            <Note>Politika zamanı geldiğinde yalnızca bekleyen bir güncelleme varsa çalışır: önce tam yedek alınır, güncellenir, site eklenti ve temalarla yüklenerek denetlenir; sorun varsa yedekten geri yüklenir ve bildirim (WordPress güncellemesi olayı) gelir. Güncelleme yoksa yedek bile alınmaz. Askıdaki site, geri açılınca bir kez çalışır. Saatler UTC’dir.</Note>
          </div></div>}

          {me.role !== "client" && <div className="ig-card" style={{ padding: 16 }}><div className="bk-stack">
            <div className="ig-strong">Tüm WordPress siteleri</div>
            {bulk === null && <Note>Okunuyor…</Note>}
            {bulk && bulk.length === 0 && <Note>WordPress sitesi yok.</Note>}
            {bulk && bulk.map((r) => <div className="ig-list-row" key={r.site.id} style={{ flexWrap: "wrap", gap: 8 }}>
              {admin && <input type="checkbox" aria-label={r.site.domain + " seç"} checked={!!pick[r.site.id]} disabled={busy === "bulk"} onChange={(e) => setPick({ ...pick, [r.site.id]: e.target.checked })} />}
              <button className="ig-ghost" style={{ flex: 1, minWidth: 160, textAlign: "left" }} onClick={() => setSid(r.site.id)}><span className="ig-strong">{r.site.domain}</span></button>
              <span className="ig-muted">{policyText(r.policy)}</span>
              {r.policy.last_status && STATUS[r.policy.last_status] ? <Pill tone={STATUS[r.policy.last_status][0]}>{STATUS[r.policy.last_status][1]}</Pill> : <Pill>{r.policy.configured ? "henüz çalışmadı" : "politika yok"}</Pill>}
              {r.site.status === "suspended" && <Pill tone="warn">askıda</Pill>}
            </div>)}
            {admin && bulk && bulk.length > 0 && <div style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center" }}>
              <Btn onClick={() => setPick(Object.fromEntries(bulk.map((r) => [r.site.id, true])))}>Hepsini seç</Btn>
              <Btn disabled={!chosen.length || !!busy || !!polErr || !pf} onClick={applyBulk}>Yukarıdaki politikayı seçili {chosen.length} siteye uygula</Btn>
            </div>}
            {admin && <Note>Toplu uygulama, yukarıdaki formdaki ayarları (açık/kapalı, çekirdek, eklenti, tema, zaman) seçili sitelere yazar; her sitenin son çalışma bilgisi korunur. Siteye tıklayınca formu o sitenin ayarlarıyla açılır.</Note>}
          </div></div>}
        </>}

        {tab === "extensions" && <>
          <div className="ig-card" style={{ padding: 16 }}><div className="bk-stack">
            <div className="bk-form">
              <Field label="Tür"><select className="ig-field" value={kind} onChange={(e) => { setKind(e.target.value); setFound(null); }}>
                <option value="plugin">Eklenti</option><option value="theme">Tema</option></select></Field>
              <Field label="Aranacak sözcük (wordpress.org)"><Txt v={q} set={setQ} placeholder={kind === "plugin" ? "örn. iletişim formu, önbellek, seo" : "örn. blog, mağaza, twenty"} onKeyDown={(e) => e.key === "Enter" && search(1, false)} maxLength={100} /></Field>
            </div>
            {qErr && <Note>{qErr}</Note>}
            <div><Btn kind="primary" disabled={!!busy || !!qErr} onClick={() => search(1, false)}>{busy === "search" ? "Aranıyor…" : "Ara"}</Btn></div>
            <Note>Yalnızca wordpress.org dizinindeki eklenti ve temalar, adlarıyla kurulur; adres ya da zip yükleme yoktur. Kurulum etkinleştirmeden önce siteyi dener: site yüklenmezse etkinleştirme geri alınır ve yeni kurulan eklenti/tema silinir. Premium (ücretli) eklentiler wordpress.org’da olmadığı için burada bulunamaz.</Note>
          </div></div>
          {found && rows.length > 0 && rows.map((it) => <div className="ig-list-row" key={it.slug} style={{ flexWrap: "wrap", gap: 8, alignItems: "flex-start" }}>
            <div style={{ flex: 1, minWidth: 220 }}>
              <div><span className="ig-strong">{it.name}</span> <span className="ig-muted">{it.slug} · {it.version}</span></div>
              {it.description && <div className="ig-muted">{it.description}</div>}
              <div className="ig-muted">{it.author && <>{it.author} · </>}{it.num_ratings ? "puan " + stars(it.rating) + " (" + it.num_ratings + " oy)" : "henüz puan yok"}{it.active_installs ? " · " + it.active_installs.toLocaleString("tr-TR") + "+ etkin kurulum" : ""}</div>
            </div>
            {it.installed ? <Pill tone={it.status === "active" ? "pos" : "neutral"}>{it.status === "active" ? "kurulu, etkin" : "kurulu"}</Pill> : !ro && <>
              <Btn disabled={!!busy} onClick={() => install(it, false)}>Kur</Btn>
              <Btn kind="primary" disabled={!!busy} onClick={() => install(it, true)}>{busy === "install:" + it.slug ? "Kuruluyor…" : "Kur ve etkinleştir"}</Btn></>}
          </div>)}
          {found && found.has_more && <div><Btn disabled={!!busy} onClick={() => search(found.page + 1, true)}>Daha fazla göster</Btn></div>}
        </>}

        {tab === "users" && <>
          {!users && !loadErr && <Note>Okunuyor…</Note>}
          {users && <>
            <Note>{users.total > users.users.length ? "İlk " + users.users.length + " kullanıcı gösteriliyor (toplam " + users.total + ")." : users.total + " kullanıcı."} Parola hash’leri okunmaz.</Note>
            {users.users.map((u) => <div className="ig-list-row" key={u.id} style={{ flexWrap: "wrap", gap: 8 }}>
              <div style={{ flex: 1, minWidth: 200 }}><span className="ig-strong">{u.login}</span> <span className="ig-muted">#{u.id}{u.name && u.name !== u.login ? " · " + u.name : ""}</span>
                <div className="ig-muted">{u.email}{u.registered ? " · kayıt " + u.registered : ""}</div></div>
              {u.roles.length === 0 ? <Pill>rolsüz</Pill> : u.roles.map((r) => <Pill key={r} tone={r === "administrator" ? "warn" : "neutral"}>{ROLE_TR[r] || r}</Pill>)}
              {!ro && <>
                <Btn disabled={!!busy} onClick={() => { setRoleFor(u); setNewRole(u.roles[0] || roles[0] || ""); }}>Rol değiştir</Btn>
                <Btn disabled={!!busy} onClick={() => resetPw(u)}>Parolayı sıfırla</Btn></>}
            </div>)}
          </>}
          {cred && <Modal title="Yeni WordPress parolası" onClose={() => setCred(null)} footer={<Btn kind="primary" onClick={() => setCred(null)}>Kaydettim, kapat</Btn>}>
            <div className="bk-stack">
              <div className="bk-banner" data-tone="warn"><span>Bu parola yalnızca şimdi gösterilir ve panelde saklanmaz. Kullanıcıya güvenli bir yolla iletin; kapatmadan önce kopyalayın.</span></div>
              <div className="ig-list-row"><span style={{ flex: 1 }}>Giriş adresi</span><code>{"https://" + cred.site + "/wp-admin/"}</code></div>
              <div className="ig-list-row"><span style={{ flex: 1 }}>Kullanıcı</span><code>{cred.login}</code></div>
              <div className="ig-list-row"><span style={{ flex: 1 }}>Parola</span><code style={{ userSelect: "all" }}>{cred.password}</code></div>
            </div>
          </Modal>}
          {roleFor && <Modal title={roleFor.login + ": rol değiştir"} onClose={() => setRoleFor(null)} footer={<><Btn onClick={() => setRoleFor(null)}>Vazgeç</Btn><Btn kind="primary" disabled={!!busy || !newRole || (roleFor.roles.length === 1 && roleFor.roles[0] === newRole)} onClick={setRole}>Rolü değiştir</Btn></>}>
            <div className="bk-stack">
              <Field label="Yeni rol"><select className="ig-field" value={newRole} onChange={(e) => setNewRole(e.target.value)}>
                {roles.map((r) => <option key={r} value={r}>{ROLE_TR[r] || r}</option>)}</select></Field>
              <Note>Kullanıcının mevcut rolleri (varsa birden fazla) tek bu rolle değiştirilir. Yönetici rolü vermek ya da almak alan adı onayı ister; sitenin son yöneticisi düşürülemez.</Note>
            </div>
          </Modal>}
        </>}

        {tab === "replace" && <>
          <div className="ig-card" style={{ padding: 16 }}><div className="bk-stack">
            {list.length > 1 && <Field label="Kopya sonrası hızlı doldur: şu sitenin adresini bu sitenin adresiyle değiştir">
              <select className="ig-field" value={srcSite} disabled={ro} onChange={(e) => fillFrom(e.target.value)}>
                <option value="">Seçin (isteğe bağlı)</option>
                {list.filter((s) => s.id !== sid).map((s) => <option key={s.id} value={s.id}>{s.domain}</option>)}</select></Field>}
            {pairs.map((p, i) => <div className="bk-form" key={i} style={{ alignItems: "flex-end" }}>
              <Field label={i === 0 ? "Aranan metin" : "Aranan metin " + (i + 1)}><Txt v={p.search} set={(v) => { setPairs(pairs.map((x, j) => j === i ? { ...x, search: v } : x)); setPrev(null); }} placeholder="https://canli-site.com" disabled={ro} maxLength={500} /></Field>
              <Field label="Yeni metin"><Txt v={p.replace} set={(v) => { setPairs(pairs.map((x, j) => j === i ? { ...x, replace: v } : x)); setPrev(null); }} placeholder="https://test.canli-site.com" disabled={ro} maxLength={500} /></Field>
              {!ro && pairs.length > 1 && <Btn onClick={() => { setPairs(pairs.filter((_, j) => j !== i)); setPrev(null); }}>Çifti kaldır</Btn>}
            </div>)}
            {!ro && pairs.length < 5 && <div><Btn onClick={() => { setPairs([...pairs, { search: "", replace: "" }]); setPrev(null); }}>Çift ekle</Btn></div>}
            <div className="ig-list-row"><span style={{ flex: 1 }}>Kesin kip (--precise): her sütunu PHP ile işler; serialize verilerde daha güvenli ama yavaştır</span><Switch on={precise} onChange={(v) => { if (!ro) { setPrecise(v); setPrev(null); } }} label="Kesin kip" /></div>
            {pairErr && pairs.some((p) => p.search) && <Note>{pairErr}</Note>}
            {!ro && <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
              <Btn kind="primary" disabled={!!busy || !!pairErr} onClick={preview}>{busy === "preview" ? "Önizleniyor…" : "Önizle (hiçbir şey değişmez)"}</Btn>
              <Btn kind="danger" disabled={!!busy || !!pairErr || !prev || prev.key !== pairKey || prev.report.total === 0} onClick={apply}>{busy === "apply" ? "Uygulanıyor…" : "Uygula"}</Btn>
            </div>}
            <Note>Düz metin aranır (düzenli ifade yok). WordPress’in serialize ettiği değerler (ayarlar, widget’lar, sayfa oluşturucu verileri) çözülüp değiştirilip yeniden serialize edilir, uzunluklar bozulmaz; yazıların guid sütununa dokunulmaz. Uygulamak önce tam yedek alır, alan adı onayı ister ve site yüklenmezse yedekten geri yükler. Sitenin kendi alan adını başka adresle değiştirmek reddedilir. Tipik kullanım: klonlanmış ya da staging sitede canlı adresleri test adresiyle değiştirmek (yukarıdaki hızlı doldurma https, http ve // biçimlerini birlikte yazar).</Note>
          </div></div>
          {prev && <div className="ig-card" style={{ padding: 16 }}><div className="bk-stack">
            <div className="ig-strong">Önizleme: {prev.report.total} yerde değişiklik yapılacak</div>
            {prev.report.rows.length === 0 && <Note>Aranan metin veritabanında bulunamadı; uygulanacak bir şey yok.</Note>}
            {prev.report.rows.map((r) => <div className="ig-list-row" key={r.table + "." + r.column}><code style={{ flex: 1 }}>{r.table}.{r.column}</code><span>{r.count}</span><Pill tone={r.type === "PHP" ? "info" : "neutral"}>{r.type === "PHP" ? "serialize güvenli (PHP)" : "SQL"}</Pill></div>)}
            {prev.report.truncated && <Note>Liste kısaltıldı; toplam sayı doğrudur.</Note>}
            {prev.key !== pairKey && <Note>Ayarlar değişti: uygulamadan önce yeniden önizleyin.</Note>}
          </div></div>}
        </>}
      </div>
    </>}
  </>;
}
