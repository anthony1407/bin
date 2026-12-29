import { useEffect, useId, useState, type ReactNode } from "react";
import { GitCompare, Save, X } from "lucide-react";
import Editor, { DiffEditor } from "../../components/CodeEditor";
import { kindOf } from "../../lib/fileKinds";
import { unsavedEdits } from "../../lib/unsaved";
import { api, readObjectText, saveObjectText, type ObjectInfo } from "../../api";
import { baseName } from "../../lib/format";
import { Button, cx, errorText, Spinner, useToast } from "../../components/ui";
import { writeText, type TextFile } from "../../lib/textFile";
import { getMonacoLanguage, kindIcons } from "./shared";

/**
 * A text or code file, read-only or, with `editIn`, editable in place. Only a
 * whole file that is UTF-8 text can be edited: saving replaces the object.
 */
function MonacoPreview({
  editIn,
  url,
  objectKey,
  contentType,
  onSaved,
}: {
  /** The bucket to save edits to; without it the file is only shown. */
  editIn?: string;
  url: string;
  objectKey: string;
  contentType: string;
  onSaved?: () => void;
}) {
  // What is stored, and the ETag it was read with.
  const [file, setFile] = useState<(TextFile & { etag: string }) | null>(null);
  const [failure, setFailure] = useState("");
  const [currentVal, setCurrentVal] = useState<string>("");
  const [isEditing, setIsEditing] = useState(false);
  const [showDiff, setShowDiff] = useState(false);
  const [saving, setSaving] = useState(false);
  const toast = useToast();

  useEffect(() => {
    let stale = false;
    readObjectText(url)
      .then((f) => {
        if (stale) return;
        setFile(f);
        setCurrentVal(f.text);
      })
      .catch((e) => !stale && setFailure(errorText(e)));
    return () => {
      stale = true;
    };
  }, [url]);

  const isDirty = isEditing && !!file && currentVal !== file.text;
  // Closing, switching or leaving asks first while there are changes.
  const owner = useId();
  useEffect(() => {
    unsavedEdits.set(owner, isDirty ? `your changes to ${baseName(objectKey)}` : undefined);
    return () => unsavedEdits.set(owner);
  }, [owner, isDirty, objectKey]);

  async function handleSave() {
    if (!editIn || !file || !isDirty || saving) return;
    setSaving(true);
    try {
      const saved = await saveObjectText(editIn, objectKey, writeText(currentVal, file.bom), file.etag);
      setFile({ ...file, text: currentVal, etag: saved.etag });
      setIsEditing(false);
      setShowDiff(false);
      toast("ok", `Saved changes to ${baseName(objectKey)} on S3.`);
      onSaved?.();
    } catch (e) {
      toast("error", errorText(e));
    } finally {
      setSaving(false);
    }
  }

  if (failure) return <div className="p-4 text-sm text-danger">The file could not be read: {failure}</div>;
  if (file === null) return <Spinner className="m-6" />;
  const content = file.text;
  const lang = getMonacoLanguage(objectKey, contentType);

  return (
    <div
      className="overflow-hidden rounded-md border border-line"
      // Ctrl+S / Cmd+S saves, wherever the focus is in the editor or its toolbar.
      onKeyDownCapture={(e) => {
        if (!isEditing || !(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey || e.key.toLowerCase() !== "s") return;
        e.preventDefault();
        e.stopPropagation();
        handleSave();
      }}
    >
      {file.locked && <div className="border-b border-line bg-warn-soft px-3 py-2 text-xs text-warn">{file.locked}</div>}
      {editIn && !file.locked && (
        <div className="flex items-center justify-between border-b border-line bg-sunken/60 px-3 py-1.5 text-xs">
          <div className="flex items-center gap-2">
            <span className="font-mono text-[10px] text-accent uppercase font-bold">{lang}</span>
            {isDirty && (
              <span className="flex items-center gap-1 text-[10px] text-warn font-semibold">
                <span className="size-1.5 rounded-full bg-warn animate-pulse" />
                Unsaved changes
              </span>
            )}
          </div>
          <div className="flex items-center gap-1.5">
            {!isEditing ? (
              <button
                type="button"
                onClick={() => setIsEditing(true)}
                className="flex items-center gap-1 rounded bg-accent/15 px-2 py-0.5 text-[11px] font-semibold text-accent hover:bg-accent/25 transition-colors"
              >
                <span>Edit File</span>
              </button>
            ) : (
              <>
                <button
                  type="button"
                  onClick={() => setShowDiff((d) => !d)}
                  className={cx(
                    "flex items-center gap-1 rounded px-2 py-0.5 text-[11px] font-medium transition-colors",
                    showDiff ? "bg-accent/20 text-accent font-semibold" : "text-muted hover:text-ink bg-sunken",
                  )}
                  title="Toggle diff comparison with saved version"
                >
                  <GitCompare className="size-3" />
                  <span>{showDiff ? "Edit Mode" : "Diff View"}</span>
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setCurrentVal(content);
                    setIsEditing(false);
                    setShowDiff(false);
                  }}
                  disabled={saving}
                  className="rounded px-2 py-0.5 text-[11px] text-muted hover:text-ink transition-colors"
                >
                  Cancel
                </button>
                <Button
                  variant="primary"
                  busy={saving}
                  disabled={!isDirty}
                  icon={<Save className="size-3" />}
                  onClick={handleSave}
                  className="h-6 px-2 text-[11px]"
                >
                  Save (S3)
                </Button>
              </>
            )}
          </div>
        </div>
      )}
      <div className="h-80">
        {showDiff ? (
          <DiffEditor
            height="100%"
            language={lang}
            original={content}
            modified={currentVal}
            theme="vs-dark"
            options={{
              readOnly: true,
              minimap: { enabled: false },
              renderSideBySide: true,
              fontSize: 12,
              padding: { top: 8 },
            }}
          />
        ) : (
          <Editor
            height="100%"
            language={lang}
            value={isEditing ? currentVal : content}
            onChange={(v) => {
              if (isEditing) setCurrentVal(v || "");
            }}
            theme="vs-dark"
            options={{
              readOnly: !isEditing || saving, // what is typed while saving would be lost
              minimap: { enabled: false },
              scrollBeyondLastLine: false,
              fontSize: 12,
              lineNumbers: "on",
              wordWrap: "on",
              renderLineHighlight: isEditing ? "line" : "none",
              padding: { top: 8 },
            }}
          />
        )}
      </div>
    </div>
  );
}

