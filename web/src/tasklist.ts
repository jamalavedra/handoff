// How a task list is shown: its layout, grouping, order, what's left out, and which properties show.
// Pure helpers (type imports only, so node's test runner loads them as they are); the toolbar in
// components/task-toolbar.tsx edits these.

import type { MemberRef, Property, PropValue } from "./lib";
import type { TaskPatch } from "./undo";

const isoDate = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
const localDate = (iso: string) => { const [y, m, d] = iso.split("-").map(Number); return new Date(y, m - 1, d); };
const addDays = (d: Date, n: number) => new Date(d.getFullYear(), d.getMonth(), d.getDate() + n);

export type Layout = "list" | "board" | "table";
// manual is the list's own order: priority, then due date, as the server and agents rank work.
export type Sort = "manual" | "title" | "status" | "due" | "created" | "updated";
// today includes what's overdue; weeks are calendar weeks, starting on the reader's first day.
export type DueFilter = "overdue" | "today" | "tomorrow" | "this_week" | "next_week" | "none";
// props are the picked values by property id: an option, a member id, or "" for not set.
export type Filter = { status: ("open" | "in_progress")[]; priority: number[]; due: DueFilter[]; props: Record<string, string[]> };
export type Rows = "compact" | "comfortable";
// The properties every task has. A project adds its own, known by their ids.
export type Builtin = "status" | "due" | "assignee" | "priority" | "todos" | "repeat" | "note";

// ListPrefs is how a list is shown, in the shape a saved view keeps it (core.ViewConfig).
export type ListPrefs = {
  layout: Layout;
  // "", status, assignee, due, or a property's id; dates also take a unit, as in "due:week"
  group_by: string;
  sort: Sort;
  filter: Filter;
  // the properties shown, in order; null shows the layout's own (see shownProps)
  visible: string[] | null;
  // the groups' order, by key, once someone has moved one
  columns: string[];
  show_done: boolean;
};

export const layoutLabel: Record<Layout, string> = { list: "List", board: "Board", table: "Table" };
export const sortLabel: Record<Sort, string> = { manual: "Manual", title: "Title", status: "Status", due: "Due date", created: "Date added", updated: "Last edited" };
export const dueFilterLabel: Record<DueFilter, string> = { today: "Today and overdue", tomorrow: "Tomorrow", this_week: "This week", next_week: "Next week", overdue: "Overdue", none: "No date" };
export const statusFilterLabel: Record<Filter["status"][number], string> = { open: "Todo", in_progress: "In progress" };
export const rowsLabel: Record<Rows, string> = { compact: "Compact", comfortable: "Comfortable" };
export const builtinLabel: Record<Builtin, string> = { status: "Status", due: "Due date", assignee: "Assignee", priority: "Priority", todos: "Todo progress", repeat: "Repeat", note: "Agent status" };
export const dateUnits = ["day", "week", "month"] as const;
export type DateUnit = (typeof dateUnits)[number];

export const emptyFilter: Filter = { status: [], priority: [], due: [], props: {} };
export const defaultPrefs: ListPrefs = { layout: "list", group_by: "", sort: "manual", filter: emptyFilter, visible: null, columns: [], show_done: false };

// activeFilters counts the filter options picked, for the Filter button's badge.
export const activeFilters = (f: Filter) => f.status.length + f.priority.length + f.due.length + Object.values(f.props).reduce((n, v) => n + v.length, 0);

// choosable are the properties a layout can show. Rows and cards always show the status and priority.
export const choosable = (layout: Layout, properties: Property[]): string[] => [
  ...(Object.keys(builtinLabel) as Builtin[]).filter((k) => layout === "table" || (k !== "status" && k !== "priority")),
  ...properties.map((p) => p.id),
];

// shownProps are the properties to show, in order. Until someone chooses, a table has the main
// columns and rows have everything, both with the project's own properties.
export function shownProps(p: Pick<ListPrefs, "layout" | "visible">, properties: Property[]): string[] {
  const all = choosable(p.layout, properties);
  if (p.visible) return p.visible.filter((k) => all.includes(k));
  return p.layout === "table" ? all.filter((k) => !["priority", "todos", "repeat", "note"].includes(k)) : all;
}

// move puts an item n places further along a list, stopping at the ends.
export function move<T>(xs: T[], x: T, n: number): T[] {
  const i = xs.indexOf(x);
  const rest = xs.filter((y) => y !== x);
  rest.splice(Math.max(0, Math.min(rest.length, i + n)), 0, x);
  return rest;
}

const isMember = (v: PropValue): v is MemberRef => typeof v === "object" && !Array.isArray(v);

