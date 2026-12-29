import { useEffect, useState } from "react";
import { GitCompare } from "lucide-react";
import { DiffEditor } from "../../components/CodeEditor";
import { api, readObjectText } from "../../api";
import { baseName } from "../../lib/format";
import { Button, errorText, Modal, Spinner } from "../../components/ui";
import type { TextFile } from "../../lib/textFile";
import { getMonacoLanguage, type DiffFile } from "./shared";

export function FileDiffModal({
  bucket,
  files,
  onClose,
}: {
  bucket: string;
  files: DiffFile[] | null;
  onClose: () => void;
}) {
  const [contents, setContents] = useState<TextFile[] | null>(null);
  const [failure, setFailure] = useState("");

  useEffect(() => {
    setContents(null);
    setFailure("");
    if (!files || files.length < 2) return;
    let stale = false;
    Promise.all(
      files.slice(0, 2).map((f) =>
        readObjectText(api.downloadURL(bucket, f.key, true, f.versionId)).catch((e) => {
          throw new Error(`${f.label ?? baseName(f.key)} could not be read: ${errorText(e)}`);
        }),
      ),
    )
      .then((c) => !stale && setContents(c))
      .catch((e) => !stale && setFailure(errorText(e)));
    return () => {
      stale = true;
    };
  }, [bucket, files]);

  if (!files || files.length < 2) return null;
  const lang = getMonacoLanguage(files[1].key, "");

  return (
    <Modal
      open={!!files}
      onClose={onClose}
      title="File Comparison (Monaco Diff Viewer)"
      wide={true}
      footer={
        <Button variant="primary" onClick={onClose}>
          Close Diff
        </Button>
      }
    >
      <div className="space-y-3">
        <div className="flex items-center justify-between text-xs font-mono">
          <div className="flex items-center gap-2 rounded bg-sunken px-2.5 py-1 text-muted">
            <span className="font-semibold text-danger">Original:</span>
            <span className="truncate max-w-xs">{files[0].label ?? baseName(files[0].key)}</span>
          </div>
          <GitCompare className="size-4 text-muted shrink-0" />
          <div className="flex items-center gap-2 rounded bg-sunken px-2.5 py-1 text-muted">
            <span className="font-semibold text-ok">Modified:</span>
            <span className="truncate max-w-xs">{files[1].label ?? baseName(files[1].key)}</span>
          </div>
        </div>

        {contents?.map(
          (c, i) =>
            c.locked && (
              <p key={i} className="rounded-md border border-line bg-warn-soft px-3 py-2 text-xs text-warn">
                <span className="font-mono">{files[i].label ?? baseName(files[i].key)}</span>: {c.locked}
              </p>
            ),
        )}
        <div className="h-96 rounded-md border border-line overflow-hidden">
          {failure ? (
            <p role="alert" className="p-4 text-sm text-danger">{failure}</p>
          ) : !contents ? (
            <div className="flex h-full items-center justify-center">
              <Spinner />
            </div>
          ) : (
            <DiffEditor
              height="100%"
              language={lang}
              original={contents[0].text}
              modified={contents[1].text}
              theme="vs-dark"
              options={{
                readOnly: true,
                minimap: { enabled: false },
                renderSideBySide: true,
                fontSize: 12,
                scrollBeyondLastLine: false,
              }}
            />
          )}
        </div>
      </div>
    </Modal>
  );
}
