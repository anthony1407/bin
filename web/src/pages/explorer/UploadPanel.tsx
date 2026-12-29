import { useEffect, useState, useSyncExternalStore } from "react";
import { X } from "lucide-react";
import { bytes, count } from "../../lib/format";
import { cx, IconButton } from "../../components/ui";
import { UploadQueue } from "../../lib/uploadQueue";

const stateLabels = { queued: "Waiting", uploading: "Uploading", done: "Done", error: "Failed", cancelled: "Cancelled" } as const;

// Once every upload has finished the panel closes itself, unless some failed
// or the pointer is over it.
const CLOSE_AFTER_MS = 4000;
const FADE_MS = 300;

export function UploadPanel({ queue }: { queue: UploadQueue<globalThis.File> }) {
  const { total, pending, done, failed, cancelled, rows } = useSyncExternalStore(queue.subscribe, queue.getSummary);
  const [hover, setHover] = useState(false);
  const [leaving, setLeaving] = useState(false);

  useEffect(() => {
    setLeaving(false);
    if (total === 0 || pending > 0 || failed > 0 || hover) return;
    const t = setTimeout(() => setLeaving(true), CLOSE_AFTER_MS);
    return () => clearTimeout(t);
  }, [total, pending, failed, hover]);
  useEffect(() => {
    if (!leaving) return;
    const t = setTimeout(() => queue.clear(), FADE_MS);
    return () => clearTimeout(t);
  }, [leaving, queue]);

  if (total === 0) return null;
  const outcome = [`${count(done)} uploaded`, failed > 0 && `${count(failed)} failed`, cancelled > 0 && `${count(cancelled)} cancelled`].filter(Boolean).join(", ");
  return (
    <div
      onMouseEnter={() => setHover(true)}
      onMouseLeave={() => setHover(false)}
      style={{ transitionDuration: `${FADE_MS}ms` }}
      className={cx(
        "fixed right-4 bottom-4 left-4 z-40 rounded-card border border-line bg-surface shadow-xl transition-all sm:left-auto sm:w-96",
        leaving && "translate-y-2 opacity-0",
      )}
    >
      <div className="flex items-center justify-between gap-3 border-b border-line px-4 py-2.5">
        <div className="text-sm font-medium" role="status">
          {pending > 0 ? `Uploading ${count(total - pending)} of ${count(total)}…` : failed + cancelled > 0 ? "Uploads ended" : "Uploads finished"}
          {(failed > 0 || (pending === 0 && total > 1)) && (
            <div className={cx("text-xs font-normal", failed > 0 ? "text-danger" : "text-muted")}>{pending > 0 ? `${count(failed)} failed so far` : outcome}</div>
          )}
        </div>
        {pending > 0 ? (
          total > 1 && (
            <button className="text-xs text-muted hover:text-danger" onClick={() => queue.cancel()}>
              Cancel all
            </button>
          )
        ) : (
          <IconButton label="Close" onClick={() => queue.clear()} className="size-7">
            <X className="size-4" />
          </IconButton>
        )}
      </div>
      <ul className="max-h-64 divide-y divide-line overflow-y-auto">
        {rows.map((j) => {
          const pct = j.size ? Math.round((j.sent / j.size) * 100) : j.state === "done" ? 100 : 0;
          const open = j.state === "queued" || j.state === "uploading";
          return (
            <li key={j.id} className="px-4 py-2.5">
              <div className="flex items-center justify-between gap-3 text-sm">
                <span className="truncate font-mono text-xs">{j.name}</span>
                {open ? (
                  <button className="text-xs text-muted hover:text-danger" onClick={() => queue.cancel(j.id)}>
                    Cancel
                  </button>
                ) : (
                  <span className={cx("text-xs", j.state === "done" ? "text-ok" : "text-danger")}>{stateLabels[j.state]}</span>
                )}
              </div>
              <div className="mt-1.5 flex items-center gap-2">
                <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-sunken">
                  <div
                    className={cx("h-full transition-all", j.state === "error" || j.state === "cancelled" ? "bg-danger" : j.state === "done" ? "bg-ok" : "bg-accent")}
                    style={{ width: `${pct}%` }}
                  />
                </div>
                <span className="num w-20 text-right text-[11px] text-muted">
                  {j.state === "queued" ? stateLabels.queued : j.state === "uploading" ? `${pct}% of ${bytes(j.size)}` : bytes(j.size)}
                </span>
              </div>
              {j.error && <div className="mt-1 text-xs text-danger">{j.error}</div>}
            </li>
          );
        })}
        {total > rows.length && <li className="px-4 py-2.5 text-xs text-muted">and {count(total - rows.length)} more</li>}
      </ul>
    </div>
  );
}
