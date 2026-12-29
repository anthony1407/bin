import assert from "node:assert/strict";
import { test } from "node:test";
import type { AuditEntry } from "../src/api";
import { auditCsv } from "../src/lib/auditExport.ts";
import { csvField } from "../src/lib/csv.ts";
import { importedKeysCsv } from "../src/lib/importedKeysCsv.ts";
import { LogFeed, type LogPage } from "../src/lib/logFeed.ts";
import { measureSpeed } from "../src/lib/speed.ts";

const entry = (id: number, more: Partial<AuditEntry> = {}) => ({ id, at: "2026-01-01T00:00:00Z", source: "s3", actor: "a", action: "PutObject", status: 200, ...more }) as AuditEntry;
const never = () => new AbortController().signal;

test("the audit export goes through every page", async () => {
  const asked: (number | undefined)[] = [];
  const progress: number[] = [];
  const log = [9, 8, 7, 6, 5].map((id) => entry(id, { resource: `file${id}` }));
  const out = await auditCsv(async (before) => {
    asked.push(before);
    const entries = log.filter((e) => before === undefined || e.id < before).slice(0, 2);
    return { entries, nextBefore: entries.at(-1)!.id > 5 ? entries.at(-1)!.id : undefined };
  }, never(), (n) => progress.push(n));
  assert.deepEqual(asked, [undefined, 8, 6]);
  assert.deepEqual(progress, [2, 4, 5]);
  assert.equal(out!.rows, 5);
  const lines = out!.parts.join("").trimEnd().split("\n");
  assert.equal(lines[0], "at,source,actor,action,bucket,resource,size,status,error,remote,requestId");
  assert.deepEqual(lines.slice(1).map((l) => l.split(",")[5]), ["file9", "file8", "file7", "file6", "file5"]);
});

test("a cancelled export gives nothing, and a failed page is not hidden", async () => {
  const abort = new AbortController();
  const out = await auditCsv(async () => (abort.abort(), { entries: [entry(1)], nextBefore: 1 }), abort.signal, () => {});
  assert.equal(out, undefined);
  await assert.rejects(auditCsv(() => Promise.reject(new Error("down")), never(), () => {}), { message: "down" });
});

test("CSV fields: quoting, and names that look like formulas", () => {
  assert.equal(csvField('a"b,c'), '"a""b,c"');
  assert.equal(csvField("a\rb"), '"a\rb"');
  assert.equal(csvField(undefined), "");
  assert.equal(csvField(-5), "-5", "a number is not text");
  assert.equal(csvField('=HYPERLINK("http://x")'), `"'=HYPERLINK(""http://x"")"`);
  for (const s of ["+1", "-1", "@SUM(A1)", " =1", "\t=1"]) assert.equal(csvField(s)[0], "'", JSON.stringify(s));
  assert.equal(csvField("folder/=a"), "folder/=a");
});

test("imported keys: remote names cannot be formulas, and secrets are saved as they are", () => {
  const csv = importedKeysCsv([
    { accessKey: "ana", secretKey: "+abc/=", kind: "user", enabled: true, groups: ["a", "b"] },
    { accessKey: "=1+1", secretKey: "s", kind: "accessKey", parent: "@SUM(A1)", enabled: false, groups: ["-1,2"] },
  ]);
  assert.deepEqual(csv.split("\n"), [
    "access_key,secret_key,kind,user,enabled,groups",
    'ana,"+abc/=",user,,true,a b',
    `'=1+1,"s",accessKey,'@SUM(A1),false,"'-1,2"`,
    "",
  ]);
});

/** A server whose log can be restarted. */
function server() {
  const s = { started: "t1", lines: [] as string[], asked: [] as number[], gate: Promise.resolve() };
  const fetchPage = async (after: number): Promise<LogPage> => {
    s.asked.push(after);
    await s.gate;
    return {
      entries: s.lines.map((message, i) => ({ seq: i + 1, time: "", level: "INFO", message })).filter((e) => e.seq > after),
      latest: s.lines.length,
      started: s.started,
    };
  };
  return { s, feed: new LogFeed(fetchPage) };
}

test("the log goes on after the server restarts", async () => {
  for (const linesAfter of [["new 1"], ["new 1", "new 2", "new 3", "new 4"]]) {
    const { s, feed } = server();
    s.lines = ["old 1", "old 2", "old 3"];
    const first = await feed.poll();
    assert.deepEqual(first.map((l) => l.message), s.lines);
    assert.equal(first.some((l) => l.restarted), false);
    assert.deepEqual(await feed.poll(), []);

    // With fewer lines than before, or already with more.
    s.started = "t2";
    s.lines = [...linesAfter];
    const after = await feed.poll();
    assert.deepEqual(after.map((l) => l.message), linesAfter);
    assert.deepEqual(after.map((l) => !!l.restarted), linesAfter.map((_, i) => i === 0));
    assert.equal(new Set([...first, ...after].map((l) => l.id)).size, first.length + after.length, "ids do not repeat");
    s.lines.push("later");
    assert.deepEqual((await feed.poll()).map((l) => l.message), ["later"]);
  }
});

test("a slow answer does not bring the same lines twice", async () => {
  const { s, feed } = server();
  s.lines = ["one"];
  let open = () => {};
  s.gate = new Promise((r) => (open = r));
  const slow = feed.poll();
  assert.deepEqual(await feed.poll(), []);
  open();
  assert.equal((await slow).length, 1);
  assert.deepEqual(s.asked, [0]);
});

test("a page that is full goes on from its last line", async () => {
  const asked: number[] = [];
  const feed = new LogFeed(async (after) => {
    asked.push(after);
    return { entries: [{ seq: after + 1, time: "", level: "INFO", message: "x" }], latest: 100, started: "t" };
  });
  await feed.poll();
  await feed.poll();
  await feed.poll();
  assert.deepEqual(asked, [0, 1, 2]);
});

test("a failed poll can be repeated", async () => {
  let fail = true;
  const feed = new LogFeed(async () => {
    if (fail) throw new Error("down");
    return { entries: [], latest: 0, started: "t" };
  });
  await assert.rejects(feed.poll());
  fail = false;
  assert.deepEqual(await feed.poll(), []);
});

test("the benchmark reports what it measures", async () => {
  let clock = 0;
  const take = (ms: number) => async () => void (clock += ms);
  const pings = [80, 4, 2, 9, 3, 2]; // the first one opens the connection
  const r = await measureSpeed(
    { ping: async () => take(pings.shift()!)(), download: async (n) => (await take(50)(), n), upload: take(200) },
    5,
    () => clock,
  );
  assert.deepEqual(r, { latencyMs: 3, downloadMBps: 100, uploadMBps: 25, sizeMB: 5 });
  await assert.rejects(measureSpeed({ ping: async () => {}, download: async () => 10, upload: async () => {} }, 1), /ended before/);
});
