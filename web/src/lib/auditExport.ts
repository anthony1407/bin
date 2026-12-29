import type { AuditEntry } from "../api";
import { csvLines } from "./csv.ts";

const COLUMNS: (keyof AuditEntry)[] = ["at", "source", "actor", "action", "bucket", "resource", "size", "status", "error", "remote", "requestId"];

type Page = { entries: AuditEntry[]; nextBefore?: number };

/**
 * The whole log as CSV, in pieces, newest first: every page of it, not just
 * what the screen has loaded. Undefined when `signal` aborts first.
 */
export async function auditCsv(fetchPage: (before?: number) => Promise<Page>, signal: AbortSignal, onProgress: (rows: number) => void): Promise<{ rows: number; parts: string[] } | undefined> {
  const parts = [COLUMNS.join(",") + "\n"];
  let rows = 0;
  let before: number | undefined;
  do {
    const page = await fetchPage(before);
    if (signal.aborted) return undefined;
    parts.push(csvLines(page.entries, COLUMNS));
    rows += page.entries.length;
    before = page.nextBefore;
    onProgress(rows);
  } while (before !== undefined);
  return { rows, parts };
}
