"use client";
import { StatCard, EmptyState } from "../../components/ingot/shell/kit";
import { useCallback, useEffect, useRef, useState } from "react";
import { Tabs } from "../../components/ingot/shell/kit";
import { confirmDialog, promptDialog } from "../dialogs";

// Site bazlı IP engeli, izin listesi ve hotlink koruması (bkz. docs/ip-engeli.md).
// API: GET /sites/{id}/ipblock, POST|DELETE .../ipblock/deny, POST|DELETE .../ipblock/allow, PUT .../ipblock/mode, PUT .../ipblock/hotlink.
// Günlükler ekranındaki "IP engelle" kısayolu blockIpDialog'u kullanır; site sayfası / günlükler bu ekranı açmadan önce siteyi seçer.

let pendingSite = null;
export const openIpBlockFor = (id) => { pendingSite = Number(id); };

const parseList = (t) => t.split(/[\s,]+/).map((x) => x.trim()).filter(Boolean);
const IPV4 = /^(\d{1,3})(\.\d{1,3}){3}(\/\d{1,2})?$/;
const IPV6 = /^[0-9a-fA-F:.]{2,45}(\/\d{1,3})?$/;
const PATH_RE = /^\/[A-Za-z0-9._~/-]{0,199}$/;
const EXT_RE = /^[a-z0-9]{1,8}$/;
const DOM_RE = /^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/;
const STATUS = {
  allow: ["pos", "İzinli listede: engellerden muaf"],
  deny: ["neg", "Engelli: siteyi göremezsiniz (403)"],
  closed: ["warn", "Site yalnız izinli IP'lere açık: siz göremezsiniz"],
};

// İstemci ön denetimi (hızlı geri bildirim); asıl doğrulama sunucuda ve ajanda yapılır (sites.NormIP).
const ipError = (v) => {
  const s = v.trim();
  if (!s) return "IP adresi ya da CIDR aralığı yazın.";
  const ok = s.includes(":") ? IPV6.test(s) : IPV4.test(s) && s.split("/")[0].split(".").every((n) => Number(n) <= 255);
  if (!ok) return "Geçerli bir IPv4/IPv6 adresi ya da CIDR aralığı yazın (örn. 203.0.113.9 ya da 203.0.113.0/24).";
  return "";
};

// Sunucu alan adı onayı isterse (kendi IP'nizi ya da çok geniş bir aralığı engellemek, siteyi kapatmak) kullanıcıya sorup yeniden dener.
// run(confirmDomain) çağrısı api() sonucunu döndürür; iptalde null.
export async function withDomainConfirm(site, run) {
  try { return await run(null); } catch (e) {
    const m = e.message || "";
    if (!/confirm_domain/.test(m)) throw e;
    const why = m.replace(/:?\s*confirm_domain alanına.*$/, "");
    const typed = await promptDialog(why.charAt(0).toUpperCase() + why.slice(1) + ".\nOnaylamak için alan adını yazın:", { title: "Onay gerekli", label: site.domain, expect: site.domain, okLabel: "Onayla" });
    if (typed === null) return null;
    return run(typed);
  }
}

// Günlükler ekranından: onay ister, engeller. Döndürür: { config, steps } | null (vazgeçildi). Hata fırlatır.
export async function blockIpDialog(api, site, ip, note) {
  if (!(await confirmDialog(ip + " adresi " + site.domain + " sitesinde engellensin mi?\nBu adresten gelen ziyaretçiler siteyi göremez (403). Panel ve diğer siteler etkilenmez; engeli IP engeli ekranından kaldırabilirsiniz.", { title: "IP engelle", danger: true, okLabel: "Engelle" }))) return null;
  return withDomainConfirm(site, (c) => api("/sites/" + site.id + "/ipblock/deny", "POST", { value: ip, note: note || "günlükten engellendi", ...(c ? { confirm_domain: c } : {}) }));
}

