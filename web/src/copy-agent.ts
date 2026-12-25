// "Copy for agent": a short block to paste into any outside agent connected to Handoff, saying what
// this is and how to read it.

export type AgentTarget = { kind: "task" | "note"; id: string; title: string; message?: { id: string; author?: string; body: string } };

export function agentBlock({ kind, id, title, message }: AgentTarget, origin: string): string {
  const lines = [`${kind === "task" ? "Task" : "Note"}: ${title}`, `URL: ${origin}/${kind}s/${id}`, `ID: ${id}`];
  if (message) lines.push("", `Message from ${message.author ?? "someone"} (comment id ${message.id}):`, ...message.body.split("\n").map((l) => `> ${l}`.trimEnd()));
  lines.push("", `Use the Handoff MCP tool get_${kind} with id ${id} to read it.`);
  return lines.join("\n");
}
