import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { CalendarCheck, Loader2, Mail, MessagesSquare, Pause, Play, RefreshCw, Square, type LucideIcon } from "lucide-react";
import { ago, api } from "../lib";
import { sourceStatus, type Source } from "../sources";
import { Card, ErrorText } from "./app";
import { ConfirmButton, IconTile, SettingsSection, StatusDot } from "./settings";
import { Button } from "@/components/ui/button";

const looks: Record<Source["kind"], { icon: LucideIcon; about: string }> = {
  email: { icon: Mail, about: "A board of what needs your reply, what you're waiting on, and what's important. Newsletters and receipts stay out." },
  meetings: { icon: CalendarCheck, about: "What you agreed to do, from your meeting notes and calendar." },
  messages: { icon: MessagesSquare, about: "What people asked you directly or in a mention, until you answer." },
};

// Sources are the reader's lists that fill themselves from their own apps.
export function Sources({ connected }: { connected: string[] }) {
  const qc = useQueryClient();
  const q = useQuery({
    queryKey: ["sources"],
    queryFn: () => api.tool<{ sources: Source[] }>("list_sources"),
    refetchInterval: (s) => (s.state.data?.sources.some((x) => x.reading) ? 2000 : 30000),
  });
  const update = (r: { sources: Source[] }) => { qc.setQueryData(["sources"], r); qc.invalidateQueries({ queryKey: ["projects"] }); qc.invalidateQueries({ queryKey: ["sidebar"] }); };
  return (
    <SettingsSection title="Lists that fill themselves" description="Each makes a private project that only you can see (not even admins can), reads the last days and keeps it up to date every half hour. The workspace's model reads the text. Write a note in the project to say what should count.">
      <ErrorText error={q.error} />
      <div className="grid items-start gap-3">
        {q.data?.sources.map((s) => <SourceCard key={s.kind} s={s} ready={s.apps.some((a) => connected.includes(a))} onChange={update} />)}
      </div>
    </SettingsSection>
  );
}

function SourceCard({ s, ready, onChange }: { s: Source; ready: boolean; onChange: (r: { sources: Source[] }) => void }) {
  const set = useMutation({ mutationFn: (action: "start" | "pause" | "read" | "stop") => api.tool<{ sources: Source[] }>("set_source", { kind: s.kind, action }), onSuccess: onChange });
  const { icon, about } = looks[s.kind];
  const status = sourceStatus(s, ago);
  return (
    <Card className="p-4">
      <div className="flex flex-wrap items-center gap-3">
        <IconTile icon={icon} />
        <div className="min-w-0 flex-1 basis-52">
          <div className="text-sm font-medium">{s.state === "off" ? s.name : <Link to="/projects/$id" params={{ id: s.project_id! }} className="rounded-sm underline-offset-2 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring/50">{s.name}</Link>}</div>
          {s.state === "off" ? <p className="text-xs text-muted-foreground">{about}</p> : <div role="status"><StatusDot tone={status.tone}>{status.text}</StatusDot></div>}
        </div>
        {s.state === "off" ? (
          <Button size="sm" disabled={!ready || set.isPending} onClick={() => set.mutate("start")}>{set.isPending ? "Turning on…" : "Turn on"}</Button>
        ) : (
          <div className="flex flex-wrap gap-1.5">
            {s.state === "on" ? (
              <>
                <Button size="sm" variant="outline" disabled={s.reading || set.isPending} onClick={() => set.mutate("read")}>{s.reading ? <Loader2 className="animate-spin" /> : <RefreshCw />}Read now</Button>
                <Button size="sm" variant="outline" disabled={set.isPending} onClick={() => set.mutate("pause")}><Pause />Pause</Button>
              </>
            ) : (
              <Button size="sm" variant="outline" disabled={set.isPending} onClick={() => set.mutate("start")}><Play />Resume</Button>
            )}
            <ConfirmButton icon={Square} label="Stop" title={`Stop ${s.name}?`} pendingLabel="Stopping…"
              description="It stops reading. The project and its tasks stay, for you alone."
              onConfirm={() => set.mutateAsync("stop")} />
          </div>
        )}
      </div>
      {s.state === "off" && !ready && <p className="mt-2 text-xs text-muted-foreground">Connect {s.apps.join(" or ")} below first.</p>}
      {s.state !== "off" && s.last_error && <p className="mt-2 text-xs text-amber-700 dark:text-amber-500">{s.last_error}</p>}
      <ErrorText error={set.error} />
    </Card>
  );
}
