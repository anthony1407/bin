import { useCallback, useEffect, useId, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { Link, useBlocker, useNavigate, useParams, useSearchParams } from "react-router";
import {
  Archive,
  BarChart3,
  Check,
  ChevronLeft,
  Code2,
  Copy,
  Download,
  ExternalLink,
  Eye,
  File,
  FileArchive,
  FileAudio,
  FileCode,
  FileImage,
  FileText,
  FileVideo,
  Filter,
  Folder,
  FolderInput,
  FolderPlus,
  GitCompare,
  Globe,
  History,
  Info,
  LayoutGrid,
  LayoutList,
  Link2,
  Lock,
  Maximize2,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  Settings2,
  Share2,
  Tag,
  Trash2,
  Undo2,
  Upload,
  X,
} from "lucide-react";
import Editor, { DiffEditor } from "../components/CodeEditor";
import { isShortcut } from "../lib/shortcuts";
import { runningUploads, unsavedEdits } from "../lib/unsaved";
import { planUpload, type UploadPlan } from "../lib/uploadConflicts";
import { ApiError, api, downloadObject, readObjectText, saveObjectText, uploadFile, type Bucket, type FolderInfo, type ObjectInfo, type ObjectVersion, type ShareLink, type TransferConflict } from "../api";
import { useIsAdmin } from "../auth";
import { baseName, bytes, count, dateTime, duration, relative, timeLeft } from "../lib/format";
import { BinMark, Button, EmptyState, Field, IconButton, Input, Modal, Spinner, cx, errorText, useCopy, useToast } from "../components/ui";
import { Select } from "../components/Select";
import { accessLabel } from "./Buckets";
import { publicReason, publicURL, stillPublic, withPublic, type PublicReason } from "../lib/publicAccess";
import { writeText, type TextFile } from "../lib/textFile";
import { UploadQueue } from "../lib/uploadQueue";

// --- file kinds ------------------------------------------------------------------

type Kind = "image" | "video" | "audio" | "pdf" | "text" | "archive" | "code" | "other";

function kindOf(key: string, contentType = ""): Kind {
  const ext = key.slice(key.lastIndexOf(".") + 1).toLowerCase();
  if (ext === "pdf" || contentType.includes("pdf")) return "pdf";
  if (contentType.startsWith("image/") || ["jpg", "jpeg", "png", "gif", "webp", "avif", "svg", "bmp", "ico"].includes(ext)) return "image";
  if (contentType.startsWith("video/") || ["mp4", "webm", "mov", "m4v", "mkv"].includes(ext)) return "video";
  if (contentType.startsWith("audio/") || ["mp3", "wav", "ogg", "flac", "m4a"].includes(ext)) return "audio";
  if (["zip", "gz", "tgz", "tar", "7z", "rar", "xz", "zst"].includes(ext)) return "archive";
  if (["js", "ts", "tsx", "go", "py", "rs", "java", "c", "h", "sh", "sql", "html", "css", "yml", "yaml", "toml"].includes(ext)) return "code";
  if (contentType.startsWith("text/") || ["txt", "md", "csv", "log", "json", "xml", "ini", "conf", "env"].includes(ext)) return "text";
  return "other";
}

function getMonacoLanguage(key: string, contentType = ""): string {
  const ext = key.slice(key.lastIndexOf(".") + 1).toLowerCase();
  if (ext === "json") return "json";
  if (["js", "jsx", "mjs", "cjs"].includes(ext)) return "javascript";
  if (["ts", "tsx"].includes(ext)) return "typescript";
  if (["py", "pyw"].includes(ext)) return "python";
  if (ext === "go") return "go";
  if (ext === "rs") return "rust";
  if (["html", "htm"].includes(ext)) return "html";
  if (["css", "scss", "less"].includes(ext)) return "css";
  if (["yml", "yaml"].includes(ext)) return "yaml";
  if (ext === "sql") return "sql";
  if (["sh", "bash", "zsh"].includes(ext)) return "shell";
  if (["xml", "svg"].includes(ext)) return "xml";
  if (["md", "markdown"].includes(ext)) return "markdown";
  if (ext === "c" || ext === "h") return "c";
  if (ext === "cpp" || ext === "hpp" || ext === "cc") return "cpp";
  if (ext === "java") return "java";
  if (contentType.includes("json")) return "json";
  if (contentType.includes("xml")) return "xml";
  if (contentType.includes("html")) return "html";
  return "plaintext";
}

const kindIcons: Record<Kind, typeof File> = {
  image: FileImage,
  video: FileVideo,
  audio: FileAudio,
  pdf: FileText,
  text: FileText,
  archive: FileArchive,
  code: FileCode,
  other: File,
};

// --- uploads ---------------------------------------------------------------------------

// Deleted files are moved under this prefix, from where they can be restored.
const TRASH = ".trash/";

// Files sent at the same time; the rest wait in the queue.
const UPLOADS_AT_ONCE = 4;
const stateLabels = { queued: "Waiting", uploading: "Uploading", done: "Done", error: "Failed", cancelled: "Cancelled" } as const;

// Once every upload has finished the panel closes itself, unless some failed
// or the pointer is over it.
const CLOSE_AFTER_MS = 4000;
const FADE_MS = 300;

function UploadPanel({ queue }: { queue: UploadQueue<globalThis.File> }) {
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

// --- share dialog ----------------------------------------------------------------------

const EXPIRY_CHOICES = [
  { label: "5 min", seconds: 300 },
  { label: "15 min", seconds: 900 },
  { label: "1 hour", seconds: 3600 },
  { label: "6 hours", seconds: 6 * 3600 },
  { label: "12 hours", seconds: 12 * 3600 },
  { label: "1 day", seconds: 86400 },
  { label: "3 days", seconds: 3 * 86400 },
  { label: "7 days", seconds: 7 * 86400 },
];
const CUSTOM_UNITS = [
  { value: "60", label: "minutes" },
  { value: "3600", label: "hours" },
  { value: "86400", label: "days" },
];

/**
 * Creates share links for one object and lists its live ones, each with the
 * time it has left, to copy again or revoke on its own. onLinks tells the
 * listing what is shared now, so its marker follows.
 */
function ShareModal({
  bucket,
  object,
  onClose,
  onLinks,
}: {
  bucket: string;
  object: ObjectInfo | null;
  onClose: () => void;
  onLinks: (key: string, links: ShareLink[]) => void;
}) {
  const [expires, setExpires] = useState<number | "custom">(86400);
  const [customAmount, setCustomAmount] = useState("2");
  const [customUnit, setCustomUnit] = useState("3600");
  const [customError, setCustomError] = useState("");
  const [download, setDownload] = useState(false);
  const [created, setCreated] = useState<{ id: string; url: string; expiresAt: string } | null>(null);
  const [links, setLinks] = useState<ShareLink[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [revoking, setRevoking] = useState<string | null>(null);
  const [max, setMax] = useState(7 * 86400);
  const [now, setNow] = useState(Date.now());
  const toast = useToast();
  const { copy } = useCopy();

  const reloadLinks = useCallback(async () => {
    if (!object) return;
    const list = await api.shareLinks(bucket, object.key);
    setLinks(list);
    onLinks(object.key, list);
  }, [bucket, object, onLinks]);

  useEffect(() => {
    if (!object) return;
    setCreated(null);
    setLinks(null);
    setCustomError("");
    reloadLinks().catch((e) => toast("error", errorText(e)));
    // From /info, which users may read too (the settings are for admins).
    api
      .info()
      .then((s) => {
        if (!s.shareMaxExpirySeconds) return;
        setMax(s.shareMaxExpirySeconds);
        setExpires((e) => (e === "custom" ? e : Math.min(e, s.shareMaxExpirySeconds)));
      })
      .catch(() => {});
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [object]);

  // The time left on each link counts down while the dialog is open.
  useEffect(() => {
    if (!object) return;
    const t = setInterval(() => setNow(Date.now()), 15000);
    return () => clearInterval(t);
  }, [object]);

  function chosenSeconds(): number | null {
    if (expires !== "custom") return expires;
    const n = Number(customAmount);
    const secs = Math.round(n * Number(customUnit));
    if (!customAmount.trim() || !Number.isFinite(n) || n <= 0) {
      setCustomError("Enter how long the link should work.");
      return null;
    }
    if (secs < 60) {
      setCustomError("The shortest link lasts 1 minute.");
      return null;
    }
    if (secs > max) {
      setCustomError(`The longest link allowed is ${duration(max)} (set in Settings; S3 links cannot exceed 7 days).`);
      return null;
    }
    return secs;
  }

  async function create() {
    if (!object) return;
    const secs = chosenSeconds();
    if (secs === null) return;
    setBusy(true);
    try {
      setCreated(await api.share(bucket, object.key, secs, download));
      await reloadLinks();
    } catch (e) {
      toast("error", errorText(e));
    } finally {
      setBusy(false);
    }
  }

  async function revoke(id: string) {
    setRevoking(id);
    try {
      await api.revokeShare(id);
      if (created?.id === id) setCreated(null);
      await reloadLinks();
      toast("ok", "Link revoked. It stopped working immediately.");
    } catch (e) {
      toast("error", errorText(e));
    } finally {
      setRevoking(null);
    }
  }

  return (
    <Modal
      open={!!object}
      onClose={onClose}
      title="Share link"
      size="lg"
      footer={
        created ? (
          <>
            <Button onClick={() => setCreated(null)}>Create another</Button>
            <Button variant="primary" onClick={onClose}>
              Done
            </Button>
          </>
        ) : (
          <>
            <Button onClick={onClose}>Cancel</Button>
            <Button variant="primary" busy={busy} onClick={create} icon={<Share2 className="size-4" />}>
              Create link
            </Button>
          </>
        )
      }
    >
      {object && (
        <div className="space-y-5">
          <p className="text-sm text-muted">
            Anyone with the link can download <span className="font-mono text-ink">{baseName(object.key)}</span> until it expires, without signing in.
          </p>

          {created ? (
            <div className="space-y-2 rounded-md border border-ok/30 bg-ok-soft/40 p-3">
              <div className="text-sm font-medium text-ok">Link created</div>
              <div className="flex gap-2">
                <Input mono readOnly value={created.url} onFocus={(e) => e.target.select()} className="text-xs" />
                <Button icon={<Copy className="size-4" />} onClick={() => copy(created.url, { done: "Link copied." })}>
                  Copy
                </Button>
              </div>
              <p className="text-xs text-muted">
                Works until {dateTime(created.expiresAt)} ({timeLeft(created.expiresAt, now)}).
              </p>
            </div>
          ) : (
            <>
              <div>
                <div className="mb-1.5 text-sm font-medium">Expires after</div>
                <div className="flex flex-wrap gap-2">
                  {EXPIRY_CHOICES.filter((c) => c.seconds <= max).map((c) => (
                    <button
                      key={c.seconds}
                      type="button"
                      onClick={() => setExpires(c.seconds)}
                      className={cx(
                        "h-8 rounded-md border px-3 text-sm",
                        expires === c.seconds ? "border-accent bg-accent-soft text-accent-ink" : "border-line-strong hover:bg-sunken",
                      )}
                    >
                      {c.label}
                    </button>
                  ))}
                  <button
                    type="button"
                    onClick={() => setExpires("custom")}
                    className={cx(
                      "h-8 rounded-md border px-3 text-sm",
                      expires === "custom" ? "border-accent bg-accent-soft text-accent-ink" : "border-line-strong hover:bg-sunken",
                    )}
                  >
                    Custom
                  </button>
                </div>
                {expires === "custom" && (
                  <div className="mt-3 flex items-start gap-2">
                    <div className="w-28">
                      <Input
                        type="number"
                        min={1}
                        aria-label="Custom duration"
                        aria-invalid={!!customError}
                        value={customAmount}
                        onChange={(e) => {
                          setCustomAmount(e.target.value);
                          setCustomError("");
                        }}
                      />
                    </div>
                    <Select
                      className="w-36"
                      aria-label="Custom duration unit"
                      value={customUnit}
                      onChange={(v) => {
                        setCustomUnit(v);
                        setCustomError("");
                      }}
                      options={CUSTOM_UNITS}
                    />
                  </div>
                )}
                {customError ? (
                  <p className="mt-1.5 text-xs font-medium text-danger">{customError}</p>
                ) : (
                  <p className="mt-1.5 text-xs text-muted">Up to {duration(max)}, the maximum set in Settings.</p>
                )}
              </div>
              <label className="flex items-center gap-2 text-sm">
                <input type="checkbox" name="download" checked={download} onChange={(e) => setDownload(e.target.checked)} className="size-4 accent-[var(--accent)]" />
                Download instead of opening in the browser
              </label>
            </>
          )}

          <div className="border-t border-line pt-4">
            <div className="mb-2 flex items-center justify-between text-sm font-medium">
              <span>Active links{links ? ` (${links.length})` : ""}</span>
            </div>
            {links === null ? (
              <div className="flex justify-center py-3">
                <Spinner />
              </div>
            ) : links.length === 0 ? (
              <p className="text-xs text-muted">This file is not shared right now.</p>
            ) : (
              <ul className="max-h-56 divide-y divide-line overflow-y-auto rounded-md border border-line">
                {links.map((l) => (
                  <li key={l.id} className="flex items-center gap-3 px-3 py-2 text-xs">
                    <span className="flex size-2 shrink-0 rounded-full bg-ok" aria-hidden="true" />
                    <div className="min-w-0 flex-1">
                      <div className="font-medium text-ink">
                        {timeLeft(l.expiresAt, now)}
                        {l.download && <span className="ml-2 rounded bg-sunken px-1.5 py-0.5 text-[10px] text-muted">download</span>}
                      </div>
                      <div className="text-muted">
                        until {dateTime(l.expiresAt)} · created {relative(l.createdAt)}
                        {l.createdBy ? ` by ${l.createdBy}` : ""}
                      </div>
                    </div>
                    {l.url && (
                      <IconButton label="Copy link" onClick={() => copy(l.url!, { done: "Link copied." })}>
                        <Copy className="size-3.5" />
                      </IconButton>
                    )}
                    <Button variant="ghost" busy={revoking === l.id} onClick={() => revoke(l.id)} className="text-danger">
                      Revoke
                    </Button>
                  </li>
                ))}
              </ul>
            )}
          </div>
        </div>
      )}
    </Modal>
  );
}

// --- detail drawer -----------------------------------------------------------------------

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

function Preview({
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

// --- fullscreen preview -----------------------------------------------------------------

function FullscreenPreview({ bucket, object, onClose }: { bucket: string; object: ObjectInfo; onClose: () => void }) {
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

// --- metadata / tags editor (inline in detail) ----------------------------------------

function MetadataEditor({ metadata }: { metadata: Record<string, string> }) {
  const entries = Object.entries(metadata);
  const { copy } = useCopy();

  function copyAll() {
    copy(JSON.stringify(metadata, null, 2), { done: "Metadata copied." });
  }

  if (entries.length === 0) {
    return (
      <div className="flex flex-col items-center gap-2 rounded-md border border-dashed border-line py-6 text-muted">
        <Info className="size-6 text-faint" />
        <span className="text-xs">No custom metadata on this object</span>
        <span className="text-[10px] text-faint">Metadata is set at upload time via x-amz-meta-* headers</span>
      </div>
    );
  }

  return (
    <div className="space-y-2">
      <div className="flex items-center justify-between">
        <span className="label-strip text-[10px]">custom metadata</span>
        <button
          onClick={copyAll}
          className="flex items-center gap-1 rounded px-2 py-0.5 text-[10px] font-medium text-muted hover:bg-sunken hover:text-ink transition-colors"
        >
          <Copy className="size-3" /> Copy JSON
        </button>
      </div>
      <div className="divide-y divide-line rounded-md border border-line text-xs">
        {entries.map(([k, v]) => (
          <div key={k} className="grid grid-cols-[6rem_1fr] gap-3 px-3 py-2">
            <span className="font-mono text-accent truncate" title={k}>{k}</span>
            <span className="font-mono break-all text-ink">{v}</span>
          </div>
        ))}
      </div>
    </div>
  );
}

function ChecksumsPanel({ checksums }: { checksums: Record<string, string> }) {
  const entries = Object.entries(checksums);
  if (entries.length === 0) return null;
  return (
    <div className="space-y-2">
      <span className="label-strip text-[10px]">checksums</span>
      <div className="divide-y divide-line rounded-md border border-line text-xs">
        {entries.map(([alg, val]) => (
          <div key={alg} className="grid grid-cols-[5rem_1fr] gap-3 px-3 py-2">
            <span className="font-semibold text-muted uppercase">{alg}</span>
            <span className="font-mono break-all text-ink">{val}</span>
          </div>
        ))}
      </div>
    </div>
  );
}

// --- bucket analytics modal -------------------------------------------------------------

const DONUT_COLORS = ["#3b82f6","#a855f7","#10b981","#f59e0b","#ec4899","#64748b"];

function DonutChart({ data, size = 160 }: { data: { label: string; value: number; color: string }[]; size?: number }) {
  const total = data.reduce((a, b) => a + b.value, 0) || 1;
  const r = size / 2 - 12;
  const c = 2 * Math.PI * r;
  let offset = 0;
  return (
    <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`} className="mx-auto">
      <circle cx={size/2} cy={size/2} r={r} fill="none" stroke="var(--sunken)" strokeWidth={20} />
      {data.map((d) => {
        const pct = d.value / total;
        if (pct < 0.005) { offset += pct * c; return null; }
        const dash = pct * c;
        const el = (
          <circle
            key={d.label}
            cx={size/2} cy={size/2} r={r}
            fill="none"
            stroke={d.color}
            strokeWidth={20}
            strokeDasharray={`${dash} ${c - dash}`}
            strokeDashoffset={-offset}
            strokeLinecap="butt"
            transform={`rotate(-90 ${size/2} ${size/2})`}
            className="transition-all duration-500"
          >
            <title>{d.label}: {Math.round(pct * 100)}%</title>
          </circle>
        );
        offset += dash;
        return el;
      })}
      <text x={size/2} y={size/2 - 6} textAnchor="middle" className="fill-ink text-lg font-bold" fontSize="18">{data.reduce((a,b) => a + (b.value > 0 ? 1 : 0), 0)}</text>
      <text x={size/2} y={size/2 + 12} textAnchor="middle" className="fill-muted text-[10px]" fontSize="10">categories</text>
    </svg>
  );
}

function BucketAnalyticsModal({
  open,
  onClose,
  bucket,
  objects,
  meta,
}: {
  open: boolean;
  onClose: () => void;
  bucket: string;
  objects: ObjectInfo[];
  meta: Bucket | null;
}) {
  const breakdown = useMemo(() => {
    const cats: { label: string; count: number; bytes: number; color: string }[] = [
      { label: "Images", count: 0, bytes: 0, color: DONUT_COLORS[0] },
      { label: "Video & Audio", count: 0, bytes: 0, color: DONUT_COLORS[1] },
      { label: "Documents", count: 0, bytes: 0, color: DONUT_COLORS[2] },
      { label: "Code & Data", count: 0, bytes: 0, color: DONUT_COLORS[3] },
      { label: "Archives", count: 0, bytes: 0, color: DONUT_COLORS[4] },
      { label: "Other", count: 0, bytes: 0, color: DONUT_COLORS[5] },
    ];
    for (const o of objects) {
      const k = kindOf(o.key, o.contentType);
      const idx = k === "image" ? 0 : (k === "video" || k === "audio") ? 1 : (k === "pdf" || k === "text") ? 2 : k === "code" ? 3 : k === "archive" ? 4 : 5;
      cats[idx].count++;
      cats[idx].bytes += o.size;
    }
    return cats;
  }, [objects]);

  const totalBytes = useMemo(() => objects.reduce((a, b) => a + b.size, 0) || 1, [objects]);
  const topObjects = useMemo(() => [...objects].sort((a, b) => b.size - a.size).slice(0, 10), [objects]);
  const avgSize = objects.length > 0 ? Math.round(totalBytes / objects.length) : 0;

  // Growth projection: estimate based on average file age
  const growthEstimate = useMemo(() => {
    if (objects.length < 2) return null;
    const now = Date.now();
    const ages = objects.map((o) => now - new Date(o.lastModified).getTime()).filter((a) => a > 0);
    if (ages.length === 0) return null;
    const oldestMs = Math.max(...ages);
    const daysActive = Math.max(oldestMs / 86400000, 1);
    const bytesPerDay = totalBytes / daysActive;
    return {
      perDay: bytesPerDay,
      in30d: totalBytes + bytesPerDay * 30,
      in90d: totalBytes + bytesPerDay * 90,
    };
  }, [objects, totalBytes]);

  const donutData = breakdown.map((c) => ({ label: c.label, value: c.bytes, color: c.color }));

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={`Storage Analytics: s3://${bucket}`}
      footer={<Button onClick={onClose}>Close</Button>}
    >
      <div className="space-y-6">
        {/* Metric stats */}
        <div className="grid grid-cols-3 gap-3">
          <div className="rounded-lg border border-line bg-sunken/40 p-3 text-center">
            <span className="label-strip text-[10px] block">total stored</span>
            <span className="font-mono text-base font-bold text-ink">
              {bytes(meta?.size ?? totalBytes)}
            </span>
          </div>
          <div className="rounded-lg border border-line bg-sunken/40 p-3 text-center">
            <span className="label-strip text-[10px] block">total objects</span>
            <span className="font-mono text-base font-bold text-ink">
              {count(meta?.objects ?? objects.length)}
            </span>
          </div>
          <div className="rounded-lg border border-line bg-sunken/40 p-3 text-center">
            <span className="label-strip text-[10px] block">avg file size</span>
            <span className="font-mono text-base font-bold text-ink">
              {bytes(avgSize)}
            </span>
          </div>
        </div>

        {/* Donut chart + Legend */}
        <div className="flex flex-col sm:flex-row items-center gap-4">
          <DonutChart data={donutData} />
          <div className="flex-1 space-y-1.5">
            <span className="label-strip text-[10px] block">type breakdown</span>
            {breakdown.map((cat) => {
              const pct = Math.round((cat.bytes / totalBytes) * 100);
              return (
                <div key={cat.label} className="flex items-center gap-2 text-xs">
                  <span className="size-2.5 rounded-full shrink-0" style={{ backgroundColor: cat.color }} />
                  <span className="truncate text-muted">{cat.label}</span>
                  <span className="font-mono text-[10px] text-muted ml-auto">{count(cat.count)} files</span>
                  <span className="font-mono font-semibold text-ink w-9 text-right">{pct}%</span>
                </div>
              );
            })}
          </div>
        </div>

        {/* Breakdown bar */}
        <div className="space-y-2">
          <div className="flex items-center justify-between text-xs font-semibold text-ink">
            <span>Storage Distribution</span>
            <span className="text-muted font-normal text-[11px] font-mono">{objects.length} files analyzed</span>
          </div>
          <div className="flex h-3 w-full overflow-hidden rounded-full bg-sunken">
            {breakdown.map((cat) => {
              const pct = (cat.bytes / totalBytes) * 100;
              if (pct < 0.5) return null;
              return (
                <div
                  key={cat.label}
                  className="h-full transition-all"
                  style={{ width: `${pct}%`, backgroundColor: cat.color }}
                  title={`${cat.label}: ${bytes(cat.bytes)} (${Math.round(pct)}%)`}
                />
              );
            })}
          </div>
        </div>

        {/* Growth projection */}
        {growthEstimate && (
          <div className="space-y-2">
            <span className="label-strip text-[10px] block">growth projection (estimated)</span>
            <div className="grid grid-cols-3 gap-3">
              <div className="rounded-lg border border-line bg-sunken/40 p-2.5 text-center">
                <span className="text-[10px] text-muted block">~per day</span>
                <span className="font-mono text-xs font-bold text-ink">{bytes(growthEstimate.perDay)}</span>
              </div>
              <div className="rounded-lg border border-line bg-sunken/40 p-2.5 text-center">
                <span className="text-[10px] text-muted block">est. 30 days</span>
                <span className="font-mono text-xs font-bold text-ink">{bytes(growthEstimate.in30d)}</span>
              </div>
              <div className="rounded-lg border border-line bg-sunken/40 p-2.5 text-center">
                <span className="text-[10px] text-muted block">est. 90 days</span>
                <span className="font-mono text-xs font-bold text-ink">{bytes(growthEstimate.in90d)}</span>
              </div>
            </div>
          </div>
        )}

        {/* Top 10 largest files */}
        <div className="space-y-2">
          <span className="label-strip text-[10px] block">Top 10 Largest Objects</span>
          <div className="divide-y divide-line rounded-lg border border-line text-xs font-mono max-h-52 overflow-y-auto">
            {topObjects.map((o, idx) => (
              <div key={o.key} className="flex items-center justify-between p-2.5 hover:bg-sunken/40">
                <div className="flex items-center gap-2 truncate pr-4">
                  <span className="text-muted text-[10px] w-4 shrink-0 font-bold">#{idx + 1}</span>
                  <span className="truncate text-ink">{o.key}</span>
                </div>
                <div className="flex items-center gap-3 shrink-0 text-muted">
                  <span className="text-ink font-semibold">{bytes(o.size)}</span>
                  <span className="text-[10px] hidden sm:inline">{relative(o.lastModified)}</span>
                </div>
              </div>
            ))}
            {topObjects.length === 0 && (
              <div className="p-4 text-center text-muted italic">No objects in this bucket yet</div>
            )}
          </div>
        </div>
      </div>
    </Modal>
  );
}

// --- versions ------------------------------------------------------------------------------

/** A file to compare: the current object, or one of its versions. */
interface DiffFile {
  key: string;
  versionId?: string;
  label?: string;
}

const shortVersion = (id: string) => (id === "null" ? "null" : id.slice(0, 8));

/** Lists the files an upload, a transfer or a restore would replace; `total` when it is known exactly. */
function ConflictAlert({ conflict, total, where, bucket }: { conflict: Pick<TransferConflict, "conflicts" | "more">; total?: number; where: string; bucket: string }) {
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

/** The history of one object, newest first, with download, compare, restore and delete. */
function VersionsPanel({
  bucket,
  current,
  onDiff,
  onChanged,
}: {
  bucket: string;
  current: ObjectInfo;
  onDiff?: (files: DiffFile[]) => void;
  onChanged: () => void;
}) {
  const [versions, setVersions] = useState<ObjectVersion[] | null>(null);
  const [truncated, setTruncated] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const [removing, setRemoving] = useState<ObjectVersion | null>(null);
  const [downloaded, setDownloaded] = useState<{ id: string; bytes: number } | null>(null);
  const toast = useToast();
  const key = current.key;

  const load = useCallback(() => {
    api
      .versions(bucket, key)
      .then((r) => {
        setVersions(r.versions);
        setTruncated(r.truncated);
      })
      .catch((e) => toast("error", errorText(e)));
  }, [bucket, key, toast]);
  useEffect(load, [load]);

  async function restore(v: ObjectVersion) {
    setBusy(v.versionId);
    try {
      await api.restoreVersion(bucket, key, v.versionId);
      toast("ok", `Version ${shortVersion(v.versionId)} is current again.`);
      load();
      onChanged();
    } catch (e) {
      toast("error", errorText(e));
    } finally {
      setBusy(null);
    }
  }

  async function remove(v: ObjectVersion) {
    setBusy(v.versionId);
    try {
      await api.deleteVersion(bucket, key, v.versionId);
      toast("ok", v.deleteMarker ? `${baseName(key)} is back.` : `Version ${shortVersion(v.versionId)} deleted.`);
      setRemoving(null);
      load();
      onChanged();
    } catch (e) {
      toast("error", errorText(e));
    } finally {
      setBusy(null);
    }
  }

  async function download(v: ObjectVersion) {
    setDownloaded({ id: v.versionId, bytes: 0 });
    try {
      await downloadObject(
        bucket,
        { key, versionId: v.versionId, size: v.size, etag: v.etag ?? "", lastModified: v.lastModified, contentType: current.contentType },
        (n) => setDownloaded({ id: v.versionId, bytes: n }),
      );
    } catch (e) {
      toast("error", errorText(e));
    } finally {
      setDownloaded(null);
    }
  }

  if (!versions) return <Spinner className="mx-auto my-10" />;

  const latest = versions[0];
  const kind = kindOf(key, current.contentType);
  const comparable = !!onDiff && (kind === "text" || kind === "code");
  const unversioned = versions.length === 1 && versions[0].versionId === "null";

  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between">
        <span className="label-strip">version history</span>
        <span className="font-mono text-xs text-muted">
          {count(versions.length)}
          {truncated ? "+" : ""} {versions.length === 1 ? "version" : "versions"}
        </span>
      </div>
      {unversioned && (
        <p className="rounded-md border border-line bg-sunken/40 px-3 py-2 text-xs text-muted">
          This object has a single version. Turn on versioning in the{" "}
          <Link to={`/buckets/${encodeURIComponent(bucket)}/settings`} className="text-accent hover:underline">
            bucket settings
          </Link>{" "}
          to keep the previous versions of overwritten or deleted files.
        </p>
      )}
      <ol className="space-y-2">
        {versions.map((v) => (
          <li
            key={v.versionId}
            className={cx("space-y-2 rounded-md border p-3", v.isLatest ? "border-accent/40 bg-accent-soft/30" : "border-line")}
          >
            <div className="flex items-center justify-between gap-2">
              <div className="flex min-w-0 items-center gap-2">
                {v.isLatest && <span className="rounded-full bg-accent px-2 py-0.5 text-[10px] font-semibold text-white">CURRENT</span>}
                {v.deleteMarker && <span className="rounded-full bg-danger-soft px-2 py-0.5 text-[10px] font-semibold text-danger">DELETED</span>}
                <span className="truncate font-mono text-xs" title={v.versionId}>
                  {shortVersion(v.versionId)}
                </span>
              </div>
              <span className="shrink-0 text-xs text-muted" title={dateTime(v.lastModified)}>
                {relative(v.lastModified)}
              </span>
            </div>
            {v.deleteMarker ? (
              <p className="text-xs text-muted">
                {v.isLatest ? "The file was deleted here. Remove this marker to bring it back." : "The file was deleted here, then written again."}
              </p>
            ) : (
              <div className="flex gap-4 font-mono text-xs text-muted">
                <span>{bytes(v.size)}</span>
                <span className="truncate" title={v.etag}>
                  {v.etag}
                </span>
              </div>
            )}
            <div className="flex flex-wrap gap-x-3 gap-y-1 border-t border-line pt-2 text-xs">
              {!v.deleteMarker && (
                <button type="button" onClick={() => download(v)} disabled={!!downloaded} className="flex items-center gap-1 text-muted hover:text-ink">
                  <Download className="size-3" />
                  {downloaded?.id === v.versionId && v.size ? `${Math.floor((downloaded.bytes / v.size) * 100)}%` : "Download"}
                </button>
              )}
              {!v.deleteMarker && !v.isLatest && comparable && !latest.deleteMarker && (
                <button
                  type="button"
                  onClick={() =>
                    onDiff?.([
                      { key, versionId: v.versionId, label: `${baseName(key)} @ ${shortVersion(v.versionId)}` },
                      { key, label: `${baseName(key)} (current)` },
                    ])
                  }
                  className="flex items-center gap-1 text-muted hover:text-ink"
                >
                  <GitCompare className="size-3" /> Compare with current
                </button>
              )}
              {!v.deleteMarker && !v.isLatest && (
                <button type="button" onClick={() => restore(v)} disabled={busy !== null} className="flex items-center gap-1 text-accent hover:underline">
                  <RotateCcw className="size-3" /> {busy === v.versionId ? "Restoring…" : "Restore"}
                </button>
              )}
              {v.deleteMarker && v.isLatest ? (
                <button type="button" onClick={() => remove(v)} disabled={busy !== null} className="flex items-center gap-1 text-accent hover:underline">
                  <Undo2 className="size-3" /> {busy === v.versionId ? "Restoring…" : "Undelete"}
                </button>
              ) : (
                <button type="button" onClick={() => setRemoving(v)} disabled={busy !== null} className="flex items-center gap-1 text-muted hover:text-danger">
                  <Trash2 className="size-3" /> Delete version
                </button>
              )}
            </div>
          </li>
        ))}
      </ol>
      <Modal
        open={removing !== null}
        onClose={() => busy === null && setRemoving(null)}
        title="Delete version"
        footer={
          <>
            <Button disabled={busy !== null} onClick={() => setRemoving(null)}>
              Cancel
            </Button>
            <Button variant="danger" busy={busy !== null} icon={<Trash2 className="size-4" />} onClick={() => removing && remove(removing)}>
              Delete forever
            </Button>
          </>
        }
      >
        {removing && (
          <p className="text-sm">
            {removing.deleteMarker ? (
              <>Remove this delete marker from the history of <span className="font-mono">{baseName(key)}</span>?</>
            ) : (
              <>
                Permanently delete version <span className="font-mono">{shortVersion(removing.versionId)}</span> of{" "}
                <span className="font-mono">{baseName(key)}</span>
                {removing.isLatest ? "? The previous version becomes the current one." : "? This cannot be undone."}
              </>
            )}
          </p>
        )}
      </Modal>
    </div>
  );
}

// --- tabbed detail drawer ---------------------------------------------------------------

type DetailTab = "preview" | "metadata" | "versions" | "info";

/** Whether anonymous users can read an object, with its public URL and a toggle. */
function PublicAccess({
  bucket,
  objectKey,
  reason,
  s3Endpoint,
  busy,
  onChange,
}: {
  bucket: string;
  objectKey: string;
  reason: PublicReason;
  s3Endpoint: string;
  busy: boolean;
  onChange: (on: boolean) => void;
}) {
  const { copied, copy } = useCopy();
  const isPublic = reason.kind !== "private";
  const url = s3Endpoint ? publicURL(s3Endpoint, bucket, objectKey) : "";

  return (
    <div className="space-y-2.5 rounded-md border border-line p-3">
      <div className="flex items-center justify-between gap-3">
        <div className="flex min-w-0 items-center gap-2 text-sm">
          {isPublic ? <Globe className="size-4 shrink-0 text-warn" /> : <Lock className="size-4 shrink-0 text-faint" />}
          <div className="min-w-0">
            <div className="font-medium">{isPublic ? "Public" : "Private"}</div>
            <div className="truncate text-xs text-muted">
              {reason.kind === "bucket" && "The whole bucket is public."}
              {reason.kind === "folder" && <>Public through the folder <span className="font-mono">{reason.prefix}</span></>}
              {reason.kind === "self" && "Anyone with the URL can download it."}
              {reason.kind === "private" && "Only signed requests and share links."}
            </div>
          </div>
        </div>
        {(reason.kind === "private" || reason.kind === "self") && (
          <Button
            busy={busy}
            icon={isPublic ? <Lock className="size-4" /> : <Globe className="size-4" />}
            onClick={() => onChange(!isPublic)}
            className="shrink-0"
          >
            {isPublic ? "Make private" : "Make public"}
          </Button>
        )}
      </div>
      {isPublic && url && (
        <div className="flex items-center gap-1.5">
          <Input readOnly mono value={url} aria-label="Public URL" className="h-8 text-xs" onFocus={(e) => e.target.select()} />
          <IconButton
            label={copied ? "Copied" : "Copy URL"}
            className="size-8 shrink-0"
            onClick={() => copy(url)}
          >
            {copied ? <Check className="size-4 text-ok" /> : <Copy className="size-4" />}
          </IconButton>
        </div>
      )}
    </div>
  );
}

function Detail({
  bucket,
  objectKey,
  onClose,
  onShare,
  onDeleted,
  onDiff,
  onVersionsChanged,
  publicAccess,
  canWrite = true,
  leaveEditor,
}: {
  bucket: string;
  objectKey: string;
  onClose: () => void;
  onShare: (o: ObjectInfo) => void;
  onDeleted: () => void;
  onDiff?: (files: DiffFile[]) => void;
  /** A version was restored or removed: the listing may have changed. */
  onVersionsChanged?: () => void;
  /** Omitted until the bucket policy is known, and for users (anonymous access is an admin setting). */
  publicAccess?: { reason: PublicReason; s3Endpoint: string; busy: boolean; onChange: (on: boolean) => void };
  /** False in a bucket the session may only read: no delete. */
  canWrite?: boolean;
  /** Does it at once, or after asking if text being edited would be lost. */
  leaveEditor: (go: () => void) => void;
}) {
  const [info, setInfo] = useState<ObjectInfo | null>(null);
  const [confirm, setConfirm] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [downloaded, setDownloaded] = useState<number | null>(null);
  const [tab, setTab] = useState<DetailTab>("preview");
  const [fullscreen, setFullscreen] = useState(false);
  const toast = useToast();
  const { copy } = useCopy();

  async function download(o: ObjectInfo) {
    setDownloaded(0);
    try {
      await downloadObject(bucket, o, setDownloaded);
    } catch (e) {
      toast("error", errorText(e));
    } finally {
      setDownloaded(null);
    }
  }

  // Like the listing's Delete, this moves the file to the trash; only what is
  // already in the trash is deleted for good.
  const inTrash = objectKey.startsWith(TRASH);
  async function remove() {
    setDeleting(true);
    try {
      if (inTrash) {
        await api.deleteObjects(bucket, [objectKey], []);
        toast("ok", `${baseName(objectKey)} permanently deleted.`);
      } else {
        await api.trashObjects(bucket, [objectKey], []);
        toast("ok", `${baseName(objectKey)} moved to trash.`);
      }
      onDeleted();
    } catch (e) {
      toast("error", errorText(e));
      setDeleting(false);
    }
  }

  // A deleted object of a versioned bucket has no current version, only its history.
  const [gone, setGone] = useState(false);
  // A late answer about the object shown before must not replace this one's.
  const shown = useRef("");
  shown.current = `${bucket}/${objectKey}`;
  const refresh = useCallback(
    () =>
      api
        .stat(bucket, objectKey)
        .then((i) => {
          if (shown.current !== `${bucket}/${objectKey}`) return;
          setInfo(i);
          setGone(false);
        })
        .catch((e) => {
          if (shown.current !== `${bucket}/${objectKey}`) return;
          if (e instanceof ApiError && e.status === 404) {
            setInfo(null);
            setGone(true);
            setTab("versions");
          } else toast("error", errorText(e));
        }),
    [bucket, objectKey, toast],
  );

  useEffect(() => {
    setInfo(null);
    setGone(false);
    setTab("preview");
    refresh();
  }, [refresh]);

  const kind = info ? kindOf(info.key, info.contentType) : null;
  const canPreview = kind && kind !== "other" && kind !== "archive";

  const tabs: { id: DetailTab; label: string; icon: typeof Eye }[] = gone
    ? [{ id: "versions", label: "Versions", icon: History }]
    : [
        { id: "preview", label: "Preview", icon: Eye },
        { id: "metadata", label: "Metadata", icon: Tag },
        { id: "versions", label: "Versions", icon: History },
        { id: "info", label: "Details", icon: Info },
      ];

  return (
    <>
      <aside className="fixed inset-0 z-30 flex flex-col bg-surface sm:inset-y-0 sm:right-0 sm:left-auto sm:w-[28rem] sm:border-l sm:border-line sm:shadow-2xl">
        {/* Header */}
        <div className="flex items-center justify-between gap-3 border-b border-line px-5 py-3.5">
          <div className="min-w-0">
            <div className="label-strip">object</div>
            <div className="truncate font-mono text-sm font-medium" title={objectKey}>
              {baseName(objectKey)}
            </div>
          </div>
          <div className="flex items-center gap-1">
            {info && canPreview && (
              <IconButton label="Fullscreen preview" onClick={() => setFullscreen(true)}>
                <Maximize2 className="size-4" />
              </IconButton>
            )}
            {!gone && (
              <IconButton label="Open in new tab" onClick={() => window.open(api.downloadURL(bucket, objectKey, true), "_blank")}>
                <ExternalLink className="size-4" />
              </IconButton>
            )}
            <IconButton label="Close" onClick={onClose}>
              <X className="size-4" />
            </IconButton>
          </div>
        </div>

        {/* Tabs */}
        <div className="flex border-b border-line">
          {tabs.map((t) => (
            <button
              key={t.id}
              onClick={() => t.id !== tab && leaveEditor(() => setTab(t.id))}
              className={cx(
                "flex flex-1 items-center justify-center gap-1.5 py-2.5 text-xs font-medium transition-colors",
                tab === t.id
                  ? "border-b-2 border-accent text-accent-ink"
                  : "text-muted hover:text-ink hover:bg-sunken/50",
              )}
            >
              <t.icon className="size-3.5" />
              {t.label}
            </button>
          ))}
        </div>

        {/* Body */}
        <div className="flex-1 overflow-y-auto px-5 py-4">
          {gone ? (
            <VersionsPanel
              bucket={bucket}
              current={{ key: objectKey, size: 0, etag: "", lastModified: "" }}
              onDiff={onDiff}
              onChanged={() => {
                refresh();
                onVersionsChanged?.();
              }}
            />
          ) : !info ? (
            <Spinner className="mx-auto my-10" />
          ) : (
            <>
              {/* Preview tab */}
              {tab === "preview" && (
                <div className="space-y-4">
                  <Preview
                    bucket={bucket}
                    object={info}
                    canWrite={canWrite}
                    onSaved={refresh}
                  />
                  <div className="grid grid-cols-3 gap-2">
                    <Button icon={<Download className="size-4" />} busy={downloaded !== null} disabled={deleting} onClick={() => download(info)}>
                      {downloaded === null ? "Download" : info.size ? `${Math.floor((downloaded / info.size) * 100)}%` : "Download"}
                    </Button>
                    <Button icon={<Share2 className="size-4" />} disabled={deleting} onClick={() => onShare(info)}>
                      Share
                    </Button>
                    {canWrite && (
                      <Button variant="danger" icon={<Trash2 className="size-4" />} busy={deleting} onClick={() => setConfirm(true)}>
                        Delete
                      </Button>
                    )}
                  </div>
                  {publicAccess && <PublicAccess bucket={bucket} objectKey={objectKey} {...publicAccess} />}
                  {/* Quick info summary */}
                  <div className="grid grid-cols-2 gap-2 text-xs">
                    <div className="rounded-md border border-line px-3 py-2">
                      <div className="label-strip text-[10px]">size</div>
                      <div className="num font-medium text-ink">{bytes(info.size)}</div>
                    </div>
                    <div className="rounded-md border border-line px-3 py-2">
                      <div className="label-strip text-[10px]">type</div>
                      <div className="font-mono text-ink truncate" title={info.contentType}>{info.contentType || "—"}</div>
                    </div>
                    <div className="rounded-md border border-line px-3 py-2">
                      <div className="label-strip text-[10px]">modified</div>
                      <div className="text-ink">{dateTime(info.lastModified)}</div>
                    </div>
                    <div className="rounded-md border border-line px-3 py-2">
                      <div className="label-strip text-[10px]">etag</div>
                      <div className="font-mono text-ink truncate" title={info.etag}>{info.etag}</div>
                    </div>
                  </div>
                </div>
              )}

              {/* Metadata tab */}
              {tab === "metadata" && (
                <div className="space-y-5">
                  <MetadataEditor metadata={info.metadata ?? {}} />
                  <ChecksumsPanel checksums={info.checksums ?? {}} />
                  {info.partsCount ? (
                    <div className="space-y-2">
                      <span className="label-strip text-[10px]">multipart</span>
                      <div className="rounded-md border border-line px-3 py-2 text-xs">
                        <span className="text-muted">Parts: </span>
                        <span className="num font-medium text-ink">{info.partsCount}</span>
                      </div>
                    </div>
                  ) : null}
                </div>
              )}

              {tab === "versions" && (
                <VersionsPanel
                  bucket={bucket}
                  current={info}
                  onDiff={onDiff}
                  onChanged={() => {
                    refresh();
                    onVersionsChanged?.();
                  }}
                />
              )}

              {/* Info tab */}
              {tab === "info" && (
                <div className="space-y-4">
                  <dl className="divide-y divide-line rounded-md border border-line text-sm">
                    {([
                      ["Key", <span className="font-mono break-all">{info.key}</span>],
                      ["Size", <span className="num">{bytes(info.size)} ({count(info.size)} B)</span>],
                      ["Content-Type", <span className="font-mono">{info.contentType || "—"}</span>],
                      ["Last Modified", dateTime(info.lastModified)],
                      ["ETag", <span className="font-mono break-all">{info.etag}</span>],
                      ...(info.partsCount ? [["Parts", <span className="num">{info.partsCount}</span>]] : []),
                    ] as [string, ReactNode][]).map(([k, v]) => (
                      <div key={k} className="grid grid-cols-[7rem_1fr] gap-3 px-3 py-2">
                        <dt className="text-muted">{k}</dt>
                        <dd className="min-w-0 text-xs leading-5">{v}</dd>
                      </div>
                    ))}
                  </dl>

                  {/* All headers if available */}
                  {info.headers && Object.keys(info.headers).length > 0 && (
                    <div className="space-y-2">
                      <span className="label-strip text-[10px]">response headers</span>
                      <dl className="divide-y divide-line rounded-md border border-line text-xs">
                        {Object.entries(info.headers).map(([k, v]) => (
                          <div key={k} className="grid grid-cols-[9rem_1fr] gap-3 px-3 py-2">
                            <dt className="font-mono text-muted truncate" title={k}>{k}</dt>
                            <dd className="font-mono break-all text-ink">{v}</dd>
                          </div>
                        ))}
                      </dl>
                    </div>
                  )}

                  {/* Direct link */}
                  <div className="space-y-2">
                    <span className="label-strip text-[10px]">direct link</span>
                    <div className="flex gap-2">
                      <Input mono readOnly value={api.downloadURL(bucket, info.key)} className="text-xs" onFocus={(e) => e.target.select()} />
                      <IconButton
                        label="Copy link"
                        onClick={() => copy(window.location.origin + api.downloadURL(bucket, info.key), { done: "Link copied." })}
                      >
                        <Copy className="size-4" />
                      </IconButton>
                    </div>
                  </div>
                </div>
              )}
            </>
          )}
        </div>
        <Modal
          open={confirm}
          onClose={() => !deleting && setConfirm(false)}
          title="Delete object"
          footer={
            <>
              <Button disabled={deleting} onClick={() => setConfirm(false)}>
                Cancel
              </Button>
              <Button variant="danger" icon={<Trash2 className="size-4" />} busy={deleting} onClick={remove}>
                {inTrash ? (deleting ? "Deleting…" : "Delete permanently") : deleting ? "Moving to trash…" : "Move to Trash"}
              </Button>
            </>
          }
        >
          <p className="text-sm">
            {inTrash ? "Permanently delete" : "Move"} <span className="font-mono">{objectKey}</span>
            {inTrash ? "?" : " to trash?"}{" "}
            {inTrash
              ? info?.versionId
                ? "Its versions are kept: you can undo this from the Versions tab or Show deleted."
                : "It is already in the trash and cannot be restored."
              : "It can be restored from the Trash."}
          </p>
        </Modal>
      </aside>
      {fullscreen && info && <FullscreenPreview bucket={bucket} object={info} onClose={() => setFullscreen(false)} />}
    </>
  );
}

// --- File Diff Modal -------------------------------------------------------------------------

function FileDiffModal({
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

// --- page ------------------------------------------------------------------------------------

export function ExplorerPage() {
  const bucket = useParams().bucket!;
  const navigate = useNavigate();
  const [params, setParams] = useSearchParams();
  const prefix = params.get("prefix") ?? "";
  const [meta, setMeta] = useState<Bucket | null>(null);
  const [objects, setObjects] = useState<ObjectInfo[]>([]);
  const [prefixes, setPrefixes] = useState<string[]>([]);
  const [folderInfo, setFolderInfo] = useState<Record<string, FolderInfo>>({});
  const [next, setNext] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [search, setSearch] = useState("");
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [detail, setDetail] = useState<string | null>(null);
  const [sharing, setSharing] = useState<ObjectInfo | null>(null);
  const [diffFiles, setDiffFiles] = useState<DiffFile[] | null>(null);
  const [folderOpen, setFolderOpen] = useState(false);
  const [folderName, setFolderName] = useState("");
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [deletingSelected, setDeletingSelected] = useState(false);
  const [downloadingZip, setDownloadingZip] = useState(false);
  const [transferOpen, setTransferOpen] = useState(false);
  const [transferTargetBucket, setTransferTargetBucket] = useState(bucket);
  const [transferPrefix, setTransferPrefix] = useState("");
  const [transferMode, setTransferMode] = useState<"copy" | "move">("copy");
  const [transferBusy, setTransferBusy] = useState(false);
  // Files at the destination the transfer would replace, once the server said so.
  // Files that restoring the selection would replace, once the server found them.
  const [restoreConflict, setRestoreConflict] = useState<TransferConflict | null>(null);
  const [transferConflict, setTransferConflict] = useState<TransferConflict | null>(null);
  useEffect(() => setTransferConflict(null), [transferOpen, transferTargetBucket, transferPrefix, transferMode]);
  const [allBuckets, setAllBuckets] = useState<Bucket[]>([]);
  const [uploads] = useState(() => {
    const queue = new UploadQueue<globalThis.File>(UPLOADS_AT_ONCE, errorText);
    // Uploads go on after leaving this page, but not after closing the panel.
    queue.subscribe(() => runningUploads.set(queue, queue.getSummary().pending > 0 ? "the files still uploading" : undefined));
    return queue;
  });
  // Chosen files whose names are taken, until the user says what to do.
  const [uploadConflict, setUploadConflict] = useState<(UploadPlan<globalThis.File> & { start: (files: globalThis.File[], replace: boolean) => void }) | null>(null);

  // Text being edited is lost by closing the drawer, showing something else in
  // it, or leaving the folder or the page: ask first.
  const [leaving, setLeaving] = useState<{ go: () => void } | null>(null);
  const leaveEditor = (go: () => void) => (unsavedEdits.list().length > 0 ? setLeaving({ go }) : go());
  const showDetail = (key: string | null) => key !== detail && leaveEditor(() => setDetail(key));
  const blocker = useBlocker(
    ({ currentLocation: from, nextLocation: to }) => unsavedEdits.list().length > 0 && (from.pathname !== to.pathname || from.search !== to.search),
  );
  const [dragging, setDragging] = useState(false);
  const { copied: copiedPath, copy } = useCopy();
  const [analyticsOpen, setAnalyticsOpen] = useState(false);
  const [s3Endpoint, setS3Endpoint] = useState("");
  const [publicBusy, setPublicBusy] = useState(false);

  useEffect(() => {
    api.info().then((i) => setS3Endpoint(i.s3Endpoint)).catch(() => {});
  }, []);

  /** Opens or closes anonymous read access to folders and objects, all in one change. */
  async function setPublic(keys: string[], on: boolean) {
    setPublicBusy(true);
    try {
      // The policy is replaced whole: start from the stored one, not from what
      // this page loaded a while ago.
      const { policy } = await api.bucket(bucket);
      const saved = await api.setPolicy(bucket, withPublic(policy, keys, on));
      if (bucketRef.current === bucket) setMeta(saved);
      const what = (list: string[]) => (list.length === 1 ? baseName(list[0]) || list[0] : `${count(list.length)} items`);
      const open = on ? [] : stillPublic(saved.policy, keys);
      const changed = keys.filter((k) => !open.some((o) => o.key === k));
      if (changed.length > 0) toast("ok", `${what(changed)} ${changed.length === 1 ? "is" : "are"} now ${on ? "public" : "private"}.`);
      if (open.length > 0) {
        const from = open[0].reason.kind === "folder" ? open[0].reason.prefix || "the whole bucket" : "the whole bucket";
        toast("error", `${what(open.map((o) => o.key))} ${open.length === 1 ? "is" : "are"} still public, because ${from} is. Make that private instead.`);
      }
    } catch (e) {
      toast("error", errorText(e));
    } finally {
      setPublicBusy(false);
    }
  }
  const isPublicKey = (key: string) => !!meta && publicReason(meta.policy, key).kind !== "private";
  const [viewMode, setViewMode] = useState<"list" | "grid">("list");
  const [filterKind, setFilterKind] = useState<Kind | "large" | "today" | null>(null);
  // Versioned buckets: objects of this folder whose latest version is a delete marker.
  const [showDeleted, setShowDeleted] = useState(false);
  const [deletedObjects, setDeletedObjects] = useState<ObjectInfo[] | null>(null);
  const [undeleting, setUndeleting] = useState<string | null>(null);
  const [restoring, setRestoring] = useState(false);
  const [confirmEmptyTrash, setConfirmEmptyTrash] = useState(false);
  const [emptyingTrash, setEmptyingTrash] = useState(false);
  const fileInput = useRef<HTMLInputElement>(null);
  const searchInput = useRef<HTMLInputElement>(null);
  const inTrashRef = useRef(false); // nothing is uploaded into the trash (set below)
  const toast = useToast();
  // Users see no bucket settings and cannot change anonymous access; in a
  // bucket they may only read, nothing that writes is offered. The server
  // refuses all of it anyway.
  const isAdmin = useIsAdmin();
  const canWrite = isAdmin || meta?.access === "write";

  useEffect(() => {
    api.buckets().then(setAllBuckets).catch(() => {});
  }, []);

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

  // The server copies the data (folders with everything inside). A move within
  // the bucket is a rename; to another bucket, the originals go to the trash
  // once their copy is in place.
  async function executeTransfer() {
    setTransferBusy(true);
    const move = transferMode === "move";
    try {
      const items = [...selected];
      const { copied, trashed } = await api.copyObjects(bucket, {
        keys: items.filter((k) => !k.endsWith("/")),
        prefixes: items.filter((k) => k.endsWith("/")),
        targetBucket: transferTargetBucket,
        targetPrefix: transferPrefix.trim(),
        move,
        replace: !!transferConflict,
      });
      const files = `${count(copied)} file${copied === 1 ? "" : "s"}`;
      toast("ok", !move ? `Copied ${files}.` : trashed > 0 ? `Moved ${files}. The originals are in the Trash.` : `Moved ${files}.`);
      setTransferOpen(false);
      setSelected(new Set());
    } catch (e) {
      if (e instanceof ApiError && e.code === "target_exists") {
        setTransferConflict(e.data as unknown as TransferConflict);
        return;
      }
      toast("error", errorText(e));
    } finally {
      setTransferBusy(false);
      load(); // a failed transfer may have done part of the work
    }
  }

  // Listings can resolve out of order (quick clicks between folders, typing a
  // search): only the latest one may update the page.
  const loadSeq = useRef(0);
  // Folder totals of another bucket must not show here.
  const bucketRef = useRef(bucket);
  useEffect(() => {
    bucketRef.current = bucket;
    setFolderInfo({});
  }, [bucket]);
  const load = useCallback(
    async (after?: string) => {
      const seq = ++loadSeq.current;
      const current = () => seq === loadSeq.current;
      setLoading(true);
      // "Load more" must not continue another folder's (or search's) listing.
      if (!after) setNext(null);
      // A fresh listing also refreshes the object count and size in the
      // header, so they follow uploads, deletes and the refresh button.
      if (!after)
        api
          .bucket(bucket)
          .then((m) => current() && setMeta(m))
          .catch((e) => current() && toast("error", errorText(e)));
      try {
        const page = await api.objects(bucket, { prefix, after, search: search || undefined, limit: 200 });
        if (!current()) return;
        // Skip the folder marker itself and, outside the trash, the trash: it
        // has its own panel, and browsing into it invites deleting from it.
        const visible = (k: string) => prefix.startsWith(TRASH) || !k.startsWith(TRASH);
        const files = page.objects.filter((o) => o.key !== prefix && visible(o.key));
        const folders = page.prefixes.filter(visible);
        setObjects((cur) => (after ? [...cur, ...files] : files));
        setPrefixes((cur) => (after ? [...cur, ...folders] : folders));
        setNext(page.truncated ? (page.nextAfter ?? null) : null);
        // Folder totals cost a pass over each folder's content: the listing
        // shows first, and they fill in when ready. They are keyed by full
        // folder path, so totals that arrive late (after "Load more" or a
        // refresh) still belong to their folder: they are merged, not
        // dropped, as long as the page still shows the same bucket.
        if (folders.length > 0)
          api
            .folderUsage(bucket, folders)
            .then((f) => bucketRef.current === bucket && setFolderInfo((cur) => ({ ...cur, ...f })))
            .catch(() => {}); // totals are a nicety; the listing stands without them
      } catch (e) {
        if (current()) toast("error", errorText(e));
      } finally {
        if (current()) setLoading(false);
      }
    },
    [bucket, prefix, search, toast],
  );

  useEffect(() => {
    setSelected(new Set());
    const t = setTimeout(() => load(), search ? 250 : 0);
    return () => clearTimeout(t);
  }, [load, search]);

  const loadDeleted = useCallback(() => {
    setDeletedObjects(null);
    api
      .objects(bucket, { prefix, deleted: true, limit: 500 })
      .then((page) => setDeletedObjects(page.objects))
      .catch((e) => toast("error", errorText(e)));
  }, [bucket, prefix, toast]);
  useEffect(() => {
    if (showDeleted) loadDeleted();
  }, [showDeleted, loadDeleted]);

  /** Brings a deleted object back by removing the delete marker that hides it. */
  async function undelete(o: ObjectInfo) {
    if (!o.versionId) return;
    setUndeleting(o.key);
    try {
      await api.deleteVersion(bucket, o.key, o.versionId);
      toast("ok", `${baseName(o.key)} restored.`);
      setDeletedObjects((cur) => cur?.filter((x) => x.key !== o.key) ?? null);
      load();
    } catch (e) {
      toast("error", errorText(e));
    } finally {
      setUndeleting(null);
    }
  }

  // The share dialog reports an object's live links; its row marker follows.
  const updateShares = useCallback((key: string, links: ShareLink[]) => {
    const last = links.reduce<string | undefined>((m, l) => (!m || l.expiresAt > m ? l.expiresAt : m), undefined);
    setObjects((cur) => cur.map((o) => (o.key === key ? { ...o, shares: links.length, shareExpiresAt: last } : o)));
  }, []);

  // Share markers count down, and drop when a link expires.
  const [clock, setClock] = useState(Date.now());
  useEffect(() => {
    const t = setInterval(() => setClock(Date.now()), 30000);
    return () => clearInterval(t);
  }, []);

  // Keyboard shortcuts: "/" focuses search, "u" opens the file picker.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!isShortcut(e)) return;
      if (e.key === "/") {
        e.preventDefault();
        searchInput.current?.focus();
      } else if (e.key === "u" && !inTrashRef.current) {
        fileInput.current?.click();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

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
      if (plan.taken.length > 0) setUploadConflict({ ...plan, start });
      else start(plan.fresh, false);
    } catch (e) {
      toast("error", `Nothing was uploaded: ${errorText(e)}`);
    }
  }

  // Drag and drop of files onto the whole window.
  const uploadRef = useRef(upload);
  uploadRef.current = upload;
  useEffect(() => {
    let hide: ReturnType<typeof setTimeout> | undefined;
    const hasFiles = (e: globalThis.DragEvent) => !!e.dataTransfer?.types.includes("Files");
    const stop = () => {
      clearTimeout(hide);
      setDragging(false);
    };
    const onOver = (e: globalThis.DragEvent) => {
      if (!hasFiles(e) || inTrashRef.current || document.querySelector("dialog[open]")) return;
      e.preventDefault();
      setDragging(true);
      clearTimeout(hide);
      hide = setTimeout(stop, 800);
    };
    const onLeave = (e: globalThis.DragEvent) => {
      if (!e.relatedTarget) stop();
    };
    const onDrop = (e: globalThis.DragEvent) => {
      if (!hasFiles(e)) return;
      e.preventDefault(); // also keeps the browser from opening the file
      stop();
      if (inTrashRef.current || document.querySelector("dialog[open]")) return;
      if (e.dataTransfer?.files.length) uploadRef.current(e.dataTransfer.files);
    };
    window.addEventListener("dragover", onOver);
    window.addEventListener("dragleave", onLeave);
    window.addEventListener("drop", onDrop);
    window.addEventListener("dragend", stop);
    return () => {
      stop();
      window.removeEventListener("dragover", onOver);
      window.removeEventListener("dragleave", onLeave);
      window.removeEventListener("drop", onDrop);
      window.removeEventListener("dragend", stop);
    };
  }, []);

  const crumbs = useMemo(() => {
    const parts = prefix.split("/").filter(Boolean);
    return parts.map((p, i) => ({
      name: i === 0 && prefix.startsWith(TRASH) ? "Trash" : p,
      prefix: parts.slice(0, i + 1).join("/") + "/",
    }));
  }, [prefix]);
  // Inside the trash: deleting is for good, and selections can be restored.
  const trashView = prefix.startsWith(TRASH);
  // Nothing is uploaded into the trash, nor into a bucket the session may only read.
  inTrashRef.current = trashView || !canWrite;

  const parentPrefix = useMemo(() => {
    if (!prefix) return null;
    const parts = prefix.replace(/\/$/, "").split("/");
    parts.pop();
    return parts.length > 0 ? parts.join("/") + "/" : "";
  }, [prefix]);

  const currentPath = prefix ? `${bucket}/${prefix}` : `${bucket}`;

  function copyCurrentPath() {
    copy(currentPath, { done: `Path copied: ${currentPath}` });
  }

  const goTo = (p: string) => {
    setSearch("");
    setParams(p ? { prefix: p } : {});
  };
  const toggle = (k: string) =>
    setSelected((s) => {
      const n = new Set(s);
      if (n.has(k)) n.delete(k);
      else n.add(k);
      return n;
    });
  // --- filter logic ---
  const filteredObjects = useMemo(() => {
    if (!filterKind) return objects;
    const now = Date.now();
    return objects.filter((o) => {
      if (filterKind === "large") return o.size > 100 * 1024 * 1024;
      if (filterKind === "today") return now - new Date(o.lastModified).getTime() < 86400000;
      return kindOf(o.key, o.contentType) === filterKind;
    });
  }, [objects, filterKind]);

  const displayedObjects = filteredObjects;
  const displayedPrefixes = filterKind ? [] : prefixes;

  const allKeys = [...displayedPrefixes, ...displayedObjects.map((o) => o.key)];
  const allSelected = allKeys.length > 0 && allKeys.every((k) => selected.has(k));

  // --- trash helpers ---
  // The trash is browsed like any folder: deleted files keep their path under
  // .trash/, and the server moves them in and out.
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
      setSelected(new Set());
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
      setSelected(new Set());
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
  async function setTrashRetention(days: number) {
    try {
      setMeta(await api.setTrashRetention(bucket, days));
      toast("ok", days === 0 ? "Deleted files are kept until the trash is emptied." : `Deleted files are removed after ${days} days in the trash.`);
    } catch (e) {
      toast("error", errorText(e));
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


  async function createFolder() {
    const name = folderName.trim().replace(/^\/+|\/+$/g, "");
    if (!name) return;
    try {
      await api.createFolder(bucket, prefix + name + "/");
      setFolderOpen(false);
      setFolderName("");
      goTo(prefix + name + "/");
    } catch (e) {
      toast("error", errorText(e));
    }
  }

  const access = meta ? accessLabel(meta) : null;
  const empty = !loading && displayedObjects.length === 0 && displayedPrefixes.length === 0;

  const FILTER_CHIPS: { id: Kind | "large" | "today"; label: string; icon: typeof FileImage }[] = [
    { id: "image", label: "Images", icon: FileImage },
    { id: "pdf", label: "PDFs", icon: FileText },
    { id: "video", label: "Videos", icon: FileVideo },
    { id: "code", label: "Code", icon: FileCode },
    { id: "archive", label: "Archives", icon: FileArchive },
    { id: "large", label: "> 100 MB", icon: Filter },
    { id: "today", label: "Modified today", icon: History },
  ];

  return (
    <div className="relative">
      {/* Bucket Header */}
      <div className="mb-5 flex flex-col gap-4 lg:flex-row lg:items-center lg:justify-between">
        <div className="min-w-0">
          <div className="flex items-center gap-2.5">
            <div className="flex size-8 shrink-0 items-center justify-center rounded-md bg-accent/10 text-accent">
              <BinMark className="size-5" />
            </div>
            <h1 className="truncate font-mono text-2xl font-bold tracking-tight text-ink">{bucket}</h1>
          </div>
          {meta && (
            <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted">
              <span>Created on: {dateTime(meta.createdAt)}</span>
              <span>·</span>
              <span>
                Access: <strong className="font-semibold uppercase tracking-wider text-ink">{access?.text ?? "PRIVATE"}</strong>
              </span>
              <span>·</span>
              <span>
                {bytes(meta.size)} - {count(meta.objects)} {meta.versioning ? "Versions" : "Objects"}
              </span>
              {meta.versioning && (
                <>
                  <span>·</span>
                  <span>versioning {meta.versioning.toLowerCase()}</span>
                </>
              )}
              {meta.quotaBytes > 0 && (
                <>
                  <span>·</span>
                  <span>quota {bytes(meta.quotaBytes)}</span>
                </>
              )}
            </div>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button icon={<RefreshCw className={cx("size-4", loading && "animate-spin")} />} onClick={() => load()}>
            Refresh
          </Button>
          <Link to={`/connect?bucket=${encodeURIComponent(bucket)}`} className="contents">
            <Button icon={<Code2 className="size-4 text-accent" />}>Connect SDK</Button>
          </Link>
          <Button icon={<BarChart3 className="size-4 text-emerald-400" />} onClick={() => setAnalyticsOpen(true)}>Analytics</Button>
          <Button
            icon={<Archive className="size-4 text-amber-400" />}
            aria-pressed={trashView}
            className={cx(trashView && "border-amber-500/50 bg-amber-500/10")}
            onClick={() => goTo(trashView ? "" : TRASH)}
          >
            Trash
          </Button>
          {meta?.versioning && (
            <Button icon={<History className="size-4" />} aria-pressed={showDeleted} onClick={() => setShowDeleted((v) => !v)}>
              Deleted files
            </Button>
          )}
          {isAdmin && (
            <Link to={`/buckets/${encodeURIComponent(bucket)}/settings`} className="contents">
              <Button icon={<Settings2 className="size-4" />}>Settings</Button>
            </Link>
          )}
          {!trashView && canWrite && (
            <Button variant="primary" icon={<Upload className="size-4" />} onClick={() => fileInput.current?.click()}>
              Upload
            </Button>
          )}
        </div>
      </div>
      <input ref={fileInput} type="file" name="files" multiple hidden onChange={(e) => {
          if (e.target.files) upload(e.target.files);
          e.target.value = ""; // so picking the same file again still uploads it
        }} />

      {/* Navigation / Path Toolbar */}
      <div className="mb-3 flex flex-wrap items-center gap-2">
        {/* Back button */}
        <button
          type="button"
          onClick={() => (parentPrefix !== null ? goTo(parentPrefix) : navigate("/buckets"))}
          title={parentPrefix !== null ? "Go to parent folder" : "Back to buckets"}
          aria-label="Back"
          className="flex size-9 shrink-0 items-center justify-center rounded-md border border-line-strong bg-surface text-ink transition-colors hover:bg-sunken"
        >
          <ChevronLeft className="size-4" />
        </button>

        {/* Path container with integrated copy button */}
        <div className="flex h-9 min-w-44 flex-1 items-center justify-between rounded-md border border-line-strong bg-surface px-3 text-sm">
          <nav className="flex min-w-0 items-center gap-1 overflow-x-auto font-mono text-sm" aria-label="Folders">
            <button
              onClick={() => goTo("")}
              className={cx(
                "shrink-0 rounded px-1.5 py-0.5 transition-colors hover:bg-sunken",
                !prefix ? "font-semibold text-ink" : "text-muted hover:text-ink",
              )}
            >
              {bucket}
            </button>
            {crumbs.map((c, i) => (
              <span key={c.prefix} className="flex shrink-0 items-center gap-1">
                <span className="text-faint">/</span>
                <button
                  onClick={() => goTo(c.prefix)}
                  className={cx(
                    "max-w-48 truncate rounded px-1.5 py-0.5 transition-colors hover:bg-sunken",
                    i === crumbs.length - 1 ? "font-semibold text-ink" : "text-muted hover:text-ink",
                  )}
                >
                  {c.name}
                </button>
              </span>
            ))}
          </nav>

          {/* Copy path button */}
          <button
            type="button"
            onClick={copyCurrentPath}
            title={`Copy path (${currentPath})`}
            aria-label="Copy path"
            className="ml-2 flex size-6 shrink-0 items-center justify-center rounded text-muted transition-colors hover:bg-sunken hover:text-ink focus:outline-none"
          >
            {copiedPath ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5" />}
          </button>
        </div>

        {/* Create new path button */}
        {!trashView && canWrite && (
          <Button icon={<FolderPlus className="size-4" />} onClick={() => setFolderOpen(true)} className="shrink-0">
            Create new path
          </Button>
        )}

        {/* Search */}
        <div className="relative w-full sm:w-56">
          <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-faint" />
          <Input
            ref={searchInput}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder={prefix ? "Search in folder…" : "Search objects…"}
            className="h-9 pr-8 pl-9"
          />
          <kbd className="pointer-events-none absolute top-1/2 right-2.5 hidden -translate-y-1/2 rounded border border-line px-1 font-mono text-[10px] text-faint sm:block">/</kbd>
        </div>
      </div>

      {/* Filter chips + view toggle */}
      <div className="mb-3 flex flex-wrap items-center gap-2">
        {FILTER_CHIPS.map((chip) => (
          <button
            key={chip.id}
            type="button"
            onClick={() => setFilterKind(filterKind === chip.id ? null : chip.id)}
            className={cx(
              "flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium transition-colors",
              filterKind === chip.id
                ? "border-accent bg-accent/15 text-accent"
                : "border-line bg-surface text-muted hover:text-ink hover:bg-sunken",
            )}
          >
            <chip.icon className="size-3" />
            {chip.label}
          </button>
        ))}
        <div className="ml-auto flex items-center gap-1">
          <button
            type="button"
            onClick={() => setViewMode("list")}
            title="List view"
            className={cx(
              "flex size-8 items-center justify-center rounded-md border transition-colors",
              viewMode === "list" ? "border-accent bg-accent/15 text-accent" : "border-line text-muted hover:text-ink",
            )}
          >
            <LayoutList className="size-4" />
          </button>
          <button
            type="button"
            onClick={() => setViewMode("grid")}
            title="Grid / Gallery view"
            className={cx(
              "flex size-8 items-center justify-center rounded-md border transition-colors",
              viewMode === "grid" ? "border-accent bg-accent/15 text-accent" : "border-line text-muted hover:text-ink",
            )}
          >
            <LayoutGrid className="size-4" />
          </button>
        </div>
      </div>

      {/* Trash banner */}
      {trashView && (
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
            <Button onClick={() => goTo("")}>Close</Button>
            {!empty && canWrite && (
              <Button variant="danger" icon={<Trash2 className="size-4" />} onClick={() => setConfirmEmptyTrash(true)}>
                Empty Trash
              </Button>
            )}
          </div>
        </div>
      )}

      {showDeleted && (
        <div className="mb-4 space-y-3 rounded-card border border-line bg-sunken/30 p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2 text-sm font-semibold">
              <History className="size-4 text-faint" />
              Deleted files in <span className="font-mono">{prefix || bucket}</span>
              {deletedObjects && <span className="font-normal text-muted">({count(deletedObjects.length)})</span>}
            </div>
            <Button onClick={() => setShowDeleted(false)}>Close</Button>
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
                    onClick={() => showDetail(o.key)}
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
      )}

      {/* Selection bar */}
      {selected.size > 0 && (
        <div className="mb-3 flex flex-wrap items-center justify-between gap-3 rounded-md border border-accent/30 bg-accent-soft px-4 py-2 text-sm">
          <span className="font-medium text-accent-ink">{count(selected.size)} selected</span>
          {trashView ? (
            <div className="flex flex-wrap items-center gap-2">
              {canWrite && (
                <Button variant="primary" icon={<Undo2 className="size-4" />} busy={restoring} onClick={() => restoreSelected()}>
                  {restoring ? "Restoring…" : "Restore"}
                </Button>
              )}
              <Button variant="ghost" onClick={() => setSelected(new Set())}>
                Clear
              </Button>
              {canWrite && (
                <Button variant="danger" icon={<Trash2 className="size-4" />} busy={deletingSelected} onClick={() => setConfirmDelete(true)}>
                  Delete permanently
                </Button>
              )}
            </div>
          ) : (
          <div className="flex flex-wrap items-center gap-2">
            {selected.size === 2 && ![...selected].some((k) => k.endsWith("/")) && (
              <Button
                icon={<GitCompare className="size-4" />}
                onClick={() => setDiffFiles(Array.from(selected, (key) => ({ key })))}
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
                    setSharing(st);
                  } catch {
                    setSharing({ key, size: 0, etag: "", lastModified: new Date().toISOString() });
                  }
                }}
              >
                Share URL
              </Button>
            )}
            {isAdmin && meta?.policy.mode !== "public" && (() => {
              const keys = [...selected];
              const anyPrivate = keys.some((k) => !isPublicKey(k));
              return (
                <Button
                  icon={anyPrivate ? <Globe className="size-4" /> : <Lock className="size-4" />}
                  busy={publicBusy}
                  onClick={() => setPublic(keys, anyPrivate)}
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
              onClick={() => {
                setTransferTargetBucket(bucket);
                setTransferPrefix(prefix);
                setTransferOpen(true);
              }}
            >
              Copy / Move
            </Button>
            <Button variant="ghost" onClick={() => setSelected(new Set())}>
              Clear
            </Button>
            {canWrite && (
              <Button variant="danger" icon={<Trash2 className="size-4" />} busy={deletingSelected} onClick={() => setConfirmDelete(true)}>
                Delete
              </Button>
            )}
          </div>
          )}
        </div>
      )}

      {/* Listing */}
      <div className="overflow-hidden rounded-card border border-line bg-surface">
        {empty ? (
          <EmptyState
            title={search ? "Nothing matches" : trashView ? "Trash is empty" : prefix ? "This folder is empty" : "This bucket is empty"}
            body={
              search ? `No object under this folder contains “${search}”.`
              : trashView ? "Deleted files show up here, where they can be restored."
              : canWrite ? "Drop files anywhere on this page, or use the Upload button."
              : "Your account may read this bucket, not add to it."
            }
            action={
              !search && !trashView && canWrite && (
                <Button variant="primary" icon={<Upload className="size-4" />} onClick={() => fileInput.current?.click()}>
                  Upload files
                </Button>
              )
            }
          />
        ) : viewMode === "grid" ? (
          <div className="p-4">
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 xl:grid-cols-6">
              {displayedPrefixes.map((p) => {
                const folderPublic = isPublicKey(p);
                return (
                  <div
                    key={p}
                    onClick={() => goTo(p)}
                    className="group relative flex cursor-pointer flex-col items-center justify-center rounded-lg border border-line bg-surface p-4 text-center transition-colors hover:border-accent/40 hover:bg-sunken/60"
                  >
                    <div
                      className="absolute top-2 left-2"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <input
                        type="checkbox"
                        name="selected"
                        aria-label={`Select ${p}`}
                        checked={selected.has(p)}
                        onChange={() => toggle(p)}
                        className="size-4 accent-[var(--accent)]"
                      />
                    </div>
                    {folderPublic && (
                      <div className="absolute top-2 right-2">
                        <span title="Public"><Globe className="size-3.5 text-warn" /></span>
                      </div>
                    )}
                    {isAdmin && meta?.policy.mode !== "public" && (
                      <div className="absolute bottom-2 right-2 opacity-0 group-hover:opacity-100 transition-opacity" onClick={(e) => e.stopPropagation()}>
                        <button
                          type="button"
                          onClick={() => setPublic([p], !folderPublic)}
                          title={folderPublic ? "Make private" : "Make public"}
                          className="flex size-6 items-center justify-center rounded-full bg-surface/90 text-muted shadow hover:text-accent backdrop-blur transition-colors"
                        >
                          {folderPublic ? <Lock className="size-3" /> : <Globe className="size-3" />}
                        </button>
                      </div>
                    )}
                    <Folder className="size-10 fill-amber-400 text-amber-500 mb-2" />
                    <span className="w-full truncate text-xs font-medium text-ink group-hover:text-accent-ink" title={p}>
                      {search ? p : baseName(p)}/
                    </span>
                    {folderInfo[p] && (
                      <span className="mt-1 text-[11px] text-muted">
                        {bytes(folderInfo[p].size)} · {count(folderInfo[p].objects)} item{folderInfo[p].objects === 1 ? "" : "s"}
                      </span>
                    )}
                  </div>
                );
              })}
              {displayedObjects.map((o) => {
                const kind = kindOf(o.key, o.contentType);
                const Icon = kindIcons[kind];
                const isImg = kind === "image";
                const isSelected = selected.has(o.key);
                const gridObjPublic = isPublicKey(o.key);
                return (
                  <div
                    key={o.key}
                    onClick={() => showDetail(o.key)}
                    className={cx(
                      "group relative flex cursor-pointer flex-col overflow-hidden rounded-lg border transition-all hover:shadow-md",
                      isSelected
                        ? "border-accent bg-accent/5 ring-1 ring-accent"
                        : detail === o.key
                        ? "border-accent bg-accent-soft/40"
                        : "border-line bg-surface hover:border-line-strong hover:bg-sunken/40"
                    )}
                  >
                    <div
                      className="absolute top-2 left-2 z-10"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <input
                        type="checkbox"
                        name="selected"
                        aria-label={`Select ${o.key}`}
                        checked={isSelected}
                        onChange={() => toggle(o.key)}
                        className="size-4 accent-[var(--accent)]"
                      />
                    </div>
                    <div className="absolute top-2 right-2 z-10 flex items-center gap-1">
                      {gridObjPublic && <span title="Public"><Globe className="size-3.5 text-warn" /></span>}
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          setSharing(o);
                        }}
                        className="flex size-7 items-center justify-center rounded-full bg-surface/90 text-muted shadow hover:text-accent backdrop-blur transition-colors opacity-0 group-hover:opacity-100 transition-opacity"
                        title="Share Presigned URL"
                      >
                        <Share2 className="size-3.5" />
                      </button>
                    </div>
                    <div className="flex h-28 w-full items-center justify-center overflow-hidden bg-sunken/80">
                      {isImg ? (
                        <img
                          src={api.downloadURL(bucket, o.key, true)}
                          alt={baseName(o.key)}
                          loading="lazy"
                          className="h-full w-full object-cover transition-transform duration-200 group-hover:scale-105"
                        />
                      ) : (
                        <Icon className="size-10 text-muted transition-colors group-hover:text-accent" />
                      )}
                    </div>
                    <div className="p-2.5">
                      <div className="truncate text-xs font-medium text-ink" title={o.key}>
                        {search ? o.key : baseName(o.key)}
                      </div>
                      <div className="mt-1 flex items-center justify-between text-[11px] text-muted">
                        <span>{bytes(o.size)}</span>
                        <span>{relative(o.lastModified)}</span>
                      </div>
                    </div>
                  </div>
                );
              })}
            </div>
          </div>
        ) : (
          <table className="w-full text-sm">
            <thead className="border-b border-line bg-sunken/60 text-left">
              <tr className="label-strip">
                <th className="w-10 py-2 pl-4">
                  <input
                    type="checkbox"
                    name="select-all"
                    aria-label="Select all"
                    checked={allSelected}
                    onChange={() => setSelected(allSelected ? new Set() : new Set(allKeys))}
                    className="size-4 accent-[var(--accent)]"
                  />
                </th>
                <th className="py-2 pr-3 font-semibold text-ink">▲ Name</th>
                <th className="hidden w-44 py-2 pr-4 font-normal md:table-cell">Last Modified</th>
                <th className="hidden w-36 py-2 pr-4 text-right font-normal sm:table-cell">Size</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-line">
              {displayedPrefixes.map((p) => {
                const folderPublic = isPublicKey(p);
                const info = folderInfo[p];
                return (
                  <tr key={p} className="group hover:bg-sunken/60">
                    <td className="py-2.5 pl-4">
                      <input type="checkbox" name="selected" aria-label={`Select ${p}`} checked={selected.has(p)} onChange={() => toggle(p)} className="size-4 accent-[var(--accent)]" />
                    </td>
                    <td className="py-2.5 pr-3">
                      <button onClick={() => goTo(p)} className="flex max-w-full items-center gap-2.5 text-left">
                        <Folder className="size-4 shrink-0 fill-amber-400 text-amber-500" />
                        <span className="truncate font-medium text-ink group-hover:text-accent-ink">{search ? p : baseName(p)}/</span>
                        {folderPublic && <span title="Public"><Globe className="size-3 shrink-0 text-warn" /></span>}
                      </button>
                      {info && (
                        <div className="num mt-0.5 pl-6.5 text-[11px] text-muted sm:hidden">
                          {bytes(info.size)}{info.lastModified && <> · {relative(info.lastModified)}</>}
                        </div>
                      )}
                    </td>
                    {info?.lastModified ? (
                      <td className="hidden py-2.5 pr-4 text-muted md:table-cell" title={dateTime(info.lastModified)}>
                        {dateTime(info.lastModified)}
                      </td>
                    ) : (
                      <td className="hidden py-2.5 pr-4 text-faint md:table-cell">-</td>
                    )}
                    <td className="hidden py-2.5 pr-4 text-right sm:table-cell">
                      <div className="flex items-center justify-end gap-1.5">
                        {info ? (
                          <span className="num text-muted" title={`${count(info.objects)} item${info.objects === 1 ? "" : "s"}`}>
                            {bytes(info.size)}
                          </span>
                        ) : (
                          <span className="text-faint">-</span>
                        )}
                        {isAdmin && meta?.policy.mode !== "public" && (
                          <IconButton
                            label={folderPublic ? "Make private" : "Make public"}
                            onClick={(e) => { e.stopPropagation(); setPublic([p], !folderPublic); }}
                            className="opacity-0 group-hover:opacity-100 transition-opacity size-7"
                          >
                            {folderPublic ? <Lock className="size-3.5 text-muted" /> : <Globe className="size-3.5 text-muted" />}
                          </IconButton>
                        )}
                      </div>
                    </td>
                  </tr>
                );
              })}
              {displayedObjects.map((o) => {
                const Icon = kindIcons[kindOf(o.key, o.contentType)];
                const objPublic = isPublicKey(o.key);
                return (
                  <tr key={o.key} className={cx("group cursor-pointer hover:bg-sunken/60", detail === o.key && "bg-accent-soft/60")} onClick={() => showDetail(o.key)}>
                    <td className="py-2.5 pl-4" onClick={(e) => e.stopPropagation()}>
                      <input type="checkbox" name="selected" aria-label={`Select ${o.key}`} checked={selected.has(o.key)} onChange={() => toggle(o.key)} className="size-4 accent-[var(--accent)]" />
                    </td>
                    <td className="max-w-0 py-2.5 pr-3">
                      <div className="flex items-center gap-2.5">
                        <Icon className="size-4 shrink-0 text-faint" />
                        <span className="truncate font-medium text-ink" title={o.key}>
                          {search ? o.key : baseName(o.key)}
                        </span>
                        {objPublic && <span title="Public"><Globe className="size-3 shrink-0 text-warn" /></span>}
                        {!!o.shares && o.shareExpiresAt && new Date(o.shareExpiresAt).getTime() > clock && (
                          <button
                            type="button"
                            onClick={(e) => {
                              e.stopPropagation();
                              setSharing(o);
                            }}
                            className="inline-flex shrink-0 items-center gap-1 rounded-full border border-accent/30 bg-accent-soft px-2 py-0.5 text-[11px] font-medium text-accent-ink hover:border-accent"
                            title={`${o.shares} active share link${o.shares === 1 ? "" : "s"}; the last one works until ${dateTime(o.shareExpiresAt)}`}
                          >
                            <Link2 className="size-3" />
                            Shared{o.shares > 1 ? ` ×${o.shares}` : ""} · {timeLeft(o.shareExpiresAt, clock)}
                          </button>
                        )}
                      </div>
                      <div className="num mt-0.5 pl-6.5 text-[11px] text-muted sm:hidden">
                        {bytes(o.size)} · {relative(o.lastModified)}
                      </div>
                    </td>
                    <td className="hidden py-2.5 pr-4 text-muted md:table-cell" title={dateTime(o.lastModified)}>
                      {dateTime(o.lastModified)}
                    </td>
                    <td className="num hidden py-2.5 pr-4 text-right text-muted sm:table-cell">
                      <div className="flex items-center justify-end gap-1.5">
                        <span>{bytes(o.size)}</span>
                        <IconButton
                          label="Share"
                          onClick={(e) => {
                            e.stopPropagation();
                            setSharing(o);
                          }}
                          className="opacity-0 group-hover:opacity-100 hover:text-accent transition-opacity size-7"
                        >
                          <Share2 className="size-3.5" />
                        </IconButton>
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
        {loading && displayedObjects.length + displayedPrefixes.length === 0 && !empty && (
          <div className="flex justify-center py-10">
            <Spinner />
          </div>
        )}
        {next && (
          <div className="border-t border-line p-3 text-center">
            <Button variant="ghost" busy={loading} onClick={() => load(next)}>
              Load more
            </Button>
          </div>
        )}
      </div>

      {/* Drop overlay */}
      {dragging && (
        <div className="pointer-events-none fixed inset-0 z-50 flex items-center justify-center bg-accent/10 p-6 backdrop-blur-[1px]">
          <div className="rounded-card border-2 border-dashed border-accent bg-surface px-10 py-8 text-center shadow-xl">
            <Upload className="mx-auto mb-3 size-8 text-accent" />
            <div className="font-medium">Drop to upload</div>
            <div className="mt-1 font-mono text-xs text-muted">
              to {bucket}/{prefix}
            </div>
          </div>
        </div>
      )}

      {detail && (
        <Detail
          bucket={bucket}
          objectKey={detail}
          onClose={() => showDetail(null)}
          leaveEditor={leaveEditor}
          onShare={setSharing}
          onDiff={setDiffFiles}
          canWrite={canWrite}
          publicAccess={
            meta && isAdmin
              ? {
                  reason: publicReason(meta.policy, detail),
                  s3Endpoint,
                  busy: publicBusy,
                  onChange: (on) => setPublic([detail], on),
                }
              : undefined
          }
          onDeleted={() => {
            setDetail(null);
            load();
            if (showDeleted) loadDeleted();
          }}
          onVersionsChanged={() => {
            load();
            if (showDeleted) loadDeleted();
          }}
        />
      )}
      <ShareModal bucket={bucket} object={sharing} onClose={() => setSharing(null)} onLinks={updateShares} />
      <FileDiffModal bucket={bucket} files={diffFiles} onClose={() => setDiffFiles(null)} />
      <UploadPanel queue={uploads} />

      <Modal
        open={leaving !== null || blocker.state === "blocked"}
        onClose={() => {
          setLeaving(null);
          blocker.reset?.();
        }}
        title="Discard your changes?"
        footer={
          <>
            <Button
              onClick={() => {
                setLeaving(null);
                blocker.reset?.();
              }}
            >
              Keep editing
            </Button>
            <Button
              variant="danger"
              onClick={() => {
                setLeaving(null);
                if (leaving) leaving.go();
                else setDetail(null);
                blocker.proceed?.();
              }}
            >
              Discard changes
            </Button>
          </>
        }
      >
        <p className="text-sm">You would lose {unsavedEdits.list().join(" and ")}. They are not saved yet.</p>
      </Modal>

      <Modal
        open={!!uploadConflict}
        onClose={() => setUploadConflict(null)}
        title="Replace files?"
        footer={
          uploadConflict && (
            <>
              <Button onClick={() => setUploadConflict(null)}>Cancel</Button>
              {uploadConflict.fresh.length > 0 && (
                <Button
                  onClick={() => {
                    uploadConflict.start(uploadConflict.fresh, false);
                    setUploadConflict(null);
                  }}
                >
                  Upload only the {count(uploadConflict.fresh.length)} new
                </Button>
              )}
              <Button
                variant="danger"
                icon={<Upload className="size-4" />}
                onClick={() => {
                  uploadConflict.start(uploadConflict.fresh, false);
                  uploadConflict.start(uploadConflict.taken, true);
                  setUploadConflict(null);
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
          {uploadConflict && (
            <ConflictAlert
              conflict={{ conflicts: uploadConflict.taken.slice(0, 20).map((f) => f.name), more: uploadConflict.taken.length > 20 }}
              total={uploadConflict.taken.length}
              where="in this folder"
              bucket="this bucket"
            />
          )}
        </div>
      </Modal>

      <Modal
        open={folderOpen}
        onClose={() => setFolderOpen(false)}
        title="New folder"
        footer={
          <>
            <Button onClick={() => setFolderOpen(false)}>Cancel</Button>
            <Button variant="primary" disabled={!folderName.trim()} onClick={createFolder}>
              Create folder
            </Button>
          </>
        }
      >
        <Field label="Folder name" hint={<span className="font-mono">{`${bucket}/${prefix}${folderName || "…"}/`}</span>}>
          <Input autoFocus value={folderName} onChange={(e) => setFolderName(e.target.value)} onKeyDown={(e) => e.key === "Enter" && createFolder()} />
        </Field>
      </Modal>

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
            : meta?.trashDays
              ? `They can be restored from the Trash for ${meta.trashDays} days.`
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
        open={transferOpen}
        onClose={() => !transferBusy && setTransferOpen(false)}
        title={`${transferMode === "copy" ? "Copy" : "Move"} ${count(selected.size)} items`}
        footer={
          <>
            <Button disabled={transferBusy} onClick={() => setTransferOpen(false)}>
              Cancel
            </Button>
            <Button
              variant={transferConflict ? "danger" : "primary"}
              busy={transferBusy}
              icon={<FolderInput className="size-4" />}
              onClick={executeTransfer}
            >
              {transferBusy
                ? "Transferring…"
                : `${transferMode === "copy" ? "Copy" : "Move"} ${transferConflict ? "and Replace" : "Objects"}`}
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
                onClick={() => setTransferMode("copy")}
                className={cx(
                  "flex items-center justify-center gap-1.5 py-2 rounded-lg border font-medium transition-colors",
                  transferMode === "copy"
                    ? "border-accent bg-accent/15 text-accent font-semibold"
                    : "border-line bg-card text-muted hover:text-ink"
                )}
              >
                <Copy className="size-3.5" /> Copy (Keep originals)
              </button>
              <button
                type="button"
                onClick={() => setTransferMode("move")}
                className={cx(
                  "flex items-center justify-center gap-1.5 py-2 rounded-lg border font-medium transition-colors",
                  transferMode === "move"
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
              value={transferTargetBucket}
              onChange={setTransferTargetBucket}
              options={allBuckets.map((b) => ({ value: b.name, label: b.name }))}
            />
          </div>

          <div>
            <label htmlFor="explorer-destination-folder-prefix" className="label-strip mb-1.5 block">Destination Folder Prefix (Optional)</label>
            <Input
              id="explorer-destination-folder-prefix"
              value={transferPrefix}
              onChange={(e) => setTransferPrefix(e.target.value)}
              placeholder="e.g. archive/2026/ or leave empty for root"
              className="font-mono text-xs"
            />
          </div>

          <div className="rounded-md border border-line bg-sunken/40 p-3 text-xs text-muted">
            <span className="font-semibold text-ink">Target path: </span>
            <span className="font-mono">
              s3://{transferTargetBucket}/{transferPrefix ? (transferPrefix.endsWith("/") ? transferPrefix : transferPrefix + "/") : ""}[filename]
            </span>
          </div>

          {transferConflict && (
            <ConflictAlert conflict={transferConflict} where="at the destination" bucket="the destination bucket" />
          )}
        </div>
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
      <BucketAnalyticsModal open={analyticsOpen} onClose={() => setAnalyticsOpen(false)} bucket={bucket} objects={objects} meta={meta} />
    </div>
  );
}
