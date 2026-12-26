import { createContext, useContext, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { Bot, Check, CircleAlert, Flag, ListChecks, Lock, MessageCircleQuestion, Repeat as RepeatIcon, RotateCcw } from "lucide-react";
import { ago, api, cn, projectName, type Event, type Project, type Property, type SavedView, type Task } from "../lib";
import { EmojiPicker } from "../components/emoji";
import { Avatar, Card, DuePill, Empty, ErrorText, PageHeader, TaskCheck, Who } from "../components/app";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { Textarea } from "@/components/ui/textarea";
import { Input } from "@/components/ui/input";
import { NativeSelect } from "@/components/ui/native-select";
import { InlineNewTask } from "../components/quickadd";
import { agentOnIt, isoDate } from "../quickadd";
import { activeFilters, arrange, choosable, dueQuery, emptyFilter, filterTasks, groupTasks, orderGroups, propText, shownProps, sortTasks, type Ctx, type DueFilter, type ListPrefs, type Rows } from "../tasklist";
import { TaskToolbar } from "../components/task-toolbar";
import { PropChip, usePeople } from "../components/property-field";
import { PropertiesDialog } from "../components/properties-dialog";
import { ImportTasks } from "../components/import";
import { ViewBar } from "../components/views";
import { PageBar, PageMenu, SavePage } from "../components/saved-pages";
import { useListView, useRows, useViews, type ListView } from "../hooks/use-list-view";
import { useMe } from "../main";
import { SettingsHeader } from "./settings";
import { Board } from "./board";
import { TableView } from "./table";
import { FollowButton } from "../components/follow";
import { PinProject } from "../components/sidebar";
import { TaskLink } from "../components/tasklink";
import { completedText, patchTask, reopen, undoableClose, useChangeFlash, useTriageReveal } from "../components/feedback";
import { Skeleton } from "@/components/ui/skeleton";
import { progressLabel } from "../todos";
import { eventDetail, revertable, verb, type Names } from "../events";
import { ExamplesBar, FirstRun } from "../components/first-run";
import { NewNote, ProjectNotes, useProjectNotes } from "./notes";
import { useSelection } from "../hooks/use-selection";

export function useInvalidate() {
  const qc = useQueryClient();
  return () => qc.invalidateQueries();
}

// How rows look, from the list's view settings: compact or comfortable, and which properties show.
// Lists outside a toolbar (trash, team) get the defaults.
const RowLook = createContext<{ rows: Rows; shown: string[]; properties: Property[] }>({ rows: "comfortable", shown: choosable("list", []), properties: [] });

// useToggleDone completes or reopens a task. The checkbox answers immediately; the server catches up,
// and Undo reopens. `wasClosed` is the state at click time: the optimistic patch flips it before
// onSuccess runs.
export function useToggleDone(t: Task) {
  const invalidate = useInvalidate();
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (wasClosed: boolean) => (wasClosed ? reopen(t.id) : api.tool<{ next?: Task }>("close_task", { id: t.id, status: "done", today: isoDate(new Date()) })),
    onMutate: (wasClosed) => patchTask(qc, t.id, { status: wasClosed ? "open" : "done" }),
    onError: (_e, _v, rollback) => rollback?.(),
    onSuccess: (r, wasClosed) => {
      if (wasClosed) return;
      const { next, event_id } = r as { next?: Task; event_id: number };
      undoableClose(qc, completedText(`Completed “${t.title}”`, next), t.id, "done", event_id);
    },
    onSettled: invalidate,
  });
}

