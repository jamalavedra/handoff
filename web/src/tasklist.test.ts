import { test } from "node:test";
import assert from "node:assert/strict";
import { activeFilters, arrange, choosable, defaultPrefs, dueQuery, emptyFilter, filterTasks, groupChoices, groupTasks, move, orderGroups, propText, readFilter, readPrefs, samePrefs, shownProps, sortTasks, startOfWeek, weekFirst, type DueFilter } from "./tasklist.ts";
import type { MemberRef, Property, PropValue } from "./lib.ts";

const now = new Date(2026, 9, 13); // Tuesday, Oct 13, 2026
type Opts = { priority?: number; due?: string; status?: string; title?: string; created?: string; updated?: string; props?: Record<string, PropValue>; assignee?: MemberRef; claimed_by?: MemberRef };
const t = (id: string, o: Opts = {}) => ({
  id, title: o.title ?? id, priority: o.priority ?? 2, due: o.due, status: o.status ?? "open", props: o.props, assignee: o.assignee, claimed_by: o.claimed_by,
  created_at: o.created ?? "2026-10-01T00:00:00Z", updated_at: o.updated ?? "2026-10-01T00:00:00Z",
});
const ids = (xs: { id: string }[]) => xs.map((x) => x.id).join("");
const shape = (gs: { key: string; tasks: { id: string }[] }[]) => gs.map((g) => [g.key, ids(g.tasks)]);

const tasks = [
  t("a", { priority: 2, due: "2026-10-20", created: "2026-10-03T00:00:00Z", updated: "2026-10-05T00:00:00Z", title: "Zebra" }),
  t("b", { priority: 0, created: "2026-10-02T00:00:00Z", title: "apple" }),
  t("c", { priority: 2, due: "2026-10-01", status: "in_progress", created: "2026-10-04T00:00:00Z", updated: "2026-10-09T00:00:00Z", title: "Mango" }),
  t("d", { priority: 1, due: "2026-10-13", title: "banana" }),
];

const ann: MemberRef = { id: "m1", name: "Ann", kind: "human" }, bob: MemberRef = { id: "m2", name: "Bob", kind: "human" }, gone: MemberRef = { id: "m3", name: "Gone", kind: "human" };
const properties: Property[] = [
  { id: "p1", name: "Stage", type: "select", options: ["Lead", "Won"] },
  { id: "p2", name: "Owner", type: "person" },
  { id: "p3", name: "Call", type: "date" },
  { id: "p4", name: "Tags", type: "multi_select", options: ["EU", "US"] },
  { id: "p5", name: "Check", type: "number" },
];
const deals = [
  t("a", { props: { Stage: "Lead", Owner: ann, Call: "2026-10-12", Tags: ["EU", "US"] } }),
  t("b", { props: { Stage: "Won", Owner: gone, Call: "2026-10-18", Tags: ["US"] } }),
  t("c", { props: { Call: "2026-11-02" } }),
  t("d", { props: { Stage: "Lead", Call: "2026-10-11" } }),
  t("e"),
];
const ctx = { properties, people: [ann, bob], now, weekStart: 1 };

test("sorts", () => {
  assert.equal(ids(sortTasks(tasks, "manual")), "abcd"); // the server's order, as it came
  assert.equal(ids(sortTasks(tasks, "status")), "cabd"); // in progress first
  assert.equal(ids(sortTasks(tasks, "due")), "cdab");
  assert.equal(ids(sortTasks(tasks, "created")), "cabd");
  assert.equal(ids(sortTasks(tasks, "updated")), "cabd");
  assert.equal(ids(sortTasks(tasks, "title")), "bdca");
  assert.equal(ids(tasks), "abcd"); // the input is left alone
});

