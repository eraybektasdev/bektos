// node --test app/screens.test.mjs  (npm test)
// Ekran kayıt defteri (screens/index.js) için DOM gerektirmeyen duman testi: her kayıt geçerli, her içe aktarma gerçek bir
// dosyaya gidiyor, her ekran dosyası varsayılan bileşen veriyor, her ekran bir yerden kullanılıyor. Ekranların GERÇEK
// çizimi (boş veriyle render, konsol hatası) için tarayıcı/jsdom gerekir; bu depoda kurulu değil (docs/STATUS.md).
import test from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";

const dir = new URL("./screens/", import.meta.url).pathname;
const index = readFileSync(join(dir, "index.js"), "utf8");
const page = readFileSync(new URL("./page.js", import.meta.url).pathname, "utf8");

const imports = [...index.matchAll(/^import (\w+) from "\.\/(\w+)";$/gm)].map((m) => ({ name: m[1], file: m[2] }));
const entries = [...index.matchAll(/^  (\w+): \{ (.*) \},?$/gm)].map((m) => ({ key: m[1], body: m[2] }));

test("ekran kaydı okunabiliyor", () => {
  assert.ok(imports.length >= 25, "içe aktarma sayısı: " + imports.length);
  assert.equal(entries.length, imports.length, "her içe aktarılan ekranın bir SCREENS kaydı olmalı (ve tersi)");
});

test("her içe aktarma var olan bir ekran dosyasına gider ve varsayılan bileşen verir", () => {
  for (const { name, file } of imports) {
    const p = join(dir, file + ".js");
    assert.ok(existsSync(p), file + ".js yok");
    const src = readFileSync(p, "utf8");
    assert.match(src, /^"use client";/, file + ".js 'use client' ile başlamalı");
    assert.match(src, /^export default function \w+\(/m, file + ".js varsayılan bileşen vermiyor");
    assert.ok(entries.some((e) => new RegExp("Component: " + name + "\\b").test(e.body)), name + " SCREENS'te kullanılmıyor");
  }
});

test("her kayıt etiket, simge, grup, roller ve bileşen taşıyor; etiketler benzersiz", () => {
  const labels = new Set();
  for (const { key, body } of entries) {
    const label = /label: "([^"]+)"/.exec(body)?.[1];
    assert.ok(label, key + ": etiket yok");
    assert.ok(!labels.has(label), key + ": yinelenen etiket " + label);
    labels.add(label);
    assert.match(body, /icon: I\.\w+/, key + ": simge yok");
    assert.match(body, /group: "[^"]+"/, key + ": grup yok");
    assert.match(body, /roles: \[[^\]]*\]/, key + ": roles yok");
    assert.match(body, /Component: \w+/, key + ": bileşen yok");
  }
});

test("'after' başka bir ekranı ya da page.js'teki yerleşik öğeyi gösteriyor", () => {
  const keys = new Set(entries.map((e) => e.key));
  for (const { key, body } of entries) {
    const a = /after: "(\w+)"/.exec(body)?.[1];
    if (!a || keys.has(a)) continue;
    assert.ok(new RegExp('"' + a + '"|\\b' + a + ":").test(page), key + ": after '" + a + "' hiçbir yerde tanımlı değil");
  }
});

test("hiçbir ekran dosyası öksüz değil", () => {
  const used = new Set(imports.map((i) => i.file));
  const all = readdirSync(dir).filter((f) => f.endsWith(".js")).map((f) => f.slice(0, -3));
  const others = all.filter((f) => f !== "index").map((f) => readFileSync(join(dir, f + ".js"), "utf8")).join("\n") + page;
  for (const f of all) {
    if (f === "index" || used.has(f)) continue;
    assert.ok(new RegExp('["\']\\./' + f + '["\']|screens/' + f + '["\']').test(others), f + ".js hiçbir yerden içe aktarılmıyor");
  }
});