export function TaskRow({ t, action }: { t: Task; action?: React.ReactNode }) {
  const me = useMe();
  const look = useContext(RowLook);
  const shows = (p: string) => look.shown.includes(p);
  const props = look.shown.flatMap((k) => { const p = look.properties.find((x) => x.id === k); const v = p && t.props?.[p.name]; return v === undefined ? [] : [{ p: p!, text: propText(p!.type, v) }]; });
  const compact = look.rows === "compact";
  const closed = t.status === "done" || t.status === "cancelled";
  const toggle = useToggleDone(t);
  const flash = useChangeFlash(t.id, t.updated_at);
  const reveal = useTriageReveal(t.triage);
  const agentWorking = agentOnIt(t);
  const waiting = !closed && !t.ready && t.blocked_by.length > 0 && !t.claimed_by;
  const showAssignee = t.assignee && t.assignee.id !== me.data?.member?.id && t.assignee.id !== t.claimed_by?.id;
  const select = useSelection();
  const selected = select.ids.includes(t.id);
  return (
    <div>
    <div data-task-row {...select.row(t.id, !t.deleted_at)} className={cn("flex items-center gap-3 rounded-2xl border border-border bg-card px-3 transition-colors hover:bg-muted/60 md:rounded-xl md:border-transparent md:bg-transparent md:hover:bg-muted data-[kbd-focus]:bg-muted data-[kbd-focus]:ring-1 data-[kbd-focus]:ring-ring data-[selected]:bg-blue-50 data-[selected]:ring-1 data-[selected]:ring-blue-300 md:data-[selected]:bg-blue-50", compact ? "min-h-11 md:min-h-9" : "min-h-14 md:min-h-11", flash && "change-flash", agentWorking && "agent-border [--agent-border-offset:1px]")}>
      <TaskCheck t={t} disabled={!!t.deleted_at || toggle.isPending} onToggle={() => toggle.mutate(closed)} />
      <TaskLink id={t.id} className={cn("flex min-w-0 flex-1 flex-col justify-center self-stretch", compact ? "py-1" : "py-2")}>
        <span className="flex min-w-0 items-center gap-1.5">
        {t.unseen && !closed && <span role="img" aria-label="Changed by someone else" title="Changed by someone else since you last opened it" className="size-2 shrink-0 rounded-full bg-unseen" />}
        <span title={t.triage === "pending" ? "The triage agent is looking at this task" : undefined} className={cn("truncate text-[15px] font-medium sm:text-sm", closed && "text-muted-foreground/70 line-through", t.triage === "pending" && "agent-shimmer", reveal && "triage-reveal")}>{t.title}</span>
        {t.triage === "failed" && <span title={`Triage failed: ${t.triage_error ?? ""}`} className="shrink-0 text-amber-600"><CircleAlert aria-label="Triage failed" className="size-3.5" /></span>}
        {t.priority < 2 && !closed && <Flag aria-label={t.priority === 0 ? "Urgent" : "High priority"} className={cn("size-3.5 shrink-0", t.priority === 0 ? "fill-red-500 text-red-500" : "text-orange-500")} />}
        </span>
        {shows("note") && !compact && t.agent_note && !closed && t.triage !== "pending" && (
          <span className="mt-0.5 flex min-w-0 items-center gap-1 text-[13px] text-muted-foreground">
            <Bot aria-hidden className="size-3 shrink-0 text-violet-500" />
            <span className="truncate">{t.agent_note.split("\n")[0]}</span>
          </span>
        )}
        {props.length > 0 && !compact && <span className="mt-1 flex min-w-0 flex-wrap gap-1">{props.map(({ p, text }) => <PropChip key={p.id} title={`${p.name}: ${text}`}>{text}</PropChip>)}</span>}
      </TaskLink>
      <div className="flex shrink-0 items-center gap-1.5">
        {t.claimed_by && !closed && (
          <span title={`${t.claimed_by.name} is working on it`} className="flex items-center gap-1.5 rounded-full bg-accent py-0.5 pr-1 pl-2 text-xs font-medium text-foreground/80 sm:pr-2">
            <span className="relative flex size-2"><span className={cn("absolute inline-flex size-full animate-ping rounded-full opacity-60", t.claimed_by.kind === "agent" ? "bg-violet-400" : "bg-amber-400")} /><span className={cn("relative inline-flex size-2 rounded-full", t.claimed_by.kind === "agent" ? "bg-violet-500" : "bg-amber-500")} /></span>
            <span className="hidden max-w-32 truncate sm:inline">{t.claimed_by.name}</span>
            <Avatar m={t.claimed_by} className="size-5 sm:hidden" />
          </span>
        )}
        {t.waiting_on && !closed && (
          <span title={`${t.assignee?.kind === "agent" ? t.assignee.name : "The agent"} needs ${t.waiting_on.id === me.data?.member?.id ? "your" : `${t.waiting_on.name}'s`} input to go on`} className="flex items-center gap-1 rounded-full bg-amber-50 px-2 py-0.5 text-xs font-medium text-amber-700 dark:bg-amber-500/15 dark:text-amber-400">
            <MessageCircleQuestion className="size-3" /><span className="hidden sm:inline">{t.waiting_on.id === me.data?.member?.id ? "Needs you" : `Needs ${t.waiting_on.name.split(" ")[0]}`}</span>
          </span>
        )}
        {waiting && <span title={`Waits on ${t.blocked_by.join(", ")}`} className="flex items-center gap-1 rounded-full bg-amber-50 px-2 py-0.5 text-xs font-medium text-amber-700"><Lock className="size-3" /><span className="hidden sm:inline">Waiting</span></span>}
        {shows("assignee") && showAssignee && <Avatar m={t.assignee!} />}
        {shows("repeat") && t.repeat && !closed && <RepeatIcon aria-label={`Repeats: ${t.repeat}`} className="size-3.5 shrink-0 text-muted-foreground" />}
        {shows("todos") && progressLabel(t.todo_progress) && (
          <span title={`${t.todo_progress!.done} of ${t.todo_progress!.total} todos done`} className={cn("flex shrink-0 items-center gap-1 text-xs tabular-nums", t.todo_progress!.done === t.todo_progress!.total ? "text-green-700 dark:text-green-400" : "text-muted-foreground")}>
            <ListChecks aria-hidden className="size-3.5" />{progressLabel(t.todo_progress)}
          </span>
        )}
        {shows("due") && t.due && <DuePill due={t.due} done={closed} />}
        {action}
        {selected && <Check aria-label="Selected" className="size-4 shrink-0 text-blue-600" />}
      </div>
    </div>
    {toggle.error && <div className="px-3"><ErrorText error={toggle.error} /></div>}
    </div>
  );
}

export function TaskList({ tasks, empty, action }: { tasks?: Task[]; empty: string; action?: (t: Task) => React.ReactNode }) {
  if (!tasks) return <TaskListSkeleton />;
  if (tasks.length === 0) return <Card><Empty>{empty}</Empty></Card>;
  return <div className="flex flex-col gap-2 md:gap-0.5">{tasks.map((t) => <TaskRow key={t.id} t={t} action={action?.(t)} />)}</div>;
}

function TaskListSkeleton() {
  return (
    <div className="flex flex-col gap-2 md:gap-0.5" aria-busy="true" aria-label="Loading tasks">
      {[62, 48, 71, 40].map((w) => (
        <div key={w} className="flex min-h-14 items-center gap-3 rounded-2xl border border-border px-4 md:min-h-11 md:border-transparent md:px-3">
          <Skeleton className="size-5 rounded-full" />
          <Skeleton className="h-3.5 rounded-full" style={{ width: `${w}%` }} />
        </div>
      ))}
    </div>
  );
}

export function MyTasksPage() {
  return <MyTasks title="My tasks" scope="mine" path="/" canSave empty="Nothing assigned to you. Agents can assign tasks to you too." />;
}

// TodayPage is the reader's own tasks that are due today or overdue, from every project.
export function TodayPage() {
  return <MyTasks title="Today" scope="today" path="/today" due="today" saved={{ group_by: "due" }} empty="Nothing due today." />;
}

// SavedPage is a list someone saved as a page: a project's tasks, or their own.
export function SavedPage() {
  const { id } = useParams({ strict: false }) as { id: string };
  const views = useViews();
  const page = views.data?.views.find((v) => v.id === id && v.page);
  if (!page) return <><ErrorText error={views.error} />{views.isLoading ? <TaskListSkeleton /> : <Card><Empty>This page was deleted, or it isn’t yours.</Empty></Card>}</>;
  if (page.project_id) return <ProjectView key={id} id={page.project_id} page={page} />;
  return <MyTasks key={id} title={page.name} scope={id} path={`/pages/${id}`} saved={page.config} page={page} empty="Nothing assigned to you." />;
}

// MyTasks lists the reader's own open tasks. due limits it to those, whatever else is filtered.
function MyTasks({ title, scope, path, saved, due, page, canSave, empty }: { title: string; scope: string; path: string; saved?: unknown; due?: DueFilter; page?: SavedView; canSave?: boolean; empty: string }) {
  const view = useListView(scope, path, saved);
  const { prefs } = view;
  const people = usePeople();
  const range = dueQuery(due ? [due] : prefs.filter.due);
  const q = useQuery({ queryKey: ["tasks", "mine", range], queryFn: () => allTasks({ assignee: "me", sort: "recent", ...range }), placeholderData: (prev, last) => (last?.queryKey[1] === "mine" && !due ? prev : undefined) });
  const recent = useQuery({ queryKey: ["tasks", "recent-done", due ? range : {}], queryFn: () => api.tool<{ tasks: Task[] }>("search_tasks", { assignee: "me", status: ["done"], sort: "recent", limit: 20, ...(due ? range : {}) }) });
  const [query, setQuery] = useState("");
  const [saving, setSaving] = useState(false);
  const completed = recent.data && filterTasks(recent.data.tasks, prefs.filter, undefined, query);
  return (
    <Look prefs={prefs}>
      <PageHeader title={title}>
        {page && <PageMenu page={page} />}
        <TaskToolbar view={view} layouts={["list", "board"]} query={query} onQuery={setQuery} people={people} onSavePage={canSave ? () => setSaving(true) : undefined} />
      </PageHeader>
      {page && <PageBar page={page} view={view} />}
      <InlineNewTask due={due ? isoDate(new Date()) : undefined} />
      <ErrorText error={q.error} />
      {scope === "mine" && <ExamplesBar tasks={q.data?.tasks} />}
      {scope === "mine" && q.data?.tasks.length === 0 && prefs.layout !== "board" ? <FirstRun /> : <Tasks tasks={q.data?.tasks} done={recent.data?.tasks} view={view} ctx={{ people }} query={query} onQuery={setQuery} empty={empty} />}
      {prefs.layout !== "board" && prefs.show_done && !!completed?.length && (
        <section className="mt-8" aria-label="Completed">
          <h2 className="mb-2 px-1 text-[13px] font-medium text-muted-foreground">Completed</h2>
          <TaskList tasks={completed} empty="" />
        </section>
      )}
      {saving && <SavePage view={view} onClose={() => setSaving(false)} />}
    </Look>
  );
}

function Look({ prefs, properties = [], children }: { prefs: ListPrefs; properties?: Property[]; children: React.ReactNode }) {
  const [rows] = useRows();
  return <RowLook.Provider value={{ rows, shown: shownProps(prefs, properties), properties }}>{children}</RowLook.Provider>;
}

// Tasks is a task list in the layout, order, filter and grouping picked in its toolbar. done are the
// latest finished tasks, which a board by status shows in its last column. table is what a project's
// table needs besides.
function Tasks({ tasks, done, view, ctx, query, onQuery, empty, table }: {
  tasks?: Task[];
  done?: Task[];
  view: ListView;
  ctx: Ctx;
  query: string;
  onQuery: (q: string) => void;
  empty: string;
  table?: { project: string; onAddProperty: () => void };
}) {
  const { prefs, change } = view;
  if (prefs.layout === "board") {
    const all = tasks && (byStatus(prefs) ? [...tasks, ...(done ?? []).filter((d) => !tasks.some((t) => t.id === d.id))] : tasks);
    const groups = all && orderGroups(groupTasks(sortTasks(filterTasks(all, prefs.filter, ctx, query), prefs.sort), prefs.group_by, ctx), prefs.columns);
    return <Board groups={groups} onOrder={(columns) => change({ columns })} />;
  }
  if (!tasks || (tasks.length === 0 && !table && !activeFilters(prefs.filter))) return <TaskList tasks={tasks} empty={empty} />;
  const sections = arrange(tasks, prefs, ctx, query);
  // The server already leaves out what a due filter does, so an empty answer can be the filter's doing.
  if (!sections.length && (tasks.length > 0 || activeFilters(prefs.filter) > 0)) {
    return <Card><Empty>{query ? `No tasks match “${query}”.` : "No tasks match these filters."} <button className="underline underline-offset-2 hover:text-foreground" onClick={() => { change({ filter: emptyFilter }); onQuery(""); }}>{query ? "Clear search" : "Clear filters"}</button></Empty></Card>;
  }
  if (prefs.layout === "table" && table) return <TableView groups={sections} prefs={prefs} properties={ctx.properties ?? []} onChange={change} {...table} />;
  if (!sections.length) return <TaskList tasks={[]} empty={empty} />;
  if (!prefs.group_by) return <TaskList tasks={sections[0].tasks} empty="" />;
  return sections.map((s) => (
    <section key={s.key} className="mb-6" aria-label={s.title}>
      <h2 className={cn("mb-2 flex items-baseline gap-2 px-1 text-[13px] font-medium", s.key === "overdue" ? "text-red-600" : "text-muted-foreground")}>
        {s.title}<span className="text-foreground/35 tabular-nums">{s.tasks.length}</span>
      </h2>
      <TaskList tasks={s.tasks} empty="" />
    </section>
  ));
}

const byStatus = (p: ListPrefs) => !p.group_by || p.group_by === "status";

// Search, sort and filter run over the whole list, so page through search_tasks at its max page size.
async function allTasks(query: Record<string, unknown>) {
  const page = 500;
  const tasks: Task[] = [];
  for (;;) {
    const r = await api.tool<{ tasks: Task[] }>("search_tasks", { ...query, limit: page, offset: tasks.length });
    tasks.push(...r.tasks);
    if (r.tasks.length < page) return { tasks };
  }
}

function ProjectChip({ active, onClick, name, n }: { active: boolean; onClick: () => void; name: string; n: number }) {
  return (
    <button
      role="tab"
      aria-selected={active}
      onClick={onClick}
      className={cn("flex h-8 shrink-0 select-none items-center gap-1.5 whitespace-nowrap rounded-full px-2.5 text-[13px] font-medium transition-colors", active ? "bg-accent text-foreground" : "text-foreground/50 hover:text-foreground/80")}
    >
      {name}<span className={cn("tabular-nums", active ? "text-foreground/40" : "text-foreground/35")}>{n}</span>
    </button>
  );
}

export function ProjectsPage() {
  const q = useQuery({ queryKey: ["projects"], queryFn: () => api.tool<{ projects: Project[] }>("list_projects") });
  const [f, setF] = useState({ name: "", emoji: "", visibility: "company" });
  const invalidate = useInvalidate();
  const m = useMutation({ mutationFn: () => api.tool("create_project", f), onSuccess: () => { setF({ name: "", emoji: "", visibility: "company" }); invalidate(); } });
  return (
    <>
      <PageHeader title="Projects"><ImportTasks projects={q.data?.projects ?? []} /></PageHeader>
      <Card className="mb-4 p-3">
        <form className="flex flex-col gap-2 sm:flex-row" onSubmit={(e) => { e.preventDefault(); m.mutate(); }}>
          <EmojiPicker value={f.emoji} onChange={(emoji) => setF({ ...f, emoji })} label="New project emoji" />
          <Input required placeholder="New project name" value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} />
          <NativeSelect value={f.visibility} onChange={(e) => setF({ ...f, visibility: e.target.value })} aria-label="Visibility">
            <option value="company">Whole company</option>
            <option value="private">Private</option>
          </NativeSelect>
          <Button type="submit">Create</Button>
        </form>
        <ErrorText error={m.error} />
      </Card>
      <Card>
        {q.data?.projects.map((p) => (
          <Link key={p.id} to="/projects/$id" params={{ id: p.id }} className="flex items-center justify-between border-b border-border px-4 py-3 last:border-0 hover:bg-muted">
            <div>
              <div className="flex items-center gap-1.5 text-sm font-medium">{p.visibility === "private" && <Lock className="size-3.5 text-muted-foreground/70" />}{projectName(p)}</div>
              {p.personal && <div className="text-xs text-muted-foreground">Only you</div>}
              {p.members && <div className="text-xs text-muted-foreground">{p.members.join(", ")}</div>}
            </div>
            <span className="text-sm text-muted-foreground">{p.open_tasks} open</span>
          </Link>
        ))}
      </Card>
    </>
  );
}