// propText is a property's value as people read it.
export function propText(type: Property["type"], v?: PropValue): string {
  if (v === undefined) return "";
  if (Array.isArray(v)) return v.join(", ");
  if (isMember(v)) return v.name;
  if (type === "date") return localDate(String(v)).toLocaleDateString("en-US", { month: "short", day: "numeric", year: "numeric" });
  return typeof v === "number" ? v.toLocaleString("en-US", { maximumFractionDigits: 20 }) : v;
}

type Sortable = { title: string; status: string; priority: number; due?: string; created_at: string; updated_at: string };
const statusRank: Record<string, number> = { in_progress: 0, open: 1, done: 2, cancelled: 3 };

// sortTasks orders a copy of the list. Ties keep the input order (the server's: priority, then due).
export function sortTasks<T extends Sortable>(tasks: T[], sort: Sort): T[] {
  if (sort === "manual") return [...tasks];
  const byDue = (a: T, b: T) => (a.due ? (b.due ? a.due.localeCompare(b.due) : -1) : b.due ? 1 : 0);
  const cmp: Record<Exclude<Sort, "manual">, (a: T, b: T) => number> = {
    title: (a, b) => a.title.localeCompare(b.title, undefined, { sensitivity: "base", numeric: true }),
    status: (a, b) => (statusRank[a.status] ?? 9) - (statusRank[b.status] ?? 9),
    due: (a, b) => byDue(a, b) || a.priority - b.priority,
    created: (a, b) => b.created_at.localeCompare(a.created_at),
    updated: (a, b) => b.updated_at.localeCompare(a.updated_at),
  };
  return [...tasks].sort(cmp[sort]);
}

type Filterable = { title: string; status: string; priority: number; due?: string; props?: Record<string, PropValue> };

// What a list is read with: the project's own properties, the people in the workspace, and today.
export type Ctx = { properties?: Property[]; people?: MemberRef[]; now?: Date; weekStart?: number };

// dueDays is the days a due filter covers: from the first (none when it has no start) up to, but not
// including, the last.
function dueDays(d: Exclude<DueFilter, "none">, now: Date, weekStart: number): { from?: string; to: string } {
  const day = (n: number) => isoDate(addDays(now, n));
  const week = startOfWeek(now, weekStart);
  const days = (n: number) => ({ from: isoDate(addDays(week, n)), to: isoDate(addDays(week, n + 7)) });
  return { overdue: { to: day(0) }, today: { to: day(1) }, tomorrow: { from: day(1), to: day(2) }, this_week: days(0), next_week: days(7) }[d];
}

// dueQuery is what search_tasks can narrow a due filter down to, so a list doesn't load tasks it won't
// show: the days from the first pick to the last. filterTasks leaves out what's between them.
export function dueQuery(due: DueFilter[], { now = new Date(), weekStart }: Ctx = {}): { due?: "none"; due_after?: string; due_before?: string } {
  if (!due.length) return {};
  if (due.every((d) => d === "none")) return { due: "none" };
  if (due.includes("none")) return {};
  const all = due.map((d) => dueDays(d as Exclude<DueFilter, "none">, now, weekStart ?? weekFirst()));
  const from = all.every((x) => x.from) ? all.map((x) => x.from!).sort()[0] : undefined;
  return { ...(from ? { due_after: isoDate(addDays(localDate(from), -1)) } : {}), due_before: all.map((x) => x.to).sort().at(-1) };
}

// filterTasks keeps the tasks matching every group that has a pick; within a group, any pick matches.
// Closed tasks pass the status filter (they're shown only when asked for, as done). query matches
// words of the title, in any order.
export function filterTasks<T extends Filterable>(tasks: T[], f: Filter, { now = new Date(), properties = [], weekStart }: Ctx = {}, query = ""): T[] {
  const ranges = f.due.map((d) => (d === "none" ? undefined : dueDays(d, now, weekStart ?? weekFirst())));
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const dueIn = (r: { from?: string; to: string } | undefined, due?: string) => (!r ? !due : !!due && due < r.to && (!r.from || due >= r.from));
  // A pick for a property that's gone filters nothing.
  const props = properties.filter((p) => f.props[p.id]?.length);
  const propIs = (p: Property, v?: PropValue) => {
    const has = v === undefined ? [""] : Array.isArray(v) ? v : [isMember(v) ? v.id : String(v)];
    return has.some((x) => f.props[p.id].includes(x));
  };
  return tasks.filter((t) =>
    (!f.status.length || t.status === "done" || t.status === "cancelled" || f.status.includes(t.status as "open")) &&
    (!f.priority.length || f.priority.includes(t.priority)) &&
    (!f.due.length || ranges.some((r) => dueIn(r, t.due))) &&
    props.every((p) => propIs(p, t.props?.[p.name])) &&
    (!words.length || words.every((w) => t.title.toLowerCase().includes(w))),
  );
}

