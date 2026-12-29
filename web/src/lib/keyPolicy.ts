// An access key's own scope, shown and edited as an S3 policy. bin enforces a
// scope (every bucket or a list of them, read & write or read-only), not
// policies: a policy that says anything else is refused instead of being
// rounded to a scope that gives more access than it says.

export interface KeyScope {
  allBuckets: boolean;
  buckets: string[]; // without allBuckets; none: no access
  readOnly: boolean;
}

export type ParsedPolicy = { scope: KeyScope; error?: undefined } | { scope?: undefined; error: string };

const ARN = "arn:aws:s3:::";
const FULL = ["s3:*"];
const READ_ONLY = ["s3:Get*", "s3:List*"];
const STATEMENT_FIELDS = ["Sid", "Effect", "Action", "Resource"];

/** The policy that says what `scope` allows. */
export function formatKeyPolicy({ allBuckets, buckets, readOnly }: KeyScope): string {
  const policy = {
    Version: "2012-10-17",
    Statement: [
      {
        Effect: "Allow",
        Action: readOnly ? READ_ONLY : FULL,
        Resource: allBuckets ? [`${ARN}*`] : buckets.flatMap((b) => [ARN + b, `${ARN}${b}/*`]),
      },
    ],
  };
  return JSON.stringify(policy, null, 2);
}

class Refused extends Error {}

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);

/** A policy field that takes a string or a list of them. */
function strings(v: unknown, field: string): string[] {
  const list = Array.isArray(v) ? v : [v];
  if (!list.every((x) => typeof x === "string")) throw new Refused(`${field} must be a text or a list of texts.`);
  return list as string[];
}

/** Whether the actions are bin's read-only level; false when they are read & write. */
function isReadOnly(actions: string[]): boolean {
  const names = actions.map((a) => a.toLowerCase()); // action names ignore case
  if (names.some((a) => a === "s3:*" || a === "*")) return false;
  const reads = names.every((a) => a.startsWith("s3:get") || a.startsWith("s3:list"));
  if (reads && names.includes("s3:get*") && names.includes("s3:list*")) return true;
  throw new Refused(
    `A key is read & write ("s3:*") or read-only ("s3:Get*" and "s3:List*"); it cannot be limited to other actions.`,
  );
}

/** The buckets the resources name, or "all". */
function bucketsOf(resources: string[]): string[] | "all" {
  const whole = new Set<string>();
  const objects = new Set<string>();
  let all = false;
  for (const r of resources) {
    if (r === "*" || r === `${ARN}*`) {
      all = true;
      continue;
    }
    const path = r.startsWith(ARN) ? r.slice(ARN.length) : "";
    const slash = path.indexOf("/");
    const bucket = slash < 0 ? path : path.slice(0, slash);
    if (!bucket) throw new Refused(`"${r}" is not a bucket: use ${ARN}<bucket> and ${ARN}<bucket>/*.`);
    if (/[*?]/.test(bucket)) throw new Refused(`"${r}": name each bucket in full, or use ${ARN}* for all of them.`);
    if (slash >= 0 && path.slice(slash) !== "/*") {
      throw new Refused(`"${r}": a key reaches whole buckets, it cannot be limited to a folder or an object.`);
    }
    (slash < 0 ? whole : objects).add(bucket);
  }
  for (const b of new Set([...whole, ...objects])) {
    if (all) break;
    if (!whole.has(b)) throw new Refused(`Add "${ARN}${b}": a key that reaches a bucket's objects also reaches the bucket itself.`);
    if (!objects.has(b)) throw new Refused(`Add "${ARN}${b}/*": a key that reaches a bucket also reaches its objects.`);
  }
  return all ? "all" : [...whole];
}

/** The scope a policy describes, or why bin cannot apply it. */
export function parseKeyPolicy(json: string): ParsedPolicy {
  let policy: unknown;
  try {
    policy = JSON.parse(json);
  } catch {
    return { error: "This is not valid JSON." };
  }
  try {
    if (!isObject(policy) || policy.Statement === undefined) throw new Refused("The policy needs a Statement.");
    const levels = new Set<boolean>();
    const buckets = new Set<string>();
    let allBuckets = false;
    for (const s of Array.isArray(policy.Statement) ? policy.Statement : [policy.Statement]) {
      if (!isObject(s)) throw new Refused("Each statement must be an object.");
      const unknown = Object.keys(s).find((k) => !STATEMENT_FIELDS.includes(k));
      if (unknown) throw new Refused(`bin does not support ${unknown} in a key's policy.`);
      if (s.Effect !== "Allow") throw new Refused(`Effect must be "Allow": a key reaches only what is allowed here, there is nothing to deny.`);
      levels.add(isReadOnly(strings(s.Action, "Action")));
      const named = bucketsOf(strings(s.Resource, "Resource"));
      if (named === "all") allBuckets = true;
      else named.forEach((b) => buckets.add(b));
    }
    if (levels.size > 1) throw new Refused("A key has one level for all its buckets: read & write or read-only, not both.");
    return { scope: { allBuckets, buckets: allBuckets ? [] : [...buckets], readOnly: levels.has(true) } };
  } catch (e) {
    if (e instanceof Refused) return { error: e.message };
    throw e;
  }
}
