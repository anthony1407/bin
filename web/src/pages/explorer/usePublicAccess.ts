import { useEffect, useRef, useState } from "react";
import { api, type Bucket } from "../../api";
import { baseName, count } from "../../lib/format";
import { errorText, useToast } from "../../components/ui";
import { stillPublic, withPublic } from "../../lib/publicAccess";

export function usePublicAccess(bucket: string, onMeta: (b: Bucket) => void) {
  const [busy, setBusy] = useState(false);
  const toast = useToast();
  const bucketRef = useRef(bucket);
  useEffect(() => {
    bucketRef.current = bucket;
  }, [bucket]);

  /** Opens or closes anonymous read access to folders and objects, all in one change. */
  async function setPublic(keys: string[], on: boolean) {
    setBusy(true);
    try {
      // The policy is replaced whole: start from the stored one, not from what
      // this page loaded a while ago.
      const { policy } = await api.bucket(bucket);
      const saved = await api.setPolicy(bucket, withPublic(policy, keys, on));
      if (bucketRef.current === bucket) onMeta(saved);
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
      setBusy(false);
    }
  }

  return { busy, setPublic };
}
