"use client";
import { confirmDialog } from "../dialogs";
import { useCallback, useEffect, useRef, useState } from "react";

// Bildirim olayları: [anahtar, başlık, ne zaman gönderilir]. Sıra ve anahtarlar sunucudaki notifyEventKeys ile aynıdır.
const EVENTS = [
  ["backup_failed", "Yedek hatası", "Otomatik ya da uzak yedek başarısız olduğunda."],
  ["site_down", "Site erişilemiyor", "Bir site dakikalık yoklamalarda art arda 2 kez yanıt vermezse; düzelince de haber verilir."],
  ["security_scan", "Güvenlik taraması", "Tarama orta ve üstü bulgu ya da zararlı kod bulduğunda."],
  ["ssl_expiry", "SSL süresi", "Sertifikanın bitmesine 14 gün (kritik: 7 gün) kala ve süre dolunca; günde en çok bir kez."],
  ["disk_full", "Disk dolu", "Disk %85'i (uyarı) ya da %95'i (kritik) aştığında."],
  ["memory_high", "Bellek yüksek", "Bellek kullanımı %92'yi aştığında."],
  ["login_failed", "Başarısız girişler", "Aynı adresten 10 dakikada 5 başarısız giriş ya da geçersiz token denemesi olduğunda."],
  ["wp_update", "WordPress güncellemesi", "Otomatik güncelleme politikası bir sitede başarısız olduğunda (site bozulduysa yedekten geri yüklenir)."],
  ["sftp_quota", "SFTP kotası", "Kotalı bir SFTP hesabı sınırı aşıp yazmaya kapandığında; yer açılınca da haber verilir."],
  ["site_link", "Site dışına çıkan bağ", "Bir sitenin public/ klasöründe, başka bir siteye ya da sunucu dosyalarına giden sembolik bağ bulunup silindiğinde (silinemezse kritik) ve bağ taraması tamamlanamadığında (zaman aşımı, ajan yanıtsız)."],
];
const KIND_LABEL = Object.fromEntries(EVENTS.map(([k, l]) => [k, l]));
KIND_LABEL.custom = "Genel";
const TONE = { crit: "neg", warn: "warn", info: "info" };
const LEVEL_LABEL = { crit: "kritik", warn: "uyarı", info: "bilgi" };
const CHANNELS = [["panel", "Panel zili"], ["webhook", "Webhook"], ["email", "E-posta"]];
const PAGE = 20;
const SEC = [["starttls", "STARTTLS (587, önerilen)"], ["tls", "TLS (465)"], ["none", "Şifresiz (yalnızca kimliksiz iç röle)"]];
const EMPTY_MAIL = { mode: "smtp", host: "", port: "587", security: "starttls", username: "", password: "", from: "", to: "" };
const parseTo = (v) => v.split(/[\s,;]+/).map((x) => x.trim()).filter(Boolean);
const browserTZ = () => { try { return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC"; } catch { return "UTC"; } };
// Sunucu değişince zilin sayacı da yenilensin (page.js bu olayı dinler).
const poke = () => { if (typeof window !== "undefined") window.dispatchEvent(new Event("bektos:notifications-changed")); };

const deliveredLabel = (d) => {
  if (!d) return [];
  return d.split(",").map((x) => ({ webhook: ["webhook ile gitti", "pos"], email: ["e-posta ile gitti", "pos"], webhook_failed: ["webhook gönderilemedi", "neg"], email_failed: ["e-posta gönderilemedi", "neg"], quiet: ["sessiz saatte gönderilmedi", "neutral"] }[x])).filter(Boolean);
};

// Bildirimler: son olaylar (okundu/okunmadı), olay × kanal matrisi, sessiz saatler, webhook ve e-posta kanalları.
// Veri: GET /notifications, POST /notifications/read, DELETE /notifications?confirm=1,
//       GET /notify, PUT /notify/prefs, PUT|DELETE /notify (webhook), PUT|DELETE /notify/email, POST /notify/test.
// Ayarlar yalnızca yönetici içindir; izleyici kutuyu okur ve kendi okundu durumunu değiştirir.
export default function Notifications({ ui, api, me }) {
  const { PageHeader, Card, Btn, Note, Pill, Txt, Field, Switch } = ui;
  const admin = me.role === "admin";
  const [items, setItems] = useState(null);
  const [total, setTotal] = useState(0);
  const [unread, setUnread] = useState(0);
  const [only, setOnly] = useState(false);
  const [cfg, setCfg] = useState(null);       // GET /notify
  const [matrix, setMatrix] = useState(null); // düzenlenen olay × kanal
  const [quiet, setQuiet] = useState(null);   // düzenlenen sessiz saat
  const [hook, setHook] = useState("");
  const [mail, setMail] = useState(EMPTY_MAIL);
  const [err, setErr] = useState(null);
  const [ok, setOk] = useState(null);
  const [busy, setBusy] = useState("");
  const alive = useRef(true);
  const gen = useRef(0);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  const loadList = useCallback(async (more) => {
    const my = ++gen.current;
    try {
      const off = more ? (items || []).length : 0;
      const r = await api("/notifications?limit=" + PAGE + "&offset=" + off + (only ? "&unread=1" : ""));
      if (!alive.current || gen.current !== my) return;
      setItems((x) => (more ? [...(x || []), ...r.items] : r.items)); setTotal(r.total); setUnread(r.unread);
    } catch (e) { if (alive.current && gen.current === my) { setErr(e.message || "hata"); setItems((x) => x || []); } }
  }, [api, only, items]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { loadList(false); }, [only]); // eslint-disable-line react-hooks/exhaustive-deps

  const applyCfg = useCallback((c) => {
    setCfg(c);
    setMatrix(JSON.parse(JSON.stringify(c.prefs.events)));
    setQuiet({ ...c.prefs.quiet, tz: c.prefs.quiet.tz && c.prefs.quiet.tz !== "UTC" ? c.prefs.quiet.tz : (c.prefs.quiet.enabled ? "UTC" : browserTZ()) });
    const e = c.email || {};
    if (e.configured) setMail({ mode: e.local ? "local" : "smtp", host: e.host || "", port: String(e.port || 587), security: e.security || "starttls", username: e.username || "", password: "", from: e.from || "", to: (e.to || []).join(", ") });
  }, []);
  useEffect(() => { if (admin) api("/notify").then((c) => alive.current && applyCfg(c)).catch((e) => alive.current && setErr(e.message || "hata")); }, [admin, api, applyCfg]);

  const act = async (label, fn, okMsg) => {
    setErr(null); setOk(null); setBusy(label);
    try { const r = await fn(); if (alive.current && okMsg) setOk(okMsg); return r; }
    catch (e) { if (alive.current) setErr(e.message || "hata"); }
    finally { if (alive.current) setBusy(""); }
  };

  const markRead = (ids) => act("read", async () => { const r = await api("/notifications/read", "POST", ids ? { ids } : { all: true }); setUnread(r.unread); setItems((x) => (x || []).map((n) => (!ids || ids.includes(n.id) ? { ...n, read: true } : n))); poke(); if (only) loadList(false); });
  const clearAll = async () => {
    if (!(await confirmDialog("Bildirim geçmişi (" + total + " kayıt) herkes için silinsin mi? Bu geri alınamaz.", { danger: true }))) return;
    act("clear", async () => { await api("/notifications?confirm=1", "DELETE"); setItems([]); setTotal(0); setUnread(0); poke(); }, "Bildirim geçmişi silindi.");
  };

  const saveMatrix = () => act("matrix", async () => { applyCfg(await api("/notify/prefs", "PUT", { events: matrix })); }, "Olay seçimi kaydedildi.");
  const saveQuiet = () => act("quiet", async () => { applyCfg(await api("/notify/prefs", "PUT", { quiet })); }, quiet.enabled ? "Sessiz saatler kaydedildi." : "Sessiz saatler kapatıldı.");
  const saveHook = () => act("hook", async () => { applyCfg(await api("/notify", "PUT", { url: hook.trim() })); setHook(""); }, "Webhook bağlandı; test mesajı gönderildi.");
  const testHook = () => act("test", async () => { await api("/notify/test", "POST", { channel: "webhook" }); }, "Webhook test mesajı gönderildi.");
  const clearHook = async () => { if (!(await confirmDialog("Webhook bağlantısı kaldırılsın mı? Webhook'a bildirim gitmeyecek.", { danger: true, okLabel: "Kaldır" }))) return; act("hook", async () => { applyCfg(await api("/notify", "DELETE")); }, "Webhook kaldırıldı."); };
  const saveMail = () => act("mail", async () => {
    const body = mail.mode === "local" ? { local: true, from: mail.from.trim(), to: parseTo(mail.to) }
      : { host: mail.host.trim(), port: Number(mail.port), security: mail.security, username: mail.username.trim(), password: mail.password, from: mail.from.trim(), to: parseTo(mail.to) };
    applyCfg(await api("/notify/email", "PUT", body)); setMail((m) => ({ ...m, password: "" }));
  }, "E-posta kanalı bağlandı; test iletisi gönderildi.");
  const testMail = () => act("test", async () => { await api("/notify/test", "POST", { channel: "email" }); }, "Test e-postası gönderildi.");
  const clearMail = async () => { if (!(await confirmDialog("E-posta kanalı kaldırılsın mı? E-posta bildirimi gitmeyecek.", { danger: true, okLabel: "Kaldır" }))) return; act("mail", async () => { applyCfg(await api("/notify/email", "DELETE")); setMail(EMPTY_MAIL); }, "E-posta kanalı kaldırıldı."); };

  const hookOn = !!cfg?.webhook?.configured, mailOn = !!cfg?.email?.configured;
  const chanReady = { panel: true, webhook: hookOn, email: mailOn };
  const mailValid = mail.from.trim() && parseTo(mail.to).length > 0 && (mail.mode === "local" || (mail.host.trim() && Number(mail.port) > 0));
  const quietBad = quiet && quiet.enabled && (quiet.start === quiet.end || !quiet.start || !quiet.end);
  const dirtyMatrix = cfg && matrix && JSON.stringify(matrix) !== JSON.stringify(cfg.prefs.events);
  const setM = (k, c, v) => setMatrix((m) => ({ ...m, [k]: { ...m[k], [c]: v } }));
  const list = items || [];

  return <>
    <PageHeader title="Bildirimler" sub="Önemli olaylar panel zilinde toplanır; isterseniz webhook ve e-postayla da size ulaşır. Hangi olayın hangi kanala gideceğini ve sessiz saatleri buradan seçersiniz." />
    {err && <div className="bk-banner" data-tone="warn"><span>{err}</span><button className="ig-ghost" onClick={() => setErr(null)}>Kapat</button></div>}
    {ok && <div className="bk-banner" data-tone="pos"><span>{ok}</span><button className="ig-ghost" onClick={() => setOk(null)}>Kapat</button></div>}

    <Card title="Son olaylar" action={<Pill tone={unread ? "warn" : "neutral"}>{unread} okunmamış</Pill>} sub="En yeni önce. Okundu durumu yalnızca sizin hesabınız içindir; kayıtlar en çok 500 olay ve 90 gün tutulur.">
      <div style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center", marginBottom: 10 }}>
        <label style={{ display: "flex", gap: 6, alignItems: "center" }}><Switch on={only} onChange={setOnly} label="Yalnızca okunmamışlar" />Yalnızca okunmamışlar</label>
        <span style={{ flex: 1 }} />
        <Btn disabled={!unread || !!busy} onClick={() => markRead(null)}>Hepsini okundu say</Btn>
        <Btn onClick={() => loadList(false)}>Yenile</Btn>
        {admin && <Btn kind="danger" disabled={!total || !!busy} onClick={clearAll}>Geçmişi temizle</Btn>}
      </div>
      {items === null && <Note>Okunuyor…</Note>}
      {list.map((n) => <div className="ig-list-row" key={n.id} style={{ flexWrap: "wrap", opacity: n.read ? 0.7 : 1 }}>
        <Pill tone={TONE[n.level] || "info"}>{LEVEL_LABEL[n.level] || n.level}</Pill>
        <div style={{ flex: "1 1 280px", minWidth: 0 }}>
          <span className={n.read ? "" : "ig-strong"}>{n.title}</span>
          {n.body && <Note>{n.body}</Note>}
          <div style={{ display: "flex", gap: 6, flexWrap: "wrap", marginTop: 4 }}>
            <Pill>{KIND_LABEL[n.kind] || n.kind}</Pill>
            {deliveredLabel(n.delivered).map(([t, tone]) => <Pill key={t} tone={tone}>{t}</Pill>)}
          </div>
        </div>
        <span style={{ width: 160, textAlign: "right" }}>{new Date(n.at).toLocaleString()}</span>
        {!n.read ? <Btn disabled={!!busy} onClick={() => markRead([n.id])}>Okundu</Btn> : <span style={{ width: 70 }} />}
      </div>)}
      {items !== null && list.length === 0 && <p style={{ textAlign: "center", margin: 12 }}>{only ? "Okunmamış bildirim yok" : "Henüz bildirim yok"}</p>}
      {list.length < total && <div style={{ marginTop: 10 }}><Btn onClick={() => loadList(true)}>Daha fazla göster ({list.length} / {total})</Btn></div>}
    </Card>

    {!admin && <Note>Olay seçimi, sessiz saatler ve kanalları yalnızca yönetici değiştirebilir.</Note>}

    {admin && cfg && matrix && <>
      <Card title="Hangi olay nereye gitsin?" sub="Her olay için kanalları seçin. Hepsi kapalı bir olay hiç bildirilmez. Webhook ve e-posta için önce aşağıda kanalı bağlayın.">
        <div className="ig-table-wrap"><div className="ig-table-scroll">
          <table className="ig-table">
            <thead><tr><th>Olay</th>{CHANNELS.map(([c, l]) => <th key={c} style={{ textAlign: "center" }}>{l}{!chanReady[c] && <Note>bağlı değil</Note>}</th>)}</tr></thead>
            <tbody>{EVENTS.map(([k, label, desc]) => <tr key={k}>
              <td style={{ whiteSpace: "normal", minWidth: 220 }}><span className="ig-strong">{label}</span><Note>{desc}</Note></td>
              {CHANNELS.map(([c, cl]) => <td key={c} style={{ textAlign: "center" }}>
                <input type="checkbox" aria-label={label + ": " + cl} checked={!!matrix[k]?.[c]} onChange={(e) => setM(k, c, e.target.checked)} /></td>)}
            </tr>)}</tbody>
          </table>
        </div></div>
        <div style={{ display: "flex", gap: 8, marginTop: 12 }}>
          <Btn kind="primary" disabled={!!busy || !dirtyMatrix} onClick={saveMatrix}>Kaydet</Btn>
          {dirtyMatrix && <Btn onClick={() => setMatrix(JSON.parse(JSON.stringify(cfg.prefs.events)))}>Değişiklikleri at</Btn>}
        </div>
      </Card>

      <Card title="Sessiz saatler" action={<Pill tone={cfg.quiet_now ? "warn" : "neutral"}>{cfg.quiet_now ? "şu an sessiz" : cfg.prefs.quiet.enabled ? "açık" : "kapalı"}</Pill>}
        sub="Bu saatlerde webhook ve e-posta gönderilmez; olaylar yine panel zilinde birikir (sessiz saatte gönderilmedi diye işaretlenir) ve sonradan gönderilmez.">
        <div className="bk-stack">
          <label style={{ display: "flex", gap: 8, alignItems: "center" }}><Switch on={quiet.enabled} onChange={(v) => setQuiet({ ...quiet, enabled: v })} label="Sessiz saatler" />Sessiz saatleri kullan</label>
          <div style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "end" }}>
            <Field label="Başlangıç"><input type="time" className="ig-field" style={{ width: 130 }} value={quiet.start} onChange={(e) => setQuiet({ ...quiet, start: e.target.value })} disabled={!quiet.enabled} /></Field>
            <Field label="Bitiş"><input type="time" className="ig-field" style={{ width: 130 }} value={quiet.end} onChange={(e) => setQuiet({ ...quiet, end: e.target.value })} disabled={!quiet.enabled} /></Field>
            <Field label="Saat dilimi"><Txt v={quiet.tz} set={(v) => setQuiet({ ...quiet, tz: v })} placeholder="Europe/Istanbul" maxLength={64} disabled={!quiet.enabled} list="nf-tz" /></Field>
            <datalist id="nf-tz">{["UTC", "Europe/Istanbul", "Europe/Berlin", "Europe/London", "America/New_York", "America/Los_Angeles", "Asia/Dubai", browserTZ()].map((z) => <option key={z} value={z} />)}</datalist>
          </div>
          <label style={{ display: "flex", gap: 8, alignItems: "center" }}><input type="checkbox" checked={quiet.critical_bypass} disabled={!quiet.enabled} onChange={(e) => setQuiet({ ...quiet, critical_bypass: e.target.checked })} />Kritik olaylar (site kapalı, disk %95, yedek hatası…) sessiz saatte de gönderilsin</label>
          {quietBad && <Note>Başlangıç ve bitiş saati dolu ve birbirinden farklı olmalı. Bitiş başlangıçtan küçükse aralık gece yarısını aşar (ör. 23:00-07:00).</Note>}
          <div><Btn kind="primary" disabled={!!busy || quietBad} onClick={saveQuiet}>Kaydet</Btn></div>
        </div>
      </Card>

      <Card title="Webhook" action={<Pill tone={hookOn ? "pos" : "neutral"}>{hookOn ? cfg.webhook.host : "bağlı değil"}</Pill>}
        sub="Slack, Discord, Mattermost ya da {&quot;text&quot;: …} kabul eden herhangi bir alıcı. Adres yalnızca https olabilir; iç ağ adresleri reddedilir.">
        <div className="bk-stack">
          <Field label="Webhook adresi"><Txt v={hook} set={setHook} placeholder="https://hooks.slack.com/services/…" autoComplete="off" /></Field>
          <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}><Btn kind="primary" disabled={!!busy || !hook.trim()} onClick={saveHook}>Kaydet ve test et</Btn>
            {hookOn && <><Btn disabled={!!busy} onClick={testHook}>Test gönder</Btn><Btn kind="danger" disabled={!!busy} onClick={clearHook}>Kaldır</Btn></>}</div>
          <Note>Adresin sonundaki gizli kısım kaydedildikten sonra bir daha gösterilmez.</Note>
        </div>
      </Card>

      <Card title="E-posta" action={<Pill tone={mailOn ? "pos" : "neutral"}>{mailOn ? (cfg.email.local ? "bu sunucu" : cfg.email.host) : "bağlı değil"}</Pill>}
        sub="Bildirimler aşağıdaki alıcılara düz metin e-postayla gider. Kaydetmeden önce bir test iletisi gönderilir; ulaşmazsa kaydedilmez.">
        <div className="bk-stack">
          <Field label="Gönderim yolu"><select className="ig-field" value={mail.mode} onChange={(e) => setMail({ ...mail, mode: e.target.value })}>
            <option value="smtp">Harici SMTP sunucusu</option><option value="local">Bu sunucunun posta servisi (Postfix, 127.0.0.1:25)</option></select></Field>
          {mail.mode === "smtp" && <>
            <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
              <div style={{ flex: "1 1 220px" }}><Field label="SMTP sunucusu"><Txt v={mail.host} set={(v) => setMail({ ...mail, host: v })} placeholder="smtp.example.com" autoComplete="off" /></Field></div>
              <div style={{ width: 110 }}><Field label="Kapı"><Txt v={mail.port} set={(v) => setMail({ ...mail, port: v.replace(/\D/g, "") })} inputMode="numeric" /></Field></div>
              <div style={{ flex: "1 1 220px" }}><Field label="Güvenlik"><select className="ig-field" value={mail.security} onChange={(e) => setMail({ ...mail, security: e.target.value })}>{SEC.map(([v, l]) => <option key={v} value={v}>{l}</option>)}</select></Field></div>
            </div>
            <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
              <div style={{ flex: "1 1 220px" }}><Field label="Kullanıcı adı (isteğe bağlı)"><Txt v={mail.username} set={(v) => setMail({ ...mail, username: v })} autoComplete="off" /></Field></div>
              <div style={{ flex: "1 1 220px" }}><Field label="Parola"><Txt v={mail.password} set={(v) => setMail({ ...mail, password: v })} type="password" autoComplete="new-password" placeholder={cfg.email.has_password ? "değiştirmemek için boş bırakın" : ""} /></Field></div>
            </div></>}
          <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
            <div style={{ flex: "1 1 220px" }}><Field label="Gönderen adresi"><Txt v={mail.from} set={(v) => setMail({ ...mail, from: v })} placeholder="bektos@example.com" /></Field></div>
            <div style={{ flex: "1 1 280px" }}><Field label="Alıcılar (en çok 5, virgülle)"><Txt v={mail.to} set={(v) => setMail({ ...mail, to: v })} placeholder="ben@example.com, ekip@example.com" /></Field></div>
          </div>
          <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}><Btn kind="primary" disabled={!!busy || !mailValid} onClick={saveMail}>Kaydet ve test et</Btn>
            {mailOn && <><Btn disabled={!!busy} onClick={testMail}>Test gönder</Btn><Btn kind="danger" disabled={!!busy} onClick={clearMail}>Kaldır</Btn></>}</div>
          <Note>SMTP parolası panel veritabanında saklanır ve bir daha gösterilmez; token ile (AI ajan) değiştirilemez. Panel iç ağdaki SMTP sunucularına bağlanmaz (yalnızca "bu sunucunun posta servisi" yerel Postfix'e gider).</Note>
        </div>
      </Card>
    </>}
    {busy && <Note>İşleniyor…</Note>}
  </>;
}
