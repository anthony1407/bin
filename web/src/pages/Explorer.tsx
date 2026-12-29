import { useEffect, useRef, useState } from "react";
import { useParams, useSearchParams } from "react-router";
import { Upload } from "lucide-react";
import type { FilterId } from "../lib/fileKinds";
import { isShortcut } from "../lib/shortcuts";
import { api, type ObjectInfo } from "../api";
import { useIsAdmin } from "../auth";
import { Button, EmptyState, Spinner } from "../components/ui";
import { publicReason } from "../lib/publicAccess";
import { BucketAnalyticsModal } from "./explorer/Analytics";
import { DeletedFiles } from "./explorer/DeletedFiles";
import { Detail } from "./explorer/Detail";
import { FileDiffModal } from "./explorer/FileDiffModal";
import { FileGrid, FileTable } from "./explorer/FileList";
import { NewFolderModal } from "./explorer/NewFolderModal";
import { SelectionBar } from "./explorer/SelectionBar";
import { ShareModal } from "./explorer/ShareModal";
import { BucketHeader, FilterBar, filterLabel, PathBar, type View } from "./explorer/Toolbar";
import { TransferModal } from "./explorer/TransferModal";
import { TrashBanner, useTrash } from "./explorer/Trash";
import { UploadPanel } from "./explorer/UploadPanel";
import { TRASH, type DiffFile } from "./explorer/shared";
import { useFileDrop } from "./explorer/useFileDrop";
import { useLeaveEditor } from "./explorer/useLeaveEditor";
import { useListing } from "./explorer/useListing";
import { usePublicAccess } from "./explorer/usePublicAccess";
import { useUploads } from "./explorer/useUploads";

