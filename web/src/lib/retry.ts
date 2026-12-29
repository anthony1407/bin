export interface RetryOptions {
  /** Whether the failure may go away by itself. */
  worthRetrying: (e: unknown) => boolean;
  signal: AbortSignal;
  /** The wait before each new attempt, which also sets how many there are. */
  delays?: number[];
}

/** Runs a task again, after a pause, while it fails for a passing reason. */
export async function retry<T>(task: () => Promise<T>, { worthRetrying, signal, delays = [1000, 3000, 10_000, 20_000] }: RetryOptions): Promise<T> {
  for (let attempt = 0; ; attempt++) {
    try {
      return await task();
    } catch (e) {
      if (signal.aborted || attempt >= delays.length || !worthRetrying(e)) throw e;
      await pause(delays[attempt], signal);
      if (signal.aborted) throw e;
    }
  }
}

/** Waits, or less if `signal` aborts. */
function pause(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const end = () => {
      clearTimeout(timer);
      signal.removeEventListener("abort", end);
      resolve();
    };
    const timer = setTimeout(end, ms);
    signal.addEventListener("abort", end);
  });
}

/** An HTTP failure that is about the connection or the moment, not the request (0: no answer). */
export function isPassing(status: number): boolean {
  return status === 0 || status === 408 || status === 429 || status === 500 || (status >= 502 && status <= 504);
}
