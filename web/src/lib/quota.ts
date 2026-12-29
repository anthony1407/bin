const units = { GiB: 1024 ** 3, TiB: 1024 ** 4 };

export type QuotaUnit = keyof typeof units;

/** The bytes of a typed quota, or null when it is not a positive amount the server can take. */
export function quotaBytes(amount: string, unit: QuotaUnit): number | null {
  const bytes = Math.round(Number(amount) * units[unit]);
  return Number.isSafeInteger(bytes) && bytes > 0 ? bytes : null;
}
