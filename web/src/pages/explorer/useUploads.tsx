import { useEffect, useRef, useState } from "react";
import { Upload } from "lucide-react";
import { runningUploads } from "../../lib/unsaved";
import { planUpload, type UploadPlan } from "../../lib/uploadConflicts";
import { api, uploadFile } from "../../api";
import { count } from "../../lib/format";
import { Button, errorText, Modal, useToast } from "../../components/ui";
import { UploadQueue } from "../../lib/uploadQueue";
import { ConflictAlert } from "./ConflictAlert";

// Files sent at the same time; the rest wait in the queue.
const UPLOADS_AT_ONCE = 4;

/**
 * Uploads into the folder being shown. `dialog` asks before files are replaced,
 * and has to be rendered.
 */
export function useUploads(bucket: string, prefix: string, load: () => void) {
  const [uploads] = useState(() => {
    const queue = new UploadQueue<globalThis.File>(UPLOADS_AT_ONCE, errorText);
    // Uploads go on after leaving this page, but not after closing the panel.
    queue.subscribe(() => runningUploads.set(queue, queue.getSummary().pending > 0 ? "the files still uploading" : undefined));
    return queue;
  });
  // Chosen files whose names are taken, until the user says what to do.
  const [conflict, setConflict] = useState<(UploadPlan<globalThis.File> & { start: (files: globalThis.File[], replace: boolean) => void }) | null>(null);
  const toast = useToast();

  // Finished uploads refresh the listing once the batch is done, and at most
  // every few seconds while a long batch runs, rather than once per file.
  const loadRef = useRef(load);
  loadRef.current = load;
  const reloadTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  uploads.onSettled = (succeeded, idle) => {
    if (idle) {
      clearTimeout(reloadTimer.current);
      reloadTimer.current = undefined;
      loadRef.current();
    } else if (succeeded && reloadTimer.current === undefined) {
      reloadTimer.current = setTimeout(() => {
        reloadTimer.current = undefined;
        loadRef.current();
      }, 2000);
    }
  };
  useEffect(() => () => clearTimeout(reloadTimer.current), []);

  // Files whose names are free start at once; if any would replace another,
  // nothing starts until the user chooses. A name taken after this check makes
  // that upload fail instead of replacing the file.
  async function upload(list: FileList) {
    const files = Array.from(list);
    const start = (files: globalThis.File[], replace: boolean) =>
      uploads.add(files, (file, onProgress, signal) => uploadFile(bucket, prefix + file.name, file, onProgress, signal, replace));
    try {
      const plan = await planUpload(files, prefix, (keys) => api.existingObjects(bucket, keys));
      if (plan.taken.length > 0) setConflict({ ...plan, start });
      else start(plan.fresh, false);
    } catch (e) {
      toast("error", `Nothing was uploaded: ${errorText(e)}`);
    }
  }

  const dialog = (
    <Modal
      open={!!conflict}
      onClose={() => setConflict(null)}
      title="Replace files?"
      footer={
        conflict && (
          <>
            <Button onClick={() => setConflict(null)}>Cancel</Button>
            {conflict.fresh.length > 0 && (
              <Button
                onClick={() => {
                  conflict.start(conflict.fresh, false);
                  setConflict(null);
                }}
              >
                Upload only the {count(conflict.fresh.length)} new
              </Button>
            )}
            <Button
              variant="danger"
              icon={<Upload className="size-4" />}
              onClick={() => {
                conflict.start(conflict.fresh, false);
                conflict.start(conflict.taken, true);
                setConflict(null);
              }}
            >
              Upload and Replace
            </Button>
          </>
        )
      }
    >
      <div className="space-y-3">
        <p className="text-sm">Nothing was uploaded yet.</p>
        {conflict && (
          <ConflictAlert
            conflict={{ conflicts: conflict.taken.slice(0, 20).map((f) => f.name), more: conflict.taken.length > 20 }}
            total={conflict.taken.length}
            where="in this folder"
            bucket="this bucket"
          />
        )}
      </div>
    </Modal>
  );
  return { uploads, upload, dialog };
}
