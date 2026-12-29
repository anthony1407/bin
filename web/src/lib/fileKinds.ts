import type { BucketBreakdown, ObjectFilter } from "../api";

export type Kind = "image" | "video" | "audio" | "pdf" | "text" | "archive" | "code" | "other";

// A listing says nothing of the content type, so the extension decides there,
// and the server filters by these same lists.
const kindExts: Record<Exclude<Kind, "other">, string[]> = {
  pdf: ["pdf"],
  image: ["jpg", "jpeg", "png", "gif", "webp", "avif", "svg", "bmp", "ico"],
  video: ["mp4", "webm", "mov", "m4v", "mkv"],
  audio: ["mp3", "wav", "ogg", "flac", "m4a"],
  archive: ["zip", "gz", "tgz", "tar", "7z", "rar", "xz", "zst"],
  code: ["js", "ts", "tsx", "go", "py", "rs", "java", "c", "h", "sh", "sql", "html", "css", "yml", "yaml", "toml"],
  text: ["txt", "md", "csv", "log", "json", "xml", "ini", "conf", "env"],
};

const kindByExt = new Map(Object.entries(kindExts).flatMap(([kind, exts]) => exts.map((e) => [e, kind as Kind])));

/** The extension of a key's file name, lower case, without the dot; "" if it has none. */
export function extOf(key: string): string {
  const name = key.slice(key.lastIndexOf("/") + 1);
  const dot = name.lastIndexOf(".");
  return dot < 0 ? "" : name.slice(dot + 1).toLowerCase();
}

export function kindOf(key: string, contentType = ""): Kind {
  if (contentType.includes("pdf")) return "pdf";
  for (const kind of ["image", "video", "audio"] as const) if (contentType.startsWith(`${kind}/`)) return kind;
  return kindByExt.get(extOf(key)) ?? (contentType.startsWith("text/") ? "text" : "other");
}

export type FilterId = Exclude<Kind, "other"> | "large" | "today";

const MiB = 1024 * 1024;

/** What to ask the server for each filter of the file list. */
export function objectFilter(id: FilterId, now = Date.now()): ObjectFilter {
  if (id === "large") return { minSize: 100 * MiB + 1 };
  if (id === "today") return { since: new Date(now - 24 * 3600 * 1000).toISOString() };
  return { ext: kindExts[id] };
}

export interface Category {
  label: string;
  objects: number;
  size: number;
}

const categoryKinds: [string, Kind[]][] = [
  ["Images", ["image"]],
  ["Video & Audio", ["video", "audio"]],
  ["Documents", ["pdf", "text"]],
  ["Code & Data", ["code"]],
  ["Archives", ["archive"]],
  ["Other", ["other"]],
];

/** Groups the totals by extension into the categories of the analytics window. */
export function categories(extensions: BucketBreakdown["extensions"]): Category[] {
  const out = categoryKinds.map(([label]) => ({ label, objects: 0, size: 0 }));
  for (const [ext, use] of Object.entries(extensions)) {
    const kind = kindByExt.get(ext) ?? "other";
    const cat = out[categoryKinds.findIndex(([, kinds]) => kinds.includes(kind))];
    cat.objects += use.objects;
    cat.size += use.size;
  }
  return out;
}
