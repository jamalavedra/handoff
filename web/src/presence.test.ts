import assert from "node:assert/strict";
import { test } from "node:test";
import { onlookers } from "./presence.ts";

const m = (id: string) => ({ id, name: id, kind: "human" as const });

test("people here come first and aren't listed again as past viewers", () => {
  const got = onlookers([{ member: m("ann") }], [{ member: m("ann"), at: "2026-01-02" }, { member: m("bob"), at: "2026-01-01" }]);
  assert.deepEqual(got.map((o) => [o.member.id, o.here, o.at]), [["ann", true, undefined], ["bob", false, "2026-01-01"]]);
});

test("nobody yet", () => {
  assert.deepEqual(onlookers(undefined, undefined), []);
});
