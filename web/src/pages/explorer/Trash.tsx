import { useState } from "react";
import { Archive, Trash2, Undo2 } from "lucide-react";
import { api, ApiError, type Bucket, type TransferConflict } from "../../api";
import { useIsAdmin } from "../../auth";
import { count } from "../../lib/format";
import { Button, errorText, Modal, useToast } from "../../components/ui";
import { ConflictAlert } from "./ConflictAlert";
import { TRASH } from "./shared";

export function TrashBanner({
  bucket,
  meta,
  onMeta,
  onClose,
  onEmpty,
}: {
  bucket: string;
  meta: Bucket | null;
  onMeta: (b: Bucket) => void;
  onClose: () => void;
  /** Omitted when there is nothing to empty, or it may not be. */
  onEmpty?: () => void;
}) {
  const isAdmin = useIsAdmin();
  const toast = useToast();

  async function setTrashRetention(days: number) {
    try {
      onMeta(await api.setTrashRetention(bucket, days));
      toast("ok", days === 0 ? "Deleted files are kept until the trash is emptied." : `Deleted files are removed after ${days} days in the trash.`);
    } catch (e) {
      toast("error", errorText(e));
    }
  }

  return (
    <div className="mb-3 flex flex-wrap items-center justify-between gap-3 rounded-md border border-amber-500/30 bg-amber-500/5 px-4 py-2.5">
      <div className="flex items-center gap-2 text-sm">
        <Archive className="size-4 shrink-0 text-amber-400" />
        <span>
          <strong className="font-semibold text-ink">Trash.</strong>{" "}
          <span className="text-muted">Deleted files keep their folders. Select items to restore them or delete them for good.</span>
        </span>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {isAdmin && (
          <label className="flex items-center gap-2 text-xs text-muted">
            Keep deleted files
            <select
              value={meta?.trashDays ?? 0}
              onChange={(e) => setTrashRetention(Number(e.target.value))}
              className="h-9 rounded-md border border-line-strong bg-surface px-2 text-sm text-ink"
            >
              {[...new Set([0, 7, 30, 90, 365, meta?.trashDays ?? 0])].sort((a, b) => (a || 1e9) - (b || 1e9)).map((d) => (
                <option key={d} value={d}>{d === 0 ? "until emptied" : `${d} days`}</option>
              ))}
            </select>
          </label>
        )}
        <Button onClick={onClose}>Close</Button>
        {onEmpty && (
          <Button variant="danger" icon={<Trash2 className="size-4" />} onClick={onEmpty}>
            Empty Trash
          </Button>
        )}
      </div>
    </div>
  );
}

/**
 * Deleting and restoring the selection, and emptying the trash. The trash is
 * browsed like any folder: deleted files keep their path under .trash/, and
 * the server moves them in and out.
 */
