import test from "node:test";
import assert from "node:assert/strict";
import { checklistSteps, checklistDone } from "./checklist-data.mjs";

const site = { id: 1, domain: "a.com" };
const states = s => s.map(x => x.state).join(",");

test("no site means no checklist", () => assert.deepEqual(checklistSteps(null), []));

test("missing data is unknown, never done", () => {
  assert.equal(states(checklistSteps(site, null, undefined, null, null)), "unknown,unknown,unknown");
  assert.equal(states(checklistSteps(site, { error: "x" }, null, { error: "x" }, [])), "unknown,unknown,unknown");
});

test("fresh site needs all three steps", () => {
  const s = checklistSteps(site, { status: "mismatch" }, [{ domain: "a.com", status: "pending" }],
    { enabled: false, configured: true }, []);
  assert.equal(states(s), "todo,todo,todo");
  assert.equal(checklistDone(s), false);
});

test("completed site; proxied DNS counts; global auto backup counts only when unconfigured", () => {
  const ok = [{ domain: "a.com", status: "ok" }];
  assert.equal(checklistDone(checklistSteps(site, { status: "proxied" }, ok, { configured: false, global_auto: true }, [])), true);
  assert.equal(states(checklistSteps(site, { status: "ok" }, ok, { configured: true, global_auto: true, enabled: false }, [])), "done,done,todo");
  assert.equal(states(checklistSteps(site, { status: "ok" }, [{ domain: "b.com", status: "ok" }], { enabled: true }, [])), "done,todo,done");
  assert.equal(states(checklistSteps(site, { status: "ok" }, ok, { enabled: false, configured: true }, [{ name: "x" }])), "done,done,done");
});
