import { useEffect, useState } from "react";
import { Folder, Globe, Link2, Lock, Share2 } from "lucide-react";
import { kindOf } from "../../lib/fileKinds";
import { api, type FolderInfo, type ObjectInfo } from "../../api";
import { baseName, bytes, count, dateTime, relative, timeLeft } from "../../lib/format";
import { cx, IconButton } from "../../components/ui";
import { kindIcons } from "./shared";

export interface FileListProps {
  bucket: string;
  prefixes: string[];
  objects: ObjectInfo[];
  /** Totals of the folders whose totals are known. */
  folderInfo: Record<string, FolderInfo>;
  /** Set when these are search results, which show their whole path. */
  search: string;
  selected: Set<string>;
  onSelect: (keys: Set<string>) => void;
  toggle: (key: string) => void;
  /** The file shown in the drawer. */
  detail: string | null;
  goTo: (prefix: string) => void;
  onOpen: (key: string) => void;
  onShare: (o: ObjectInfo) => void;
  isPublic: (key: string) => boolean;
  /** Whether single folders may be opened to everyone or closed here. */
  canPublish: boolean;
  onPublic: (keys: string[], on: boolean) => void;
}

export function FileGrid({ bucket, prefixes, objects, folderInfo, search, selected, toggle, detail, goTo, onOpen, onShare, isPublic, canPublish, onPublic }: FileListProps) {
  return (
    <div className="p-4">
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 xl:grid-cols-6">
        {prefixes.map((p) => {
          const folderPublic = isPublic(p);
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
              {canPublish && (
                <div className="absolute bottom-2 right-2 opacity-0 group-hover:opacity-100 transition-opacity" onClick={(e) => e.stopPropagation()}>
                  <button
                    type="button"
                    onClick={() => onPublic([p], !folderPublic)}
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
        {objects.map((o) => {
          const kind = kindOf(o.key, o.contentType);
          const Icon = kindIcons[kind];
          const isImg = kind === "image";
          const isSelected = selected.has(o.key);
          const gridObjPublic = isPublic(o.key);
          return (
            <div
              key={o.key}
              onClick={() => onOpen(o.key)}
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
                    onShare(o);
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
  );
}

export function FileTable({ prefixes, objects, folderInfo, search, selected, onSelect, toggle, detail, goTo, onOpen, onShare, isPublic, canPublish, onPublic }: FileListProps) {
  const allKeys = [...prefixes, ...objects.map((o) => o.key)];
  const allSelected = allKeys.length > 0 && allKeys.every((k) => selected.has(k));

  // Share markers count down, and drop when a link expires.
  const [clock, setClock] = useState(Date.now());
  useEffect(() => {
    const t = setInterval(() => setClock(Date.now()), 30000);
    return () => clearInterval(t);
  }, []);

  return (
    <table className="w-full text-sm">
      <thead className="border-b border-line bg-sunken/60 text-left">
        <tr className="label-strip">
          <th className="w-10 py-2 pl-4">
            <input
              type="checkbox"
              name="select-all"
              aria-label="Select all"
              checked={allSelected}
              onChange={() => onSelect(allSelected ? new Set() : new Set(allKeys))}
              className="size-4 accent-[var(--accent)]"
            />
          </th>
          <th className="py-2 pr-3 font-semibold text-ink">▲ Name</th>
          <th className="hidden w-44 py-2 pr-4 font-normal md:table-cell">Last Modified</th>
          <th className="hidden w-36 py-2 pr-4 text-right font-normal sm:table-cell">Size</th>
        </tr>
      </thead>
      <tbody className="divide-y divide-line">
        {prefixes.map((p) => {
          const folderPublic = isPublic(p);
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
                  {canPublish && (
                    <IconButton
                      label={folderPublic ? "Make private" : "Make public"}
                      onClick={(e) => { e.stopPropagation(); onPublic([p], !folderPublic); }}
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
        {objects.map((o) => {
          const Icon = kindIcons[kindOf(o.key, o.contentType)];
          const objPublic = isPublic(o.key);
          return (
            <tr key={o.key} className={cx("group cursor-pointer hover:bg-sunken/60", detail === o.key && "bg-accent-soft/60")} onClick={() => onOpen(o.key)}>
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
                        onShare(o);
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
                      onShare(o);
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
  );
}