export function useTrash({
  bucket,
  trashDays,
  trashView,
  selected,
  clearSelection,
  goTo,
  load,
}: {
  bucket: string;
  /** Days deleted files are kept; 0: until the trash is emptied. */
  trashDays: number;
  trashView: boolean;
  selected: Set<string>;
  clearSelection: () => void;
  goTo: (prefix: string) => void;
  load: () => void;
}) {
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [deletingSelected, setDeletingSelected] = useState(false);
  const [restoring, setRestoring] = useState(false);
  // Files that restoring the selection would replace, once the server found them.
  const [restoreConflict, setRestoreConflict] = useState<TransferConflict | null>(null);
  const [confirmEmptyTrash, setConfirmEmptyTrash] = useState(false);
  const [emptyingTrash, setEmptyingTrash] = useState(false);
  const toast = useToast();

  // Once the trash holds nothing, remove it too (with any folder markers left
  // inside) and leave it, rather than staying in an empty folder.
  async function leaveTrashIfEmpty(): Promise<boolean> {
    const left = await api.objects(bucket, { prefix: TRASH, delimiter: "", limit: 1000 });
    // A partial listing proves nothing: files may follow the folder markers.
    if (left.truncated || left.objects.some((o) => !o.key.endsWith("/"))) return false;
    await api.deleteObjects(bucket, [], [TRASH]);
    goTo("");
    return true;
  }
  async function softDeleteSelected() {
    setDeletingSelected(true);
    try {
      // Folders go to the trash too, with everything inside. What is already
      // in the trash is deleted for good: moving it again would nest it
      // under .trash/.trash/.
      const inTrash = (k: string) => k.startsWith(TRASH);
      const items = [...selected];
      const files = items.filter((k) => !k.endsWith("/"));
      const folders = items.filter((k) => k.endsWith("/"));
      const goneFiles = files.filter(inTrash);
      const goneFolders = folders.filter(inTrash);
      if (goneFiles.length + goneFolders.length > 0) await api.deleteObjects(bucket, goneFiles, goneFolders);
      const toTrash = items.length - goneFiles.length - goneFolders.length;
      if (toTrash > 0) {
        await api.trashObjects(bucket, files.filter((k) => !inTrash(k)), folders.filter((k) => !inTrash(k)));
      }
      setConfirmDelete(false);
      clearSelection();
      if (trashView && (await leaveTrashIfEmpty())) {
        toast("ok", "Trash emptied.");
        return;
      }
      toast("ok", toTrash > 0
        ? `Moved ${count(toTrash)} item${toTrash === 1 ? "" : "s"} to trash.`
        : `Permanently deleted ${count(items.length)} item${items.length === 1 ? "" : "s"}.`);
      load();
    } catch (e) {
      toast("error", errorText(e));
    } finally {
      setDeletingSelected(false);
    }
  }
  // Restores the selected files, and everything inside the selected folders,
  // to where they were deleted from.
  async function restoreSelected(replace = false) {
    setRestoring(true);
    try {
      const items = [...selected];
      await api.restoreObjects(bucket, items.filter((k) => !k.endsWith("/")), items.filter((k) => k.endsWith("/")), replace);
      setRestoreConflict(null);
      clearSelection();
      toast("ok", `Restored ${count(items.length)} item${items.length === 1 ? "" : "s"}.`);
      if (!(await leaveTrashIfEmpty())) load();
    } catch (e) {
      if (e instanceof ApiError && e.code === "target_exists") {
        setRestoreConflict(e.data as unknown as TransferConflict); // ask first
        return;
      }
      setRestoreConflict(null);
      toast("error", errorText(e));
    } finally {
      setRestoring(false);
    }
  }
  async function emptyTrash() {
    setEmptyingTrash(true);
    try {
      await api.deleteObjects(bucket, [], [TRASH]);
      setConfirmEmptyTrash(false);
      toast("ok", "Trash emptied.");
      goTo("");
    } catch (e) {
      toast("error", errorText(e));
    } finally {
      setEmptyingTrash(false);
    }
  }

  const dialogs = (
    <>
      <Modal
        open={confirmDelete}
        onClose={() => !deletingSelected && setConfirmDelete(false)}
        title="Delete objects"
        footer={
          <>
            <Button disabled={deletingSelected} onClick={() => setConfirmDelete(false)}>
              Cancel
            </Button>
            <Button variant="danger" icon={<Trash2 className="size-4" />} busy={deletingSelected} onClick={softDeleteSelected}>
              {trashView
                ? (deletingSelected ? "Deleting…" : `Delete permanently (${count(selected.size)})`)
                : (deletingSelected ? "Moving to trash…" : `Move to Trash (${count(selected.size)})`)}
            </Button>
          </>
        }
      >
        <p className="text-sm">
          {trashView ? "Permanently delete" : "Move"} {count(selected.size)} selected item{selected.size === 1 ? "" : "s"}{trashView ? "" : " to trash"}?
          {[...selected].some((k) => k.endsWith("/")) &&
            (trashView ? " Folders are deleted with everything inside them." : " Folders are moved with everything inside them.")}
        </p>
        <p className="text-xs text-muted mt-2">
          {trashView
            ? "These items are already in the trash and cannot be restored."
            : trashDays
              ? `They can be restored from the Trash for ${trashDays} days.`
              : "They can be restored from the Trash until it is emptied."}
        </p>
      </Modal>

      <Modal
        open={confirmEmptyTrash}
        onClose={() => !emptyingTrash && setConfirmEmptyTrash(false)}
        title="Empty Trash"
        footer={
          <>
            <Button disabled={emptyingTrash} onClick={() => setConfirmEmptyTrash(false)}>
              Cancel
            </Button>
            <Button variant="danger" icon={<Trash2 className="size-4" />} busy={emptyingTrash} onClick={emptyTrash}>
              Empty Trash
            </Button>
          </>
        }
      >
        <p className="text-sm">Permanently delete everything in the Trash? This cannot be undone.</p>
      </Modal>

      <Modal
        open={!!restoreConflict}
        onClose={() => !restoring && setRestoreConflict(null)}
        title="Replace newer files?"
        footer={
          <>
            <Button disabled={restoring} onClick={() => setRestoreConflict(null)}>
              Cancel
            </Button>
            <Button variant="danger" icon={<Undo2 className="size-4" />} busy={restoring} onClick={() => restoreSelected(true)}>
              {restoring ? "Restoring…" : "Restore and Replace"}
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          <p className="text-sm">Nothing was restored yet. After these files were deleted, others were saved with the same name.</p>
          {restoreConflict && <ConflictAlert conflict={restoreConflict} where="in the original folders" bucket="this bucket" />}
        </div>
      </Modal>
    </>
  );

  return {
    askDelete: () => setConfirmDelete(true),
    deleting: deletingSelected,
    restore: () => restoreSelected(),
    restoring,
    askEmpty: () => setConfirmEmptyTrash(true),
    dialogs,
  };
}
