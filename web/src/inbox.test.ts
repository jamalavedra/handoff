import assert from "node:assert/strict";
import { test } from "node:test";
import { fold, who } from "./inbox.ts";
import type { Notification } from "./lib.ts";

let id = 100;
const n = (task: string, kind: Notification["kind"], actor: string, more: Partial<Notification> = {}): Notification =>
  ({ id: id--, kind, task_id: task, task_title: task, actor: { id: actor, name: actor, kind: "agent" }, excerpt: `${actor} says`, read: false, at: "", ...more });

test("unread updates about one task become one row with the newest words", () => {
  const rows = fold([n("a", "agent_done", "Ana", { excerpt: "newest" }), n("b", "agent_done", "Bo"), n("a", "agent_done", "Bo", { excerpt: "older" }), n("a", "agent_done", "Ana")]);
  assert.deepEqual(rows.map((r) => [r.task_id, r.all.length, r.excerpt]), [["a", 3, "newest"], ["b", 1, "Bo says"]]);
  assert.deepEqual(who(rows[0]), [{ names: "Ana and Bo", verb: "finished" }]);
});

test("a mention, an assignment and an approval keep their own rows, in place", () => {
  const rows = fold([n("a", "agent_done", "Ana"), n("a", "mention", "Bo"), n("a", "assigned", "Bo"), n("a", "approval", "Bo"), n("a", "mention", "Bo"), n("a", "agent_done", "Ana")]);
  assert.deepEqual(rows.map((r) => [r.kind, r.all.length]), [["agent_done", 2], ["mention", 1], ["assigned", 1], ["approval", 1], ["mention", 1]]);
});

test("changes to what you follow fold per task, and per note", () => {
  const rows = fold([n("", "followed", "Ana", { note_id: "n1" }), n("", "followed", "Bo", { note_id: "n2" }), n("a", "followed", "Bo"), n("", "followed", "Bo", { note_id: "n1" })]);
  assert.deepEqual(rows.map((r) => [r.note_id ?? r.task_id, r.all.length]), [["n1", 2], ["n2", 1], ["a", 1]]);
  assert.deepEqual(who(rows[0]), [{ names: "Ana and Bo", verb: "changed" }]);
});

test("what was already read stays as it was", () => {
  const rows = fold([n("a", "agent_done", "Ana"), n("a", "agent_done", "Ana", { read: true }), n("a", "agent_done", "Ana", { read: true })]);
  assert.deepEqual(rows.map((r) => [r.read, r.all.length]), [[false, 1], [true, 1], [true, 1]]);
});

test("many names are cut short; a missing one reads as Someone", () => {
  const [row] = fold([n("a", "agent_done", "Ana"), n("a", "agent_done", "Bo"), n("a", "agent_done", "Cy"), n("a", "agent_done", "x", { actor: undefined })]);
  assert.equal(who(row)[0].names, "Ana, Bo and 2 more");
  assert.deepEqual(fold([]), []);
});