export function ExplorerPage() {
  const bucket = useParams().bucket!;
  const [params, setParams] = useSearchParams();
  const prefix = params.get("prefix") ?? "";
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState<FilterId | null>(null);
  const [view, setView] = useState<View>("list");
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const clearSelection = () => setSelected(new Set());
  const [detail, setDetail] = useState<string | null>(null);
  const [sharing, setSharing] = useState<ObjectInfo | null>(null);
  const [diffFiles, setDiffFiles] = useState<DiffFile[] | null>(null);
  const [folderOpen, setFolderOpen] = useState(false);
  const [transferOpen, setTransferOpen] = useState(false);
  const [analyticsOpen, setAnalyticsOpen] = useState(false);
  const [showDeleted, setShowDeleted] = useState(false);
  const [deletedChanged, setDeletedChanged] = useState(0);
  const [s3Endpoint, setS3Endpoint] = useState("");
  const fileInput = useRef<HTMLInputElement>(null);
  const searchInput = useRef<HTMLInputElement>(null);
  const inTrashRef = useRef(false); // nothing is uploaded into the trash (set below)

  const { meta, setMeta, objects, prefixes, folderInfo, next, loading, load, updateShares } = useListing(bucket, prefix, search, filter);
  const publicAccess = usePublicAccess(bucket, setMeta);
  const { uploads, upload, dialog: uploadDialog } = useUploads(bucket, prefix, load);
  const { leaveEditor, dialog: leaveDialog } = useLeaveEditor(() => setDetail(null));
  const showDetail = (key: string | null) => key !== detail && leaveEditor(() => setDetail(key));

  // Users see no bucket settings and cannot change anonymous access; in a
  // bucket they may only read, nothing that writes is offered. The server
  // refuses all of it anyway.
  const isAdmin = useIsAdmin();
  const canWrite = isAdmin || meta?.access === "write";
  const isPublicKey = (key: string) => !!meta && publicReason(meta.policy, key).kind !== "private";
  const canPublish = isAdmin && meta?.policy.mode !== "public";

  useEffect(() => {
    api.info().then((i) => setS3Endpoint(i.s3Endpoint)).catch(() => {});
  }, []);

  useEffect(() => {
    setSelected(new Set());
    const t = setTimeout(() => load(), search ? 250 : 0);
    return () => clearTimeout(t);
  }, [load, search]);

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

  const dragging = useFileDrop(inTrashRef, upload);

  // Inside the trash: deleting is for good, and selections can be restored.
  const trashView = prefix.startsWith(TRASH);
  // Nothing is uploaded into the trash, nor into a bucket the session may only read.
  inTrashRef.current = trashView || !canWrite;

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

  const trash = useTrash({ bucket, trashDays: meta?.trashDays ?? 0, trashView, selected, clearSelection, goTo, load });

  const empty = !loading && objects.length === 0 && prefixes.length === 0;
  const list = {
    bucket,
    prefixes,
    objects,
    folderInfo,
    search,
    selected,
    onSelect: setSelected,
    toggle,
    detail,
    goTo,
    onOpen: showDetail,
    onShare: setSharing,
    isPublic: isPublicKey,
    canPublish,
    onPublic: publicAccess.setPublic,
  };

  return (
    <div className="relative">
      <BucketHeader
        bucket={bucket}
        meta={meta}
        loading={loading}
        trashView={trashView}
        showDeleted={showDeleted}
        canWrite={canWrite}
        onRefresh={() => load()}
        onAnalytics={() => setAnalyticsOpen(true)}
        onTrash={() => goTo(trashView ? "" : TRASH)}
        onDeletedFiles={() => setShowDeleted((v) => !v)}
        onUpload={() => fileInput.current?.click()}
      />
      <input ref={fileInput} type="file" name="files" multiple hidden onChange={(e) => {
          if (e.target.files) upload(e.target.files);
          e.target.value = ""; // so picking the same file again still uploads it
        }} />

      <PathBar
        bucket={bucket}
        prefix={prefix}
        search={search}
        onSearch={setSearch}
        searchInput={searchInput}
        goTo={goTo}
        onNewFolder={!trashView && canWrite ? () => setFolderOpen(true) : undefined}
      />
      <FilterBar filter={filter} onFilter={setFilter} view={view} onView={setView} />

      {trashView && (
        <TrashBanner bucket={bucket} meta={meta} onMeta={setMeta} onClose={() => goTo("")} onEmpty={!empty && canWrite ? trash.askEmpty : undefined} />
      )}
      {showDeleted && (
        <DeletedFiles
          bucket={bucket}
          prefix={prefix}
          canWrite={canWrite}
          refresh={deletedChanged}
          onOpen={showDetail}
          onRestored={() => load()}
          onClose={() => setShowDeleted(false)}
        />
      )}
      <SelectionBar
        bucket={bucket}
        prefix={prefix}
        selected={selected}
        onClear={clearSelection}
        trashView={trashView}
        canWrite={canWrite}
        deleting={trash.deleting}
        onDelete={trash.askDelete}
        restoring={trash.restoring}
        onRestore={trash.restore}
        onShare={setSharing}
        onDiff={setDiffFiles}
        onTransfer={() => setTransferOpen(true)}
        isPublic={isPublicKey}
        canPublish={canPublish}
        publicBusy={publicAccess.busy}
        onPublic={publicAccess.setPublic}
      />

      {/* Listing */}
      <div className="overflow-hidden rounded-card border border-line bg-surface">
        {empty ? (
          <EmptyState
            title={search || filter ? "Nothing matches" : trashView ? "Trash is empty" : prefix ? "This folder is empty" : "This bucket is empty"}
            body={
              filter ? `No file ${search ? `under this folder contains “${search}” and matches` : "in this folder matches"} the filter “${filterLabel(filter)}”.`
              : search ? `No object under this folder contains “${search}”.`
              : trashView ? "Deleted files show up here, where they can be restored."
              : canWrite ? "Drop files anywhere on this page, or use the Upload button."
              : "Your account may read this bucket, not add to it."
            }
            action={
              !search && !filter && !trashView && canWrite && (
                <Button variant="primary" icon={<Upload className="size-4" />} onClick={() => fileInput.current?.click()}>
                  Upload files
                </Button>
              )
            }
          />
        ) : view === "grid" ? (
          <FileGrid {...list} />
        ) : (
          <FileTable {...list} />
        )}
        {loading && objects.length + prefixes.length === 0 && !empty && (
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
                  busy: publicAccess.busy,
                  onChange: (on) => publicAccess.setPublic([detail], on),
                }
              : undefined
          }
          onDeleted={() => {
            setDetail(null);
            load();
            setDeletedChanged((n) => n + 1);
          }}
          onVersionsChanged={() => {
            load();
            setDeletedChanged((n) => n + 1);
          }}
        />
      )}
      <ShareModal bucket={bucket} object={sharing} onClose={() => setSharing(null)} onLinks={updateShares} />
      <FileDiffModal bucket={bucket} files={diffFiles} onClose={() => setDiffFiles(null)} />
      <UploadPanel queue={uploads} />
      {leaveDialog}
      {uploadDialog}
      <NewFolderModal open={folderOpen} onClose={() => setFolderOpen(false)} bucket={bucket} prefix={prefix} onCreated={goTo} />
      {trash.dialogs}
      <TransferModal
        open={transferOpen}
        onClose={() => setTransferOpen(false)}
        bucket={bucket}
        prefix={prefix}
        selected={selected}
        onDone={clearSelection}
        onChanged={() => load()}
      />
      <BucketAnalyticsModal open={analyticsOpen} onClose={() => setAnalyticsOpen(false)} bucket={bucket} meta={meta} />
    </div>
  );
}