export function ProjectPage() {
  const { id } = useParams({ strict: false }) as { id: string };
  return <ProjectView id={id} />;
}

// ProjectView is a project's tasks and notes, or a list of its tasks saved as a page.
function ProjectView({ id, page }: { id: string; page?: SavedView }) {
  const search = useSearch({ strict: false }) as { tab?: string; view?: string };
  const views = useViews();
  const mine = views.data?.views.filter((v) => v.project_id === id && !v.page) ?? [];
  const projects = useQuery({ queryKey: ["projects"], queryFn: () => api.tool<{ projects: Project[] }>("list_projects") });
  const p = projects.data?.projects.find((x) => x.id === id);
  // A list that fills itself opens as its board; "all" is the plain list.
  const active = mine.find((v) => v.id === search.view) ?? (p?.personal && !search.view ? mine[0] : undefined);
  const view = useListView(page?.id ?? id, page ? `/pages/${page.id}` : `/projects/${id}`, (page ?? active)?.config, active?.id);
  const { prefs } = view;
  const showDone = prefs.show_done;
  const people = usePeople();
  const done = useQuery({ queryKey: ["tasks", "project", id, "done"], enabled: prefs.layout === "board" && byStatus(prefs), queryFn: () => api.tool<{ tasks: Task[] }>("search_tasks", { project: id, status: ["done"], sort: "recent", limit: 20 }) });
  const range = dueQuery(prefs.filter.due);
  const q = useQuery({ queryKey: ["tasks", "project", id, showDone, range], queryFn: () => allTasks({ project: id, include_done: showDone, ...range }), placeholderData: (prev, last) => (last?.queryKey[2] === id ? prev : undefined) });
  const invalidate = useInvalidate();
  const setEmoji = useMutation({ mutationFn: (emoji: string) => api.tool("update_project", { project: id, emoji }), onSuccess: invalidate });
  // Tasks or the project's notes, kept in the address so Back from a note lands on the notes.
  const notesTab = !page && search.tab === "notes";
  const navigate = useNavigate();
  const setTab = (tab?: string) => navigate({ to: ".", search: (s) => ({ ...s, tab }), replace: true });
  const notes = useProjectNotes(id);
  const [query, setQuery] = useState("");
  const [editing, setEditing] = useState(false);
  const [editingProperties, setEditingProperties] = useState(false);
  const properties = p?.properties ?? [];
  // A saved view's look arrives with the views: until then the list would show in another one.
  const ready = page || !(views.isLoading || projects.isLoading);
  const [saving, setSaving] = useState(false);
  return (
    <Look prefs={prefs} properties={properties}>
      <PageHeader title={page?.name ?? (p ? projectName(p) : "Project")}>
        {page && <PageMenu page={page} />}
        {p && !page && <PinProject p={p} />}
        {p && !page && <FollowButton kind="project" id={p.id} />}
        {p && !page && <EmojiPicker value={p.emoji ?? ""} onChange={(emoji) => setEmoji.mutate(emoji)} label="Project emoji" />}
        {notesTab ? <NewNote project={id} /> : <TaskToolbar view={view} layouts={["list", "board", "table"]} query={query} onQuery={setQuery} properties={properties} people={people} onEdit={p ? () => setEditing(true) : undefined} onEditProperties={p ? () => setEditingProperties(true) : undefined} onSavePage={page ? undefined : () => setSaving(true)} />}
      </PageHeader>
      {!page && <div className="-mx-4 mb-4 flex gap-1.5 overflow-x-auto px-4 [scrollbar-width:none] md:mx-0 md:px-0" role="tablist" aria-label="Show">
        <ProjectChip active={!notesTab} onClick={() => setTab(undefined)} name="Tasks" n={p?.open_tasks ?? q.data?.tasks.length ?? 0} />
        <ProjectChip active={notesTab} onClick={() => setTab("notes")} name="Notes" n={notes.notes?.length ?? 0} />
      </div>}
      <ErrorText error={setEmoji.error} />
      {notesTab ? <><ErrorText error={notes.error} /><ProjectNotes notes={notes.notes} more={notes.hasNextPage ? () => notes.fetchNextPage() : undefined} loadingMore={notes.isFetchingNextPage} /></> : (
        <>
          {page ? <PageBar page={page} view={view} /> : <ViewBar project={id} views={mine} active={active} view={view} all={p?.personal ? "all" : undefined} />}
          <InlineNewTask project={id} />
          <Tasks tasks={ready ? q.data?.tasks : undefined} done={done.data?.tasks} view={view} ctx={{ properties, people }} query={query} onQuery={setQuery} empty="No tasks here yet." table={{ project: id, onAddProperty: () => setEditingProperties(true) }} />
        </>
      )}
      {p && <EditProjectDialog key={String(editing)} open={editing} project={p} onClose={() => setEditing(false)} />}
      {saving && <SavePage project={id} view={view} onClose={() => setSaving(false)} />}
      <PropertiesDialog open={editingProperties} project={id} properties={properties} onClose={() => setEditingProperties(false)} onAdded={(added) => { if (prefs.visible) view.change({ visible: [...prefs.visible, added] }); }} />
    </Look>
  );
}

