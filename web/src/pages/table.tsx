import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { api, cn, type MemberRef, type Property, type Task } from "../lib";
import { DuePill, ErrorText, TaskCheck } from "../components/app";
import { TaskLink } from "../components/tasklink";
import { DateField, Picker, PropertyField, usePeople } from "../components/property-field";
import { builtinLabel, move, noValue, shownProps, type Builtin, type Group, type ListPrefs } from "../tasklist";
import { progressLabel } from "../todos";
import { repeatLabel } from "../quickadd";
import { useTaskUpdate } from "../hooks/use-task-update";
import { useSelection } from "../hooks/use-selection";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { statusChoices, useMoveTasks } from "./board";
import { useToggleDone } from "./tasks";

const priorityText = ["Urgent", "High", "Normal", "Low", "Someday"];
const cell = "flex min-h-8 w-full min-w-0 items-center rounded-lg px-2 text-left text-sm outline-none transition-colors hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring/40";
const td = "max-w-56 min-w-28 border-b border-border px-1 py-0.5 align-middle";

// TableView is a project's tasks with a column per property, edited in place. Columns move and hide
// from their header's menu; the last row adds a task.
export function TableView({ groups, prefs, properties, project, onChange, onAddProperty }: {
  groups: Group<Task>[];
  prefs: ListPrefs;
  properties: Property[];
  project: string;
  onChange: (p: Partial<ListPrefs>) => void;
  onAddProperty: () => void;
}) {
  const columns = shownProps(prefs, properties);
  const label = (k: string) => builtinLabel[k as Builtin] ?? properties.find((p) => p.id === k)?.name;
  return (
    <div data-wide className="-mx-4 overflow-x-auto px-4 pb-2 md:mx-0 md:px-0">
      <table className="w-full border-separate border-spacing-0 text-sm">
        <thead>
          <tr className="text-left text-[13px] text-muted-foreground">
            <th scope="col" className="sticky left-0 z-10 min-w-52 border-b border-border bg-background px-2 py-1.5 font-medium">Title</th>
            {columns.map((k, i) => (
              <th key={k} scope="col" className="border-b border-border px-1 py-0.5 font-medium">
                <DropdownMenu>
                  <DropdownMenuTrigger className={cn(cell, "text-[13px] data-[state=open]:bg-accent")}><span className="truncate">{label(k)}</span></DropdownMenuTrigger>
                  <DropdownMenuContent align="start">
                    <DropdownMenuItem disabled={i === 0} onSelect={() => onChange({ visible: move(columns, k, -1) })}>Move left</DropdownMenuItem>
                    <DropdownMenuItem disabled={i === columns.length - 1} onSelect={() => onChange({ visible: move(columns, k, 1) })}>Move right</DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => onChange({ visible: columns.filter((x) => x !== k) })}>Hide</DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              </th>
            ))}
            <th scope="col" className="w-9 border-b border-border">
              <button type="button" aria-label="Edit properties" title="Edit properties" onClick={onAddProperty} className="flex size-8 items-center justify-center rounded-lg outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring/40"><Plus className="size-4" /></button>
            </th>
          </tr>
        </thead>
        {groups.map((g) => (
          <tbody key={g.key}>
            {g.title && (
              <tr><th scope="rowgroup" colSpan={columns.length + 2} className="px-2 pt-5 pb-1 text-left text-[13px] font-medium text-muted-foreground">{g.title} <span className="text-foreground/35 tabular-nums">{g.tasks.length}</span></th></tr>
            )}
            {g.tasks.map((t) => <Row key={t.id} t={t} columns={columns} properties={properties} />)}
          </tbody>
        ))}
        <tfoot><tr><td colSpan={columns.length + 2}><NewRow project={project} /></td></tr></tfoot>
      </table>
    </div>
  );
}

