import { useState, useSyncExternalStore } from "react";
import { useQuery } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { api, type SavedView } from "../lib";
import { activeFilters, readFilter, readPrefs, samePrefs, type ListPrefs, type Rows } from "../tasklist";

const read = (key: string): unknown => { try { return JSON.parse(localStorage.getItem(key) ?? "null"); } catch { return null; } };
const write = (key: string, v: unknown) => {
  try {
    if (v === null) localStorage.removeItem(key);
    else localStorage.setItem(key, JSON.stringify(v));
  } catch { /* private mode: this page only */ }
};

let rows: Rows = read("handoff-rows") === "compact" ? "compact" : "comfortable";
const rowsChanged = new Set<() => void>();
const onRows = (f: () => void) => { rowsChanged.add(f); return () => { rowsChanged.delete(f); }; };

// useRows is how roomy rows are: a choice for this screen, not part of a view. The toolbar sets it and
// the list reads it, so they share one value.
export function useRows(): [Rows, (r: Rows) => void] {
  return [useSyncExternalStore(onRows, () => rows), (r) => { rows = r; write("handoff-rows", r); rowsChanged.forEach((f) => f()); }];
}

export const useViews = () => useQuery({ queryKey: ["views"], queryFn: () => api.tool<{ views: SavedView[] }>("list_views") });

export type ListView = {
  prefs: ListPrefs;
  change: (patch: Partial<ListPrefs>) => void;
  // whether it looks different from how it was saved, and how to go back to that
  changed: boolean;
  reset: () => void;
  link: string;
};

// useListView is how one list is shown: as its view was saved, with this person's own changes on top.
// Changes stay in this browser, per list and view, until they're saved to the view. A filter in the
// address wins, so a copied link shows the same tasks.
export function useListView(scope: string, path: string, saved: unknown, view?: string): ListView {
  const key = `handoff-list:${scope}:${view ?? ""}`;
  const [drafts, setDrafts] = useState<Record<string, unknown>>({});
  const draft = key in drafts ? drafts[key] : read(key);
  const navigate = useNavigate();
  const filter = (useSearch({ strict: false }) as { filter?: unknown }).filter;
  const base = readPrefs(saved);
  const mine = draft ? readPrefs(draft) : base;
  const prefs = filter === undefined ? mine : { ...mine, filter: readFilter(filter) };
  const keep = (v: ListPrefs | null) => { write(key, v); setDrafts((d) => ({ ...d, [key]: v })); };
  const address = (f?: unknown) => navigate({ to: ".", search: (s) => ({ ...s, filter: f }), replace: true });
  const params = new URLSearchParams();
  if (view) params.set("view", view);
  if (JSON.stringify(prefs.filter) !== JSON.stringify(base.filter)) params.set("filter", JSON.stringify(prefs.filter));
  const query = params.toString();
  return {
    prefs,
    change: (patch) => {
      const next = { ...prefs, ...patch };
      keep(samePrefs(next, base) ? null : next);
      if (patch.filter) address(activeFilters(patch.filter) ? patch.filter : undefined);
    },
    changed: !samePrefs(prefs, base),
    reset: () => { keep(null); address(); },
    link: path + (query && `?${query}`),
  };
}
