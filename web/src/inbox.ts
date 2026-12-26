// The notifications list: unread updates about one task fold into a single row, so a busy task doesn't
// push everything else down. What asks something of you keeps its own row.

import type { Notification } from "./lib";

const ownRow = new Set<Notification["kind"]>(["mention", "assigned", "approval"]);

export const verb = { mention: "mentioned you in", assigned: "assigned you", approval: "needs your approval on", agent_done: "finished", followed: "changed" } as const;

// A row is its newest notification, with everything folded into it (itself first).
export type Row = Notification & { all: Notification[] };

export function fold(items: Notification[]): Row[] {
  const rows: Row[] = [];
  const open = new Map<string, Row>();
  const about = (n: Notification) => n.note_id ?? n.task_id;
  for (const n of items) { // newest first
    const row = n.read || ownRow.has(n.kind) ? undefined : open.get(about(n));
    if (row) {
      row.all.push(n);
      continue;
    }
    const fresh = { ...n, all: [n] };
    rows.push(fresh);
    if (!n.read && !ownRow.has(n.kind)) open.set(about(n), fresh);
  }
  return rows;
}

const list = (names: string[]) => (names.length < 3 ? names.join(" and ") : `${names.slice(0, 2).join(", ")} and ${names.length - 2} more`);

// who names who did what in a row, newest first: [{ names: "Ana and Bo", verb: "finished" }].
export function who(row: Row): { names: string; verb: string }[] {
  const by = new Map<string, string[]>();
  for (const n of row.all) {
    const names = by.get(verb[n.kind]) ?? [];
    const name = n.actor?.name ?? "Someone";
    if (!names.includes(name)) names.push(name);
    by.set(verb[n.kind], names);
  }
  return [...by].map(([v, names]) => ({ names: list(names), verb: v }));
}
