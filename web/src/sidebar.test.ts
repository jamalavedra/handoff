import assert from "node:assert/strict";
import { test } from "node:test";
import { addSection, editSection, moveSection, nudge, nudgeSection, pin, place, plainLayout, projectsSection, removeSection, sectionOf, shown, unpin, type SidebarItem, type SidebarLayout } from "./sidebar.ts";

const all = ["a", "b", "c", "d"].map((id) => ({ id }));
const item = (id: string): SidebarItem => ({ kind: "project", id });
const base = plainLayout(all);
// "pins: b | s1: a | projects: c d", as the sidebar draws it.
const draw = (l: SidebarLayout) => {
  const s = shown(l, all);
  return [{ id: "pins", items: s.pins }, ...s.sections].map((x) => [`${x.id}:`, ...x.items.map((y) => y.id)].join(" ")).join(" | ");
};

test("pinning moves a project on top; unpinning puts it back in its section", () => {
  const l = pin(pin(base, item("c")), item("a"), "c");
  assert.equal(draw(l), "pins: a c | projects: b d");
  assert.equal(draw(unpin(l, "a")), "pins: c | projects: a b d");
  assert.equal(pin(l, item("a"), "a"), l);
});

test("a new section sits above Projects and takes projects in the order dropped", () => {
  let l = addSection(base, "s1", "Clients");
  assert.equal(draw(l), "pins: | s1: | projects: a b c d");
  l = place(place(place(l, item("d"), "s1"), item("b"), "s1"), item("a"), "s1", "b");
  assert.equal(draw(l), "pins: | s1: d a b | projects: c");
  assert.equal(sectionOf(l, "a"), "s1");
  assert.equal(draw(place(l, item("a"), projectsSection, "c")), "pins: | s1: d b | projects: a c");
  assert.equal(place(l, item("a"), "s1", "a"), l);
});

test("moving a pinned project into a section unpins it", () => {
  const l = place(pin(addSection(base, "s1", "Clients"), item("a")), item("a"), "s1");
  assert.equal(draw(l), "pins: | s1: a | projects: b c d");
});

test("deleting a section returns its projects; Projects itself stays", () => {
  const l = place(addSection(base, "s1", "Clients"), item("a"), "s1");
  assert.equal(draw(removeSection(l, "s1")), "pins: | projects: b c d a");
  assert.equal(removeSection(l, projectsSection), l);
  assert.equal(removeSection(l, "nope"), l);
});

test("up and down skip over pinned projects and stop at the ends", () => {
  const l = pin(base, item("b"));
  assert.equal(draw(nudge(l, "c", -1)), "pins: b | projects: c a d");
  assert.equal(draw(nudge(l, "a", -1)), "pins: b | projects: a c d");
  assert.equal(draw(nudge(l, "d", 1)), "pins: b | projects: a c d");
  assert.equal(draw(nudge(pin(l, item("a")), "a", -1)), "pins: a b | projects: c d");
});

test("sections, Projects included, can be reordered, renamed and folded", () => {
  const l = addSection(addSection(base, "s1", "One"), "s2", "Two");
  const order = (x: SidebarLayout) => x.sections.map((s) => s.id).join(" ");
  assert.equal(order(l), "s1 s2 projects");
  assert.equal(order(moveSection(l, projectsSection, "s1")), "projects s1 s2");
  assert.equal(moveSection(l, "s1", "s1"), l);
  assert.equal(order(nudgeSection(l, "s2", -1)), "s2 s1 projects");
  assert.equal(order(nudgeSection(l, "s1", -1)), "s1 s2 projects");
  const e = editSection(editSection(l, "s1", { name: "Uno" }), "s1", { collapsed: true }).sections[0];
  assert.deepEqual([e.name, e.collapsed], ["Uno", true]);
});

test("projects that are gone aren't drawn", () => {
  assert.equal(draw(pin(place(base, item("zz"), projectsSection), item("yy"))), "pins: | projects: a b c d");
});
