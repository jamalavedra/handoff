import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Bell, BellOff, BellRing, Check } from "lucide-react";
import { toast } from "sonner";
import { api, cn } from "../lib";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";

type Mode = "" | "follow" | "mute";
type Follow = { kind: "task" | "project"; id: string; mode: Mode };

const choices: { mode: Mode; icon: typeof Bell; label: string; hint: string }[] = [
  { mode: "", icon: Bell, label: "Normal", hint: "Mentions and what's given to you" },
  { mode: "follow", icon: BellRing, label: "Follow", hint: "Every change, in your notifications" },
  { mode: "mute", icon: BellOff, label: "Mute", hint: "Only what's meant for you, and no “changed” dot" },
];

// FollowButton sets how much you hear about a task or project. A task without a setting of its own
// goes by its project's, and shows it.
export function FollowButton({ kind, id, project }: { kind: "task" | "project"; id: string; project?: string }) {
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const q = useQuery({ queryKey: ["follows"], queryFn: () => api.tool<{ follows: Follow[] }>("list_follows") });
  const set = useMutation({
    mutationFn: (mode: Mode) => api.tool<{ follows: Follow[] }>("follow", { [kind]: id, mode }),
    onSuccess: (r) => { qc.setQueryData(["follows"], r); qc.invalidateQueries({ queryKey: ["tasks"] }); setOpen(false); },
    onError: (e) => toast.error(e.message),
  });
  const mode = (k: string, ref?: string) => q.data?.follows.find((f) => f.kind === k && f.id === ref)?.mode ?? "";
  const own = mode(kind, id);
  const inherited = kind === "task" && !own ? mode("project", project) : "";
  const shown = choices.find((c) => c.mode === (own || inherited))!;
  const label = `Notifications: ${shown.label}${inherited ? ", from its project" : ""}`;
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button type="button" aria-label={label} title={label} className={cn("flex size-9 shrink-0 items-center justify-center rounded-full outline-none hover:bg-accent focus-visible:ring-[3px] focus-visible:ring-ring/50", shown.mode ? "text-foreground" : "text-muted-foreground")}>
          <shown.icon className="size-4" />
        </button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-72 overflow-hidden rounded-xl p-1">
        <div role="radiogroup" aria-label="Notifications">
          {choices.map((c) => (
            <button key={c.mode} type="button" role="radio" aria-checked={own === c.mode} disabled={set.isPending} onClick={() => set.mutate(c.mode)} className="flex w-full items-start gap-2.5 rounded-lg px-2.5 py-2 text-left text-sm outline-none hover:bg-muted focus-visible:bg-muted">
              <c.icon className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
              <span className="min-w-0 flex-1">
                <span className="block font-medium">{c.label}</span>
                <span className="block text-xs text-muted-foreground">{!c.mode && inherited ? `As the project is set: ${shown.label.toLowerCase()}` : c.hint}</span>
              </span>
              {own === c.mode && <Check className="mt-0.5 size-4 shrink-0 text-muted-foreground" />}
            </button>
          ))}
        </div>
      </PopoverContent>
    </Popover>
  );
}
