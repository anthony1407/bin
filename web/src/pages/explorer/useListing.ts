import { useCallback, useEffect, useRef, useState } from "react";
import { objectFilter, type FilterId } from "../../lib/fileKinds";
import { api, type Bucket, type FolderInfo, type ObjectInfo, type ShareLink } from "../../api";
import { errorText, useToast } from "../../components/ui";
import { TRASH } from "./shared";

/** The files and folders of a folder, or of a search or filter in it, and the bucket they are in. */
export function useListing(bucket: string, prefix: string, search: string, filter: FilterId | null) {
  const [meta, setMeta] = useState<Bucket | null>(null);
  const [objects, setObjects] = useState<ObjectInfo[]>([]);
  const [prefixes, setPrefixes] = useState<string[]>([]);
  const [folderInfo, setFolderInfo] = useState<Record<string, FolderInfo>>({});
  const [next, setNext] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const toast = useToast();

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
        const page = await api.objects(bucket, { prefix, after, search: search || undefined, filter: filter ? objectFilter(filter) : undefined, limit: 200 });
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
    [bucket, prefix, search, filter, toast],
  );

  // The share dialog reports an object's live links; its row marker follows.
  const updateShares = useCallback((key: string, links: ShareLink[]) => {
    const last = links.reduce<string | undefined>((m, l) => (!m || l.expiresAt > m ? l.expiresAt : m), undefined);
    setObjects((cur) => cur.map((o) => (o.key === key ? { ...o, shares: links.length, shareExpiresAt: last } : o)));
  }, []);

  return { meta, setMeta, objects, prefixes, folderInfo, next, loading, load, updateShares };
}
