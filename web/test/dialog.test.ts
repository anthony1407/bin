import assert from "node:assert/strict";
import { test } from "node:test";
import { showDialog } from "../src/lib/dialog.ts";

test("a dialog opens with the cursor in the field that asked for it", () => {
  // Focusing does nothing while the dialog is hidden, and showing it moves the focus to its first button.
  let open = false;
  let focused = "";
  const dialog = (field: boolean) =>
    ({
      showModal: () => ((open = true), (focused = "close button")),
      querySelector: (sel: string) => (field && sel === "[data-autofocus]" ? { focus: () => open && (focused = "field") } : null),
    }) as unknown as HTMLDialogElement;
  showDialog(dialog(true));
  assert.equal(focused, "field");
  showDialog(dialog(false));
  assert.equal(focused, "close button");
});
