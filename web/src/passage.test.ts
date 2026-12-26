import assert from "node:assert/strict";
import { test } from "node:test";
import { locate, maxPassage, picked } from "./passage.ts";

const cut = (nodes: string[], text: string, before?: string) => {
  const r = locate(nodes, { text, before });
  if (!r) return null;
  if (r.start.node === r.end.node) return nodes[r.start.node].slice(r.start.offset, r.end.offset);
  return [nodes[r.start.node].slice(r.start.offset), ...nodes.slice(r.start.node + 1, r.end.node), nodes[r.end.node].slice(0, r.end.offset)].join("|");
};

test("a passage is found across formatting, bullets and spacing", () => {
  assert.equal(cut(["We ", "launch", " on ", "Friday", ", then:"], "launch on  Friday"), "launch| on |Friday");
  assert.equal(cut(["write the post", "\n", "send it"], "post send"), "post|\n|send");
  assert.equal(cut(["Año “uno” 🎉 fin"], "UNO fin"), "uno” 🎉 fin");
});

test("the words before it tell two apart; without a match it's the first", () => {
  const nodes = ["pay Ana today, pay Bo today"];
  assert.deepEqual(locate(nodes, { text: "today", before: "pay Bo" })?.start, { node: 0, offset: 22 });
  assert.deepEqual(locate(nodes, { text: "today", before: "gone" })?.start, { node: 0, offset: 8 });
  assert.deepEqual(locate(nodes, { text: "today" })?.start, { node: 0, offset: 8 });
});

test("what isn't there isn't found", () => {
  assert.equal(locate(["We launch"], { text: "never" }), null);
  assert.equal(locate([], { text: "x" }), null);
  assert.equal(locate(["a — b"], { text: "—" }), null);
});

test("a selection keeps its words and the few before it", () => {
  assert.deepEqual(picked("  ten\n euros ", "We charge "), { text: "ten euros", before: "We charge" });
  assert.equal(picked(" — ", ""), null);
  assert.equal(picked("a".repeat(maxPassage + 1), ""), null);
  assert.equal(picked("x", "word ".repeat(40))!.before!.length, 60);
});
