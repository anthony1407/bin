import assert from "node:assert/strict";
import { test } from "node:test";
import { categories, extOf, kindOf, objectFilter } from "../src/lib/fileKinds.ts";
import { localPath } from "../src/lib/localPath.ts";
import { quotaBytes } from "../src/lib/quota.ts";

test("after signing in, only pages of the panel open", () => {
  for (const ok of ["/buckets/photos?prefix=a%20b%2F#x", "/settings", "/buckets/a?next=//evil.example"]) assert.equal(localPath(ok), ok);
  const bad = [null, "", "settings", "//evil.example", "/\\evil.example", "/\t/evil.example", "/\n/evil.example", "/x/..//evil.example", "/.//evil.example", "https://evil.example", "javascript:alert(1)"];
  for (const next of bad) assert.equal(localPath(next), "/buckets", JSON.stringify(next));
});

test("a file's kind comes from its name's extension", () => {
  assert.equal(extOf("dir.v2/readme"), "");
  assert.equal(extOf("a/.env"), "env");
  assert.equal(extOf("A.TAR.GZ"), "gz");
  assert.equal(kindOf("pdf"), "other"); // a file called "pdf" has no extension
  assert.equal(kindOf("dir.jpg/readme"), "other");
  assert.equal(kindOf("a.JPG"), "image");
  assert.equal(kindOf("noext", "image/png"), "image");
  assert.equal(kindOf("noext", "application/pdf"), "pdf");
  assert.equal(kindOf("noext", "text/plain"), "text");
  assert.equal(kindOf("main.go", "text/plain"), "code");
});

test("each filter asks the server for what its files are", () => {
  for (const id of ["image", "pdf", "video", "code", "archive"] as const) {
    const { ext } = objectFilter(id);
    assert.ok(ext!.length > 0 && ext!.every((e) => kindOf(`x.${e}`) === id), id);
  }
  assert.deepEqual(objectFilter("large"), { minSize: 104857601 });
  assert.deepEqual(objectFilter("today", Date.UTC(2026, 0, 2, 12)), { since: "2026-01-01T12:00:00.000Z" });
});

test("analytics adds up every extension once", () => {
  const got = categories({
    jpg: { objects: 1, size: 10 },
    png: { objects: 2, size: 20 },
    mp3: { objects: 1, size: 5 },
    pdf: { objects: 1, size: 7 },
    constructor: { objects: 1, size: 1 },
    "": { objects: 3, size: 4 },
  });
  assert.deepEqual(got, [
    { label: "Images", objects: 3, size: 30 },
    { label: "Video & Audio", objects: 1, size: 5 },
    { label: "Documents", objects: 1, size: 7 },
    { label: "Code & Data", objects: 0, size: 0 },
    { label: "Archives", objects: 0, size: 0 },
    { label: "Other", objects: 4, size: 5 },
  ]);
});

test("a quota is a whole number of bytes, or an error", () => {
  assert.equal(quotaBytes("1", "TiB"), 1024 ** 4);
  assert.equal(quotaBytes("0.3", "GiB"), 322122547);
  for (const bad of ["", " ", "0", "-1", "x", "1e30", "0.0000000001"]) assert.equal(quotaBytes(bad, "GiB"), null, bad);
});
