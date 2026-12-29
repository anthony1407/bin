/**
 * Copies text, and tells whether it did. Browsers offer navigator.clipboard
 * over HTTPS and on localhost only; over plain HTTP, the usual way to reach a
 * server in the local network, the text is copied from a field of the page.
 */
export async function copyText(text: string): Promise<boolean> {
  if (navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // Refused, for example by the browser's settings: try the other way.
    }
  }
  return copyFromField(text);
}

function copyFromField(text: string): boolean {
  const before = document.activeElement as HTMLElement | null;
  const field = document.createElement("textarea");
  field.value = text;
  field.readOnly = true; // no on-screen keyboard
  field.style.position = "fixed";
  field.style.opacity = "0";
  // An open dialog makes the rest of the page inert: a field outside the top
  // one cannot be selected, and nothing would be copied.
  const dialogs = document.querySelectorAll("dialog[open]");
  (dialogs[dialogs.length - 1] ?? document.body).append(field);
  try {
    field.select();
    return document.activeElement === field && document.execCommand("copy");
  } catch {
    return false;
  } finally {
    field.remove();
    before?.focus?.({ preventScroll: true });
  }
}
