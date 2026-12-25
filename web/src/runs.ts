// How a run of an automation reads in its history. Pure helpers; the list is components/automation-runs.tsx.

import type { ActivityStep } from "./activity";
import type { MemberRef } from "./lib";

type Ref = { id: string; title: string };

export type Run = {
  id: string;
  task: Ref;
  agent?: MemberRef;
  trigger: "schedule" | "run_now" | "assigned" | "webhook";
  started_at: string;
  ended_at?: string;
  status: "running" | "done" | "asked_person" | "stopped" | "failed";
  stop_reason?: string;
  note?: string;
  steps: ActivityStep[];
  touched: Ref[];
  reply_id?: string;
};

export const triggerLabel: Record<Run["trigger"], string> = {
  schedule: "On schedule", run_now: "Run now", assigned: "Handed over", webhook: "Webhook",
};

export type Tone = "on" | "off" | "warn" | "error";

// runStatus is how a run ended, for its chip. A webhook run only knows whether the call got through.
export function runStatus(r: Pick<Run, "status" | "trigger">): { label: string; tone: Tone } {
  const hook = r.trigger === "webhook";
  switch (r.status) {
    case "running": return { label: hook ? "Calling" : "Running", tone: "off" };
    case "done": return { label: hook ? "Delivered" : "Finished", tone: "on" };
    case "asked_person": return { label: "Asked a person", tone: "warn" };
    case "stopped": return { label: "Stopped at the limit", tone: "warn" };
    case "failed": return { label: hook ? "Not delivered" : "Failed", tone: "error" };
  }
}

// took is how long a run lasted ("under a minute", "4 min"), once it ended.
export function took(r: Pick<Run, "started_at" | "ended_at">): string {
  if (!r.ended_at) return "";
  const min = Math.round((Date.parse(r.ended_at) - Date.parse(r.started_at)) / 60_000);
  return min < 1 ? "under a minute" : min < 60 ? `${min} min` : `${Math.floor(min / 60)} h ${min % 60} min`;
}
