import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Bot, ListChecks, Plus } from "lucide-react";
import { toast } from "sonner";
import { api, type Task } from "../lib";
import { useMe } from "../main";
import { Card } from "./app";
import { useQuickAdd } from "./quickadd";
import { Button } from "@/components/ui/button";

const isExample = (t: Task) => !!t.external_id?.startsWith("example-");

// ExamplesBar says which tasks came with the workspace, and clears them in one go.
export function ExamplesBar({ tasks }: { tasks?: Task[] }) {
  const qc = useQueryClient();
  const clear = useMutation({
    mutationFn: () => api.tool<{ cleared: number }>("clear_examples"),
    onSuccess: (r) => { toast(`Moved ${r.cleared} example tasks to the trash`); qc.invalidateQueries(); },
    onError: (e) => toast.error(e instanceof Error ? e.message : String(e)),
  });
  if (!tasks?.some(isExample)) return null;
  return (
    <div className="mb-4 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-xl bg-muted px-3 py-2 text-sm">
      <span className="min-w-0 flex-1 text-foreground/80">The tasks labelled Example show what Handoff does. Try them, or clear them for everyone.</span>
      <Button size="sm" variant="outline" disabled={clear.isPending} onClick={() => clear.mutate()}>{clear.isPending ? "Clearing…" : "Clear examples"}</Button>
    </div>
  );
}

// FirstRun is an empty task list: what goes here and the first things to do.
export function FirstRun() {
  const quick = useQuickAdd();
  const admin = useMe().data?.member?.role === "admin";
  return (
    <Card className="flex flex-col items-center px-6 py-12 text-center">
      <span className="mb-3 flex size-10 items-center justify-center rounded-full bg-accent text-foreground/70"><ListChecks className="size-5" /></span>
      <p className="max-w-md text-sm text-foreground/80">Nothing assigned to you. Write down what needs doing, and hand it to a person or an agent when it isn't yours.</p>
      <div className="mt-5 flex flex-wrap justify-center gap-2">
        <Button size="sm" onClick={() => quick.open()}><Plus />New task</Button>
        <Button size="sm" variant="outline" asChild><Link to={admin ? "/settings" : "/settings/agents"}><Bot />{admin ? "Set up the agent" : "Connect an agent"}</Link></Button>
      </div>
    </Card>
  );
}
