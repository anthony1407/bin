import assert from "node:assert/strict";
import { test } from "node:test";
import { sendParts } from "../src/lib/parts.ts";
import { isPassing, retry } from "../src/lib/retry.ts";
import { Unsaved } from "../src/lib/unsaved.ts";
import { planUpload } from "../src/lib/uploadConflicts.ts";

const never = () => new AbortController().signal;
const worthRetrying = (e: unknown) => (e as Error).message === "network";

test("a part that fails for a passing reason is sent again", async () => {
  let tries = 0;
  const value = await retry(async () => {
    if (++tries < 3) throw new Error("network");
    return "etag";
  }, { worthRetrying, signal: never(), delays: [1, 1, 1] });
  assert.equal(value, "etag");
  assert.equal(tries, 3);
});

test("retrying ends, and does not start for a refusal", async () => {
  for (const [message, want] of [["network", 3], ["quota", 1]] as const) {
    let tries = 0;
    await assert.rejects(retry(async () => { tries++; throw new Error(message); }, { worthRetrying, signal: never(), delays: [1, 1] }), { message });
    assert.equal(tries, want, message);
  }
});

test("cancelling ends the wait at once", async () => {
  const abort = new AbortController();
  let tries = 0;
  const p = retry(async () => { tries++; throw new Error("network"); }, { worthRetrying, signal: abort.signal, delays: [60_000] });
  setTimeout(() => abort.abort(), 5);
  await assert.rejects(p);
  assert.equal(tries, 1);

  // Cancelled while it was being sent: there is nothing to wait for either.
  const stop = new AbortController();
  const fails = async () => { stop.abort(); throw new Error("network"); };
  const late = setTimeout(() => assert.fail("still waiting"), 1000);
  await assert.rejects(retry(fails, { worthRetrying, signal: stop.signal, delays: [60_000] }));
  clearTimeout(late);
});

test("what is worth retrying", () => {
  for (const s of [0, 408, 429, 500, 502, 503, 504]) assert.equal(isPassing(s), true, String(s));
  for (const s of [400, 401, 403, 404, 412, 507]) assert.equal(isPassing(s), false, String(s));
});

test("parts go a few at a time, every one once", async () => {
  const sent: number[] = [];
  let running = 0;
  let peak = 0;
  await sendParts(10, 4, never(), async (i) => {
    peak = Math.max(peak, ++running);
    await new Promise((r) => setTimeout(r, 1));
    running--;
    sent.push(i);
  });
  assert.deepEqual(sent.sort((a, b) => a - b), [0, 1, 2, 3, 4, 5, 6, 7, 8, 9]);
  assert.equal(peak, 4);
});

test("the first failed part stops the others and is the one reported", async () => {
  const started: number[] = [];
  await assert.rejects(
    sendParts(100, 3, never(), (i, signal) => {
      started.push(i);
      if (i === 1) return Promise.reject(new Error("part 2 failed"));
      return new Promise((_, reject) => signal.addEventListener("abort", () => reject(new Error("stopped"))));
    }),
    { message: "part 2 failed" },
  );
  assert.deepEqual(started, [0, 1, 2]);
});

test("cancelling the upload stops its parts", async () => {
  const abort = new AbortController();
  const p = sendParts(5, 2, abort.signal, (_, signal) => new Promise((_, reject) => signal.addEventListener("abort", () => reject(new Error("stopped")))));
  abort.abort();
  await assert.rejects(p, { message: "stopped" });
  let sent = 0;
  await sendParts(5, 2, abort.signal, async () => void sent++);
  assert.equal(sent, 0, "already cancelled");
});

test("chosen files are split into new ones and ones that would replace", async () => {
  const asked: number[] = [];
  const files = Array.from({ length: 1200 }, (_, i) => ({ name: `f${i}` }));
  const plan = await planUpload(files, "docs/", async (keys) => {
    asked.push(keys.length);
    return keys.filter((k) => k === "docs/f3" || k === "docs/f1100");
  });
  assert.deepEqual(plan.taken.map((f) => f.name), ["f3", "f1100"]);
  assert.equal(plan.fresh.length, 1198);
  assert.deepEqual(asked, [500, 500, 200]);
});

test("leaving asks only while something would be lost", () => {
  const u = new Unsaved();
  assert.deepEqual(u.list(), []);
  u.set("a", "edits");
  u.set("b", "uploads");
  u.set("c", "edits");
  assert.deepEqual(u.list(), ["edits", "uploads"]);
  u.set("a");
  u.set("c");
  u.set("b");
  assert.deepEqual(u.list(), []);
});
