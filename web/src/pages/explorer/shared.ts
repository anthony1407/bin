import { File, FileArchive, FileAudio, FileCode, FileImage, FileText, FileVideo } from "lucide-react";
import type { Kind } from "../../lib/fileKinds";

export const kindIcons: Record<Kind, typeof File> = {
  image: FileImage,
  video: FileVideo,
  audio: FileAudio,
  pdf: FileText,
  text: FileText,
  archive: FileArchive,
  code: FileCode,
  other: File,
};

// Deleted files are moved under this prefix, from where they can be restored.
export const TRASH = ".trash/";

/** A file to compare: the current object, or one of its versions. */
export interface DiffFile {
  key: string;
  versionId?: string;
  label?: string;
}

export function getMonacoLanguage(key: string, contentType = ""): string {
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
