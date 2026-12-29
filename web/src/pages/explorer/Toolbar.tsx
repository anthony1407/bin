import { useMemo, type RefObject } from "react";
import { Link, useNavigate } from "react-router";
import { Archive, BarChart3, Check, ChevronLeft, Code2, Copy, FileArchive, FileCode, FileImage, FileText, FileVideo, Filter, FolderPlus, History, LayoutGrid, LayoutList, RefreshCw, Search, Settings2, Upload } from "lucide-react";
import type { FilterId } from "../../lib/fileKinds";
import type { Bucket } from "../../api";
import { useIsAdmin } from "../../auth";
import { bytes, count, dateTime } from "../../lib/format";
import { BinMark, Button, cx, Input, useCopy } from "../../components/ui";
import { accessLabel } from "../Buckets";
import { TRASH } from "./shared";

/** The bucket's name, what it holds, and what can be done with it. */
export function BucketHeader({
  bucket,
  meta,
  loading,
  trashView,
  showDeleted,
  canWrite,
  onRefresh,
  onAnalytics,
  onTrash,
  onDeletedFiles,
  onUpload,
}: {
  bucket: string;
  meta: Bucket | null;
  loading: boolean;
  trashView: boolean;
  showDeleted: boolean;
  canWrite: boolean;
  onRefresh: () => void;
  onAnalytics: () => void;
  onTrash: () => void;
  onDeletedFiles: () => void;
  onUpload: () => void;
}) {
  const isAdmin = useIsAdmin();
  const access = meta ? accessLabel(meta) : null;
  return (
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
        <Button icon={<RefreshCw className={cx("size-4", loading && "animate-spin")} />} onClick={onRefresh}>
          Refresh
        </Button>
        <Link to={`/connect?bucket=${encodeURIComponent(bucket)}`} className="contents">
          <Button icon={<Code2 className="size-4 text-accent" />}>Connect SDK</Button>
        </Link>
        <Button icon={<BarChart3 className="size-4 text-emerald-400" />} onClick={onAnalytics}>Analytics</Button>
        <Button
          icon={<Archive className="size-4 text-amber-400" />}
          aria-pressed={trashView}
          className={cx(trashView && "border-amber-500/50 bg-amber-500/10")}
          onClick={onTrash}
        >
          Trash
        </Button>
        {meta?.versioning && (
          <Button icon={<History className="size-4" />} aria-pressed={showDeleted} onClick={onDeletedFiles}>
            Deleted files
          </Button>
        )}
        {isAdmin && (
          <Link to={`/buckets/${encodeURIComponent(bucket)}/settings`} className="contents">
            <Button icon={<Settings2 className="size-4" />}>Settings</Button>
          </Link>
        )}
        {!trashView && canWrite && (
          <Button variant="primary" icon={<Upload className="size-4" />} onClick={onUpload}>
            Upload
          </Button>
        )}
      </div>
    </div>
  );
}

/** Where the listing is, the way back, and the search box. */
export function PathBar({
  bucket,
  prefix,
  search,
  onSearch,
  searchInput,
  goTo,
  onNewFolder,
}: {
  bucket: string;
  prefix: string;
  search: string;
  onSearch: (text: string) => void;
  searchInput: RefObject<HTMLInputElement | null>;
  goTo: (prefix: string) => void;
  /** Omitted where nothing may be added. */
  onNewFolder?: () => void;
}) {
  const navigate = useNavigate();
  const { copied: copiedPath, copy } = useCopy();
  const crumbs = useMemo(() => {
    const parts = prefix.split("/").filter(Boolean);
    return parts.map((p, i) => ({
      name: i === 0 && prefix.startsWith(TRASH) ? "Trash" : p,
      prefix: parts.slice(0, i + 1).join("/") + "/",
    }));
  }, [prefix]);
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

  return (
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
      {onNewFolder && (
        <Button icon={<FolderPlus className="size-4" />} onClick={onNewFolder} className="shrink-0">
          Create new path
        </Button>
      )}

      {/* Search */}
      <div className="relative w-full sm:w-56">
        <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-faint" />
        <Input
          ref={searchInput}
          value={search}
          onChange={(e) => onSearch(e.target.value)}
          placeholder={prefix ? "Search in folder…" : "Search objects…"}
          className="h-9 pr-8 pl-9"
        />
        <kbd className="pointer-events-none absolute top-1/2 right-2.5 hidden -translate-y-1/2 rounded border border-line px-1 font-mono text-[10px] text-faint sm:block">/</kbd>
      </div>
    </div>
  );
}

const FILTER_CHIPS: { id: FilterId; label: string; icon: typeof FileImage }[] = [
  { id: "image", label: "Images", icon: FileImage },
  { id: "pdf", label: "PDFs", icon: FileText },
  { id: "video", label: "Videos", icon: FileVideo },
  { id: "code", label: "Code", icon: FileCode },
  { id: "archive", label: "Archives", icon: FileArchive },
  { id: "large", label: "> 100 MB", icon: Filter },
  { id: "today", label: "Modified today", icon: History },
];

export const filterLabel = (id: FilterId) => FILTER_CHIPS.find((c) => c.id === id)?.label;

export type View = "list" | "grid";

export function FilterBar({
  filter,
  onFilter,
  view,
  onView,
}: {
  filter: FilterId | null;
  onFilter: (id: FilterId | null) => void;
  view: View;
  onView: (view: View) => void;
}) {
  return (
    <div className="mb-3 flex flex-wrap items-center gap-2">
      {FILTER_CHIPS.map((chip) => (
        <button
          key={chip.id}
          type="button"
          aria-pressed={filter === chip.id}
          onClick={() => onFilter(filter === chip.id ? null : chip.id)}
          className={cx(
            "flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium transition-colors",
            filter === chip.id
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
          onClick={() => onView("list")}
          title="List view"
          className={cx(
            "flex size-8 items-center justify-center rounded-md border transition-colors",
            view === "list" ? "border-accent bg-accent/15 text-accent" : "border-line text-muted hover:text-ink",
          )}
        >
          <LayoutList className="size-4" />
        </button>
        <button
          type="button"
          onClick={() => onView("grid")}
          title="Grid / Gallery view"
          className={cx(
            "flex size-8 items-center justify-center rounded-md border transition-colors",
            view === "grid" ? "border-accent bg-accent/15 text-accent" : "border-line text-muted hover:text-ink",
          )}
        >
          <LayoutGrid className="size-4" />
        </button>
      </div>
    </div>
  );
}