// weekFirst is the day a week starts on for this reader, 0 (Sunday) to 6. Browsers that can't say get
// Sunday for the largest regions that use it, else Monday.
export function weekFirst(locale = navigator.language): number {
  const l = new Intl.Locale(locale) as Intl.Locale & { getWeekInfo?: () => { firstDay: number }; weekInfo?: { firstDay: number } };
  const day = (l.getWeekInfo?.() ?? l.weekInfo)?.firstDay;
  if (day) return day % 7;
  return ["US", "CA", "MX", "BR", "JP", "IN", "IL", "KR"].includes(l.maximize().region ?? "") ? 0 : 1;
}

export const startOfWeek = (d: Date, first: number) => addDays(d, -((d.getDay() - first + 7) % 7));

// A group is a section of a list or a column of a board. set is the change that puts a task in it;
// a group without one (Overdue, Upcoming) takes no drops.
export type Group<T> = { key: string; title: string; tasks: T[]; set?: TaskPatch };

type Groupable = Filterable & { claimed_by?: unknown; assignee?: MemberRef };

// The key of the group for tasks without a value. Other keys are values: an option, a member, a date.
export const noValue = "";

// groupChoices are the ways a list can be grouped: by status, assignee, due date, or a property with
// one value from a set, or a date.
export function groupChoices(properties: Property[]): { key: string; label: string; date: boolean }[] {
  return [
    { key: "status", label: "Status", date: false },
    { key: "assignee", label: "Assignee", date: false },
    { key: "due", label: "Due date", date: true },
    ...properties.filter((p) => ["select", "person", "date"].includes(p.type)).map((p) => ({ key: p.id, label: p.name, date: p.type === "date" })),
  ];
}

const bucket: Record<DateUnit, (d: Date, first: number) => Date> = {
  day: (d) => d,
  week: startOfWeek,
  month: (d) => new Date(d.getFullYear(), d.getMonth(), 1),
};
const bucketTitle = (unit: DateUnit, d: Date) =>
  unit === "month" ? d.toLocaleDateString("en-US", { month: "long", year: "numeric" })
    : (unit === "week" ? "Week of " : "") + d.toLocaleDateString("en-US", { ...(unit === "day" ? { weekday: "short" } : {}), month: "short", day: "numeric", year: "numeric" });

// groupTasks splits tasks by group_by, keeping their order within each group. Every option and person
// gets a group, even an empty one, so a board can take a card there; dates only those in use.
export function groupTasks<T extends Groupable>(tasks: T[], groupBy: string, ctx: Ctx = {}): Group<T>[] {
  const { properties = [], people = [], now = new Date() } = ctx;
  const [key, unit] = groupBy.split(":") as [string, DateUnit | undefined];
  const property = properties.find((p) => p.id === key);
  const put = (groups: Group<T>[], of: (t: T) => string) => {
    const byKey = new Map(groups.map((g) => [g.key, g]));
    for (const t of tasks) byKey.get(of(t))?.tasks.push(t);
    return groups;
  };
  const byValue = (values: { key: string; title: string }[], none: string, of: (t: T) => string, set: (v: string) => TaskPatch) =>
    put([{ key: noValue, title: none, tasks: [], set: set(noValue) }, ...values.map((v) => ({ ...v, tasks: [], set: set(v.key) }))], of);
  const byPerson = (none: string, of: (t: T) => MemberRef | undefined, set: (v: string) => TaskPatch) => {
    // Someone who has left still has a group while tasks name them.
    const all = new Map([...people, ...tasks.flatMap((t) => of(t) ?? [])].map((m) => [m.id, { key: m.id, title: m.name }]));
    return byValue([...all.values()], none, (t) => of(t)?.id ?? noValue, set);
  };
  const byDate = (unit: DateUnit, none: string, of: (t: T) => string | undefined, set: (v: string) => TaskPatch) => {
    const start = (iso: string) => bucket[unit](localDate(iso), ctx.weekStart ?? weekFirst());
    const keyOf = (t: T) => { const v = of(t); return v ? isoDate(start(v)) : noValue; };
    const keys = [...new Set(tasks.map(keyOf))].filter(Boolean).sort();
    return byValue(keys.map((k) => ({ key: k, title: bucketTitle(unit, localDate(k)) })), none, keyOf, set);
  };

  if (property) {
    const { name, type, options = [] } = property;
    const set = (v: string) => ({ props: { [name]: v || null } });
    const of = (t: T) => t.props?.[name];
    if (type === "select") return byValue(options.map((o) => ({ key: o, title: o })), `No ${name}`, (t) => (of(t) as string | undefined) ?? noValue, set);
    if (type === "person") return byPerson(`No ${name}`, (t) => of(t) as MemberRef | undefined, set);
    if (type === "date") return byDate(unit ?? "week", `No ${name}`, (t) => of(t) as string | undefined, set);
  }
  if (key === "assignee") return byPerson("Unassigned", (t) => t.assignee, (assignee) => ({ assignee }));
  if (key === "due" && unit) return byDate(unit, "No date", (t) => t.due, (due) => ({ due }));
  if (key === "due") {
    const today = isoDate(now);
    return put([
      { key: "overdue", title: "Overdue", tasks: [] },
      { key: "today", title: "Today", tasks: [], set: { due: today } },
      { key: "upcoming", title: "Upcoming", tasks: [] },
      { key: "none", title: "No date", tasks: [], set: { due: "" } },
    ], (t) => (!t.due ? "none" : t.due < today ? "overdue" : t.due === today ? "today" : "upcoming"));
  }
  // By status, and by anything that's gone (a deleted property): claimed work is being worked on.
  return put([
    { key: "open", title: "To do", tasks: [], set: { status: "open" } },
    { key: "in_progress", title: "Working", tasks: [], set: { status: "in_progress" } },
    { key: "done", title: "Done", tasks: [], set: { status: "done" } },
  ], (t) => (t.status === "done" || t.status === "cancelled" ? "done" : t.status === "in_progress" || t.claimed_by ? "in_progress" : "open"));
}

