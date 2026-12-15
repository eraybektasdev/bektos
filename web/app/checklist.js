import { useEffect, useState } from "react";
import { Icons as I } from "../components/ingot/shell/kit";
import { api } from "./apiclient";
import { checklistDone, checklistSteps } from "./checklist-data.mjs";

const KEY = "bektos.checklist.dismissed";
const read = () => { try { return localStorage.getItem(KEY) === "1"; } catch { return false; } };

// İlk sitenin DNS / yedek durumunu okur; SSL bilgisi Genel bakıştan gelir.
export default function Checklist({ site, certs, onNavigate, onSite }) {
  const [hidden, setHidden] = useState(read);
  const [data, setData] = useState(null);
  const id = site?.id;
  useEffect(() => {
    if (!id || hidden) return;
    let alive = true;
    setData(null);
    const get = path => api(path).catch(e => ({ error: e.message || "hata" }));
    Promise.all([get("/sites/" + id + "/dns-check"), get("/sites/" + id + "/backups/schedule"), get("/sites/" + id + "/backups")])
      .then(([dns, sched, backups]) => { if (alive) setData({ dns, sched, backups: Array.isArray(backups) ? backups : null }); });
    return () => { alive = false; };
  }, [id, hidden]);
  if (!site || hidden || site.status === "suspended") return null;
  const steps = checklistSteps(site, data?.dns, certs, data?.sched, data?.backups);
  if (!data || checklistDone(steps)) return null;
  const left = steps.filter(s => s.state !== "done").length;
  const dismiss = () => { try { localStorage.setItem(KEY, "1"); } catch {} setHidden(true); };
  const go = s => { if (s.tab) onSite(site.id, s.tab); else onNavigate(s.page); };
  return <section className={["ig-card", "bk-checklist"].join(" ")} aria-label="İlk kullanım kontrol listesi">
    <div className="bk-bar">
      <h2>Sitenizi yayına hazırlayın <span>{steps.length - left} / {steps.length}</span></h2>
      <button className="ig-ghost" onClick={dismiss}>Gizle</button>
    </div>
    <ol>
      {steps.map(s => <li key={s.id} data-state={s.state}>
        <span className="bk-check" aria-hidden="true">{s.state === "done" ? <I.Check size={14} /> : null}</span>
        <span><strong>{s.title}</strong><small>{s.state === "unknown" ? "Durum okunamadı. Ayrıntı sayfasından kontrol edin." : s.hint}</small></span>
        {s.state !== "done" && <button className="ig-btn" onClick={() => go(s)}>{s.action} <I.ChevronRight size={14} /></button>}
      </li>)}
    </ol>
  </section>;
}
