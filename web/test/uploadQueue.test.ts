import assert from "node:assert/strict";
import { test } from "node:test";
import { Slots } from "../src/lib/slots.ts";
import { MAX_ROWS, UploadQueue, type Send } from "../src/lib/uploadQueue.ts";

type F = { name: string; size: number };
const files = (n: number, prefix = "f"): F[] => Array.from({ length: n }, (_, i) => ({ name: `${prefix}${i}`, size: 10 }));
const tick = () => new Promise((r) => setImmediate(r));

/** Uploads that end when told to, or when cancelled. */
function manual() {
  const open = new Map<string, { ok: () => void; fail: () => void; progress: (n: number) => void }>();
  const sent: string[] = [];
  const send: Send<F> = (file, progress, signal) =>
    new Promise((resolve, reject) => {
      const end = (f: (v?: unknown) => void) => () => (open.delete(file.name), f(new Error("broken")));
      sent.push(file.name);
      open.set(file.name, { ok: end(resolve), fail: end(reject), progress });
      signal.addEventListener("abort", end(reject));
    });
  return { open, sent, send };
}
const queue = (limit = 4) => new UploadQueue<F>(limit, (e) => (e as Error).message);

test("thousands of files go a few at a time and none is lost", async () => {
  const q = queue();
  let running = 0;
  let peak = 0;
  const seen = new Set<string>();
  const idle = new Promise<void>((r) => (q.onSettled = (_, idle) => idle && r()));
  q.add(files(3000), async (f) => {
    peak = Math.max(peak, ++running);
    await null;
    seen.add(f.name);
    running--;
    if (f.name === "f7") throw new Error("broken");
  });
  await idle;
  const { total, pending, done, failed, rows } = q.getSummary();
  assert.deepEqual({ total, pending, done, failed, peak, sent: seen.size }, { total: 3000, pending: 0, done: 2999, failed: 1, peak: 4, sent: 3000 });
  // The failure is on top of a list too long to show whole.
  assert.equal(rows.length, MAX_ROWS);
  assert.deepEqual([rows[0].name, rows[0].state, rows[0].error], ["f7", "error", "broken"]);
});

test("a finished upload starts the next, also in files added later", async () => {
  const m = manual();
  const q = queue(2);
  q.add(files(3, "a"), m.send);
  q.add(files(1, "b"), m.send);
  assert.deepEqual(m.sent, ["a0", "a1"]);
  m.open.get("a1")!.fail();
  await tick();
  assert.deepEqual(m.sent, ["a0", "a1", "a2"]);
  await new Promise((r) => setTimeout(r, 150)); // the panel is told a little later
  const { total, pending, done, failed, rows } = q.getSummary();
  assert.deepEqual({ total, pending, done, failed }, { total: 4, pending: 3, done: 0, failed: 1 });
  assert.equal(rows[0].name, "a1"); // the failure is on top in a short list too
  m.open.get("a0")!.ok();
  await tick();
  assert.deepEqual(m.sent, ["a0", "a1", "a2", "b0"]);
});

test("cancelling one, then all", async () => {
  const m = manual();
  const q = queue(2);
  let idles = 0;
  q.onSettled = (_, idle) => idle && idles++;
  q.add(files(6), m.send);
  const id = (name: string) => q.getSummary().rows.find((r) => r.name === name)!.id;
  q.cancel(id("f3")); // waiting: never sent
  q.cancel(id("f0")); // running: makes room for f2
  await tick();
  assert.deepEqual(m.sent, ["f0", "f1", "f2"]);
  q.cancel();
  await tick();
  assert.deepEqual(m.sent, ["f0", "f1", "f2"]); // nothing else started
  const { cancelled, failed, pending } = q.getSummary();
  assert.deepEqual({ cancelled, failed, pending, idles }, { cancelled: 6, failed: 0, pending: 0, idles: 1 });
});

test("clearing keeps what is still uploading", async () => {
  const m = manual();
  const q = queue(1);
  q.add(files(3), m.send);
  m.open.get("f0")!.ok();
  await tick();
  q.clear();
  assert.deepEqual(q.getSummary().rows.map((r) => [r.name, r.state]), [["f1", "uploading"], ["f2", "queued"]]);
});

test("progress reaches the panel, but not once per event", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const m = manual();
  const q = queue();
  q.add(files(1), m.send);
  let calls = 0;
  q.subscribe(() => calls++);
  for (let n = 1; n <= 9; n++) m.open.get("f0")!.progress(n);
  assert.equal(calls, 0);
  t.mock.timers.tick(100);
  assert.deepEqual([calls, q.getSummary().rows[0].sent], [1, 9]);
});

test("slots: the limit holds, in order, and an aborted wait takes none", async () => {
  const slots = new Slots(1);
  const never = new AbortController().signal;
  const gone = new AbortController();
  assert.equal(await slots.acquire(never), true);
  const order: string[] = [];
  const left = slots.acquire(gone.signal).then((ok) => order.push(`left ${ok}`));
  const next = slots.acquire(never).then((ok) => order.push(`next ${ok}`));
  gone.abort();
  await left;
  slots.release();
  await next;
  assert.deepEqual(order, ["left false", "next true"]);
  assert.equal(await slots.acquire(gone.signal), false); // already aborted
  slots.release();
  assert.equal(await slots.acquire(never), true); // the slot is free again
});
