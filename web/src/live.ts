import { useEffect } from "react";
import { useQueryClient } from "@tanstack/react-query";
import type { Progress } from "./activity";

type Listener = (m: Progress) => void;
const listeners = new Set<Listener>();

// onProgress hears the agent's steps as it works (see agent-activity.ts). They change nothing stored,
// so they go to whoever shows them instead of refreshing every query.
export function onProgress(fn: Listener) {
  listeners.add(fn);
  return () => { listeners.delete(fn); };
}

// useLive keeps every open query fresh: the server pushes "task X changed" and we refetch.
export function useLive(enabled: boolean) {
  const qc = useQueryClient();
  useEffect(() => {
    if (!enabled || typeof EventSource === "undefined") return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const refresh = () => {
      clearTimeout(timer);
      // A tab in the background leaves its open task or note alone: reading it again counts as looking
      // at it ("Viewed by"). It catches up when the tab is shown.
      timer = setTimeout(() => qc.invalidateQueries({ predicate: (q) => !(document.hidden && ["task", "note"].includes(String(q.queryKey[0]))) }), 150);
    };
    const es = new EventSource("/api/live");
    let lost = false;
    es.onmessage = (e) => {
      try {
        const m = JSON.parse(e.data) as { kind: string; task?: string; note?: string };
        if (m.kind === "progress") return void listeners.forEach((l) => l(m as Progress));
        if (m.kind === "sidebar") return void ["sidebar", "projects"].forEach((k) => qc.invalidateQueries({ queryKey: [k] }));
        if (m.kind === "presence" && document.hidden) return;
        if (m.kind === "presence" && m.note) return void qc.invalidateQueries({ queryKey: ["note", m.note] });
        if (m.kind === "presence" && m.task) return void qc.invalidateQueries({ queryKey: ["task", m.task] });
      } catch {
        // not JSON: refresh everything
      }
      refresh();
    };
    es.onerror = () => { lost = true; };
    es.onopen = () => { if (lost) refresh(); lost = false; };
    return () => { clearTimeout(timer); es.close(); };
  }, [enabled, qc]);
}
