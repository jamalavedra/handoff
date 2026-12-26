import { useQuery } from "@tanstack/react-query";
import { ago, api } from "../lib";
import { runStatus, took, triggerLabel, type Run } from "../runs";
import { ErrorText } from "./app";
import { ActivityTrail } from "./activity-trail";
import { StatusDot } from "./settings";
import { TaskLink } from "./tasklink";
import { Skeleton } from "@/components/ui/skeleton";

const pill = "max-w-full truncate rounded-full border border-border bg-card px-2 py-0.5 text-xs text-foreground/80 hover:bg-accent hover:text-foreground";

// AutomationRuns is an automation's history, newest first: why each run started, how it ended, the
// steps it took, and links to its chat and the tasks it touched.
export function AutomationRuns({ task }: { task: string }) {
  const q = useQuery({ queryKey: ["runs", task], queryFn: () => api.tool<{ runs: Run[] }>("list_automation_runs", { id: task }) });
  if (q.error) return <ErrorText error={q.error} />;
  if (!q.data) return <div aria-busy="true" aria-label="Loading runs"><Skeleton className="h-3.5 w-1/2 rounded-full" /></div>;
  if (!q.data.runs.length) return <p className="text-[13px] text-muted-foreground">No runs yet. They show up here once an agent runs this.</p>;
  return (
    <ol className="flex flex-col gap-4" aria-label="Runs, newest first">
      {q.data.runs.map((r) => {
        const s = runStatus(r);
        return (
          <li key={r.id} className="flex min-w-0 flex-col gap-1.5 text-[13px]">
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
              <StatusDot tone={s.tone}>{s.label}</StatusDot>
              <span className="text-muted-foreground">
                {triggerLabel[r.trigger]} · <time dateTime={r.started_at} title={new Date(r.started_at).toLocaleString()}>{ago(r.started_at)}</time>{r.ended_at && ` · ${took(r)}`}{r.agent && ` · ${r.agent.name}`}
              </span>
            </div>
            {r.note && <p className="break-words text-foreground/80">{r.note}</p>}
            <ActivityTrail steps={r.steps} />
            <div className="flex flex-wrap gap-1">
              <TaskLink id={r.task.id} className={pill}>{r.reply_id ? "Open its reply" : "Open the task"}</TaskLink>
              {r.touched.map((t) => <TaskLink key={t.id} id={t.id} className={pill}>{t.title}</TaskLink>)}
            </div>
          </li>
        );
      })}
    </ol>
  );
}
