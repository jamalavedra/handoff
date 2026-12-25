import type { ReactNode } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, ArrowRight, MoreHorizontal } from "lucide-react";
import { toast } from "sonner";
import { api, cn, type Task } from "../lib";
import { Card, Empty } from "../components/app";
import { markLocal, saveTask, undoable } from "../components/feedback";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { isoDate } from "../quickadd";
import { move, type Group } from "../tasklist";
import { inversePatch, type TaskPatch } from "../undo";
import { TaskRow } from "./tasks";
import { useTaskDrop } from "../hooks/use-selection";

export const statusChoices = [
  { value: "open", label: "To do" },
  { value: "in_progress", label: "Working" },
  { value: "done", label: "Done" },
];

async function moveTask(t: Task, to: string) {
  if (to === "done") return api.tool("close_task", { id: t.id, status: "done", today: isoDate(new Date()) });
  if (to === "in_progress") return api.tool("update_task", { id: t.id, status: "in_progress" });
  let status = t.status;
  if (t.claimed_by) {
    await api.tool("release_task", { id: t.id });
    if (status === "in_progress") status = "open"; // release reopens started tasks
  }
  if (status !== "open") await api.tool("update_task", { id: t.id, status: "open" });
}

// DropColumn is a board column that takes dragged task cards (Board and Team).
export function DropColumn({ id, label, onDrop, disabled, children }: { id?: string; label: string; onDrop: (ids: string[]) => void; disabled?: boolean; children: ReactNode }) {
  const drop = useTaskDrop(onDrop);
  return (
    <section
      id={id}
      aria-label={label}
      {...(disabled ? {} : drop.props)}
      className={cn("flex w-[82vw] max-w-xs shrink-0 snap-start flex-col gap-2 self-start rounded-2xl bg-accent p-2 transition-colors md:w-72", drop.over && "bg-accent ring-2 ring-ring")}
    >
      {children}
    </section>
  );
}

// DragCard is a row on a board. The row itself drags, carrying the selection when it is in one.
export function DragCard({ t, moving }: { t: Task; moving: boolean }) {
  return (
    <div className={cn("cursor-grab active:cursor-grabbing", moving && "opacity-50")}>
      <TaskRow t={t} />
    </div>
  );
}

// useMoveTasks puts tasks in a group: a status, which may release a claim, or a field's value. A field
// can be put back with Undo.
export function useMoveTasks() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ tasks, set }: { tasks: Task[]; set: TaskPatch; title?: string }) =>
      Promise.all(tasks.map((t) => { markLocal(t.id); return typeof set.status === "string" ? moveTask(t, set.status) : saveTask(t.id, set); })),
    onSuccess: (_r, { tasks, set, title }) => {
      if (set.status || !title) return;
      const what = tasks.length === 1 ? `“${tasks[0].title}”` : `${tasks.length} tasks`;
      undoable(qc, `Moved ${what} to ${title}`, () => Promise.all(tasks.map((t) => saveTask(t.id, inversePatch(t, set)))));
    },
    onError: (e) => toast.error(e.message),
    onSettled: () => qc.invalidateQueries(),
  });
}

// Board shows tasks in a column per group; drag a card (or a selection) to change what it's grouped by.
// Columns move from their menu, in an order kept with the view.
export function Board({ groups, onOrder }: { groups?: Group<Task>[]; onOrder: (keys: string[]) => void }) {
  const moving = useMoveTasks();
  if (!groups) return <Card><Empty>Loading…</Empty></Card>;
  const byId = new Map(groups.flatMap((g) => g.tasks).map((t) => [t.id, t]));
  const keys = groups.map((g) => g.key);
  return (
    <div data-wide className="-mx-4 flex snap-x snap-mandatory gap-3 overflow-x-auto px-4 pb-2 md:mx-0 md:px-0">
      {groups.map((g, i) => (
        <DropColumn key={g.key} label={g.title} disabled={!g.set} onDrop={(ids) => { const tasks = ids.flatMap((id) => byId.get(id) ?? []).filter((t) => !g.tasks.includes(t)); if (g.set && tasks.length) moving.mutate({ tasks, set: g.set, title: g.title }); }}>
          <div className="group flex items-center gap-2 px-2 pt-1 text-[13px] text-muted-foreground">
            <h2 className="truncate font-medium">{g.title}</h2>
            <span className="text-muted-foreground/70">{g.tasks.length}</span>
            <DropdownMenu>
              <DropdownMenuTrigger aria-label={`Move the column ${g.title}`} className="-my-1 ml-auto flex size-7 items-center justify-center rounded-full outline-none transition-opacity hover:bg-accent focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-ring/40 data-[state=open]:opacity-100 [@media(pointer:fine)]:opacity-0 [@media(pointer:fine)]:group-hover:opacity-100"><MoreHorizontal className="size-4" /></DropdownMenuTrigger>
              <DropdownMenuContent>
                <DropdownMenuItem disabled={i === 0} onSelect={() => onOrder(move(keys, g.key, -1))}><ArrowLeft />Move left</DropdownMenuItem>
                <DropdownMenuItem disabled={i === groups.length - 1} onSelect={() => onOrder(move(keys, g.key, 1))}><ArrowRight />Move right</DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
          {g.tasks.map((t) => <DragCard key={t.id} t={t} moving={moving.isPending && moving.variables.tasks.includes(t)} />)}
          {g.tasks.length === 0 && <div className="px-2 py-6 text-center text-sm text-muted-foreground/70">Nothing here</div>}
        </DropColumn>
      ))}
    </div>
  );
}
