// node --test app/fresh.test.mjs  (npm test)
import test from "node:test";
import assert from "node:assert/strict";
import { freshFor } from "./fresh.mjs";

test("freshFor: kimlik aynıysa sonuç uygulanır", () => {
  const cur = { id: 5 }, got = [];
  freshFor(() => cur.id, 5, (v) => got.push(v))("a");
  assert.deepEqual(got, ["a"]);
});

test("freshFor: site değiştikten sonra gelen eski yanıt yok sayılır (ARAY-SAG-1)", () => {
  const cur = { id: 5 }, got = [];
  const late = freshFor(() => cur.id, 5, (v) => got.push("site5:" + v)); // site 5 için istek başladı
  cur.id = 6;                                                          // kullanıcı #/site/6'ya geçti
  const fresh6 = freshFor(() => cur.id, 6, (v) => got.push("site6:" + v));
  fresh6("yeni");
  late("eski");                                                        // site 5'in gecikmiş yanıtı sonradan gelir
  assert.deepEqual(got, ["site6:yeni"]);
});

test("freshFor: A -> B -> A dönüşünde ilk A isteğinin yanıtı kabul edilir (yalnız kimlik karşılaştırılır)", () => {
  const cur = { id: 5 }, got = [];
  const first = freshFor(() => cur.id, 5, (v) => got.push(v));
  cur.id = 6; cur.id = 5;
  first("x");
  assert.deepEqual(got, ["x"]);
});
