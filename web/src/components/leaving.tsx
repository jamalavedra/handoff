import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { UserCheck, UserMinus } from "lucide-react";
import { toast } from "sonner";
import { api, type Member, type Task } from "../lib";
import { ErrorText } from "./app";
import { ConfirmButton } from "./settings";
import { Button } from "@/components/ui/button";
import { NativeSelect } from "@/components/ui/native-select";
import { useInvalidate } from "../pages/tasks";

type Handed = { to: { name: string }; agents: number; automations: number; hidden: number };

const count = (n: number, what: string) => `${n} ${what}${n === 1 ? "" : "s"}`;

// RemoveMember removes someone, handing their agents and automations to another person in the same step.
export function RemoveMember({ m, people }: { m: Member; people: Member[] }) {
  const invalidate = useInvalidate();
  const [to, setTo] = useState("");
  const remove = async () => {
    const r = await api.tool<{ handed?: Handed }>("update_member", { id: m.id, remove: true, hand_to: to || undefined });
    const h = r.handed;
    toast(`${m.name} was removed`, h && { description: `${h.to.name} has ${count(h.agents, "agent")} and ${count(h.automations, "automation")} of theirs now.${h.hidden ? ` ${count(h.hidden, "automation")} stayed behind, in projects ${h.to.name} can't see.` : ""}` });
    invalidate();
  };
  return (
    <ConfirmButton icon={UserMinus} label="Remove" title={`Remove ${m.name}?`} pendingLabel="Removing…" onConfirm={remove}
      description="They lose access to the workspace. Their tasks and comments stay.">
      <label className="flex flex-col gap-1.5 text-sm font-medium *:data-[slot=native-select-wrapper]:w-full">Give their agents and automations to
        <NativeSelect value={to} onChange={(e) => setTo(e.target.value)}>
          <option value="">Nobody: they stop</option>
          {people.filter((p) => p.id !== m.id && p.status === "active").map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
        </NativeSelect>
        {to && <span className="text-xs font-normal text-muted-foreground">Agents that connect with a key or a sign-in need a new one from their new owner.</span>}
      </label>
    </ConfirmButton>
  );
}

// TakeOver offers an automation whose maker has left to whoever is looking at it.
export function TakeOver({ t }: { t: Task }) {
  const invalidate = useInvalidate();
  const take = useMutation({
    mutationFn: () => api.tool<{ task: Task }>("take_over_automation", { id: t.id }),
    onSuccess: (r) => { toast(`“${t.title}” runs for you now`, { description: r.task.assignee && `${r.task.assignee.name} does the work.` }); invalidate(); },
  });
  if (!t.orphaned) return null;
  return (
    <div className="mb-4 rounded-xl bg-amber-50 px-3 py-2.5 text-sm text-amber-900 dark:bg-amber-500/10 dark:text-amber-300">
      <div className="flex flex-wrap items-center gap-2">
        <span className="min-w-48 flex-1">This automation stopped: {t.created_by?.name ?? "whoever"} set it up and has left. Take it over and it runs for you, with what you can see.</span>
        <Button size="sm" disabled={take.isPending} onClick={() => take.mutate()}><UserCheck />Take over</Button>
      </div>
      <ErrorText error={take.error} />
    </div>
  );
}
