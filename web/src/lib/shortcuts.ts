// Places where a key means something else: fields, the code editor (whose
// focus is not in a textarea), open lists, and anything that opts out.
const KEYBOARD_USERS = "input, textarea, select, [contenteditable]:not([contenteditable='false']), .monaco-editor, [role='textbox'], [role='combobox'], [role='listbox'], [role='menu']";

/** Whether a page-wide shortcut may answer this key press. */
export function isShortcut(e: Pick<KeyboardEvent, "target" | "ctrlKey" | "metaKey" | "altKey" | "defaultPrevented" | "repeat">): boolean {
  if (e.defaultPrevented || e.repeat || e.ctrlKey || e.metaKey || e.altKey) return false;
  const at = e.target as Element | null;
  if (typeof at?.closest === "function" && at.closest(KEYBOARD_USERS)) return false;
  // What is behind an open dialog is out of reach, for the keyboard too.
  return !document.querySelector("dialog[open], [aria-modal='true']");
}
