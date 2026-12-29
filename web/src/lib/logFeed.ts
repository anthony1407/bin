import type { LogEntry } from "../api";

export interface LogPage {
  entries: LogEntry[];
  /** Number of the newest line. */
  latest: number;
  /** When the server started: its lines are numbered from 1 again each time. */
  started?: string;
}

export interface LogLine extends LogEntry {
  /** Unlike `seq`, not repeated after the server restarts. */
  id: string;
  /** The first line after a restart. */
  restarted?: boolean;
}

/** Follows the server log, asking for what came after the last line seen. */
export class LogFeed {
  private latest = 0;
  private started: string | undefined;
  private runs = 0;
  private busy = false;
  private fetchPage: (after: number) => Promise<LogPage>;

  constructor(fetchPage: (after: number) => Promise<LogPage>) {
    this.fetchPage = fetchPage;
  }

  /** The new lines. None while an earlier call is still waiting: both would bring the same ones. */
  async poll(): Promise<LogLine[]> {
    if (this.busy) return [];
    this.busy = true;
    try {
      let page = await this.fetchPage(this.latest);
      const restarted = this.started !== undefined && page.started !== this.started;
      if (restarted) {
        // Counted from the old server's last line, the answer lacks the new one's first lines.
        if (this.latest > 0) page = await this.fetchPage(0);
        this.runs++;
      }
      this.started = page.started;
      this.latest = page.entries.at(-1)?.seq ?? page.latest;
      return page.entries.map((e, i) => ({ ...e, id: `${this.runs}-${e.seq}`, restarted: (restarted && i === 0) || undefined }));
    } finally {
      this.busy = false;
    }
  }
}
