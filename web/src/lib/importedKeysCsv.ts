import type { ImportedKey } from "../api";
import { csvField } from "./csv.ts";

/** The access keys an import created, with their new secrets, to save as a file. */
export function importedKeysCsv(keys: ImportedKey[]): string {
  const rows = keys.map((k) =>
    [
      csvField(k.accessKey), // names come from the remote server
      // Made by bin, and never marked as text: a secret with something added does not work.
      `"${k.secretKey.replaceAll('"', '""')}"`,
      k.kind,
      csvField(k.parent),
      String(k.enabled),
      csvField(k.groups.join(" ")),
    ].join(","),
  );
  return ["access_key,secret_key,kind,user,enabled,groups", ...rows].join("\n") + "\n";
}
