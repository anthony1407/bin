import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Check, Copy, Download, ExternalLink, Eye, Globe, History, Info, Lock, Maximize2, Share2, Tag, Trash2, X } from "lucide-react";
import { kindOf } from "../../lib/fileKinds";
import { api, ApiError, downloadObject, type ObjectInfo } from "../../api";
import { baseName, bytes, count, dateTime } from "../../lib/format";
import { Button, cx, errorText, IconButton, Input, Modal, Spinner, useCopy, useToast } from "../../components/ui";
import { publicURL, type PublicReason } from "../../lib/publicAccess";
import { FullscreenPreview, Preview } from "./Preview";
import { VersionsPanel } from "./VersionsPanel";
import { TRASH, type DiffFile } from "./shared";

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

export function Detail({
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
