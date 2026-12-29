import { useEffect, useState } from "react";
import { Copy, FolderInput } from "lucide-react";
import { api, ApiError, type Bucket, type TransferConflict } from "../../api";
import { count } from "../../lib/format";
import { Button, cx, errorText, Input, Modal, useToast } from "../../components/ui";
import { Select } from "../../components/Select";
import { ConflictAlert } from "./ConflictAlert";

/** Copies or moves the selected files and folders, asking before it replaces any. */
export function TransferModal({
  open,
  onClose,
  bucket,
  prefix,
  selected,
  onDone,
  onChanged,
}: {
  open: boolean;
  onClose: () => void;
  bucket: string;
  prefix: string;
  selected: Set<string>;
  onDone: () => void;
  /** The listing may have changed, also when the transfer failed. */
  onChanged: () => void;
}) {
  const [targetBucket, setTargetBucket] = useState(bucket);
  const [targetPrefix, setTargetPrefix] = useState("");
  const [mode, setMode] = useState<"copy" | "move">("copy");
  const [busy, setBusy] = useState(false);
  // Files at the destination the transfer would replace, once the server said so.
  const [conflict, setConflict] = useState<TransferConflict | null>(null);
  useEffect(() => setConflict(null), [open, targetBucket, targetPrefix, mode]);
  const [allBuckets, setAllBuckets] = useState<Bucket[]>([]);
  const toast = useToast();

  useEffect(() => {
    api.buckets().then(setAllBuckets).catch(() => {});
  }, []);

  // It opens on the folder being shown; what is typed after that stays.
  useEffect(() => {
    if (!open) return;
    setTargetBucket(bucket);
    setTargetPrefix(prefix);
  }, [open]);

  // The server copies the data (folders with everything inside). A move within
  // the bucket is a rename; to another bucket, the originals go to the trash
  // once their copy is in place.
  async function executeTransfer() {
    setBusy(true);
    const move = mode === "move";
    try {
      const items = [...selected];
      const { copied, trashed } = await api.copyObjects(bucket, {
        keys: items.filter((k) => !k.endsWith("/")),
        prefixes: items.filter((k) => k.endsWith("/")),
        targetBucket,
        targetPrefix: targetPrefix.trim(),
        move,
        replace: !!conflict,
      });
      const files = `${count(copied)} file${copied === 1 ? "" : "s"}`;
      toast("ok", !move ? `Copied ${files}.` : trashed > 0 ? `Moved ${files}. The originals are in the Trash.` : `Moved ${files}.`);
      onClose();
      onDone();
    } catch (e) {
      if (e instanceof ApiError && e.code === "target_exists") {
        setConflict(e.data as unknown as TransferConflict);
        return;
      }
      toast("error", errorText(e));
    } finally {
      setBusy(false);
      onChanged(); // a failed transfer may have done part of the work
    }
  }

  return (
    <Modal
      open={open}
      onClose={() => !busy && onClose()}
      title={`${mode === "copy" ? "Copy" : "Move"} ${count(selected.size)} items`}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>
            Cancel
          </Button>
          <Button
            variant={conflict ? "danger" : "primary"}
            busy={busy}
            icon={<FolderInput className="size-4" />}
            onClick={executeTransfer}
          >
            {busy
              ? "Transferring…"
              : `${mode === "copy" ? "Copy" : "Move"} ${conflict ? "and Replace" : "Objects"}`}
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        <div>
          <span className="label-strip mb-1.5 block">Transfer Action</span>
          <div className="grid grid-cols-2 gap-2 text-xs">
            <button
              type="button"
              onClick={() => setMode("copy")}
              className={cx(
                "flex items-center justify-center gap-1.5 py-2 rounded-lg border font-medium transition-colors",
                mode === "copy"
                  ? "border-accent bg-accent/15 text-accent font-semibold"
                  : "border-line bg-card text-muted hover:text-ink"
              )}
            >
              <Copy className="size-3.5" /> Copy (Keep originals)
            </button>
            <button
              type="button"
              onClick={() => setMode("move")}
              className={cx(
                "flex items-center justify-center gap-1.5 py-2 rounded-lg border font-medium transition-colors",
                mode === "move"
                  ? "border-accent bg-accent/15 text-accent font-semibold"
                  : "border-line bg-card text-muted hover:text-ink"
              )}
            >
              <FolderInput className="size-3.5" /> Move (Remove originals)
            </button>
          </div>
        </div>

        <div>
          <label htmlFor="explorer-destination-bucket" className="label-strip mb-1.5 block">Destination Bucket</label>
          <Select
            id="explorer-destination-bucket"
            aria-label="Destination Bucket"
            value={targetBucket}
            onChange={setTargetBucket}
            options={allBuckets.map((b) => ({ value: b.name, label: b.name }))}
          />
        </div>

        <div>
          <label htmlFor="explorer-destination-folder-prefix" className="label-strip mb-1.5 block">Destination Folder Prefix (Optional)</label>
          <Input
            id="explorer-destination-folder-prefix"
            value={targetPrefix}
            onChange={(e) => setTargetPrefix(e.target.value)}
            placeholder="e.g. archive/2026/ or leave empty for root"
            className="font-mono text-xs"
          />
        </div>

        <div className="rounded-md border border-line bg-sunken/40 p-3 text-xs text-muted">
          <span className="font-semibold text-ink">Target path: </span>
          <span className="font-mono">
            s3://{targetBucket}/{targetPrefix ? (targetPrefix.endsWith("/") ? targetPrefix : targetPrefix + "/") : ""}[filename]
          </span>
        </div>

        {conflict && (
          <ConflictAlert conflict={conflict} where="at the destination" bucket="the destination bucket" />
        )}
      </div>
    </Modal>
  );
}
