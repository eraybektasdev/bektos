import test from "node:test";
import assert from "node:assert/strict";
import { resourceUsage, siteState, sslState, summarize } from "./overview-data.mjs";

test("pending, unknown and local SSL certificates are not marked valid", () => {
  assert.equal(sslState({ status: "pending" }).tone, "warn");
  assert.equal(sslState({ status: "ok" }).tone, "pos");
  assert.equal(sslState(null).tone, "neutral");
  assert.equal(sslState({ status: "unexpected" }).priority, 0);
  assert.equal(sslState({ status: "expiring", issuer: "Local CA" }).tone, "neutral");
  assert.equal(sslState({ status: "expiring" }).tone, "warn");
  assert.equal(siteState({ status: "unknown" }).tone, "neutral");
});

test("order by urgency without changing the site list or losing alias alerts", () => {
  const sites = ["a", "b", "c", "d"].map(domain => ({ domain, status: domain === "d" ? "suspended" : "active" }));
  const { rows, tasks } = summarize(sites, [
    { domain: "b", status: "pending" }, { domain: "c", status: "expired" },
    { domain: "d", status: "expired" }, { domain: "c", status: "ok" },
    { domain: "alias", status: "expiring" },
  ]);
  assert.deepEqual(tasks.map(t => t.domain), ["c", "alias", "b"]);
  assert.deepEqual(rows.map(r => r.site.domain), ["c", "b", "a", "d"]);
  assert.equal(rows[2].ssl.tone, "neutral");
  assert.deepEqual(sites.map(s => s.domain), ["a", "b", "c", "d"]);
});

test("only inactive services and security updates produce server alerts", () => {
  const { tasks } = summarize([], null, [{ name: "web", active: true }, { name: "db", active: false }],
    { pending: [{ security: true }, { security: false }] });
  assert.deepEqual(tasks.map(t => [t.page, t.detail]), [["server", "db"], ["server", 1]]);
  assert.deepEqual(summarize([], null, null, null).tasks, []);
});

test("distinguish missing and stale measurements from zero usage", () => {
  const sample = { ts: 100, cpu: 0, mem_total: 80, mem_used: 20, disk_total: 0, disk_used: 0 };
  assert.deepEqual(resourceUsage(sample, 150), { cpu: 0, memory: 25, disk: null });
  assert.equal(resourceUsage(sample, 401), null);
  assert.equal(resourceUsage(null, 150), null);
});

test("a new panel version adds one notice that opens the server page; no notice when current or unknown", () => {
  const sites = [{ domain: "a", status: "active" }];
  const withNew = summarize(sites, [], [], null, { update_available: true, latest: "v0.1.2" }).tasks;
  assert.deepEqual(withNew.map(t => [t.message, t.detail, t.page]), [["Yeni bir bektOS sürümü var", "v0.1.2", "server"]]);
  assert.equal(summarize(sites, [], [], null, { update_available: false, latest: "v0.1.1" }).tasks.length, 0);
  assert.equal(summarize(sites, [], [], null, null).tasks.length, 0);
  assert.equal(summarize(sites, [], [], null, undefined).tasks.length, 0);
  assert.equal(summarize(sites, [], [], null, { update_available: true }).tasks.length, 0);
});
