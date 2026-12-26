import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Laptop, Square } from "lucide-react";
import { api } from "../lib";
import { runText, type RunNow } from "../computer";
import { ErrorText } from "./app";
import { Button } from "@/components/ui/button";

// RunBar shows work on this task going on, or waiting to start, on someone's own computer, and stops it.
export function RunBar({ task, run }: { task: string; run: RunNow }) {
  const qc = useQueryClient();
  const stop = useMutation({ mutationFn: () => api.tool("stop_run", { id: task }), onSettled: () => qc.invalidateQueries({ queryKey: ["task", task] }) });
  return (
    <div className="mb-5">
      <div role="status" className="flex items-center gap-3 rounded-xl bg-violet-50 px-3 py-2 text-sm text-violet-900 dark:bg-violet-500/10 dark:text-violet-200">
        <Laptop className="size-4 shrink-0" />
        <span className="min-w-0 flex-1"><b className="font-medium">{run.agent.name}</b> {runText(run)}<span className="opacity-60"> · for {run.for.name}</span></span>
        <Button size="sm" variant="outline" onClick={() => stop.mutate()} disabled={run.stopping || stop.isPending} aria-label={`Stop ${run.agent.name}`}><Square />Stop</Button>
      </div>
      <ErrorText error={stop.error} />
    </div>
  );
}
