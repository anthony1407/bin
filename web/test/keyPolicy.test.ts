import assert from "node:assert/strict";
import { test } from "node:test";
import { formatKeyPolicy, parseKeyPolicy } from "../src/lib/keyPolicy.ts";

const statement = (s: object) => JSON.stringify({ Version: "2012-10-17", Statement: [{ Effect: "Allow", Action: "s3:*", Resource: ["arn:aws:s3:::a", "arn:aws:s3:::a/*"], ...s }] });
const both = (b: string) => [`arn:aws:s3:::${b}`, `arn:aws:s3:::${b}/*`];

test("every scope survives being written as a policy", () => {
  for (const readOnly of [true, false]) {
    for (const [allBuckets, buckets] of [[true, []], [false, ["a", "b.c-d"]]] as [boolean, string[]][]) {
      const scope = { allBuckets, buckets, readOnly };
      assert.deepEqual(parseKeyPolicy(formatKeyPolicy(scope)), { scope });
    }
  }
  // No buckets: no access.
  const none = { allBuckets: false, buckets: [], readOnly: false };
  assert.deepEqual(parseKeyPolicy(formatKeyPolicy(none)), { scope: none });
});

test("equivalent policies are accepted", () => {
  assert.deepEqual(parseKeyPolicy(statement({ Sid: "x", Action: "S3:*" })).scope, { allBuckets: false, buckets: ["a"], readOnly: false });
  assert.equal(parseKeyPolicy(statement({ Resource: "*" })).scope?.allBuckets, true);
  const two = { Statement: ["a", "b"].map((b) => ({ Effect: "Allow", Action: ["s3:Get*", "s3:List*"], Resource: both(b) })) };
  assert.deepEqual(parseKeyPolicy(JSON.stringify(two)).scope, { allBuckets: false, buckets: ["a", "b"], readOnly: true });
});

test("a policy that bin would apply with more access than it says is refused", () => {
  const refused: [string, string, RegExp][] = [
    ["not JSON", "{", /not valid JSON/],
    ["no statement", "{}", /Statement/],
    ["null", "null", /Statement/],
    ["deny", statement({ Effect: "Deny" }), /Allow/],
    ["no effect", statement({ Effect: undefined }), /Allow/],
    ["one action", statement({ Action: ["s3:PutObject"] }), /read & write/],
    ["part of the read actions", statement({ Action: ["s3:GetObject"] }), /read & write/],
    ["only get", statement({ Action: ["s3:Get*"] }), /read & write/],
    ["reads and a write", statement({ Action: ["s3:Get*", "s3:List*", "s3:PutObject"] }), /read & write/],
    ["no actions", statement({ Action: [] }), /read & write/],
    ["NotAction", statement({ NotAction: "s3:DeleteObject" }), /NotAction/],
    ["a condition", statement({ Condition: { IpAddress: {} } }), /Condition/],
    ["a folder", statement({ Resource: ["arn:aws:s3:::a", "arn:aws:s3:::a/private/*"] }), /folder/],
    ["an object", statement({ Resource: ["arn:aws:s3:::a/x"] }), /folder/],
    ["objects without the bucket", statement({ Resource: "arn:aws:s3:::a/*" }), /Add "arn:aws:s3:::a"/],
    ["the bucket without its objects", statement({ Resource: "arn:aws:s3:::a" }), /Add "arn:aws:s3:::a\/\*"/],
    ["a bucket pattern", statement({ Resource: both("logs-*") }), /in full/],
    ["another service", statement({ Resource: "arn:aws:sqs:::a" }), /not a bucket/],
    ["resources that are not text", statement({ Resource: [1] }), /text/],
    ["two levels", JSON.stringify({ Statement: [{ Effect: "Allow", Action: "s3:*", Resource: both("a") }, { Effect: "Allow", Action: ["s3:Get*", "s3:List*"], Resource: both("b") }] }), /one level/],
  ];
  for (const [name, json, why] of refused) {
    const r = parseKeyPolicy(json);
    assert.equal(r.scope, undefined, name);
    assert.match(r.error ?? "", why, name);
  }
});
