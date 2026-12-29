import { useCallback, useEffect, useState } from "react";
import { Link } from "react-router";
import { Download, GitCompare, RotateCcw, Trash2, Undo2 } from "lucide-react";
import { kindOf } from "../../lib/fileKinds";
import { api, downloadObject, type ObjectInfo, type ObjectVersion } from "../../api";
import { baseName, bytes, count, dateTime, relative } from "../../lib/format";
import { Button, cx, errorText, Modal, Spinner, useToast } from "../../components/ui";
import type { DiffFile } from "./shared";

const shortVersion = (id: string) => (id === "null" ? "null" : id.slice(0, 8));

/** The history of one object, newest first, with download, compare, restore and delete. */
export function VersionsPanel({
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
