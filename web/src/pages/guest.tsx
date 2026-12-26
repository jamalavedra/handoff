import { useQuery } from "@tanstack/react-query";
import { Link, useRouterState } from "@tanstack/react-router";
import { ChevronLeft, LogOut } from "lucide-react";
import { Toaster } from "@/components/ui/sonner";
import { api, statusLabel, type Me, type Task } from "../lib";
import { useLive } from "../live";
import { useWatch } from "../hooks/use-watch";
import { Badge, Card, DuePill, Empty, ErrorText, PageHeader } from "../components/app";
import { Presence } from "../components/presence";
import { PassageText, setPassageDraft } from "../components/passage";
import { TaskChat, taskQuery } from "../components/task-chat";
import { TaskText, Todos } from "../components/todos";

// GuestApp is all a guest gets: the tasks shared with them, and each one's text, steps and chat. The
// server refuses them everything else, so none of the member pages would work here.
export function GuestApp({ me, onLogout }: { me: Me; onLogout: () => void }) {
  useLive(true);
  const task = useRouterState({ select: (s) => s.location.pathname }).match(/^\/tasks\/([^/]+)/)?.[1];
  return (
    <div className="flex h-dvh flex-col">
      <header className="flex shrink-0 items-center gap-3 border-b border-border px-4 pt-[env(safe-area-inset-top)]">
        <div className="flex min-h-14 min-w-0 flex-1 items-center gap-2">
          {task && <Link to="/" aria-label="All shared tasks" className="-ml-2 flex size-9 shrink-0 items-center justify-center rounded-full text-muted-foreground hover:bg-accent"><ChevronLeft className="size-5" /></Link>}
          <span className="truncate font-semibold">{me.org?.name}</span>
          <Badge>Guest</Badge>
        </div>
        <span className="hidden truncate text-sm text-muted-foreground sm:inline">{me.member?.email}</span>
        <button type="button" onClick={onLogout} aria-label="Sign out" title="Sign out" className="flex size-9 shrink-0 items-center justify-center rounded-full text-muted-foreground hover:bg-accent"><LogOut className="size-4" /></button>
      </header>
      {task ? <GuestTask key={task} id={task} /> : <SharedTasks />}
      <Toaster />
    </div>
  );
}

function SharedTasks() {
  const q = useQuery({ queryKey: ["shared"], queryFn: () => api.tool<{ tasks: Task[] }>("shared_tasks") });
  return (
    <main className="mx-auto w-full max-w-[800px] flex-1 overflow-y-auto px-4 py-6">
      <PageHeader title="Shared with you" />
      <ErrorText error={q.error} />
      <Card className="overflow-hidden">
        {q.data?.tasks.length === 0 && <Empty>No task is shared with you right now.</Empty>}
        {q.data?.tasks.map((t) => (
          <Link key={t.id} to="/tasks/$id" params={{ id: t.id }} className="flex min-h-12 items-center gap-3 border-b border-border px-4 py-2 last:border-0 hover:bg-muted">
            <span className="min-w-0 flex-1 truncate text-sm font-medium">{t.title}</span>
            {t.due && <DuePill due={t.due} done={t.status === "done"} />}
            <Badge>{statusLabel[t.status]}</Badge>
          </Link>
        ))}
      </Card>
    </main>
  );
}

function GuestTask({ id }: { id: string }) {
  const q = useQuery({ ...taskQuery(id), refetchInterval: 10000 });
  useWatch("watch_task", id);
  if (q.error) return <main className="p-6"><ErrorText error={q.error} /></main>;
  if (!q.data) return null;
  const t = q.data.task;
  return (
    <main className="flex min-h-0 flex-1 flex-col md:flex-row">
      <section aria-label="Task" className="max-h-[45dvh] shrink-0 overflow-y-auto border-b border-border px-4 py-5 md:max-h-none md:flex-1 md:border-b-0 md:px-8">
        <div className="mb-3 flex flex-wrap items-center gap-2">
          <Badge>{statusLabel[t.status]}</Badge>
          {t.due && <DuePill due={t.due} done={t.status === "done"} />}
          <span className="ml-auto"><Presence here={q.data.here} /></span>
        </div>
        <h1 className="mb-3 text-2xl leading-tight font-semibold">{t.title}</h1>
        <div className="mb-1"><PassageText on={id} onPick={t.deleted_at ? undefined : (p) => setPassageDraft(id, p)}><TaskText id={id} body={t.body ?? ""} disabled onSave={async () => {}} /></PassageText></div>
        <Todos task={id} todos={t.todos ?? []} disabled />
      </section>
      <section aria-label="Chat" className="flex min-h-0 flex-1 flex-col pb-[env(safe-area-inset-bottom)] md:max-w-md md:border-l md:border-border">
        <TaskChat id={id} />
      </section>
    </main>
  );
}
