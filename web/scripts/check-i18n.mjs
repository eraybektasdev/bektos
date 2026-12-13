// Çeviri eksiği ratchet'i (npm test içinde): scripts/i18n-missing.py heuristik çalışır (kod dizeleri yanlış pozitif verir),
// bu yüzden mutlak sıfır istemek yerine dosya başına eksik sayısının scripts/i18n-baseline.json'daki değeri AŞMAMASI
// istenir. Yeni Türkçe metin ekleyip en.json girişi unutulursa sayı artar ve test kırılır.
// Güncelleme (eksikleri çevirdikten sonra sayıyı düşürmek için):  node scripts/check-i18n.mjs --update
import { spawnSync } from "node:child_process";
import { readdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const app = new URL("../app", import.meta.url).pathname;
const baseFile = new URL("./i18n-baseline.json", import.meta.url).pathname;
const files = [
  ...readdirSync(app).filter((f) => f.endsWith(".js") && f !== "i18n.js"),
  ...readdirSync(join(app, "screens")).filter((f) => f.endsWith(".js")).map((f) => "screens/" + f),
].sort();

const py = spawnSync("python3", [new URL("./i18n-missing.py", import.meta.url).pathname, ...files], { cwd: app, encoding: "utf8" });
if (py.error || py.status !== 0) {
  console.error("i18n-missing.py çalışmadı: " + (py.error ? py.error.message : py.stderr));
  process.exit(1);
}
const counts = {};
for (const m of py.stdout.matchAll(/^### (\S+) (\d+)$/gm)) counts[m[1]] = Number(m[2]);
if (Object.keys(counts).length !== files.length) {
  console.error("i18n-missing.py beklenen sayıda dosya raporlamadı: " + Object.keys(counts).length + "/" + files.length);
  process.exit(1);
}
if (process.argv.includes("--update")) {
  writeFileSync(baseFile, JSON.stringify(counts, null, 1) + "\n");
  console.log("i18n taban çizgisi güncellendi");
  process.exit(0);
}
const base = JSON.parse(readFileSync(baseFile, "utf8"));
const worse = Object.entries(counts).filter(([f, n]) => n > (base[f] ?? 0));
if (worse.length) {
  console.error("Çevirisi eksik YENİ metin var (web/app/en.json'a ekleyin; ayrıntı: cd web/app && python3 ../scripts/i18n-missing.py <dosya>):");
  for (const [f, n] of worse) console.error("  " + f + ": " + n + " (taban " + (base[f] ?? 0) + ")");
  process.exit(1);
}
const better = Object.entries(counts).filter(([f, n]) => n < (base[f] ?? 0));
console.log("i18n ratchet tamam (" + files.length + " dosya)" + (better.length ? "; " + better.length + " dosyada eksik azaldı, 'node scripts/check-i18n.mjs --update' ile tabanı düşürün" : ""));
