import { useState } from "react";
import { Download, FolderInput, GitCompare, Globe, Lock, Share2, Trash2, Undo2 } from "lucide-react";
import { api, type ObjectInfo } from "../../api";
import { count } from "../../lib/format";
import { Button, errorText, useToast } from "../../components/ui";
import type { DiffFile } from "./shared";

/** What can be done with the selected files and folders; nothing while none is selected. */
export function SelectionBar({
  bucket,
  prefix,
  selected,
  onClear,
  trashView,
  canWrite,
  deleting,
  onDelete,
  restoring,
  onRestore,
  onShare,
  onDiff,
  onTransfer,
  isPublic,
  canPublish,
  publicBusy,
  onPublic,
}: {
  bucket: string;
  prefix: string;
  selected: Set<string>;
  onClear: () => void;
  trashView: boolean;
  canWrite: boolean;
  deleting: boolean;
  onDelete: () => void;
  restoring: boolean;
  onRestore: () => void;
  onShare: (o: ObjectInfo) => void;
  onDiff: (files: DiffFile[]) => void;
  onTransfer: () => void;
  isPublic: (key: string) => boolean;
  canPublish: boolean;
  publicBusy: boolean;
  onPublic: (keys: string[], on: boolean) => void;
}) {
  const [downloadingZip, setDownloadingZip] = useState(false);
  const toast = useToast();

  // The server streams the archive (folders with everything inside) and the
  // browser saves it as it arrives: nothing is held in memory here.
  async function downloadSelectedZip() {
    setDownloadingZip(true);
    try {
      const items = [...selected];
      const url = await api.zip(
        bucket,
        items.filter((k) => !k.endsWith("/")),
        items.filter((k) => k.endsWith("/")),
        prefix,
      );
      const a = document.createElement("a");
      a.href = url;
      document.body.append(a);
      a.click();
      a.remove();
      toast("ok", "ZIP download started.");
    } catch (e) {
      toast("error", errorText(e));
    } finally {
      setDownloadingZip(false);
    }
  }

  if (selected.size === 0) return null;
  return (
    <div className="mb-3 flex flex-wrap items-center justify-between gap-3 rounded-md border border-accent/30 bg-accent-soft px-4 py-2 text-sm">
      <span className="font-medium text-accent-ink">{count(selected.size)} selected</span>
      {trashView ? (
        <div className="flex flex-wrap items-center gap-2">
          {canWrite && (
            <Button variant="primary" icon={<Undo2 className="size-4" />} busy={restoring} onClick={onRestore}>
              {restoring ? "Restoring…" : "Restore"}
            </Button>
          )}
          <Button variant="ghost" onClick={onClear}>
            Clear
          </Button>
          {canWrite && (
            <Button variant="danger" icon={<Trash2 className="size-4" />} busy={deleting} onClick={onDelete}>
              Delete permanently
            </Button>
          )}
        </div>
      ) : (
      <div className="flex flex-wrap items-center gap-2">
        {selected.size === 2 && ![...selected].some((k) => k.endsWith("/")) && (
          <Button
            icon={<GitCompare className="size-4" />}
            onClick={() => onDiff(Array.from(selected, (key) => ({ key })))}
          >
            Compare (Diff)
          </Button>
        )}
        {selected.size === 1 && !([...selected][0].endsWith("/")) && (
          <Button
            icon={<Share2 className="size-4" />}
            onClick={async () => {
              const key = [...selected][0];
              try {
                const st = await api.stat(bucket, key);
                onShare(st);
              } catch {
                onShare({ key, size: 0, etag: "", lastModified: new Date().toISOString() });
              }
            }}
          >
            Share URL
          </Button>
        )}
        {canPublish && (() => {
          const keys = [...selected];
          const anyPrivate = keys.some((k) => !isPublic(k));
          return (
            <Button
              icon={anyPrivate ? <Globe className="size-4" /> : <Lock className="size-4" />}
              busy={publicBusy}
              onClick={() => onPublic(keys, anyPrivate)}
            >
              {anyPrivate ? "Make public" : "Make private"}
            </Button>
          );
        })()}
        <Button
          icon={<Download className="size-4" />}
          busy={downloadingZip}
          onClick={downloadSelectedZip}
        >
          {downloadingZip ? "Zipping…" : "Download ZIP"}
        </Button>
        <Button
          icon={<FolderInput className="size-4" />}
          onClick={onTransfer}
        >
          Copy / Move
        </Button>
        <Button variant="ghost" onClick={onClear}>
          Clear
        </Button>
        {canWrite && (
          <Button variant="danger" icon={<Trash2 className="size-4" />} busy={deleting} onClick={onDelete}>
            Delete
          </Button>
        )}
      </div>
      )}
    </div>
  );
}