test("filters", () => {
  assert.equal(ids(filterTasks(tasks, emptyFilter, { now })), "abcd");
  assert.equal(ids(filterTasks(tasks, { ...emptyFilter, status: ["in_progress"] }, { now })), "c");
  assert.equal(ids(filterTasks(tasks, { ...emptyFilter, priority: [0, 1] }, { now })), "bd");
  assert.equal(ids(filterTasks(tasks, { ...emptyFilter, due: ["overdue", "none"] }, { now })), "bc");
  assert.equal(ids(filterTasks(tasks, { ...emptyFilter, due: ["today"] }, { now })), "cd"); // overdue too
  assert.equal(ids(filterTasks(tasks, { ...emptyFilter, due: ["next_week"] }, { now, weekStart: 1 })), "a");
  assert.equal(ids(filterTasks(tasks, { ...emptyFilter, due: ["tomorrow"], priority: [2] }, { now })), "");
  // Done tasks (shown only when asked for) aren't hidden by a status pick.
  assert.equal(ids(filterTasks([t("x", { status: "done" })], { ...emptyFilter, status: ["open"] }, { now })), "x");
  assert.equal(ids(filterTasks(tasks, emptyFilter, { now }, "an")), "cd"); // mANgo, bANana
  assert.equal(ids(filterTasks(tasks, emptyFilter, { now }, "BAN  na")), "d");
  assert.equal(activeFilters({ status: ["open"], priority: [0, 1], due: [], props: { p1: ["Lead", ""] } }), 5);
});

test("due ranges are calendar days and weeks", () => {
  // Which of the days around a date each filter takes, by how many days off they are.
  const days = (at: Date, due: DueFilter, weekStart: number) => {
    const all = Array.from({ length: 29 }, (_, i) => i - 14).map((n) => {
      const d = new Date(at.getFullYear(), at.getMonth(), at.getDate() + n);
      return { ...t(String(n)), due: `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}` };
    });
    const got = filterTasks(all, { ...emptyFilter, due: [due] }, { now: at, weekStart });
    return [Number(got[0].id), Number(got.at(-1)!.id), got.length];
  };
  const sunday = new Date(2026, 9, 18), monday = new Date(2026, 9, 19), eve = new Date(2026, 11, 31, 23, 59); // a Thursday
  assert.deepEqual(days(sunday, "today", 1), [-14, 0, 15]);
  assert.deepEqual(days(sunday, "overdue", 1), [-14, -1, 14]);
  assert.deepEqual(days(sunday, "tomorrow", 1), [1, 1, 1]);
  assert.deepEqual(days(sunday, "this_week", 1), [-6, 0, 7]);
  assert.deepEqual(days(sunday, "this_week", 0), [0, 6, 7]);
  assert.deepEqual(days(sunday, "next_week", 1), [1, 7, 7]);
  assert.deepEqual(days(monday, "this_week", 1), [0, 6, 7]);
  assert.deepEqual(days(monday, "this_week", 0), [-1, 5, 7]);
  assert.deepEqual(days(monday, "next_week", 0), [6, 12, 7]);
  assert.deepEqual(days(eve, "tomorrow", 1), [1, 1, 1]);
  assert.deepEqual(days(eve, "this_week", 1), [-3, 3, 7]);
  assert.deepEqual(days(eve, "next_week", 1), [4, 10, 7]);
});

test("asks the server only for the days a due filter can show", () => {
  const at = { now, weekStart: 1 };
  assert.deepEqual(dueQuery([], at), {});
  assert.deepEqual(dueQuery(["today"], at), { due_before: "2026-10-14" });
  assert.deepEqual(dueQuery(["next_week"], at), { due_after: "2026-10-18", due_before: "2026-10-26" });
  assert.deepEqual(dueQuery(["next_week", "tomorrow"], at), { due_after: "2026-10-13", due_before: "2026-10-26" });
  assert.deepEqual(dueQuery(["overdue", "next_week"], at), { due_before: "2026-10-26" });
  assert.deepEqual(dueQuery(["none"], at), { due: "none" });
  assert.deepEqual(dueQuery(["none", "today"], at), {}); // dated and undated: only the browser can
});

test("filters by a project's own properties", () => {
  const by = (props: Record<string, string[]>) => ids(filterTasks(deals, { ...emptyFilter, props }, ctx));
  assert.equal(by({ p1: ["Lead"] }), "ad");
  assert.equal(by({ p1: ["Won", ""] }), "bce"); // any pick matches, not set included
  assert.equal(by({ p1: ["Lead"], p4: ["US"] }), "a"); // every property has to
  assert.equal(by({ p2: ["m1"] }), "a");
  assert.equal(by({ p1: [] }), "abcde");
  assert.equal(by({ deleted: ["x"] }), "abcde"); // a property that's gone hides nothing
});

