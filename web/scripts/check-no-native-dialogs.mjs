// confirm()/prompt()/alert() yerine app/dialogs.js (confirmDialog, promptDialog, choiceDialog) kullanılır.
// Kullanım: node scripts/check-no-native-dialogs.mjs   (npm test içinde çalışır)
import { readFileSync, readdirSync, statSync } from "node:fs";
import { join } from "node:path";
const root = new URL("../app", import.meta.url).pathname;
const files = [];
const walk = (d) => { for (const f of readdirSync(d)) { const p = join(d, f); statSync(p).isDirectory() ? walk(p) : /\.(js|tsx?)$/.test(f) && files.push(p); } };
walk(root);
const bad = [];
for (const f of files) {
  if (f.endsWith("/i18n.js")) continue; // window.confirm/alert/prompt sarmalayıcısı (üçüncü taraf kod için)
  readFileSync(f, "utf8").split("\n").forEach((l, i) => { if (/(^|[^\w.$])(confirm|prompt|alert)\(/.test(l.replace(/\/\/.*$/, ""))) bad.push(f.slice(root.length + 1) + ":" + (i + 1)); });
}
if (bad.length) { console.error("Yerel tarayıcı penceresi kullanılmış (dialogs.js kullanın):\n  " + bad.join("\n  ")); process.exit(1); }
console.log("yerel confirm/prompt/alert yok (" + files.length + " dosya tarandı)");
