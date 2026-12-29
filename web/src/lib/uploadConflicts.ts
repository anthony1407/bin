// Asking about many names at once; the server takes up to 1,000, in at most 1 MiB.
const NAMES_PER_REQUEST = 500;

export interface UploadPlan<F> {
  fresh: F[];
  /** Files whose name is taken in the folder. */
  taken: F[];
}

/** Splits the chosen files into new ones and ones that would replace another. */
export async function planUpload<F extends { name: string }>(files: F[], prefix: string, existing: (keys: string[]) => Promise<string[]>): Promise<UploadPlan<F>> {
  const found = new Set<string>();
  for (let i = 0; i < files.length; i += NAMES_PER_REQUEST) {
    for (const key of await existing(files.slice(i, i + NAMES_PER_REQUEST).map((f) => prefix + f.name))) found.add(key);
  }
  const plan: UploadPlan<F> = { fresh: [], taken: [] };
  for (const f of files) (found.has(prefix + f.name) ? plan.taken : plan.fresh).push(f);
  return plan;
}
