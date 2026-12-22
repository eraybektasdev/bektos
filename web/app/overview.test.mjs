import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { TOOL_GROUPS, attention, attentionSummary, certIssue, comparableVersion, otherLogin, resourceUsage, sparkSegments, toolGroups } from "./overview-data.mjs";

const cert = (domain, days, extra = {}) => ({ domain, status: days < 0 ? "expired" : days < 14 ? "expiring" : "ok", days_left: days, not_after: "2027-01-01T00:00:00Z", issuer: "Let's Encrypt", ...extra });
const read = { certs: [], services: [], updates: { pending: [] }, uptime: { sites: [] }, version: null };

test("certificate severity follows the notification thresholds (14 days warn, 7 days critical)", () => {
  assert.equal(certIssue(cert("a", 15)), null);
  assert.equal(certIssue(cert("a", 14)).tone, "warn"); // the agent still says "ok" at 14, the watcher already warns
  assert.equal(certIssue(cert("a", 8)).tone, "warn");
  assert.equal(certIssue(cert("a", 7)).tone, "neg");
  assert.equal(certIssue(cert("a", 7)).detail, "7 gün kaldı");
  assert.equal(certIssue(cert("a", 0)).detail, "Bugün bitiyor");
  assert.equal(certIssue(cert("a", -1)).message, "SSL sertifikasının süresi doldu");
  assert.equal(certIssue(cert("a", 3, { issuer: "Caddy Local Authority" })), null);
  assert.equal(certIssue({ domain: "a", status: "pending", days_left: 0 }).tone, "warn");
  assert.equal(certIssue({ domain: "a", status: "unexpected", days_left: 0 }), null);
  assert.equal(certIssue(null), null);
});

test("problems are ordered by severity and point to the page that fixes them", () => {
  const sites = [{ id: 1, domain: "ok.test", status: "active" }, { id: 2, domain: "bozuk.test", status: "failed" }, { id: 3, domain: "aski.test", status: "suspended" }];
  const items = attention({
    ...read, sites,
    certs: [cert("ok.test", 12), cert("alias.test", 2), cert("aski.test", -1), cert("ok.test", 40)],
    services: [{ name: "caddy", active: true }, { name: "fail2ban", active: false }],
    updates: { pending: [{ name: "openssl", security: true }, { name: "vim", security: false }], reboot_required: true },
    uptime: { sites: [{ domain: "ok.test", up: false }, { domain: "aski.test", up: false }, { domain: "bozuk.test", up: true }] },
    version: { update_available: true, latest: "v0.2.0" },
  });
  assert.deepEqual(items.map((i) => i.key), ["site-2", "down-ok.test", "services", "ssl-alias.test", "ssl-ok.test", "security", "reboot", "version"]);
  assert.deepEqual(items.map((i) => i.tone), ["neg", "neg", "neg", "neg", "warn", "warn", "warn", "info"]);
  assert.deepEqual(items[0].to, { site: 2 });
  assert.equal(items[2].subject, "fail2ban");
  assert.deepEqual(items[3].to, { ssl: "alias.test" });
  assert.deepEqual([items[5].count, items[5].detail], [1, "openssl"]);
  const summary = attentionSummary(items);
  assert.deepEqual([summary.problems, summary.failed, summary.clear], [7, 0, false]);
});

test("several stopped services become one row that names them", () => {
  const [row] = attention({ ...read, services: ["a", "b", "c", "d"].map((name) => ({ name, active: false })) });
  assert.deepEqual([row.count, row.message, row.detail, row.subject], [4, "servis çalışmıyor", "a, b, c …", undefined]);
});

test("a source that could not be read is reported as unchecked, never as healthy", () => {
  const items = attention({ sites: [], sitesFailed: true, mon: null, certs: null, services: null, updates: null, uptime: null, version: null });
  assert.deepEqual(items.map((i) => i.key), ["check-sites", "check-metrics", "check-uptime", "check-services", "check-ssl", "check-updates"]);
  assert.ok(items.every((i) => i.tone === "off" && i.to.retry));
  const summary = attentionSummary(items);
  assert.deepEqual([summary.problems, summary.failed, summary.clear], [0, 6, false]);
});

test("missing or stale measurements are unchecked, a fresh one is not", () => {
  const sample = { ts: 1000, cpu: 1, mem_total: 2, mem_used: 1, disk_total: 2, disk_used: 1 };
  const keys = (mon) => attention({ ...read, mon, now: 1100 }).map((i) => i.key);
  assert.deepEqual(keys({ latest: null }), ["check-metrics"]);
  assert.deepEqual(keys({ latest: { ...sample, ts: 100 } }), ["check-metrics"]);
  assert.deepEqual(keys({ latest: sample }), []);
});