export function Preview({
  bucket,
  object,
  compact,
  canWrite,
  onSaved,
}: {
  bucket: string;
  object: ObjectInfo;
  compact?: boolean;
  canWrite?: boolean;
  onSaved?: () => void;
}) {
  const kind = kindOf(object.key, object.contentType);
  const url = api.downloadURL(bucket, object.key, true);
  const Icon = kindIcons[kind];
  const maxH = compact ? "max-h-48" : "max-h-80";
  let body: ReactNode;
  if (kind === "image") body = <img src={url} alt={object.key} className={`mx-auto ${maxH} object-contain`} />;
  else if (kind === "video") body = <video src={url} controls className={`${maxH} w-full bg-black`} />;
  else if (kind === "audio") body = <audio src={url} controls className="w-full p-3" />;
  else if (kind === "pdf") body = <iframe src={url} title={object.key} className="h-80 w-full border-0" />;
  else if ((kind === "text" || kind === "code") && object.size > 0)
    body = (
      <MonacoPreview
        key={url}
        editIn={canWrite ? bucket : undefined}
        url={url}
        objectKey={object.key}
        contentType={object.contentType ?? ""}
        onSaved={onSaved}
      />
    );
  else
    body = (
      <div className="flex flex-col items-center gap-2 py-10 text-muted">
        <Icon className="size-10 text-faint" />
        <span className="text-xs">No preview for this file type</span>
      </div>
    );
  return <div className="overflow-hidden rounded-md border border-line bg-sunken">{body}</div>;
}

export function FullscreenPreview({ bucket, object, onClose }: { bucket: string; object: ObjectInfo; onClose: () => void }) {
  const kind = kindOf(object.key, object.contentType);
  const url = api.downloadURL(bucket, object.key, true);

  useEffect(() => {
    function handleKey(e: KeyboardEvent) {
      if (e.key === "Escape") onClose();
    }
    window.addEventListener("keydown", handleKey);
    return () => window.removeEventListener("keydown", handleKey);
  }, [onClose]);

  let body: ReactNode;
  if (kind === "image") body = <img src={url} alt={object.key} className="max-h-[85vh] max-w-full object-contain" />;
  else if (kind === "video") body = <video src={url} controls autoPlay className="max-h-[85vh] max-w-full bg-black" />;
  else if (kind === "audio") body = <audio src={url} controls autoPlay className="w-full max-w-lg" />;
  else if (kind === "pdf") body = <iframe src={url} title={object.key} className="h-[85vh] w-full max-w-5xl border-0 rounded-lg" />;
  else if (kind === "text" || kind === "code")
    body = (
      <div className="h-[85vh] w-full max-w-5xl overflow-hidden rounded-lg border border-line">
        <MonacoPreview key={url} url={url} objectKey={object.key} contentType={object.contentType ?? ""} />
      </div>
    );
  else body = <div className="text-muted">No preview available</div>;

  return (
    <div role="dialog" aria-modal="true" aria-label={`Preview of ${baseName(object.key)}`} className="fixed inset-0 z-50 flex items-center justify-center bg-black/80 backdrop-blur-sm" onClick={onClose}>
      <div className="relative" onClick={(e) => e.stopPropagation()}>
        <button
          onClick={onClose}
          className="absolute -top-10 right-0 flex size-8 items-center justify-center rounded-full bg-white/10 text-white hover:bg-white/20 transition-colors"
        >
          <X className="size-5" />
        </button>
        {body}
      </div>
      <div className="absolute bottom-4 left-1/2 -translate-x-1/2 rounded-full bg-black/60 px-4 py-2 text-sm text-white/80 font-mono">
        {baseName(object.key)}
      </div>
    </div>
  );
}
