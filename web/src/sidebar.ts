// The arrangement of a member's sidebar (get_sidebar / set_sidebar): pins on top, then sections in
// order. Every change is a new layout, saved whole.

export type SidebarItem = { kind: "project"; id: string };
export type SidebarSection = { id: string; name: string; collapsed: boolean; items: SidebarItem[] };
export type SidebarLayout = { pins: SidebarItem[]; sections: SidebarSection[] };

// The built-in section: every project not in another one. It can be moved and folded, not removed.
export const projectsSection = "projects";

// plainLayout is the sidebar before it has loaded: every project under Projects.
export const plainLayout = (projects: { id: string }[]): SidebarLayout => ({
  pins: [],
  sections: [{ id: projectsSection, name: "Projects", collapsed: false, items: projects.map((p) => ({ kind: "project", id: p.id })) }],
});

const has = (items: SidebarItem[], id: string) => items.some((x) => x.id === id);

// insert puts x before the element `before` names, or last.
function insert<T extends { id: string }>(list: T[], x: T, before?: string): T[] {
  const rest = list.filter((y) => y.id !== x.id);
  const at = before === undefined ? -1 : rest.findIndex((y) => y.id === before);
  return at < 0 ? [...rest, x] : [...rest.slice(0, at), x, ...rest.slice(at)];
}

// shift moves the element with this id one place up (-1) or down (1).
function shift<T extends { id: string }>(list: T[], id: string, by: -1 | 1): T[] {
  const from = list.findIndex((x) => x.id === id);
  const to = from + by;
  if (from < 0 || to < 0 || to >= list.length) return list;
  const next = [...list];
  [next[from], next[to]] = [next[to], next[from]];
  return next;
}

export const isPinned = (l: SidebarLayout, id: string) => has(l.pins, id);

export const pin = (l: SidebarLayout, item: SidebarItem, before?: string): SidebarLayout =>
  item.id === before ? l : { ...l, pins: insert(l.pins, item, before) };

export const unpin = (l: SidebarLayout, id: string): SidebarLayout => ({ ...l, pins: l.pins.filter((x) => x.id !== id) });

export const sectionOf = (l: SidebarLayout, id: string) => l.sections.find((s) => has(s.items, id))?.id ?? projectsSection;

// place moves an item into a section, before another item or last. It's no longer pinned: a pinned item
// shows only on top, so moving one into a section would otherwise look like nothing happened.
export function place(l: SidebarLayout, item: SidebarItem, section: string, before?: string): SidebarLayout {
  if (item.id === before) return l;
  return {
    pins: l.pins.filter((x) => x.id !== item.id),
    sections: l.sections.map((s) => ({ ...s, items: s.id === section ? insert(s.items, item, before) : s.items.filter((x) => x.id !== item.id) })),
  };
}

// nudge moves an item one place among what's shown around it: the pins, or its section's unpinned items.
export function nudge(l: SidebarLayout, id: string, by: -1 | 1): SidebarLayout {
  if (isPinned(l, id)) return { ...l, pins: shift(l.pins, id, by) };
  return {
    ...l,
    sections: l.sections.map((s) => {
      if (!has(s.items, id)) return s;
      const shown = shift(s.items.filter((x) => !isPinned(l, x.id)), id, by);
      return { ...s, items: [...shown, ...s.items.filter((x) => isPinned(l, x.id))] };
    }),
  };
}

export const addSection = (l: SidebarLayout, id: string, name: string): SidebarLayout => ({
  ...l,
  sections: insert(l.sections, { id, name, collapsed: false, items: [] }, projectsSection),
});

export const editSection = (l: SidebarLayout, id: string, patch: Partial<Pick<SidebarSection, "name" | "collapsed">>): SidebarLayout => ({
  ...l,
  sections: l.sections.map((s) => (s.id === id ? { ...s, ...patch } : s)),
});

// removeSection gives its items back to Projects.
export function removeSection(l: SidebarLayout, id: string): SidebarLayout {
  const gone = l.sections.find((s) => s.id === id);
  if (!gone || id === projectsSection) return l;
  return {
    ...l,
    sections: l.sections.filter((s) => s.id !== id).map((s) => (s.id === projectsSection ? { ...s, items: [...s.items, ...gone.items] } : s)),
  };
}

export const moveSection = (l: SidebarLayout, id: string, before: string): SidebarLayout => {
  const s = l.sections.find((x) => x.id === id);
  return !s || id === before ? l : { ...l, sections: insert(l.sections, s, before) };
};

export const nudgeSection = (l: SidebarLayout, id: string, by: -1 | 1): SidebarLayout => ({ ...l, sections: shift(l.sections, id, by) });

// shown is the layout with its items looked up, for drawing: what isn't there is left out, and a pinned
// item shows among the pins only.
export function shown<T extends { id: string }>(l: SidebarLayout, all: T[]) {
  const by = new Map(all.map((x) => [x.id, x]));
  const look = (items: SidebarItem[]) => items.flatMap((x) => by.get(x.id) ?? []);
  return {
    pins: look(l.pins),
    sections: l.sections.map(({ items, ...s }) => ({ ...s, items: look(items.filter((x) => !isPinned(l, x.id))) })),
  };
}
