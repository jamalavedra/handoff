import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckSquare, Plus, X } from "lucide-react";
import { toast } from "sonner";
import { api, cn, type Task, type TaskRef } from "../lib";
import { CommandDialog, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from "@/components/ui/command";
import { undoable } from "./feedback";
import { TaskLink } from "./tasklink";

// RelatedTasks lists the tasks linked with this one, whichever side linked them, and adds or drops
// links. With none it shows nothing until picking is on (the ⋯ menu's "Add related task…").
export function RelatedTasks({ task, related, locked, picking, setPicking }: { task: string; related: TaskRef[]; locked: boolean; picking: boolean; setPicking: (on: boolean) => void }) {
  const qc = useQueryClient();
  const link = (other: string, remove: boolean) => api.tool("link_tasks", { blocker: task, blocked: other, type: "related", remove });
  const change = useMutation({
    mutationFn: (v: { other: TaskRef; remove: boolean }) => link(v.other.id, v.remove),
    onSuccess: (_r, v) => {
      qc.invalidateQueries();
      undoable(qc, `${v.remove ? "Unlinked" : "Linked"} “${v.other.title}”`, () => link(v.other.id, !v.remove), () => link(v.other.id, v.remove));
    },
    onError: (e) => toast.error(e.message),
  });
  return (
    <>
      {related.length > 0 && (
        <section aria-label="Related tasks" className="mb-6">
          <h2 className="mb-1 text-[13px] font-medium text-muted-foreground">Related</h2>
          <ul className="-mx-2 flex flex-col">
            {related.map((r) => (
              <li key={r.id} className="group flex min-h-9 items-center gap-2 rounded-lg px-2 text-sm hover:bg-muted">
                <CheckSquare aria-hidden className="size-4 shrink-0 text-muted-foreground" />
                <TaskLink id={r.id} className={cn("min-w-0 flex-1 truncate py-1.5", (r.status === "done" || r.status === "cancelled") && "text-muted-foreground line-through")}>{r.title}</TaskLink>
                {!locked && (
                  <button type="button" onClick={() => change.mutate({ other: r, remove: true })} aria-label={`Unlink “${r.title}”`} title="Unlink" className="flex size-7 shrink-0 items-center justify-center rounded text-muted-foreground opacity-0 outline-none hover:bg-foreground/10 hover:text-foreground focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-ring group-hover:opacity-100 max-md:opacity-60">
                    <X className="size-3.5" />
                  </button>
                )}
              </li>
            ))}
          </ul>
          {!locked && <button type="button" onClick={() => setPicking(true)} className="-mx-2 flex min-h-8 items-center gap-2 rounded-lg px-2 text-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"><Plus className="size-4" />Add related task</button>}
        </section>
      )}
      <CommandDialog open={picking} onOpenChange={setPicking} shouldFilter={false} title="Add related task" description="Find a task to link with this one" className="top-24 translate-y-0 rounded-2xl sm:max-w-lg">
        {picking && <Picker skip={[task, ...related.map((r) => r.id)]} onPick={(t) => { setPicking(false); change.mutate({ other: t, remove: false }); }} />}
      </CommandDialog>
    </>
  );
}

function Picker({ skip, onPick }: { skip: string[]; onPick: (t: Task) => void }) {
  const [query, setQuery] = useState("");
  const q = query.trim();
  const [debounced, setDebounced] = useState(q);
  useEffect(() => {
    const t = setTimeout(() => setDebounced(q), 150);
    return () => clearTimeout(t);
  }, [q]);
  const tasks = useQuery({
    queryKey: ["tasks", "related", debounced],
    queryFn: () => api.tool<{ tasks: Task[] }>("search_tasks", { query: debounced, include_done: !!debounced, sort: debounced ? "" : "recent", limit: 12 }),
    placeholderData: (prev) => prev,
  });
  const found = (tasks.data?.tasks ?? []).filter((t) => !skip.includes(t.id));
  return (
    <>
      <CommandInput placeholder="Find a task…" value={query} onValueChange={setQuery} />
      <CommandList className="max-h-[min(60dvh,22rem)]">
        <CommandEmpty>{tasks.isFetching ? "Searching…" : "No matches."}</CommandEmpty>
        {found.length > 0 && (
          <CommandGroup heading="Tasks">
            {found.map((t) => (
              <CommandItem key={t.id} value={t.id} onSelect={() => onPick(t)}>
                <CheckSquare className="text-muted-foreground" />
                <span className="truncate">{t.title}</span>
                <span className="ml-auto shrink-0 text-xs text-muted-foreground">{t.project}</span>
              </CommandItem>
            ))}
          </CommandGroup>
        )}
      </CommandList>
    </>
  );
}
