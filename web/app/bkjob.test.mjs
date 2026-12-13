// node --test app/bkjob.test.mjs  (npm test)
import test from "node:test";
import assert from "node:assert/strict";
import { waitBackupJob } from "./bkjob.mjs";

const run = (id) => ({ job: { id, state: "running", step: "yedek alınıyor" } });
const nosleep = () => Promise.resolve();

test("iş bittiğinde sonuç döner; adım iletileri bildirilir ve kimlik sabitlenir", async () => {
  const seq = [run("a1"), { job: { id: "a1", state: "done" }, name: "x.tar.gz", remote: true }];
  const urls = [], steps = [];
  const r = await waitBackupJob(7, run("a1"), { get: async (p) => { urls.push(p); return seq.shift(); }, sleep: nosleep, onStep: (s) => steps.push(s) });
  assert.equal(r.name, "x.tar.gz");
  assert.deepEqual(urls, ["/sites/7/backups/job?id=a1", "/sites/7/backups/job?id=a1"]);
  assert.deepEqual(steps, ["yedek alınıyor", "yedek alınıyor"]);
});

test("başarısız iş açık iletiyle hata verir", async () => {
  await assert.rejects(waitBackupJob(1, run("b2"), { get: async () => ({ job: { id: "b2", state: "failed", error: "disk dolu" }, error: "yedek alınamadı: disk dolu" }), sleep: nosleep }), /yedek alınamadı: disk dolu/);
  await assert.rejects(waitBackupJob(1, run("b2"), { get: async () => ({ job: { id: "b2", state: "failed", error: "ham ileti" } }), sleep: nosleep }), /ham ileti/);
});

test("kayıt yoksa (ajan yeniden başladı) sonuç uydurulmaz", async () => {
  await assert.rejects(waitBackupJob(1, run("c3"), { get: async () => ({ job: { id: "c3", state: "none" } }), sleep: nosleep }), /kaydı bulunamadı/);
});

test("geçici yoklama hataları tolere edilir, ardışık 5 hata vazgeçirir ve işin sürebileceği söylenir", async () => {
  let n = 0;
  const r = await waitBackupJob(1, run("d4"), { get: async () => { if (++n < 3) throw new Error("ağ"); return { job: { id: "d4", state: "done" } }; }, sleep: nosleep });
  assert.equal(r.job.state, "done");
  let calls = 0;
  await assert.rejects(waitBackupJob(1, run("d4"), { get: async () => { calls++; throw new Error("ağ"); }, sleep: nosleep }), /sunucuda sürüyor olabilir/);
  assert.equal(calls, 5);
});

test("hemen biten işte (200) yoklama yapılmaz", async () => {
  let called = false;
  const r = await waitBackupJob(1, { job: { id: "e5", state: "done" }, steps: ["tamam"] }, { get: async () => { called = true; }, sleep: nosleep });
  assert.equal(called, false);
  assert.deepEqual(r.steps, ["tamam"]);
});

test("job alanı olmayan (eski, eşzamanlı) yanıt olduğu gibi döner", async () => {
  const r = await waitBackupJob(1, { name: "y.tar.gz" }, { get: async () => { throw new Error("çağrılmamalı"); }, sleep: nosleep });
  assert.equal(r.name, "y.tar.gz");
});
