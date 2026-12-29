import assert from "node:assert/strict";
import { test } from "node:test";
import { MAX_TEXT_BYTES, readText, totalSize, writeText } from "../src/lib/textFile.ts";

const utf8 = (s: string) => new TextEncoder().encode(s);

test("a whole UTF-8 file comes back byte for byte", () => {
  for (const s of ["", "hello\n", "año, 日本語, 👋", "\uFEFFwith a BOM\r\n"]) {
    const f = readText(utf8(s), utf8(s).length);
    assert.equal(f.locked, "");
    assert.deepEqual(writeText(f.text, f.bom), utf8(s));
  }
  assert.equal(readText(utf8("\uFEFFx"), 4).text, "x");
});

test("a file longer than what was read cannot be edited", () => {
  const f = readText(utf8("first part"), 5000);
  assert.equal(f.text, "first part");
  assert.match(f.locked, /first 512 KB/);
  // Nor one whose size the server did not tell.
  assert.notEqual(readText(utf8("x"), null).locked, "");
});

test("a character cut at the end of a partial file is not shown as damage", () => {
  const f = readText(utf8("año").slice(0, 2), 4);
  assert.equal(f.text, "a");
  assert.match(f.locked, /first 512 KB/);
});

test("a file that is not UTF-8 is shown but cannot be edited", () => {
  const f = readText(new Uint8Array([0x61, 0xf1, 0x6f]), 3); // "año" in Latin-1
  assert.equal(f.text, "a\uFFFDo");
  assert.match(f.locked, /not UTF-8/);
});

test("the size of the whole file", () => {
  assert.equal(totalSize(200, null, 7), 7);
  assert.equal(totalSize(206, `bytes 0-${MAX_TEXT_BYTES - 1}/921600`, MAX_TEXT_BYTES), 921600);
  assert.equal(totalSize(206, "bytes 0-1/*", 2), null);
  assert.equal(totalSize(206, null, 2), null);
});
