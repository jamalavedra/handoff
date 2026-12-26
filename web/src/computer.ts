// Agents that are a coding tool on their owner's own computer (internal/core/bridge.go), in words.

import type { MemberRef } from "./lib";

export type Computer = {
  tool: "claude" | "codex";
  computer: string;
  online: boolean;
  mode: "edit" | "full";
  // For the agent's owner and admins:
  folder?: string;
  limit_minutes?: number;
  allowed?: string[];
  last_seen_at?: string;
};

// The work waiting for, or going on, for one task on someone's computer.
export type RunNow = { id: string; agent: MemberRef; for: MemberRef; state: "queued" | "running"; stopping?: boolean; computer: string; online: boolean; started_at?: string };

export const modeText = (m: Computer["mode"]) => (m === "full" ? "Full access: runs any command" : "Edits files in its folder only");

// runText is what follows the agent's name while it works, or waits to.
export function runText(r: RunNow) {
  const where = r.computer || "its computer";
  if (r.stopping) return "is stopping…";
  if (r.state === "running") return r.online ? `is working on ${where}` : `was working on ${where}, which went offline`;
  return r.online ? `starts soon on ${where}` : `starts when ${where} is back online`;
}

export const setupCommands = (base: string) => `go install github.com/joalavedra/handoff/cmd/handoff@latest
cd ~/code/my-project
handoff bridge pair ${base}
handoff bridge install`;
