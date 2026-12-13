"use client";
// Runtime TR/EN switch. The UI source is Turkish; en.json maps Turkish strings (whole labels or
// fragments) to English. Whatever has no entry stays Turkish, so missing translations degrade gracefully.
import { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import en from "./en.json";

const KEY = "bk-lang";
const ATTRS = ["placeholder", "title", "aria-label"];
const unescape = (s) => s.replace(/\\n/g, "\n").replace(/\\"/g, '"').replace(/\\\\/g, "\\");
const exact = new Map(Object.entries(en).map(([k, v]) => [unescape(k), unescape(v)]));
const frags = [...exact.entries()].filter(([k]) => k.trim().length >= 8).sort((a, b) => b[0].length - a[0].length);
const cache = new Map();
// "45 gün", "12 satır": number + short unit words are too short to live in en.json as fragments.
const notLetter = "(?![A-Za-zÇĞİÖŞÜçğıöşü])";
const unitRules = [["gün", "days"], ["saat", "hours"], ["satır", "rows"], ["tablo", "tables"], ["kayıt", "records"], ["eklenti", "plugins"], ["tema", "themes"], ["süreç", "processes"], ["dk", "min"], ["sn", "sec"], ["etkin", "active"], ["öğe", "items"]]
  .map(([tr, en]) => [new RegExp("(\\d[\\d.,]*)\\s*" + tr + notLetter, "g"), "$1 " + en]);

export function tr(text) {
  if (!text || !/[A-Za-zÇĞİÖŞÜçğıöşü]/.test(text)) return text;
  if (cache.has(text)) return cache.get(text);
  let out = text;
  const m = text.match(/^(\s*)([\s\S]*?)(\s*)$/);
  const core = exact.get(m[2]);
  if (core !== undefined) out = m[1] + core + m[3];
  else {
    for (const [k, v] of frags) if (out.includes(k)) out = out.split(k).join(v);
    for (const [re, v] of unitRules) out = out.replace(re, v);
  }
  if (cache.size > 5000) cache.clear();
  cache.set(text, out);
  return out;
}

let lang = "tr";
const texts = new WeakMap();
const attrs = new WeakMap();
// data-no-i18n: kullanıcı verisi (ör. bayinin beyaz etiket panel adı) çevrilmez; sekme başlığıyla aynı görünür.
const skip = (el) => el && el.closest && el.closest("script,style,code,pre,textarea,[data-no-i18n]");

function procText(n) {
  if (skip(n.parentElement)) return;
  const rec = texts.get(n);
  if (rec && n.nodeValue === rec.out) return; // our own write
  const src = n.nodeValue;
  const out = lang === "en" ? tr(src) : src;
  texts.set(n, { src, out });
  if (out !== src) n.nodeValue = out;
}
function procAttrs(el) {
  let rec = attrs.get(el);
  if (!rec) attrs.set(el, (rec = {}));
  for (const a of ATTRS) {
    const v = el.getAttribute && el.getAttribute(a);
    if (v == null) continue;
    if (rec[a] && v === rec[a].out) continue;
    const out = lang === "en" ? tr(v) : v;
    rec[a] = { src: v, out };
    if (out !== v) el.setAttribute(a, out);
  }
}
function walk(root) {
  if (root.nodeType === 3) return procText(root);
  if (root.nodeType !== 1) return;
  procAttrs(root);
  const w = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
  for (let n = w.nextNode(); n; n = w.nextNode()) n.nodeType === 3 ? procText(n) : procAttrs(n);
}
function relang() {
  const w = document.createTreeWalker(document.body, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
  for (let n = w.nextNode(); n; n = w.nextNode()) {
    if (n.nodeType === 3) {
      const r = texts.get(n);
      if (r) { r.out = lang === "en" ? tr(r.src) : r.src; if (n.nodeValue !== r.out) n.nodeValue = r.out; } else procText(n);
    } else {
      const rec = attrs.get(n);
      if (rec) for (const a of Object.keys(rec)) { rec[a].out = lang === "en" ? tr(rec[a].src) : rec[a].src; if (n.getAttribute(a) !== rec[a].out) n.setAttribute(a, rec[a].out); }
      else procAttrs(n);
    }
  }
  document.documentElement.lang = lang;
}

let started = false;
function start() {
  if (started) return;
  started = true;
  const wrap = (name) => { const f = window[name]; window[name] = (msg, ...r) => f.call(window, lang === "en" ? tr(String(msg)) : msg, ...r); };
  ["confirm", "alert", "prompt"].forEach(wrap);
  new MutationObserver((recs) => {
    for (const r of recs) {
      if (r.type === "characterData") procText(r.target);
      else if (r.type === "attributes") procAttrs(r.target);
      else r.addedNodes.forEach(walk);
    }
  }).observe(document.body, { subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: ATTRS });
}

export function LangSwitch() {
  const [l, setL] = useState("tr");
  const [slot, setSlot] = useState(null);
  useEffect(() => {
    const sync = () => { const next = document.getElementById("ig-language-slot"); setSlot((old) => old === next ? old : next); };
    sync();
    const observer = new MutationObserver(sync);
    observer.observe(document.body, { childList: true, subtree: true });
    return () => observer.disconnect();
  }, []);
  useEffect(() => {
    let v = null;
    try { v = localStorage.getItem(KEY); } catch {}
    lang = v === "en" || v === "tr" ? v : (navigator.language || "").toLowerCase().startsWith("tr") ? "tr" : "en";
    setL(lang);
    start();
    relang();
  }, []);
  const pick = (x) => { lang = x; try { localStorage.setItem(KEY, x); } catch {} setL(x); relang(); };
  const b = (x) => <button key={x} onClick={() => pick(x)} aria-label={x === "tr" ? "Türkçe" : "English"} aria-pressed={l === x}>{x.toUpperCase()}</button>;
  const content = <div data-no-i18n className={"bk-lang-switch" + (slot ? "" : " bk-lang-fallback")}><span>Dil / Language</span><div>{["tr", "en"].map(b)}</div></div>;
  return slot ? createPortal(content, slot) : content;
}
