// The explorer's uploads: any number of files, a few at a time. Browsers give
// a server six connections and refuse requests beyond some thousand waiting
// ones, so starting every upload at once blocks the panel and loses files.

export type UploadState = "queued" | "uploading" | "done" | "error" | "cancelled";

export interface UploadJob {
  id: number;
  name: string;
  size: number;
  sent: number;
  state: UploadState;
  error?: string;
}

/** What the upload panel shows. */
export interface UploadSummary {
  total: number;
  /** Queued or uploading. */
  pending: number;
  done: number;
  failed: number;
  cancelled: number;
  /** At most MAX_ROWS jobs. In a longer list, or once some failed, the failed and the ones uploading come first. */
  rows: UploadJob[];
}

export type Send<F> = (file: F, onProgress: (sent: number) => void, signal: AbortSignal) => Promise<unknown>;

interface Entry {
  job: UploadJob;
  abort: AbortController;
  /** Uploads the file; dropped once it settles, so the file can be freed. */
  start?: () => Promise<unknown>;
}

export const MAX_ROWS = 100;
const PUBLISH_MS = 100;
const EMPTY: UploadSummary = { total: 0, pending: 0, done: 0, failed: 0, cancelled: 0, rows: [] };

export class UploadQueue<F extends { name: string; size: number }> {
  private entries: Entry[] = [];
  private waiting: Entry[] = [];
  private running = 0;
  private nextId = 1;
  private listeners = new Set<() => void>();
  private summary = EMPTY;
  private timer: ReturnType<typeof setTimeout> | undefined;
  private limit: number;
  private errorText: (e: unknown) => string;

  /** Called when an upload settles; `idle` once nothing is left. */
  onSettled: (succeeded: boolean, idle: boolean) => void = () => {};

  constructor(limit: number, errorText: (e: unknown) => string) {
    this.limit = limit;
    this.errorText = errorText;
  }

  add(files: F[], send: Send<F>) {
    for (const file of files) {
      const entry: Entry = {
        job: { id: this.nextId++, name: file.name, size: file.size, sent: 0, state: "queued" },
        abort: new AbortController(),
      };
      entry.start = () =>
        send(
          file,
          (sent) => {
            entry.job.sent = sent;
            this.changed();
          },
          entry.abort.signal,
        );
      this.entries.push(entry);
      this.waiting.push(entry);
    }
    this.fill();
    this.publish();
  }

  /** Cancels one upload, or every one that has not finished. */
  cancel(id?: number) {
    const stopped = this.entries.filter((e) => (id === undefined || e.job.id === id) && (e.job.state === "queued" || e.job.state === "uploading"));
    // The queued ones first: a running one that stops would start the next.
    const queued = new Set(stopped.filter((e) => e.job.state === "queued"));
    this.waiting = this.waiting.filter((e) => !queued.has(e));
    for (const e of queued) {
      e.job.state = "cancelled";
      e.start = undefined;
    }
    for (const e of stopped) if (!queued.has(e)) e.abort.abort();
    if (queued.size > 0 && this.running === 0) this.onSettled(false, true);
    this.publish();
  }

  /** Forgets the finished uploads. */
  clear() {
    this.entries = this.entries.filter((e) => e.job.state === "queued" || e.job.state === "uploading");
    this.publish();
  }

  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  /** The same object until something changes. */
  getSummary = () => this.summary;

  private fill() {
    while (this.running < this.limit && this.waiting.length > 0) this.run(this.waiting.shift()!);
  }

  private async run(entry: Entry) {
    const { job } = entry;
    this.running++;
    job.state = "uploading";
    try {
      await entry.start!();
      job.state = "done";
      job.sent = job.size;
    } catch (e) {
      job.state = entry.abort.signal.aborted ? "cancelled" : "error";
      if (job.state === "error") job.error = this.errorText(e);
    }
    entry.start = undefined;
    this.running--;
    this.fill();
    const idle = this.running === 0;
    if (idle) this.publish();
    else this.changed();
    this.onSettled(job.state === "done", idle);
  }

  /** Publishes soon: progress events come far more often than anyone can read. */
  private changed() {
    this.timer ??= setTimeout(() => this.publish(), PUBLISH_MS);
  }

  private publish() {
    clearTimeout(this.timer);
    this.timer = undefined;
    const s: UploadSummary = { ...EMPTY, total: this.entries.length, rows: [] };
    for (const { job } of this.entries) {
      if (job.state === "done") s.done++;
      else if (job.state === "error") s.failed++;
      else if (job.state === "cancelled") s.cancelled++;
      else s.pending++;
    }
    let shown = this.entries.map((e) => e.job);
    if (shown.length > MAX_ROWS || s.failed > 0) {
      const first = (j: UploadJob) => (j.state === "error" ? 0 : j.state === "uploading" ? 1 : j.state === "queued" ? 2 : 3);
      shown = [0, 1, 2, 3].flatMap((rank) => shown.filter((j) => first(j) === rank)).slice(0, MAX_ROWS);
    }
    s.rows = shown.map((j) => ({ ...j }));
    this.summary = s;
    this.listeners.forEach((l) => l());
  }
}
