// Reading and writing text objects in the panel's editor without changing
// anything the user did not edit.

/** Text and code files are shown up to this size; larger ones are cut and cannot be edited. */
export const MAX_TEXT_BYTES = 512 * 1024;

const BOM = "\uFEFF";

export interface TextFile {
  text: string;
  /** Whether the file starts with a UTF-8 byte order mark; `text` leaves it out. */
  bom: boolean;
  /** Why the file cannot be edited: saving `text` would not give back the same file. "" when it can. */
  locked: string;
}

/** The size of the whole object, from the answer to a ranged request; null when it does not say. */
export function totalSize(status: number, contentRange: string | null, received: number): number | null {
  if (status !== 206) return received;
  const m = /^bytes \d+-\d+\/(\d+)$/.exec(contentRange ?? "");
  return m ? Number(m[1]) : null;
}

/** Decodes the first bytes of an object of `total` bytes. */
export function readText(data: Uint8Array, total: number | null): TextFile {
  const whole = data.length === total;
  let text: string;
  let utf8 = true;
  try {
    // While streaming, a character cut at the end of a partial file is not an error.
    text = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(data, { stream: !whole });
  } catch {
    utf8 = false;
    text = new TextDecoder("utf-8", { ignoreBOM: true }).decode(data);
  }
  const bom = text.startsWith(BOM);
  return {
    text: bom ? text.slice(1) : text,
    bom,
    locked: !whole
      ? `Only the first ${MAX_TEXT_BYTES / 1024} KB are shown, so this file cannot be edited here. Download it to see or change all of it.`
      : !utf8
        ? "This file is not UTF-8 text, so saving it from here would damage it. Download it to change it."
        : "",
  };
}

/** The bytes to store for an edited file. */
export function writeText(text: string, bom: boolean): Uint8Array<ArrayBuffer> {
  return new TextEncoder().encode((bom ? BOM : "") + text);
}
