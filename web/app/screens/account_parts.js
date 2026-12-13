"use client";
import { confirmDialog } from "../dialogs";
import { useCallback, useEffect, useRef, useState } from "react";

// Kullanıcı erişimi ekranlarının ortak parçaları: açık oturumlar ve giriş geçmişi tabloları.
// Yönetici ekranı (/users/{id}/…) ve kişisel ekran (/me/…) aynı bileşenleri kullanır.

export const REASON = { bad_password: "Yanlış parola", unknown_user: "Bilinmeyen kullanıcı adı", bad_code: "Hatalı doğrulama kodu", disabled: "Hesap askıda" };
export const fmtTime = (v) => (v ? new Date(v).toLocaleString("tr-TR") : "–");

// Tarayıcı bilgisini ("Chrome · macOS") kısa ve güvenli bir etikete çevirir; tanınmazsa ham metin kırpılır.
export function uaLabel(ua) {
  if (!ua) return "–";
  const b = /Edg\//.test(ua) ? "Edge" : /OPR\/|Opera/.test(ua) ? "Opera" : /Firefox\//.test(ua) ? "Firefox" : /Chrome\//.test(ua) ? "Chrome" : /Safari\//.test(ua) ? "Safari" : /curl\//i.test(ua) ? "curl" : "";
  const o = /Windows/.test(ua) ? "Windows" : /Android/.test(ua) ? "Android" : /iPhone|iPad|iOS/.test(ua) ? "iOS" : /Mac OS X|Macintosh/.test(ua) ? "macOS" : /Linux/.test(ua) ? "Linux" : "";
  return b || o ? [b, o].filter(Boolean).join(" · ") : ua.slice(0, 40);
}

// Açık oturumlar. base: "/users/7" ya da "/me". self: kendi hesabı (geçerli oturum korunur; "diğerlerini kapat").
export function SessionsPanel({ ui, api, base, self, onChange }) {
  const { Btn, Note, Pill } = ui;
  const [list, setList] = useState(null);
  const [err, setErr] = useState(null);
  const [ok, setOk] = useState(null);
  const [busy, setBusy] = useState(false);
  const alive = useRef(true);
  const gen = useRef(0);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  const load = useCallback(async () => {
    const my = ++gen.current;
    try { const l = await api(base + "/sessions"); if (alive.current && gen.current === my) { setList(l || []); setErr(null); } }
    catch (e) { if (alive.current && gen.current === my) { setErr(e.message || "hata"); setList((x) => x || []); } }
  }, [api, base]);
  useEffect(() => { setList(null); load(); }, [load]);

  const act = async (fn) => {
    setBusy(true); setErr(null); setOk(null);
    try { await fn(); await load(); onChange && onChange(); } catch (e) { if (alive.current) setErr(e.message || "hata"); }
    finally { if (alive.current) setBusy(false); }
  };
  const revoke = async (s) => { if (!(await confirmDialog("Bu oturum (" + uaLabel(s.user_agent) + ", " + (s.ip || "bilinmeyen adres") + ") sonlandırılsın mı? Kullanıcı yeniden giriş yapmak zorunda kalır.", { danger: true, okLabel: "Sonlandır" }))) return;
    act(async () => { await api(base + "/sessions/" + s.id, "DELETE"); setOk("Oturum sonlandırıldı."); }); };
  const others = (list || []).filter((s) => !s.current);
  const revokeAll = async () => { if (!(await confirmDialog(self ? "Bu oturum dışındaki tüm oturumlar (" + others.length + ") kapatılsın mı?" : "Kullanıcının tüm oturumları (" + (list || []).length + ") kapatılsın mı? Hemen yeniden giriş yapması gerekir.", { danger: true, okLabel: "Kapat" }))) return;
    act(async () => { const r = await api(base + "/sessions", "DELETE"); setOk(r.revoked + " oturum kapatıldı."); }); };

  return <div className="bk-stack">
    {err && <div className="bk-banner" data-tone="warn"><span>{err}</span></div>}
    {ok && <div className="bk-banner" data-tone="pos"><span>{ok}</span></div>}
    {list === null ? <Note>Okunuyor…</Note> : list.length === 0 ? <Note>Açık oturum yok.</Note> : list.map((s) => <div className="ig-list-row" key={s.id} style={{ flexWrap: "wrap" }}>
      <span style={{ flex: "1 1 220px" }}><span className="ig-strong">{uaLabel(s.user_agent)}</span> {s.current && <Pill tone="pos">bu oturum</Pill>}<Note>{s.ip ? <code>{s.ip}</code> : "adres kaydı yok"} · açıldı {fmtTime(s.created_at)} · bitiş {fmtTime(s.expires_at)}</Note></span>
      {!s.current && <Btn disabled={busy} onClick={() => revoke(s)}>Sonlandır</Btn>}
    </div>)}
    <div style={{ display: "flex", gap: 8 }}>
      <Btn disabled={busy || !list || (self ? others.length === 0 : list.length === 0)} onClick={revokeAll}>{self ? "Diğer oturumları kapat" : "Tüm oturumları kapat"}</Btn>
      <Btn disabled={busy} onClick={load}>Yenile</Btn>
    </div>
  </div>;
}

