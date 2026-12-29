import assert from "node:assert/strict";
import { test } from "node:test";
import { stillPublic, withPublic } from "../src/lib/publicAccess.ts";

const exact = (prefix: string) => ({ prefix, access: "readonly" as const, exact: true });

test("several items open and close together", () => {
  const open = withPublic({ mode: "private" }, ["a.txt", "b.txt", "dir/"], true);
  assert.deepEqual(open, { mode: "custom", rules: [exact("a.txt"), exact("b.txt"), { prefix: "dir/", access: "readonly" }] });
  assert.deepEqual(withPublic(open, ["a.txt", "dir/"], false), { mode: "custom", rules: [exact("b.txt")] });
  assert.deepEqual(withPublic(open, ["a.txt", "b.txt", "dir/"], false), { mode: "private" });
});

test("anonymous uploads stay when reading is closed", () => {
  const rules = [{ prefix: "in/", access: "readwrite" as const }, exact("a")];
  assert.deepEqual(withPublic({ mode: "custom", rules }, ["in/", "a"], false), { mode: "custom", rules: [{ prefix: "in/", access: "writeonly" }] });
});

test("an item in a public folder is reported as still public", () => {
  const policy = withPublic({ mode: "custom", rules: [{ prefix: "dir/", access: "readonly" }, exact("a")] }, ["a", "dir/x"], false);
  assert.deepEqual(stillPublic(policy, ["a", "dir/x"]), [{ key: "dir/x", reason: { kind: "folder", prefix: "dir/" } }]);
  assert.equal(stillPublic({ mode: "public" }, ["a"]).length, 1);
});
