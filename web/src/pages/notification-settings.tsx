import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { api } from "../lib";
import { Card, ErrorText } from "../components/app";
import { SettingsSection, Toggle } from "../components/settings";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { SettingsHeader } from "./settings";

type Kind = "mention" | "assigned" | "input" | "approval" | "agent_done";
type Settings = { push: Record<Kind, boolean>; quiet_from: string; quiet_to: string; timezone: string; devices: number; digest: boolean; push_available: boolean };
type Change = { push?: Partial<Record<Kind, boolean>>; quiet_from?: string; quiet_to?: string; digest?: boolean };

const kinds: { kind: Kind; label: string }[] = [
  { kind: "mention", label: "Someone mentions you" },
  { kind: "assigned", label: "Someone gives you a task" },
  { kind: "input", label: "An agent needs your answer" },
  { kind: "approval", label: "An agent needs your approval" },
  { kind: "agent_done", label: "The agent finished what you asked" },
];

// NotificationSettingsPage is what reaches you outside the app: push on your phone, and the daily email.
export function NotificationSettingsPage() {
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["notification-settings"], queryFn: () => api.tool<Settings>("get_notification_settings") });
  const save = useMutation({
    mutationFn: (v: Change) => api.tool<Settings>("set_notification_settings", v),
    onSuccess: (r) => qc.setQueryData(["notification-settings"], r),
  });
  const s = q.data;
  const [quiet, setQuiet] = useState({ from: "", to: "" });
  useEffect(() => { if (s) setQuiet({ from: s.quiet_from, to: s.quiet_to }); }, [s?.quiet_from, s?.quiet_to]);
  const changed = !!s && (quiet.from !== s.quiet_from || quiet.to !== s.quiet_to);
  return (
    <>
      <SettingsHeader active="notifications" />
      <ErrorText error={q.error || save.error} />
      {s && (
        <>
          <SettingsSection title="On your phone" description={
            !s.push_available ? "This server doesn't send push notifications yet; whoever runs it can turn them on."
              : s.devices ? "What the Handoff app notifies you about. Nothing is sent while you have the task open."
                : <>Sign in to the Handoff app and allow notifications to get these. <Link to="/settings/devices" className="underline underline-offset-2">Pair a device</Link></>
          }>
            <Card className="divide-y divide-border px-4 py-1">
              {kinds.map((k) => (
                <Toggle key={k.kind} label={k.label} checked={s.push[k.kind]} disabled={save.isPending || !s.push_available} onChange={() => save.mutate({ push: { [k.kind]: !s.push[k.kind] } })} />
              ))}
              <form className="flex flex-wrap items-center gap-2 py-3 text-sm" onSubmit={(e) => { e.preventDefault(); save.mutate({ quiet_from: quiet.from, quiet_to: quiet.to }); }}>
                <span className="mr-auto">Quiet hours <span className="text-xs text-muted-foreground">{s.timezone}</span></span>
                <Input type="time" aria-label="Quiet from" className="w-28" value={quiet.from} onChange={(e) => setQuiet({ ...quiet, from: e.target.value })} />
                <span className="text-muted-foreground">to</span>
                <Input type="time" aria-label="Quiet until" className="w-28" value={quiet.to} onChange={(e) => setQuiet({ ...quiet, to: e.target.value })} />
                {changed && <Button type="submit" size="sm" variant="secondary" disabled={save.isPending}>Save</Button>}
                {!changed && s.quiet_from && <Button type="button" size="sm" variant="ghost" disabled={save.isPending} onClick={() => save.mutate({ quiet_from: "", quiet_to: "" })}>Clear</Button>}
              </form>
            </Card>
          </SettingsSection>
          <SettingsSection title="By email">
            <Card className="px-4 py-1">
              <Toggle label="Daily summary" hint="Each morning, what's unread. Nothing on days without news." checked={s.digest} disabled={save.isPending} onChange={() => save.mutate({ digest: !s.digest })} />
            </Card>
          </SettingsSection>
        </>
      )}
    </>
  );
}
