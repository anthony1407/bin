/**
 * Shows a dialog with the cursor in the field that asked for it. React focuses
 * an `autoFocus` field when it is added, while the dialog is still hidden, and
 * showing the dialog then focuses its first button. Input marks such a field.
 */
export function showDialog(d: HTMLDialogElement) {
  d.showModal();
  d.querySelector<HTMLElement>("[data-autofocus]")?.focus();
}
