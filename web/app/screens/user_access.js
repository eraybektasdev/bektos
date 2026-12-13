"use client";
import { confirmDialog } from "../dialogs";
import { useCallback, useEffect, useRef, useState } from "react";
import { DataTable, Modal, Tabs, Icons as I } from "../../components/ingot/shell/kit";
import { SessionsPanel, LoginsPanel, fmtTime } from "./account_parts";
import { ROLE_LABEL } from "./shared";

const ROLES = ["admin", "viewer", "client"];
const validEmail = (v) => v === "" || (v.length <= 254 && /^[A-Za-z0-9._%+-]{1,64}@[A-Za-z0-9.-]{1,190}\.[A-Za-z]{2,63}$/.test(v));

// Kullanıcı erişimi (yalnızca yönetici): başkasının e-posta/rol/parolası, hesabı askıya alma/etkinleştirme,
// açık oturumlar ve giriş geçmişi. Kendinizi kilitleyemezsiniz; son aktif yönetici düşürülemez (sunucu da denetler).
// Veri: GET /users, PATCH /users/{id}, POST /users/{id}/suspend|resume, /users/{id}/sessions, /users/{id}/logins, /logins.
export default function UserAccess({ ui, api, me }) {
  const { PageHeader, Btn, Note, Pill, Field, Txt } = ui;
  const [tab, setTab] = useState("accounts");
  const [users, setUsers] = useState(null);
  const [err, setErr] = useState(null);
  const [ok, setOk] = useState(null);
  const [busy, setBusy] = useState(false);
  const [edit, setEdit] = useState(null);     // { u, email, role, password, msg }
  const [susp, setSusp] = useState(null);     // { u, reason, msg }
  const [sess, setSess] = useState(null);     // u
  const [histUser, setHistUser] = useState("");
  const alive = useRef(true);
  const gen = useRef(0);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  const load = useCallback(async () => {
    const my = ++gen.current;
    try { const l = await api("/users"); if (alive.current && gen.current === my) { setUsers(l || []); setErr(null); } }
    catch (e) { if (alive.current && gen.current === my) { setErr(e.message || "hata"); setUsers((x) => x || []); } }
  }, [api]);
  useEffect(() => { load(); }, [load]);

  const admins = (users || []).filter((u) => u.role === "admin" && !u.disabled).length;
  const isSelf = (u) => u.id === me.id;
  // Sunucunun uyguladığı korumaların arayüz karşılığı: düğmeyi gizlemek yetmez, sunucu da reddeder.
  const lastAdmin = (u) => u.role === "admin" && !u.disabled && admins <= 1;

  const saveEdit = async () => {
    const { u } = edit;
    const body = {};
    if (edit.email.trim() !== (u.email || "")) body.email = edit.email.trim();
    if (edit.role !== u.role) body.role = edit.role;
    if (edit.password) body.password = edit.password;
    if (Object.keys(body).length === 0) { setEdit(null); return; }
    setBusy(true); setEdit((x) => ({ ...x, msg: null }));
    try {
      await api("/users/" + u.id, "PATCH", body);
      if (!alive.current) return;
      setEdit(null); setOk(u.username + ": değişiklikler kaydedildi" + (body.password ? "; parola sıfırlandı, açık oturumlar kapatıldı." : "."));
      await load();
    } catch (e) { if (alive.current) setEdit((x) => x && { ...x, msg: e.message || "hata" }); }
    finally { if (alive.current) setBusy(false); }
  };
  const doSuspend = async () => {
    const { u, reason } = susp;
    setBusy(true); setSusp((x) => ({ ...x, msg: null }));
    try {
      await api("/users/" + u.id + "/suspend", "POST", reason.trim() ? { reason: reason.trim() } : {});
      if (!alive.current) return;
      setSusp(null); setOk(u.username + " askıya alındı; açık oturumları kapatıldı."); await load();
    } catch (e) { if (alive.current) setSusp((x) => x && { ...x, msg: e.message || "hata" }); }
    finally { if (alive.current) setBusy(false); }
  };
  const resume = async (u) => {
    if (!(await confirmDialog(u.username + " yeniden etkinleştirilsin mi? Giriş yapabilir.", { okLabel: "Etkinleştir" }))) return;
    setBusy(true); setErr(null); setOk(null);
    try { await api("/users/" + u.id + "/resume", "POST", {}); if (alive.current) { setOk(u.username + " etkinleştirildi."); await load(); } }
    catch (e) { if (alive.current) setErr(e.message || "hata"); }
    finally { if (alive.current) setBusy(false); }
  };

  const cols = [
    { key: "name", label: "Kullanıcı", sort: (u) => u.username.toLowerCase(), render: (u) => <span><span className="ig-strong">{u.username}</span> {isSelf(u) && <Pill>siz</Pill>} {u.totp_enabled && <Pill>2FA</Pill>}</span> },
    { key: "email", label: "E-posta", sort: (u) => (u.email || "").toLowerCase(), render: (u) => u.email || <span className="ig-muted">–</span> },
    { key: "role", label: "Rol", sort: (u) => u.role, render: (u) => <Pill tone={u.role === "admin" ? "pos" : "neutral"}>{ROLE_LABEL[u.role] || u.role}</Pill> },
    { key: "last", label: "Son giriş", sort: (u) => u.last_login || "", render: (u) => u.last_login ? fmtTime(u.last_login) : <span className="ig-muted">hiç girmedi</span> },
    { key: "sess", label: "Oturum", sort: (u) => u.sessions || 0, render: (u) => u.sessions || 0 },
    { key: "state", label: "Durum", sort: (u) => (u.disabled ? 1 : 0), render: (u) => u.disabled ? <span><Pill tone="warn">askıda</Pill>{u.disabled_reason && <span className="ig-muted"> {u.disabled_reason}</span>}</span> : <Pill tone="pos">etkin</Pill> },
  ];
  const actions = (u) => [
    { label: "Düzenle", icon: I.Settings, onClick: () => setEdit({ u, email: u.email || "", role: u.role, password: "", msg: null }) },
    { label: "Oturumlar", icon: I.Clock, onClick: () => setSess(u) },
    { label: "Giriş geçmişi", icon: I.FileText, onClick: () => { setHistUser(u.username); setTab("history"); } },
    { label: "Askıya al", icon: I.Clock, danger: true, hidden: u.disabled || isSelf(u) || lastAdmin(u), onClick: () => setSusp({ u, reason: "", msg: null }) },
    { label: "Etkinleştir", icon: I.Play, hidden: !u.disabled, disabled: busy, onClick: () => resume(u) },
  ];

  const emailBad = edit && !validEmail(edit.email.trim());
  const pwBad = edit && edit.password !== "" && (edit.password.length < 10 || new TextEncoder().encode(edit.password).length > 72);
  const roleDemote = edit && edit.u.role === "admin" && edit.role !== "admin";
  const changed = edit && (edit.email.trim() !== (edit.u.email || "") || edit.role !== edit.u.role || edit.password !== "");

  return <>
    <PageHeader title="Kullanıcı erişimi" sub="Hesapları düzenleyin, askıya alın, açık oturumları sonlandırın ve giriş geçmişini inceleyin. Hesap açmak ve site atamak için Kullanıcılar sayfasını kullanın." />
    <Tabs label="Kullanıcı erişimi" value={tab} onChange={setTab} items={[{ id: "accounts", label: "Hesaplar" }, { id: "history", label: "Giriş geçmişi" }]} />
    {ok && <div className="bk-banner" data-tone="pos"><span>{ok}</span></div>}
    {err && <div className="bk-banner" data-tone="warn"><span>{err}</span><button className="ig-ghost" onClick={load}>Yeniden dene</button></div>}
    {tab === "accounts" && <>
      {<DataTable title="Hesaplar" loading={users === null} rows={(users || []).map((u) => ({ ...u, id: String(u.id) }))} toolbar={<Btn disabled={busy} onClick={load}>Yenile</Btn>}
        searchText={(u) => u.username + " " + (u.email || "") + " " + u.role} empty="Eşleşen hesap yok." columns={cols} actions={(r) => actions(users.find((u) => String(u.id) === r.id) || r)} />}
      <Note>Askıdaki hesap giriş yapamaz ve açık oturumları hemen kapanır; verisi ve site atamaları korunur. Kendinizi askıya alamaz, rolünüzü düşüremez ve parolanızı buradan sıfırlayamazsınız; son aktif yönetici düşürülemez, askıya alınamaz, silinemez.</Note>
    </>}
    {tab === "history" && <div className="ig-card" style={{ padding: 16, marginTop: 12 }}><LoginsPanel key={histUser} ui={ui} api={api} base="/logins" all initialUser={histUser} /></div>}

    {edit && <Modal title={"Hesabı düzenle: " + edit.u.username} onClose={() => !busy && setEdit(null)} footer={<><Btn onClick={() => setEdit(null)} disabled={busy}>Vazgeç</Btn><Btn kind="primary" disabled={busy || !changed || emailBad || pwBad} onClick={saveEdit}>Kaydet</Btn></>}>
      <div className="bk-stack">
        {edit.msg && <div className="bk-banner" data-tone="warn"><span>{edit.msg}</span></div>}
        <Field label="E-posta (boş bırakırsanız silinir)"><Txt v={edit.email} set={(v) => setEdit({ ...edit, email: v })} type="email" maxLength={254} autoComplete="off" /></Field>
        {emailBad && <Note>Geçerli bir e-posta adresi girin.</Note>}
        <Field label="Rol"><select className="ig-field" value={edit.role} disabled={isSelf(edit.u) || lastAdmin(edit.u)} onChange={(e) => setEdit({ ...edit, role: e.target.value })}>{(edit.u.role === "reseller" ? ["reseller"] : ROLES).map((r) => <option key={r} value={r}>{ROLE_LABEL[r]}</option>)}</select></Field>
        {edit.u.role === "reseller" && <Note>Bayi rolü değiştirilemez; kota ve marka için Bayiler sayfasını kullanın.</Note>}
        {isSelf(edit.u) && <Note>Kendi rolünüzü değiştiremezsiniz; başka bir yönetici değiştirsin.</Note>}
        {!isSelf(edit.u) && lastAdmin(edit.u) && <Note>Son aktif yönetici olduğu için rolü değiştirilemez.</Note>}
        {roleDemote && !isSelf(edit.u) && <div className="bk-banner" data-tone="warn"><span>Yönetici yetkisi kaldırılacak: kullanıcı kullanıcı yönetimi dahil yönetici işlemlerine erişemez.</span></div>}
        {edit.u.role === "client" && edit.role !== "client" && <div className="bk-banner" data-tone="warn"><span>Müşteri olmaktan çıkınca site atamaları ve paketi kaldırılır.</span></div>}
        {isSelf(edit.u)
          ? <Note>Kendi parolanızı Ayarlar bölümünden (mevcut parolanızla) değiştirin.</Note>
          : <Field label="Yeni parola (boş bırakırsanız değişmez)"><Txt v={edit.password} set={(v) => setEdit({ ...edit, password: v })} type="password" placeholder="en az 10 karakter" autoComplete="new-password" maxLength={200} /></Field>}
        {pwBad && <Note>Parola 10-72 bayt olmalı (Türkçe karakterler 2 bayt sayılır).</Note>}
        {edit.password !== "" && !pwBad && <div className="bk-banner" data-tone="warn"><span>Parola sıfırlanınca kullanıcının tüm açık oturumları kapanır. Yeni parolayı kullanıcıya güvenli bir yolla iletin.</span></div>}
      </div>
    </Modal>}

    {susp && <Modal title={"Hesabı askıya al: " + susp.u.username} onClose={() => !busy && setSusp(null)} footer={<><Btn onClick={() => setSusp(null)} disabled={busy}>Vazgeç</Btn><Btn kind="danger" disabled={busy} onClick={doSuspend}>Askıya al</Btn></>}>
      <div className="bk-stack">
        {susp.msg && <div className="bk-banner" data-tone="warn"><span>{susp.msg}</span></div>}
        <p>Kullanıcı giriş yapamaz ve açık oturumları hemen kapanır. Verisi, site atamaları ve API token'ları (varsa) silinmez; istediğiniz zaman etkinleştirebilirsiniz.</p>
        <Field label="Neden (isteğe bağlı, en çok 200 karakter; denetim kaydına yazılır)"><Txt v={susp.reason} set={(v) => setSusp({ ...susp, reason: v })} maxLength={200} /></Field>
      </div>
    </Modal>}

    {sess && <Modal title={"Açık oturumlar: " + sess.username} onClose={() => { setSess(null); load(); }} footer={<Btn kind="primary" onClick={() => { setSess(null); load(); }}>Kapat</Btn>}>
      <SessionsPanel ui={ui} api={api} base={"/users/" + sess.id} self={isSelf(sess)} />
    </Modal>}
  </>;
}
