"use client";
// Tarayıcının confirm()/prompt() pencereleri yerine uygulama içi modal: tema ile uyumlu, klavye erişilebilir,
// mobilde düzgün görünür ve çeviri (i18n) DOM üzerinden çalıştığı için dil değişimine uyar.
//   if (!(await confirmDialog("Silinsin mi?", { danger: true, okLabel: "Sil" }))) return;
//   const ad = await promptDialog("Yeni klasör adı:", { defaultValue: "" });          // iptalde null
//   const yazilan = await promptDialog("Onay için adı yazın", { expect: site.domain });  // eşleşmeden Tamam açılmaz
//   const secim = await choiceDialog("Veriler ne olsun?", [{ value: "keep", label: "Sakla" }, { value: "purge", label: "Sil", danger: true }]);
// <DialogHost /> uygulama kökünde bir kez bulunmalıdır. Aynı anda tek pencere gösterilir, gerisi sıraya girer.
import { useEffect, useRef, useState } from "react";

let host = null;
const waiting = [];
let seq = 0;
const push = (d) => new Promise((resolve) => { const item = { ...d, resolve, id: ++seq }; if (host) host(item); else waiting.push(item); });

export const confirmDialog = (message, opts = {}) => push({ kind: "confirm", message, ...opts });
export const promptDialog = (message, opts = {}) => push({ kind: "prompt", message, ...opts });
export const choiceDialog = (message, choices, opts = {}) => push({ kind: "choice", message, choices, ...opts });

let clearAll = null;
// Oturum düşünce vb. durumlarda bekleyen/açık pencereleri iptal eder (çağıranlar iptal değeriyle devam eder).
export const cancelDialogs = () => { waiting.splice(0).forEach((d) => d.resolve(d.kind === "confirm" ? false : null)); clearAll?.(); };

export function DialogHost() {
  const [queue, setQueue] = useState([]);
  const ref = useRef([]);
  ref.current = queue;
  useEffect(() => {
    host = (item) => setQueue((q) => [...q, item]);
    clearAll = () => { ref.current.forEach((d) => d.resolve(d.kind === "confirm" ? false : null)); setQueue([]); };
    waiting.splice(0).forEach(host);
    return () => { host = null; clearAll = null; };
  }, []);
  const cur = queue[0];
  if (!cur) return null;
  const finish = (value) => { cur.resolve(value); setQueue((q) => q.slice(1)); };
  return <Dialog key={cur.id} d={cur} finish={finish} />;
}

function Dialog({ d, finish }) {
  const [val, setVal] = useState(d.defaultValue ?? "");
  const cancelValue = d.kind === "confirm" ? false : null;
  const cancel = () => finish(cancelValue);
  const okRef = useRef(null), cancelRef = useRef(null), inputRef = useRef(null);
  useEffect(() => {
    const k = (e) => { if (e.key === "Escape") { e.stopPropagation(); cancel(); } };
    window.addEventListener("keydown", k, true);
    return () => window.removeEventListener("keydown", k, true);
  });
  useEffect(() => { (d.kind === "prompt" ? inputRef : d.danger ? cancelRef : okRef).current?.focus(); }, []); // eslint-disable-line react-hooks/exhaustive-deps
  const raw = d.expect !== undefined || d.type === "password"; // parola ve onay metni olduğu gibi alınır, diğerleri kırpılır
  const clean = raw ? val : val.trim();
  const valid = d.kind !== "prompt" || (d.expect !== undefined ? val === d.expect : clean !== "") && (!d.minLength || val.length >= d.minLength);
  const title = d.title || (d.kind === "prompt" ? "Bilgi girin" : d.danger ? "Emin misiniz?" : "Onay");
  const okLabel = d.okLabel || (d.danger ? "Sil" : "Tamam");
  const submit = (e) => { e.preventDefault(); if (valid) finish(d.kind === "prompt" ? clean : true); };
  return (
    <div className="ig-overlay ig-overlay-top" onMouseDown={(e) => e.target === e.currentTarget && cancel()}>
      <form className="ig-modal ig-dialog" role={d.danger ? "alertdialog" : "dialog"} aria-modal="true" aria-label={title} onSubmit={submit}>
        <div className="ig-modal-head"><h2 className="ig-card-title">{title}</h2></div>
        <div className="ig-modal-body">
          <p className="ig-dialog-msg">{d.message}</p>
          {d.kind === "prompt" && <label className="ig-label">{d.label || null}
            <input ref={inputRef} className="ig-field" type={d.type || "text"} value={val} placeholder={d.placeholder || ""} autoComplete="off" spellCheck={false} onChange={(e) => setVal(e.target.value)} /></label>}
          {d.kind === "prompt" && d.expect !== undefined && val !== "" && val !== d.expect && <p className="ig-card-sub" style={{ margin: 0 }}>Yazdığınız değer eşleşmiyor.</p>}
        </div>
        <div className="ig-modal-foot ig-dialog-foot">
          <button ref={cancelRef} type="button" className="ig-btn" onClick={cancel}>{d.cancelLabel || "Vazgeç"}</button>
          {d.kind === "choice"
            ? d.choices.map((c) => <button key={c.value} type="button" className={c.danger ? "ig-btn ig-danger" : c.primary ? "ig-primary" : "ig-btn"} onClick={() => finish(c.value)}>{c.label}</button>)
            : <button ref={okRef} type="submit" className={d.danger ? "ig-btn ig-danger" : "ig-primary"} disabled={!valid}>{okLabel}</button>}
        </div>
      </form>
    </div>
  );
}