test("the other sign-in is never this session's own record, and a newer one from elsewhere wins", () => {
  const login = (at, ip) => ({ at, ip });
  const mine = login("2026-12-22T09:00:00Z", "10.0.0.1");
  const elsewhere = login("2026-12-22T12:00:00Z", "203.0.113.9");
  const earlier = login("2026-12-21T08:00:00Z", "10.0.0.1");
  const sessions = [{ current: false, created_at: "2026-12-22T12:00:00Z", ip: "203.0.113.9" }, { current: true, created_at: "2026-12-22T09:00:01Z", ip: "10.0.0.1" }];
  assert.equal(otherLogin({ items: [elsewhere, mine, earlier] }, sessions), elsewhere);
  assert.equal(otherLogin({ items: [mine, earlier] }, sessions), earlier);
  assert.equal(otherLogin({ items: [mine] }, sessions), null);
  // after a password change the session has no record of its own: older records may be this very browser
  const renewed = [{ current: true, created_at: "2026-12-22T11:00:00Z", ip: "10.0.0.1" }];
  assert.equal(otherLogin({ items: [mine, earlier] }, renewed), null);
  assert.equal(otherLogin({ items: [elsewhere, mine] }, renewed), elsewhere);
  assert.equal(otherLogin({ items: [mine] }, [{ current: true, created_at: "0001-01-01T00:00:00Z", ip: "10.0.0.1" }]), null);
  assert.equal(otherLogin({ items: [mine] }, null), null);
  assert.equal(otherLogin(null, sessions), null);
});

test("only plain release versions can be called up to date", () => {
  assert.ok(comparableVersion("v0.1.3"));
  assert.ok(comparableVersion("1.2.3"));
  for (const v of ["dev", "v0.1.3-4-gabc1234", "v0.1.3-dirty", "f378e40", "", undefined]) assert.equal(comparableVersion(v), false, String(v));
});

test("sources still loading produce no rows and no all-clear", () => {
  const items = attention({ sites: [] });
  assert.deepEqual(items, []);
  assert.equal(attentionSummary(items, { loading: true }).clear, false);
  assert.equal(attentionSummary(attention(read)).clear, true);
});

test("distinguish missing and stale measurements from zero usage", () => {
  const sample = { ts: 100, cpu: 0, mem_total: 80, mem_used: 20, disk_total: 0, disk_used: 0 };
  assert.deepEqual(resourceUsage(sample, 150), { cpu: 0, memory: 25, disk: null });
  assert.equal(resourceUsage(sample, 401), null);
  assert.equal(resourceUsage(null, 150), null);
});

test("sparkline places samples by time and does not bridge gaps", () => {
  const now = 100000;
  const at = (ago, cpu) => ({ ts: now - ago, cpu });
  const segments = sparkSegments([at(90000, 1), at(7200, 10), at(6840, 20), at(360, 30), at(0, 140)], "cpu", 24, now);
  assert.equal(segments.length, 2); // the sample older than the window is dropped, the two hour hole splits the line
  assert.deepEqual(segments[0].map((p) => p[1]), [10, 20]);
  assert.deepEqual(segments[1].at(-1), [1, 100]);
  assert.deepEqual(sparkSegments([], "cpu", 24, now), []);
  assert.deepEqual(sparkSegments([{ ts: now, mem_total: 0, mem_used: 0 }], "memory", 24, now), []);
});

test("every screen in the registry has a group in the tool grid", () => {
  const registry = readFileSync(new URL("./screens/index.js", import.meta.url), "utf8");
  const ids = [...registry.matchAll(/^ {2}(\w+): \{ label:/gm)].map((m) => m[1]);
  assert.ok(ids.length > 20, "registry could not be read");
  const page = readFileSync(new URL("./page.js", import.meta.url), "utf8");
  const nav = page.slice(page.indexOf("const nav0 = ["), page.indexOf("Object.entries(SCREENS)"));
  const builtin = [...nav.matchAll(/\{ id: "(\w+)"/g)].map((m) => m[1]).filter((id) => id !== "home" && id !== "tools");
  const grouped = new Set(TOOL_GROUPS.flatMap(([, list]) => list));
  assert.deepEqual([...ids, ...builtin].filter((id) => !grouped.has(id)), []);
});

test("the grid only shows what the role can open and keeps unknown screens", () => {
  const groups = toolGroups([{ id: "home" }, { id: "tools" }, { id: "mail" }, { id: "sites" }, { id: "brand_new" }]);
  assert.deepEqual(groups.map(([label, list]) => [label, list.map((i) => i.id)]), [["Web siteleri", ["sites"]], ["E-posta", ["mail"]], ["Diğer", ["brand_new"]]]);
});
