// Menüdeki her öğenin kendine ait bir simgesi olmalı (yinelenen simge gezinmeyi zorlaştırır).
// Kullanım: node scripts/check-nav-icons.mjs   (npm test içinde çalışır)
import { readFileSync } from "node:fs";
const page = readFileSync(new URL("../app/page.js", import.meta.url), "utf8");
const reg = readFileSync(new URL("../app/screens/index.js", import.meta.url), "utf8");
const nav = page.slice(page.indexOf("const nav0 = ["), page.indexOf("Object.entries(SCREENS)"));
const items = [];
for (const m of nav.matchAll(/id: "(\w+)"[^}]*?icon: I\.(\w+)/g)) items.push([m[1], m[2]]);
for (const m of reg.matchAll(/^\s{2}(\w+): \{[^\n]*?icon: I\.(\w+)/gm)) items.push([m[1], m[2]]);
const by = {};
for (const [id, icon] of items) (by[icon] ??= []).push(id);
const dup = Object.entries(by).filter(([, ids]) => ids.length > 1);
if (items.length < 20) { console.error("menü öğeleri okunamadı:", items.length); process.exit(1); }
if (dup.length) { console.error("Yinelenen menü simgeleri:\n" + dup.map(([i, ids]) => "  " + i + ": " + ids.join(", ")).join("\n")); process.exit(1); }
console.log("menü simgeleri benzersiz (" + items.length + " öğe)");
