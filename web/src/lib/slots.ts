/** Lets at most `limit` tasks hold a slot at a time; the others wait their turn. */
export class Slots {
  private free: number;
  private waiting: (() => void)[] = [];

  constructor(limit: number) {
    this.free = limit;
  }

  /** Waits for a slot. Resolves to false, holding none, when `signal` aborts first. */
  acquire(signal: AbortSignal): Promise<boolean> {
    if (signal.aborted) return Promise.resolve(false);
    if (this.free > 0) {
      this.free--;
      return Promise.resolve(true);
    }
    return new Promise((resolve) => {
      const take = () => {
        signal.removeEventListener("abort", leave);
        resolve(true);
      };
      const leave = () => {
        this.waiting.splice(this.waiting.indexOf(take), 1);
        resolve(false);
      };
      signal.addEventListener("abort", leave, { once: true });
      this.waiting.push(take);
    });
  }

  /** Gives the slot to the next in line. */
  release() {
    const next = this.waiting.shift();
    if (next) next();
    else this.free++;
  }
}