test("arranges flat by default, in sections when grouped", () => {
  assert.deepEqual(shape(arrange(tasks, defaultPrefs, { now })), [["all", "abcd"]]);
  assert.deepEqual(shape(arrange(tasks, { ...defaultPrefs, group_by: "due" }, { now })), [["overdue", "c"], ["today", "d"], ["upcoming", "a"], ["none", "b"]]);
  assert.deepEqual(arrange([], defaultPrefs, { now }), []);
  assert.deepEqual(arrange([], { ...defaultPrefs, group_by: "due" }, { now }), []);
  assert.deepEqual(shape(arrange(deals, { ...defaultPrefs, group_by: "p1", columns: ["Won"] }, ctx)), [["Won", "b"], ["", "ce"], ["Lead", "ad"]]); // the group that was moved comes first
});

test("groups by status, with claimed work as working", () => {
  const gs = groupTasks([t("a"), t("b", { claimed_by: ann }), t("c", { status: "in_progress" }), t("d", { status: "done", claimed_by: ann }), t("e", { status: "cancelled" })], "");
  assert.deepEqual(shape(gs), [["open", "a"], ["in_progress", "bc"], ["done", "de"]]);
  assert.deepEqual(gs.map((g) => g.set), [{ status: "open" }, { status: "in_progress" }, { status: "done" }]);
  // A view grouped by a property that was deleted still shows every task.
  assert.deepEqual(shape(groupTasks(deals, "deleted", ctx)), [["open", "abcde"], ["in_progress", ""], ["done", ""]]);
});

test("groups by a select, empty options included", () => {
  const gs = groupTasks(deals.slice(2), "p1", ctx);
  assert.deepEqual(gs.map((g) => [g.title, ids(g.tasks)]), [["No Stage", "ce"], ["Lead", "d"], ["Won", ""]]);
  assert.deepEqual(gs.map((g) => g.set), [{ props: { Stage: null } }, { props: { Stage: "Lead" } }, { props: { Stage: "Won" } }]);
});

test("groups by a person, keeping one who left while tasks name them", () => {
  assert.deepEqual(groupTasks(deals, "p2", ctx).map((g) => [g.title, ids(g.tasks)]), [["No Owner", "cde"], ["Ann", "a"], ["Bob", ""], ["Gone", "b"]]);
  const gs = groupTasks([t("a", { assignee: bob }), t("b")], "assignee", ctx);
  assert.deepEqual(gs.map((g) => [g.title, ids(g.tasks), g.set]), [["Unassigned", "b", { assignee: "" }], ["Ann", "", { assignee: "m1" }], ["Bob", "a", { assignee: "m2" }]]);
});

test("groups by date: day, week and month", () => {
  assert.deepEqual(shape(groupTasks(deals, "p3:day", ctx)), [["", "e"], ["2026-10-11", "d"], ["2026-10-12", "a"], ["2026-10-18", "b"], ["2026-11-02", "c"]]);
  // Sunday the 11th ends a week that starts on Monday, and starts one that starts on Sunday.
  assert.deepEqual(shape(groupTasks(deals, "p3:week", ctx)), [["", "e"], ["2026-10-05", "d"], ["2026-10-12", "ab"], ["2026-11-02", "c"]]);
  assert.deepEqual(shape(groupTasks(deals, "p3:week", { ...ctx, weekStart: 0 })), [["", "e"], ["2026-10-11", "ad"], ["2026-10-18", "b"], ["2026-11-01", "c"]]);
  const months = groupTasks(deals, "p3:month", ctx);
  assert.deepEqual(months.map((g) => [g.title, ids(g.tasks)]), [["No Call", "e"], ["October 2026", "abd"], ["November 2026", "c"]]);
  assert.deepEqual(months[1].set, { props: { Call: "2026-10-01" } });
  assert.deepEqual(shape(groupTasks(tasks, "due:month", ctx)), [["", "b"], ["2026-10-01", "acd"]]);
  // Overdue and Upcoming aren't a date, so nothing can be dropped there.
  assert.deepEqual(groupTasks(tasks, "due", ctx).map((g) => g.set), [undefined, { due: "2026-10-13" }, undefined, { due: "" }]);
});

