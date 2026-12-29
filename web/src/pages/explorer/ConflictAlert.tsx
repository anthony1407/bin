import type { TransferConflict } from "../../api";
import { count } from "../../lib/format";

/** Lists the files an upload, a transfer or a restore would replace; `total` when it is known exactly. */
export function ConflictAlert({ conflict, total, where, bucket }: { conflict: Pick<TransferConflict, "conflicts" | "more">; total?: number; where: string; bucket: string }) {
  const n = total ?? conflict.conflicts.length;
  return (
    <div role="alert" className="rounded-md border border-danger/30 bg-danger-soft p-3 text-xs">
      <p className="font-semibold text-danger">
        {conflict.more && total === undefined ? "More than " : ""}
        {count(n)} file{n === 1 ? "" : "s"} already exist{n === 1 ? "s" : ""} {where} and will be replaced.
      </p>
      <ul className="mt-2 max-h-32 space-y-0.5 overflow-y-auto font-mono text-ink">
        {conflict.conflicts.map((k) => (
          <li key={k} className="break-all">
            {k}
          </li>
        ))}
        {n > conflict.conflicts.length && <li className="text-muted">and {count(n - conflict.conflicts.length)} more</li>}
      </ul>
      <p className="mt-2 text-muted">Replaced files do not go to the Trash. They can only be recovered if {bucket} has versioning on.</p>
    </div>
  );
}
