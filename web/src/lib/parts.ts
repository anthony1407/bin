/**
 * Runs `send` for every index below `count`, `limit` at a time. The first
 * failure stops the others: what they would send is thrown away anyway.
 */
export async function sendParts(count: number, limit: number, signal: AbortSignal, send: (index: number, signal: AbortSignal) => Promise<void>): Promise<void> {
  const stop = new AbortController();
  const abort = () => stop.abort();
  signal.addEventListener("abort", abort);
  if (signal.aborted) abort();
  let next = 0;
  let failure: { error: unknown } | undefined;
  const worker = async () => {
    while (next < count && !stop.signal.aborted) {
      try {
        await send(next++, stop.signal);
      } catch (error) {
        failure ??= { error }; // the others then fail because they were stopped
        abort();
      }
    }
  };
  try {
    await Promise.all(Array.from({ length: Math.min(limit, count) }, worker));
  } finally {
    signal.removeEventListener("abort", abort);
  }
  if (failure) throw failure.error;
}
