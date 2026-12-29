import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { copyText } from "../src/lib/clipboard.ts";

type Node = { name: string; children: unknown[]; append: (c: unknown) => void };
const node = (name: string): Node => ({ name, children: [], append(c) { this.children.push(c); } });

/** A page where only what is inside the top open dialog, if any, can take the focus. */
function page({ dialogs = [] as Node[], clipboard = undefined as unknown, execCommand = () => true } = {}) {
  const body = node("body");
  const reachable = dialogs.at(-1) ?? body;
  const copied: string[] = [];
  const button = { focused: 0, focus() { this.focused++; doc.activeElement = this; } };
  const doc: any = {
    body,
    activeElement: button,
    querySelectorAll: () => dialogs,
    createElement: () => {
      const el = {
        value: "",
        style: {},
        select() { if (reachable.children.includes(el)) doc.activeElement = el; },
        remove() { for (const p of [body, ...dialogs]) p.children = p.children.filter((c) => c !== el); },
      };
      return el;
    },
    execCommand: () => {
      const ok = execCommand();
      if (ok) copied.push(doc.activeElement.value);
      return ok;
    },
  };
  Object.defineProperty(globalThis, "navigator", { value: { clipboard }, configurable: true });
  (globalThis as any).document = doc;
  return { copied, body, dialogs, button };
}
afterEach(() => delete (globalThis as any).document);

test("the clipboard of the browser is used when there is one", async () => {
  const written: string[] = [];
  const p = page({ clipboard: { writeText: async (t: string) => void written.push(t) } });
  assert.equal(await copyText("secret"), true);
  assert.deepEqual(written, ["secret"]);
  assert.deepEqual(p.copied, []);
});

test("over plain HTTP the text is copied from a field, which leaves no trace", async () => {
  const p = page();
  assert.equal(await copyText("secret"), true);
  assert.deepEqual(p.copied, ["secret"]);
  assert.equal(p.body.children.length, 0);
  assert.equal(p.button.focused, 1, "the focus goes back to the button");
});

test("with dialogs open the field goes inside the top one", async () => {
  const p = page({ dialogs: [node("below"), node("top")] });
  assert.equal(await copyText("secret"), true);
  assert.deepEqual(p.copied, ["secret"]);
  assert.equal(p.dialogs[1].children.length, 0);
});

test("a refused clipboard falls back, and a failure is told", async () => {
  const refuse = { writeText: () => Promise.reject(new Error("denied")) };
  const p = page({ clipboard: refuse });
  assert.equal(await copyText("a"), true);
  assert.deepEqual(p.copied, ["a"]);
  page({ clipboard: refuse, execCommand: () => false });
  assert.equal(await copyText("a"), false);
  page({ execCommand: () => { throw new Error("no"); } });
  assert.equal(await copyText("a"), false);
});