export default function IpBlock({ ui, me, api, sites, h }) {
  const { PageHeader, Btn, Note, Pill, Field, Txt, Switch } = ui;
  const canWrite = me.role !== "viewer";
  const list = sites.filter((s) => s.kind);
  const [sid, setSid] = useState(() => (pendingSite && list.some((s) => s.id === pendingSite) ? pendingSite : list[0]?.id || 0));
  const [tab, setTab] = useState("deny");
  const [cfg, setCfg] = useState(null); // GET /sites/{id}/ipblock
  const [loadErr, setLoadErr] = useState("");
  const [msg, setMsg] = useState(null); // { tone, text }
  const [busy, setBusy] = useState(false);
  const [form, setForm] = useState({ value: "", note: "" }); // engel / izin ekleme formu (sekmeye göre)
  const [formErr, setFormErr] = useState("");
  const [paths, setPaths] = useState("");
  const [hot, setHot] = useState(null);
  const alive = useRef(true);
  const gen = useRef(0);
  useEffect(() => { alive.current = true; pendingSite = null; return () => { alive.current = false; }; }, []);
  useEffect(() => { if (list.length && !list.some((s) => s.id === sid)) setSid(pendingSite && list.some((s) => s.id === pendingSite) ? pendingSite : list[0].id); }, [list.length, sid]); // eslint-disable-line react-hooks/exhaustive-deps
  const site = list.find((s) => s.id === sid);
  const susp = site?.status === "suspended";
  const ro = !canWrite || susp;
  const base = "/sites/" + sid + "/ipblock";

  const fill = (c) => {
    setCfg(c);
    setPaths((c.only_paths || []).join("\n"));
    setHot({ enabled: !!c.hotlink?.enabled, ext: (c.hotlink?.extensions || c.default_extensions || []).join(", "), allowed: (c.hotlink?.allowed || []).join("\n"), blockEmpty: !!c.hotlink?.block_empty });
  };
  const load = useCallback(async () => {
    if (!sid) return;
    const my = ++gen.current;
    setCfg(null); setLoadErr(""); setHot(null);
    try { const c = await api("/sites/" + sid + "/ipblock"); if (alive.current && gen.current === my) fill(c); }
    catch (e) { if (alive.current && gen.current === my) setLoadErr(e.message || "hata"); }
  }, [api, sid]);
  useEffect(() => { load(); }, [load]);
  useEffect(() => { setForm({ value: "", note: "" }); setFormErr(""); }, [tab, sid]);

  const act = async (fn) => { setBusy(true); setMsg(null); try { await fn(); } catch (e) { if (alive.current) setMsg({ tone: "neg", text: e.message || "hata" }); } finally { if (alive.current) setBusy(false); } };
  const done = (r, text) => { fill(r.config); setMsg({ tone: "pos", text: site.domain + ": " + text + ((r.steps || []).length > 1 ? " · " + r.steps[r.steps.length - 1] : "") }); };
  const lim = cfg?.limits || {};
  const deny = cfg?.deny || [], allow = cfg?.allow || [];

  const add = (kind, value, note) => act(async () => {
    const bad = ipError(value);
    if (bad) { setFormErr(bad); return; }
    setFormErr("");
    try {
      const r = await withDomainConfirm(site, (c) => api(base + "/" + kind, "POST", { value: value.trim(), note: (note || "").trim(), ...(c ? { confirm_domain: c } : {}) }));
      if (!r) return;
      done(r, kind === "deny" ? "IP engellendi." : "izinli listeye eklendi.");
      setForm({ value: "", note: "" });
    } catch (e) { setFormErr(e.message || "hata"); }
  });
  const del = (kind, e) => act(async () => {
    const q = kind === "deny"
      ? e.value + " engeli kaldırılsın mı? Bu adresten gelen ziyaretçiler siteyi yeniden görebilir."
      : e.value + " izinli listeden çıkarılsın mı?" + (cfg.allow_only ? " Site yalnız izinli IP'lere açık olduğundan bu adres siteye giremez hale gelir." : "");
    if (!(await confirmDialog(q, { danger: kind === "allow" && cfg.allow_only, okLabel: kind === "deny" ? "Engeli kaldır" : "Çıkar" }))) return;
    const r = await withDomainConfirm(site, (c) => api(base + "/" + kind + "?value=" + encodeURIComponent(e.value) + (c ? "&confirm_domain=" + encodeURIComponent(c) : ""), "DELETE"));
    if (r) done(r, kind === "deny" ? "engel kaldırıldı." : "izinli listeden çıkarıldı.");
  });

  // ---- yalnız izinli IP'ler kipi ----
  const pathList = parseList(paths);
  const pathErr = pathList.length > lim.paths ? "Yol sayısı sınırı aşıldı (en fazla " + lim.paths + ")." : pathList.find((p) => !PATH_RE.test(p) || p.includes("..") || p.includes("//")) ? "Yollar / ile başlamalı (örn. /wp-admin); joker, .., // ve sorgu dizesi kullanılamaz." : "";
  const saveMode = (on) => act(async () => {
    if (on) {
      if (pathErr) { setMsg({ tone: "neg", text: pathErr }); return; }
      if (allow.length === 0) { setMsg({ tone: "neg", text: "Önce izinli listeye en az bir IP ekleyin (yoksa site herkese kapanır)." }); return; }
      const what = pathList.length && !pathList.includes("/") ? pathList.join(", ") + " adresleri" : site.domain + " sitesinin tamamı";
      const typed = await promptDialog(what + " izinli listedekiler dışında herkese KAPANIR (403). Panel etkilenmez. Sunucunun kendi IP adresi listede değilse uptime izleme ve WordPress zamanlanmış görevleri de 403 alır.\nOnaylamak için alan adını yazın:", { title: "Yalnız izinli IP'ler", label: site.domain, expect: site.domain, okLabel: "Siteyi kısıtla" });
      if (typed === null) return;
      done(await api(base + "/mode", "PUT", { allow_only: true, paths: pathList, confirm_domain: typed }), "yalnız izinli IP'ler kipi açıldı.");
    } else done(await api(base + "/mode", "PUT", { allow_only: false }), "kısıt kaldırıldı, site herkese açık.");
  });

  // ---- hotlink ----
  const hotExts = hot ? parseList(hot.ext).map((x) => x.replace(/^\./, "").toLowerCase()) : [];
  const hotDoms = hot ? parseList(hot.allowed).map((x) => x.toLowerCase()) : [];
  const hotErr = !hot ? "" : hotExts.length > lim.extensions ? "Uzantı sayısı sınırı aşıldı (en fazla " + lim.extensions + ")." : hotExts.find((x) => !EXT_RE.test(x)) ? "Uzantılar harf ve rakamdan oluşmalı (örn. jpg, png)." : hotDoms.length > lim.referrers ? "İzinli alan adı sayısı sınırı aşıldı (en fazla " + lim.referrers + ")." : hotDoms.find((x) => !DOM_RE.test(x)) ? "Geçersiz alan adı: yalnız alan adı yazın (örn. ortak.example.org; http:// olmadan)." : "";
  const saveHot = (enabled) => act(async () => {
    if (hotErr) { setMsg({ tone: "neg", text: hotErr }); return; }
    done(await api(base + "/hotlink", "PUT", { enabled, extensions: hotExts, allowed: hotDoms, block_empty: hot.blockEmpty }), enabled ? (cfg.hotlink?.enabled ? "hotlink koruması güncellendi." : "hotlink koruması açıldı.") : "hotlink koruması kapatıldı (ayarlar saklandı).");
  });

  const entries = (kind, rows) => rows.length === 0 ? <Note>{kind === "deny" ? "Engellenmiş IP yok." : "İzinli listede IP yok."}</Note> : rows.map((e) => <div className="ig-list-row" key={e.value} style={{ flexWrap: "wrap", gap: 8 }}>
    <div style={{ flex: 1, minWidth: 200 }}><code>{e.value}</code>{e.note && <span className="ig-muted"> · {e.note}</span>}
      {cfg.client_ip && e.value === cfg.client_ip && <> <Pill tone="info">sizin IP adresiniz</Pill></>}</div>
    {!ro && <Btn disabled={busy} onClick={() => del(kind, e)}>{kind === "deny" ? "Engeli kaldır" : "Çıkar"}</Btn>}
  </div>);
  const addForm = (kind, max, count) => !ro && <div className="ig-card" style={{ padding: 16 }}>
    <div className="bk-stack">
      {formErr && <div className="bk-banner" data-tone="neg"><span>{formErr}</span></div>}
      <div className="bk-form">
        <Field label="IP adresi ya da CIDR aralığı"><Txt v={form.value} set={(v) => setForm({ ...form, value: v })} placeholder="203.0.113.9  ya da  203.0.113.0/24" /></Field>
        <Field label={"Not (isteğe bağlı, en fazla " + lim.note + " karakter)"}><Txt v={form.note} set={(v) => setForm({ ...form, note: v })} maxLength={lim.note} placeholder={kind === "deny" ? "örn. kaba kuvvet saldırısı" : "örn. ofis"} /></Field>
      </div>
      <div style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center" }}>
        <Btn kind="primary" disabled={busy || count >= max} onClick={() => add(kind, form.value, form.note)}>{kind === "deny" ? "Engelle" : "İzinli listeye ekle"}</Btn>
        {cfg.client_ip && <Btn disabled={busy} onClick={() => setForm({ ...form, value: cfg.client_ip })}>Bu bilgisayarın IP adresini yaz ({cfg.client_ip})</Btn>}
        <span className="ig-muted">{count} / {max}</span>
      </div>
    </div>
  </div>;

  const items = [{ id: "deny", label: "Engelli IP'ler", count: deny.length || undefined }, { id: "allow", label: cfg?.allow_only ? "İzinli IP'ler (kısıt açık)" : "İzinli IP'ler", count: allow.length || undefined }, { id: "hotlink", label: cfg?.hotlink?.enabled ? "Hotlink koruması (açık)" : "Hotlink koruması" }];
  const you = cfg && STATUS[cfg.your_status];

  return <>
    <PageHeader title="IP engeli ve hotlink koruması" sub="Bir IP adresini ya da CIDR aralığını sitenizin web sunucusunda engelleyin, siteyi yalnız belirli IP'lere açın ya da resim/video dosyalarınızın başka sitelerden kullanılmasını önleyin. Her değişiklik Caddy'de doğrulanır; geçersizse otomatik geri alınır." />
    {list.length === 0 ? <div className="ig-card"><EmptyState title="Henüz site yok" description="İlgili siteleri oluşturduğunuzda bu bölümden yönetebilirsiniz." site /></div> : <>
      <div style={{ display: "flex", gap: 12, alignItems: "flex-end", flexWrap: "wrap", marginBottom: 12 }}>
        <Field label="Site"><select className="ig-field" value={sid} onChange={(e) => { setSid(Number(e.target.value)); setMsg(null); }}>
          {list.map((s) => <option key={s.id} value={s.id}>{s.domain}{s.status === "suspended" ? " (askıda)" : ""}</option>)}</select></Field>
        <Btn disabled={busy || !cfg} onClick={load}>Yenile</Btn>
        {site && <Btn onClick={() => h.goto("logs_all")}>Günlüklere git</Btn>}
      </div>
      {msg && <div className="bk-banner" data-tone={msg.tone}><span>{msg.text}</span><button className="ig-ghost" onClick={() => setMsg(null)}>Kapat</button></div>}
      {susp && <div className="bk-banner" data-tone="warn"><span>Site askıda: ayarlar yalnızca okunur. Değiştirmek için önce siteyi geri açın.</span></div>}
      {!canWrite && <Note>İzleyici olarak ayarları görebilirsiniz; değiştiremezsiniz.</Note>}
      {loadErr && <div className="bk-banner" data-tone="neg"><span>{loadErr}</span><button className="ig-ghost" onClick={load}>Yeniden dene</button></div>}
      {!cfg && !loadErr && <Note>Okunuyor…</Note>}
      {cfg && <>
        {cfg.allow_only && <div className="bk-banner" data-tone="warn"><span>{(cfg.only_paths || []).length ? (cfg.only_paths || []).join(", ") + " adresleri" : site.domain}  yalnız izinli IP'lere açık; diğer ziyaretçiler 403 alıyor.</span>{!ro && <button className="ig-ghost" onClick={() => saveMode(false)}>Kısıtı kaldır</button>}</div>}
        {you && <div className="bk-banner" data-tone={you[0]}><span>Bu bilgisayarın IP adresi {cfg.client_ip}: {you[1]}.</span>{!ro && cfg.your_status !== "allow" && cfg.allow_only && <button className="ig-ghost" onClick={() => add("allow", cfg.client_ip, "ben")}>İzinli listeye ekle</button>}</div>}
        <Tabs label="IP engeli bölümleri" value={tab} onChange={setTab} items={items} />
        <div className="bk-stack" style={{ marginTop: 12 }}>
          {tab === "deny" && <>
            {addForm("deny", lim.deny, deny.length)}
            {entries("deny", deny)}
            <Note>Engelli adresten gelen her istek 403 alır; izinli listedeki adresler engellerden muaftır (örn. bir aralığı engelleyip içinden tek bir adresi izinli yapabilirsiniz). Büyük bir aralığı ya da kendi IP adresinizi engellemek alan adı onayı ister. Bu engel yalnız bu sitenin ana adresinde geçerlidir (park/ek alan adları ve diğer siteler etkilenmez); sunucuya her ağ erişimini kesmek için Güvenlik duvarı sayfasını kullanın. Bir proxy/CDN (örn. Cloudflare turuncu bulut) arkasındaki sitede web sunucusu ziyaretçinin değil proxy'nin IP adresini görür.</Note>
          </>}

          {tab === "allow" && <>
            {addForm("allow", lim.allow, allow.length)}
            {entries("allow", allow)}
            <div className="ig-card" style={{ padding: 16 }}><div className="bk-stack">
              <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
                <span className="ig-strong" style={{ flex: 1 }}>Yalnız izinli IP'ler kipi</span>
                <Pill tone={cfg.allow_only ? "warn" : "neutral"}>{cfg.allow_only ? "Açık" : "Kapalı"}</Pill>
              </div>
              <Field label={"Yalnız şu adresler kapansın (satır başına bir yol; boş = tüm site; en fazla " + lim.paths + ")"}>
                <textarea className="ig-field" rows={3} value={paths} disabled={ro} spellCheck={false} placeholder={"/wp-admin\n/wp-login.php"} onChange={(e) => setPaths(e.target.value)} /></Field>
              {pathErr && <Note>{pathErr}</Note>}
              {!ro && <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
                <Btn kind="primary" disabled={busy || !!pathErr || allow.length === 0} onClick={() => saveMode(true)}>{cfg.allow_only ? "Kısıtı güncelle" : "Kısıtı aç"}</Btn>
                {cfg.allow_only && <Btn disabled={busy} onClick={() => saveMode(false)}>Kısıtı kaldır</Btn>}
              </div>}
              <Note>Açıkken izinli listedeki adresler dışında herkes 403 alır. Yol verirseniz yalnız o yollar (ve altındakiler) kapanır; örn. /wp-admin yalnız ofis IP'nize açık kalır. WordPress'in /wp-admin/admin-ajax.php yolu ziyaretçiler için gerektiğinden her zaman açık kalır. Tüm site kipinde sunucunun kendi IP adresini de izinli listeye ekleyin; yoksa uptime izleme ve WordPress zamanlanmış görevleri 403 alır. Açmak için izinli listede en az bir IP ve alan adı onayı gerekir; dizin parolası (Dizin koruması) bu kısıttan önce çalışır.</Note>
            </div></div>
          </>}

          {tab === "hotlink" && hot && <>
            <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
              <Pill tone={cfg.hotlink?.enabled ? "pos" : "neutral"}>{cfg.hotlink?.enabled ? "Açık: başka sitelerden gelen istekler 403 alıyor" : "Kapalı"}</Pill>
              <span style={{ flex: 1 }} />
              {!ro && !cfg.hotlink?.enabled && <Btn kind="primary" disabled={busy || !!hotErr} onClick={() => saveHot(true)}>Korumayı aç</Btn>}
              {!ro && cfg.hotlink?.enabled && <Btn disabled={busy} onClick={() => saveHot(false)}>Korumayı kapat</Btn>}
            </div>
            <Field label={"Korunacak dosya türleri (virgülle ya da boşlukla ayırın, en fazla " + lim.extensions + ")"}>
              <Txt v={hot.ext} set={(v) => setHot({ ...hot, ext: v })} disabled={ro} placeholder="jpg, png, gif, mp4" /></Field>
            {!ro && <div><Btn disabled={busy} onClick={() => setHot({ ...hot, ext: (cfg.default_extensions || []).join(", ") })}>Varsayılan türleri yaz</Btn></div>}
            <Field label={"Ek izinli siteler (satır başına bir alan adı, en fazla " + lim.referrers + "; alt alan adları da kapsanır)"}>
              <textarea className="ig-field" rows={3} value={hot.allowed} disabled={ro} spellCheck={false} placeholder={"ortak.example.org\ncdn.example.net"} onChange={(e) => setHot({ ...hot, allowed: e.target.value })} /></Field>
            <div className="ig-list-row"><span style={{ flex: 1 }}>Referer'sız (doğrudan adres çubuğundan açılan) istekleri de engelle</span><Switch on={hot.blockEmpty} onChange={(v) => !ro && setHot({ ...hot, blockEmpty: v })} label="Referer'sız istekleri engelle" /></div>
            {hotErr && <Note>{hotErr}</Note>}
            {!ro && cfg.hotlink?.enabled && <div><Btn kind="primary" disabled={busy || !!hotErr} onClick={() => saveHot(true)}>Ayarları güncelle</Btn></div>}
            <Note>Seçili dosya türleri için Referer başlığı başka bir siteyi gösteren istekler 403 alır; sitenin kendi adresi ve alt alan adları her zaman izinlidir. Referer'ı olmayan istekler (doğrudan açma, bazı gizlilik ayarları, e-posta istemcileri) varsayılan olarak geçer; bunları da engellerseniz resimleriniz adres çubuğuna yazılarak da açılamaz. Referer taklit edilebilir: bu koruma bant genişliği hırsızlığını azaltır, bir erişim denetimi değildir. Ayarlar kapatınca saklanır. Yalnız bu sitenin ana adresinde geçerlidir.</Note>
          </>}
        </div>
      </>}
    </>}
  </>;
}
