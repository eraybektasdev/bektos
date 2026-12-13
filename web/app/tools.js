"use client";
import { useState } from "react";
import { PageHeader, Icons as I } from "../components/ingot/shell/kit";

// Araç dizini: kenar çubuğunda "Diğer araçlar" altında kalan ekranlar dahil hepsini arayıp tek tıkla açar
// (cPanel/Plesk'in araç ızgarasının karşılığı).
export default function Tools({ items, onOpen }) {
  const [q, setQ] = useState("");
  const needle = q.trim().toLocaleLowerCase("tr-TR");
  const shown = items.filter((n) => !needle || (n.label + " " + (n.keywords || "") + " " + (n.group || "")).toLocaleLowerCase("tr-TR").includes(needle));
  const groups = {};
  shown.forEach((n) => { (groups[n.group || "Genel"] = groups[n.group || "Genel"] || []).push(n); });
  return <div className="bk-tools">
    <PageHeader title="Araç dizini" sub="Panelin tüm araçları tek yerde; aramak için yazmaya başlayın." />
    <label className="bk-tools-search"><I.Search size={16} /><input type="search" autoFocus value={q} onChange={(e) => setQ(e.target.value)} placeholder="Araç ara…" aria-label="Araç ara" /></label>
    {!shown.length && <p className="bk-tools-none">Eşleşen araç yok.</p>}
    {Object.entries(groups).map(([g, list]) => <section key={g} aria-label={g}>
      <h2>{g}</h2>
      <div className="bk-tools-grid">{list.map((n) => <button key={n.id} className="bk-tool" onClick={() => onOpen(n.id)}><n.icon size={18} /><span>{n.label}</span></button>)}</div>
    </section>)}
  </div>;
}
