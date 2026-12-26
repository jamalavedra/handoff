// A list that fills itself from one of the reader's own apps (internal/core/sources.go).
export type Source = {
  kind: "email" | "meetings" | "messages"; name: string; apps: string[]; state: "off" | "on" | "paused";
  project_id?: string; reading?: boolean; last_run_at?: string; last_error?: string; added: number; closed: number;
};

// sourceStatus is a source's state in one line: what it's doing, when it last read, and what that changed.
export function sourceStatus(s: Source, ago: (iso?: string) => string): { tone: "on" | "off" | "warn"; text: string } {
  const read = s.last_run_at ? `Last read ${ago(s.last_run_at)}` : "Not read yet";
  if (s.state === "paused") return { tone: "off", text: `Paused · ${read}` };
  if (s.reading) return { tone: "on", text: "Reading…" };
  if (s.last_error) return { tone: "warn", text: read };
  const did = [s.added && `${s.added} added`, s.closed && `${s.closed} closed`].filter(Boolean).join(", ");
  return { tone: "on", text: [read, s.last_run_at && (did || "nothing new")].filter(Boolean).join(" · ") };
}