// orderGroups applies the order people gave the groups; ones they haven't seen go last.
export function orderGroups<G extends { key: string }>(groups: G[], order: string[]): G[] {
  const rank = (g: G) => { const i = order.indexOf(g.key); return i < 0 ? order.length : i; };
  return [...groups].sort((a, b) => rank(a) - rank(b));
}

// arrange filters, sorts and (if asked) splits a list into sections, dropping empty ones. Ungrouped,
// it's one untitled section.
export function arrange<T extends Sortable & Groupable>(tasks: T[], p: Pick<ListPrefs, "sort" | "group_by" | "filter" | "columns">, ctx: Ctx = {}, query = ""): Group<T>[] {
  const shown = sortTasks(filterTasks(tasks, p.filter, ctx, query), p.sort);
  const groups = p.group_by ? orderGroups(groupTasks(shown, p.group_by, ctx), p.columns) : [{ key: "all", title: "", tasks: shown }];
  return groups.filter((g) => g.tasks.length > 0);
}

// readFilter and readPrefs take what was saved (a view, this browser, a link), keeping only what's
// still valid.
const strings = (xs: unknown) => (Array.isArray(xs) ? xs.filter((x): x is string => typeof x === "string") : []);

export function readFilter(raw: unknown): Filter {
  const f = (raw && typeof raw === "object" ? raw : {}) as Partial<Record<keyof Filter, unknown>>;
  const props = f.props && typeof f.props === "object" ? Object.entries(f.props).map(([k, v]) => [k, strings(v)] as const).filter(([, v]) => v.length) : [];
  return {
    status: strings(f.status).filter((x): x is Filter["status"][number] => Object.hasOwn(statusFilterLabel, x)),
    priority: Array.isArray(f.priority) ? f.priority.filter((x) => typeof x === "number" && x >= 0 && x <= 4) : [],
    due: strings(f.due).filter((x): x is DueFilter => Object.hasOwn(dueFilterLabel, x)),
    props: Object.fromEntries(props.sort(([a], [b]) => a.localeCompare(b))),
  };
}

export function readPrefs(raw: unknown): ListPrefs {
  const v = (raw && typeof raw === "object" ? raw : {}) as Partial<Record<keyof ListPrefs, unknown>>;
  const known = <K extends string>(x: unknown, of: Record<K, string>, otherwise: K) => (typeof x === "string" && Object.hasOwn(of, x) ? (x as K) : otherwise);
  return {
    layout: known(v.layout, layoutLabel, defaultPrefs.layout),
    group_by: typeof v.group_by === "string" ? v.group_by : "",
    sort: known(v.sort, sortLabel, defaultPrefs.sort),
    filter: readFilter(v.filter),
    visible: Array.isArray(v.visible) ? strings(v.visible) : null,
    columns: strings(v.columns),
    show_done: v.show_done === true,
  };
}

// samePrefs compares what two saved forms mean, so a view counts as changed only when it looks different.
export const samePrefs = (a: unknown, b: unknown) => JSON.stringify(readPrefs(a)) === JSON.stringify(readPrefs(b));
