import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { isShortcut } from "../src/lib/shortcuts.ts";

const key = (within: string | null, more = {}) =>
  ({ target: { closest: (sel: string) => (within && sel.split(", ").includes(within) ? {} : null) }, ctrlKey: false, metaKey: false, altKey: false, defaultPrevented: false, repeat: false, ...more }) as any;
const page = (dialog: boolean) => ((globalThis as any).document = { querySelector: () => (dialog ? {} : null) });
afterEach(() => delete (globalThis as any).document);

test("a shortcut answers on the page, not where the user types or chooses", () => {
  page(false);
  assert.equal(isShortcut(key(null)), true);
  assert.equal(isShortcut({ ...key(null), target: {} }), true, "a target that is not an element");
  for (const at of ["input", "textarea", "select", ".monaco-editor", "[role='textbox']", "[role='listbox']"]) assert.equal(isShortcut(key(at)), false, at);
});

test("nor with a modifier, held down, already handled, or behind a dialog", () => {
  page(false);
  for (const more of [{ ctrlKey: true }, { metaKey: true }, { altKey: true }, { defaultPrevented: true }, { repeat: true }]) assert.equal(isShortcut(key(null, more)), false, JSON.stringify(more));
  page(true);
  assert.equal(isShortcut(key(null)), false);
});