const PER = 25;

// Giriş geçmişi: zaman, adres, sonuç. base: "/me/logins", "/users/7/logins" ya da "/logins" (tüm kullanıcılar).
// admin: kullanıcı adı ve IP süzgeçleri. Sunucu sayfalar.
export function LoginsPanel({ ui, api, base, all, initialUser = "" }) {
  const { Btn, Note, Pill, Txt } = ui;
  const [f, setF] = useState({ username: initialUser, status: "", ip: "" });
  const [applied, setApplied] = useState(f);
  const [page, setPage] = useState(1);
  const [data, setData] = useState(null);
  const [err, setErr] = useState(null);
  const [loading, setLoading] = useState(false);
  const alive = useRef(true);
  const gen = useRef(0);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  useEffect(() => { const t = setTimeout(() => setApplied((a) => (a.username === f.username.trim() && a.ip === f.ip.trim() && a.status === f.status ? a : { username: f.username.trim(), ip: f.ip.trim(), status: f.status })), 350); return () => clearTimeout(t); }, [f]);
  useEffect(() => { setPage(1); }, [applied, base]);
  const ipBad = applied.ip && !/^[0-9a-fA-F:.]{2,45}$/.test(applied.ip);

  const load = useCallback(async () => {
    if (ipBad) return;
    const my = ++gen.current;
    setLoading(true); setErr(null);
    const p = new URLSearchParams({ page: String(page), per_page: String(PER) });
    if (applied.status) p.set("status", applied.status);
    if (applied.ip) p.set("ip", applied.ip);
    if (all && applied.username) p.set("username", applied.username);
    try { const r = await api(base + "?" + p.toString()); if (alive.current && gen.current === my) { setData(r); if (r.pages > 0 && page > r.pages) setPage(r.pages); } }
    catch (e) { if (alive.current && gen.current === my) setErr(e.message || "hata"); }
    finally { if (alive.current && gen.current === my) setLoading(false); }
  }, [api, base, all, applied, page, ipBad]);
  useEffect(() => { load(); }, [load]);

  const items = data?.items || [];
  const total = data?.total || 0;
  const pages = data?.pages || 0;
  return <div className="bk-stack">
    <div style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center" }}>
      {all && <div style={{ width: 200 }}><Txt v={f.username} set={(v) => setF({ ...f, username: v })} aria-label="Kullanıcı adı" placeholder="Kullanıcı adı" maxLength={64} /></div>}
      <div style={{ width: 170 }}><Txt v={f.ip} set={(v) => setF({ ...f, ip: v })} aria-label="IP adresi" placeholder="IP adresi" maxLength={45} /></div>
      <select className="ig-field" aria-label="Sonuç" style={{ width: 150 }} value={f.status} onChange={(e) => setF({ ...f, status: e.target.value })}>
        <option value="">Tüm sonuçlar</option><option value="ok">Başarılı</option><option value="failed">Başarısız</option></select>
      <Btn disabled={loading} onClick={load}>Yenile</Btn>
    </div>
    {ipBad && <div className="bk-banner" data-tone="warn"><span>Geçerli bir IP adresi girin.</span></div>}
    {err && <div className="bk-banner" data-tone="warn"><span>{err}</span><button className="ig-ghost" onClick={load}>Yeniden dene</button></div>}
    {!data && !err && <Note>Okunuyor…</Note>}
    {data && <div style={{ opacity: loading ? 0.6 : 1 }}>
      {items.map((l) => <div className="ig-list-row" key={l.id} style={{ flexWrap: "wrap" }}>
        <span style={{ flex: "1 1 200px" }}>{all && <span className="ig-strong">{l.username} </span>}<Note>{uaLabel(l.user_agent)}{l.ok ? "" : " · " + (REASON[l.reason] || "Başarısız")}</Note></span>
        <span style={{ width: 130 }}>{l.ip ? <code>{l.ip}</code> : <Note>–</Note>}</span>
        <Pill tone={l.ok ? "pos" : "neg"}>{l.ok ? "başarılı" : "başarısız"}</Pill>
        <span style={{ width: 160, textAlign: "right" }}>{fmtTime(l.at)}</span>
      </div>)}
      {items.length === 0 && <p style={{ textAlign: "center", margin: 12 }}>{applied.status || applied.ip || applied.username ? "Süzgeçlere uyan kayıt yok" : "Kayıt yok"}</p>}
      <div style={{ display: "flex", gap: 8, alignItems: "center", justifyContent: "space-between", marginTop: 10 }}>
        <Note>{total} kayıt</Note>
        <div style={{ display: "flex", gap: 8, alignItems: "center" }}>
          <Btn disabled={loading || page <= 1} onClick={() => setPage(page - 1)}>Önceki</Btn>
          <span>{pages === 0 ? 0 : page} / {pages}</span>
          <Btn disabled={loading || page >= pages} onClick={() => setPage(page + 1)}>Sonraki</Btn>
        </div>
      </div>
    </div>}
  </div>;
}
