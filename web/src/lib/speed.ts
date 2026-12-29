export interface SpeedResult {
  /** Median time of a request, in milliseconds. */
  latencyMs: number;
  downloadMBps: number;
  uploadMBps: number;
  sizeMB: number;
}

export interface SpeedServer {
  ping: () => Promise<unknown>;
  /** Downloads that many bytes and resolves to how many came. */
  download: (size: number) => Promise<number>;
  upload: (body: Blob) => Promise<unknown>;
}

const MB = 1024 * 1024;

/** Measures the connection between this browser and the server. */
export async function measureSpeed(server: SpeedServer, sizeMB: number, now: () => number = () => performance.now()): Promise<SpeedResult> {
  const timed = async <T>(task: () => Promise<T>) => {
    const start = now();
    const value = await task();
    return { value, ms: Math.max(now() - start, 0.1) };
  };
  await server.ping(); // the first request may also open the connection
  const pings: number[] = [];
  for (let i = 0; i < 5; i++) pings.push((await timed(server.ping)).ms);
  const down = await timed(() => server.download(sizeMB * MB));
  if (down.value !== sizeMB * MB) throw new Error("The download ended before all the bytes arrived.");
  const body = new Blob([new Uint8Array(sizeMB * MB)]);
  const up = await timed(() => server.upload(body));
  return {
    latencyMs: pings.sort((a, b) => a - b)[2],
    downloadMBps: sizeMB / (down.ms / 1000),
    uploadMBps: sizeMB / (up.ms / 1000),
    sizeMB,
  };
}
