// node --test app/route.test.mjs  (npm test)
import test from "node:test";
import assert from "node:assert/strict";
import { parseHash, buildHash } from "./route.mjs";

test("parseHash: sayfa, site ve alt sekme", () => {
  assert.deepEqual(parseHash("#/sites"), { page: "sites", siteId: null, sub: "" });
  assert.deepEqual(parseHash("#/site/12"), { page: "site", siteId: 12, sub: "" });
  assert.deepEqual(parseHash("#/site/12/domains"), { page: "site", siteId: 12, sub: "domains" });
  assert.deepEqual(parseHash("#/settings/api"), { page: "settings", siteId: null, sub: "api" });
  assert.deepEqual(parseHash("#/audit?x=1"), { page: "audit", siteId: null, sub: "" });
});

test("parseHash: geçersiz girdi güvenli varsayılana düşer", () => {
  for (const h of ["", "#", "#/", "#/../etc", "#/Site", "#/<script>", "#/%E0%A4%A", "#//x"]) assert.equal(parseHash(h).page, null, h);
  assert.deepEqual(parseHash("#/site/abc"), { page: "site", siteId: null, sub: "" });
  assert.deepEqual(parseHash("#/site/0/x"), { page: "site", siteId: null, sub: "" });
  assert.deepEqual(parseHash("#/site/99999999999"), { page: "site", siteId: null, sub: "" });
  assert.equal(parseHash("#/site/5/../../x").sub, "");
  assert.equal(parseHash("#/settings/AB").sub, "");
});

test("buildHash <-> parseHash gidiş-dönüş", () => {
  const cases = [{ page: "home" }, { page: "sites" }, { page: "site", siteId: 7 }, { page: "site", siteId: 7, sub: "logs" }, { page: "settings", sub: "security" }, { page: "api_tokens" }];
  for (const c of cases) { const p = parseHash(buildHash(c)); assert.equal(p.page, c.page); assert.equal(p.siteId, c.siteId ?? null); assert.equal(p.sub, c.sub ?? ""); }
  assert.equal(buildHash({ page: "site", siteId: 7, sub: "overview" }), "#/site/7");
  assert.equal(buildHash({ page: "site", siteId: null, sub: "logs" }), "#/site");
  assert.equal(buildHash({ page: "" }), "#/");
});