test("weeks start where the reader's do", () => {
  assert.equal(weekFirst("en-US"), 0);
  assert.equal(weekFirst("en-GB"), 1);
  assert.deepEqual(startOfWeek(new Date(2027, 0, 1), 1), new Date(2026, 11, 28)); // across a year end
  assert.deepEqual(startOfWeek(new Date(2026, 9, 12), 1), new Date(2026, 9, 12));
});

test("offers grouping only by what has groups", () => {
  assert.deepEqual(groupChoices(properties).map((c) => c.key), ["status", "assignee", "due", "p1", "p2", "p3"]);
});

test("shows the layout's own properties until someone chooses", () => {
  const own = properties.map((p) => p.id);
  assert.deepEqual(shownProps(defaultPrefs, properties), ["due", "assignee", "todos", "repeat", "note", ...own]);
  assert.deepEqual(shownProps({ layout: "table", visible: null }, properties), ["status", "due", "assignee", ...own]);
  assert.deepEqual(shownProps({ layout: "table", visible: ["p3", "gone", "due"] }, properties), ["p3", "due"]); // in the chosen order
  assert.deepEqual(shownProps({ layout: "table", visible: [] }, properties), []); // hiding everything stays hidden
  assert.ok(!choosable("board", []).includes("status"));
});

test("moves along a list, stopping at the ends", () => {
  assert.deepEqual(move(["a", "b", "c"], "b", -1), ["b", "a", "c"]);
  assert.deepEqual(move(["a", "b", "c"], "b", 1), ["a", "c", "b"]);
  assert.deepEqual(move(["a", "b"], "a", -1), ["a", "b"]);
  assert.deepEqual(move(["a", "b"], "b", 1), ["a", "b"]);
  assert.deepEqual(orderGroups([{ key: "x" }, { key: "y" }, { key: "z" }], ["z", "x"]).map((g) => g.key), ["z", "x", "y"]);
});

test("reads values as people do", () => {
  assert.equal(propText("person", ann), "Ann");
  assert.equal(propText("multi_select", ["EU", "US"]), "EU, US");
  assert.equal(propText("date", "2026-10-09"), "Oct 9, 2026");
  assert.equal(propText("number", 25000.5), "25,000.5");
  assert.equal(propText("number", 0), "0");
  assert.equal(propText("text"), "");
});

test("reads saved preferences, dropping what's invalid", () => {
  for (const nothing of [null, undefined, "text", 3, []]) assert.deepEqual(readPrefs(nothing), defaultPrefs);
  assert.deepEqual(readPrefs({ layout: "table", group_by: "p1", sort: "due", visible: ["due", 3], columns: ["Won"], show_done: true, extra: 1, filter: { status: ["open", "bogus"], priority: [1, 9], due: ["today", "toString"], props: { p1: ["Lead", 4], p2: [] } } }), {
    layout: "table", group_by: "p1", sort: "due", visible: ["due"], columns: ["Won"], show_done: true, filter: { status: ["open"], priority: [1], due: ["today"], props: { p1: ["Lead"] } },
  });
  assert.equal(readPrefs({ sort: "priority" }).sort, "manual");
  assert.deepEqual(readFilter("due"), emptyFilter);
});

test("a view has changed only when it looks different", () => {
  assert.ok(samePrefs(null, defaultPrefs));
  assert.ok(samePrefs({ layout: "list", filter: {} }, defaultPrefs)); // as the server returns an untouched view
  assert.ok(samePrefs({ filter: { props: { a: ["1"], b: ["2"] } } }, { filter: { props: { b: ["2"], a: ["1"] } } }));
  assert.ok(!samePrefs({ visible: [] }, { visible: null }));
});
