import { useEffect, useRef, useState, type RefObject } from "react";

/** Drag and drop of files onto the whole window, unless `refuse` is set. Returns whether some are over it. */
export function useFileDrop(refuse: RefObject<boolean>, onFiles: (files: FileList) => void): boolean {
  const [dragging, setDragging] = useState(false);
  const filesRef = useRef(onFiles);
  filesRef.current = onFiles;
  useEffect(() => {
    let hide: ReturnType<typeof setTimeout> | undefined;
    const hasFiles = (e: globalThis.DragEvent) => !!e.dataTransfer?.types.includes("Files");
    const stop = () => {
      clearTimeout(hide);
      setDragging(false);
    };
    const onOver = (e: globalThis.DragEvent) => {
      if (!hasFiles(e) || refuse.current || document.querySelector("dialog[open]")) return;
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
      if (refuse.current || document.querySelector("dialog[open]")) return;
      if (e.dataTransfer?.files.length) filesRef.current(e.dataTransfer.files);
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
  return dragging;
}
