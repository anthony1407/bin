import { useCallback, useEffect, useState } from "react";
import { History, Undo2 } from "lucide-react";
import { api, type ObjectInfo } from "../../api";
import { baseName, count, dateTime, relative } from "../../lib/format";
import { Button, errorText, Spinner, useToast } from "../../components/ui";

/** Versioned buckets: objects of a folder whose latest version is a delete marker. */
export function DeletedFiles({
  bucket,
  prefix,
  canWrite,
  refresh,
  onOpen,
  onRestored,
  onClose,
}: {
  bucket: string;
  prefix: string;
  canWrite: boolean;
  /** Changes when they must be read again. */
  refresh: number;
  onOpen: (key: string) => void;
  onRestored: () => void;
  onClose: () => void;
}) {
  const [deletedObjects, setDeletedObjects] = useState<ObjectInfo[] | null>(null);
  const [undeleting, setUndeleting] = useState<string | null>(null);
  const toast = useToast();

  const loadDeleted = useCallback(() => {
    setDeletedObjects(null);
    api
      .objects(bucket, { prefix, deleted: true, limit: 500 })
      .then((page) => setDeletedObjects(page.objects))
      .catch((e) => toast("error", errorText(e)));
  }, [bucket, prefix, toast]);
  useEffect(loadDeleted, [loadDeleted, refresh]);

  /** Brings a deleted object back by removing the delete marker that hides it. */
  async function undelete(o: ObjectInfo) {
    if (!o.versionId) return;
    setUndeleting(o.key);
    try {
      await api.deleteVersion(bucket, o.key, o.versionId);
      toast("ok", `${baseName(o.key)} restored.`);
      setDeletedObjects((cur) => cur?.filter((x) => x.key !== o.key) ?? null);
      onRestored();
    } catch (e) {
      toast("error", errorText(e));
    } finally {
      setUndeleting(null);
    }
  }

  return (
    <div className="mb-4 space-y-3 rounded-card border border-line bg-sunken/30 p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2 text-sm font-semibold">
          <History className="size-4 text-faint" />
          Deleted files in <span className="font-mono">{prefix || bucket}</span>
          {deletedObjects && <span className="font-normal text-muted">({count(deletedObjects.length)})</span>}
        </div>
        <Button onClick={onClose}>Close</Button>
      </div>
      <p className="text-xs text-muted">Their versions are kept. Restore brings back the last version before the delete.</p>
      {!deletedObjects ? (
        <Spinner className="mx-auto my-4" />
      ) : deletedObjects.length === 0 ? (
        <div className="py-3 text-center text-sm text-muted">No deleted files in this folder.</div>
      ) : (
        <div className="max-h-60 divide-y divide-line overflow-y-auto rounded-md border border-line text-xs">
          {deletedObjects.map((o) => (
            <div key={o.key} className="flex items-center justify-between gap-2 px-3 py-2 hover:bg-sunken/40">
              <button
                type="button"
                onClick={() => onOpen(o.key)}
                className="min-w-0 truncate text-left font-mono hover:underline"
                title="Show versions"
              >
                {o.key.slice(prefix.length)}
              </button>
              <div className="flex shrink-0 items-center gap-3">
                <span className="text-muted" title={dateTime(o.lastModified)}>
                  deleted {relative(o.lastModified)}
                </span>
                {canWrite && (
                  <button
                    type="button"
                    disabled={undeleting !== null}
                    onClick={() => undelete(o)}
                    className="flex items-center gap-1 font-medium text-accent hover:underline"
                  >
                    <Undo2 className="size-3" /> {undeleting === o.key ? "Restoring…" : "Restore"}
                  </button>
                )}
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