function Row({ t, columns, properties }: { t: Task; columns: string[]; properties: Property[] }) {
  const select = useSelection();
  const toggle = useToggleDone(t);
  const update = useTaskUpdate();
  const closed = t.status === "done" || t.status === "cancelled";
  return (
    <tr data-task-row {...select.row(t.id, false)} className="group data-[kbd-focus]:bg-muted data-[selected]:bg-blue-50">
      <th scope="row" className="sticky left-0 z-10 max-w-80 min-w-52 border-b border-border bg-background px-1 font-normal group-data-[kbd-focus]:bg-accent group-data-[selected]:bg-blue-50">
        <span className="flex items-center gap-2">
          <TaskCheck t={t} disabled={toggle.isPending} onToggle={() => toggle.mutate(closed)} />
          <TaskLink id={t.id} className={cn("min-w-0 flex-1 truncate rounded py-1.5 text-left font-medium outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring/40", closed && "text-muted-foreground/70 line-through")}>{t.title}</TaskLink>
        </span>
        <ErrorText error={toggle.error} />
      </th>
      {columns.map((k) => {
        const p = properties.find((x) => x.id === k);
        return (
          <td key={k} className={td}>
            {p ? <PropertyField property={p} value={t.props?.[p.name]} onChange={(v) => update(t, { props: { [p.name]: v } })} /> : <BuiltinCell k={k as Builtin} t={t} />}
          </td>
        );
      })}
      <td className="border-b border-border" />
    </tr>
  );
}

function BuiltinCell({ k, t }: { k: Builtin; t: Task }) {
  const people = usePeople();
  const update = useTaskUpdate();
  const moveTasks = useMoveTasks();
  const empty = <span aria-hidden className="text-muted-foreground/50">Empty</span>;
  const closed = t.status === "done" || t.status === "cancelled";
  switch (k) {
    case "status": {
      const now = closed ? "done" : t.status;
      return <Picker label="Status" className={cell} choices={statusChoices} value={[now]} onPick={([v]) => { if (v) moveTasks.mutate({ tasks: [t], set: { status: v } }); }}>{statusChoices.find((c) => c.value === now)?.label}</Picker>;
    }
    case "due":
      return <DateField label="Due date" value={t.due ?? ""} text={t.due ? <DuePill due={t.due} done={closed} /> : empty} onChange={(due) => update(t, { due })} />;
    case "assignee": {
      const none: MemberRef = { id: noValue, name: "Unassigned", kind: "human" };
      return <Picker label="Assignee" className={cell} choices={[none, ...people].map((m) => ({ value: m.id, label: m.name }))} value={[t.assignee?.id ?? noValue]} onPick={([assignee]) => { if (assignee !== undefined) update(t, { assignee }); }}>{t.assignee ? <span className="truncate">{t.assignee.name}</span> : empty}</Picker>;
    }
    case "priority":
      return <Picker label="Priority" className={cell} choices={priorityText.map((label, i) => ({ value: String(i), label }))} value={[String(t.priority)]} onPick={([v]) => { if (v) update(t, { priority: Number(v) }); }}>{priorityText[t.priority]}</Picker>;
    case "todos":
      return <span className="px-2 text-muted-foreground tabular-nums">{progressLabel(t.todo_progress)}</span>;
    case "repeat":
      return <span className="block truncate px-2 text-muted-foreground">{t.repeat && repeatLabel[t.repeat]}</span>;
    case "note":
      return <span title={t.agent_note} className="block truncate px-2 text-muted-foreground">{t.agent_note?.split("\n")[0]}</span>;
  }
}

// NewRow adds a task by its title and stays ready for the next one.
function NewRow({ project }: { project: string }) {
  const qc = useQueryClient();
  const [title, setTitle] = useState("");
  const add = useMutation({
    mutationFn: (title: string) => api.tool("create_tasks", { tasks: [{ title, project }] }),
    onSuccess: () => { setTitle(""); return qc.invalidateQueries(); },
  });
  return (
    <form className="sticky left-0 w-fit" onSubmit={(e) => { e.preventDefault(); if (title.trim() && !add.isPending) add.mutate(title.trim()); }}>
      <label className="flex items-center gap-2 px-2 text-muted-foreground"><Plus aria-hidden className="size-4" />
        <input value={title} onChange={(e) => setTitle(e.target.value)} onKeyDown={(e) => { if (e.key === "Escape") { setTitle(""); e.currentTarget.blur(); } }} placeholder="New row" aria-label="New row" maxLength={300} className="h-9 w-64 rounded-lg bg-transparent px-1 text-sm text-foreground outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring/40" />
      </label>
      <ErrorText error={add.error} />
    </form>
  );
}