// EditProjectDialog renames a project and edits its description (Edit list in View settings).
function EditProjectDialog({ open, project, onClose }: { open: boolean; project: Project; onClose: () => void }) {
  const invalidate = useInvalidate();
  const [name, setName] = useState(project.name);
  const [description, setDescription] = useState(project.description ?? "");
  const save = useMutation({
    mutationFn: () => api.tool("update_project", { project: project.id, name: name.trim(), description: description.trim() }),
    onSuccess: () => { invalidate(); onClose(); },
  });
  return (
    <Dialog open={open} onOpenChange={(o) => { if (!o) onClose(); }}>
      <DialogContent className="rounded-2xl sm:max-w-md">
        <DialogTitle>Edit list</DialogTitle>
        <DialogDescription className="sr-only">Rename the project or change its description</DialogDescription>
        <form className="flex flex-col gap-3" onSubmit={(e) => { e.preventDefault(); if (name.trim()) save.mutate(); }}>
          <Input autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder="Name" aria-label="Name" maxLength={100} />
          <Textarea rows={3} value={description} onChange={(e) => setDescription(e.target.value)} placeholder="What this project is about (agents read it too)" aria-label="Description" />
          <ErrorText error={save.error} />
          <div className="flex justify-end gap-2">
            <Button type="button" variant="ghost" onClick={onClose}>Cancel</Button>
            <Button type="submit" disabled={!name.trim() || save.isPending}>Save</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function TrashPage() {
  const q = useQuery({ queryKey: ["tasks", "trash"], queryFn: () => api.tool<{ tasks: Task[] }>("search_tasks", { trashed: true }) });
  const invalidate = useInvalidate();
  const restore = useMutation({ mutationFn: (id: string) => api.tool("restore_task", { id }), onSuccess: invalidate });
  return (
    <>
      <PageHeader title="Trash" />
      <TaskList tasks={q.data?.tasks} empty="Trash is empty." action={(t) => <Button size="sm" variant="outline" onClick={() => restore.mutate(t.id)}><RotateCcw className="size-3.5" />Restore</Button>} />
    </>
  );
}

// EventLine is one change in a history. restoreKind names the events whose previous_body it offers to
// restore (a task's updates, or a note's).
// onRevert offers to undo the change with revert_change; names spells out old assignees and projects.
export function EventLine({ e, showTask = true, showNote = true, restoreKind = "updated", onRestore, onRevert, names }: { e: Event; showTask?: boolean; showNote?: boolean; restoreKind?: string; onRestore?: (body: string) => void; onRevert?: (e: Event) => void; names?: Names }) {
  const previous = e.kind === restoreKind && typeof e.data.previous_body === "string" ? (e.data.previous_body as string) : undefined;
  const detail = eventDetail(e, names);
  const note = showNote && typeof e.data.note_id === "string" ? { id: e.data.note_id, title: String(e.data.title ?? "a note") } : undefined;
  return (
    <div className="flex gap-3 py-1.5 text-sm">
      <span className="w-14 shrink-0 text-xs leading-5 text-muted-foreground/70 sm:w-20">{ago(e.at)}</span>
      <div className="min-w-0">
        <Who m={e.actor} by={e.on_behalf_of} /> <span className="text-muted-foreground">{verb(e)}</span>{" "}
        {note && <Link to="/notes/$id" params={{ id: note.id }} className="font-medium hover:underline">{note.title}</Link>}
        {showTask && e.task_id && <TaskLink id={e.task_id} className="font-medium hover:underline">{e.task_title || e.task_id}</TaskLink>}
        {detail && <span className="text-muted-foreground"> — {detail}</span>}
        <span className="ml-2 hidden text-xs text-muted-foreground/70 sm:inline">via {e.via}</span>
        {previous && onRestore && <button onClick={() => onRestore(previous)} className="ml-2 text-xs text-muted-foreground underline-offset-2 hover:text-foreground hover:underline">Restore previous version</button>}
        {onRevert && revertable(e) && <button onClick={() => onRevert(e)} className="ml-2 text-xs text-muted-foreground underline-offset-2 hover:text-foreground hover:underline">Revert</button>}
      </div>
    </div>
  );
}

export function ActivityPage() {
  const q = useQuery({ queryKey: ["activity"], queryFn: () => api.tool<{ events: Event[] }>("activity", { limit: 200 }) });
  return (
    <>
      <SettingsHeader active="activity" />
      <Card className="px-4 py-2">{q.data?.events.length === 0 ? <Empty>No activity yet.</Empty> : q.data?.events.map((e) => <EventLine key={e.id} e={e} />)}</Card>
    </>
  );
}
