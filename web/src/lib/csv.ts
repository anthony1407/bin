/** One CSV field. Text that a spreadsheet would run as a formula is marked as text. */
export function csvField(v: string | number | undefined): string {
  let s = String(v ?? "");
  // Object names and access keys come from whoever sent the request.
  if (typeof v === "string" && /^\s*[=+\-@\t\r]/.test(s)) s = "'" + s;
  return /[",\r\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
}

export function csvLines<T>(rows: T[], columns: (keyof T)[]): string {
  return rows.map((r) => columns.map((c) => csvField(r[c] as string | number | undefined)).join(",") + "\n").join("");
}
