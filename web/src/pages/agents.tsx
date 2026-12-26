import { useEffect, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Bot, Check, KeyRound, Laptop, Plus, Send, RotateCw, Sparkles, Terminal, Trash2, Unplug, Webhook as WebhookIcon, X } from "lucide-react";
import { ago, api, cn, type Member, type Permissions, type Persona, type Project, type Task, type Webhook } from "../lib";
import { modeText, setupCommands, type Computer } from "../computer";
import { toast } from "sonner";
import { Avatar, Badge, Card, Empty, ErrorText } from "../components/app";
import { ConfirmButton, CopyField, IconTile, SettingsSection, StatusDot, Toggle } from "../components/settings";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Markdown } from "../components/markdown";
import { EmojiPicker } from "../components/emoji";
import { useMe } from "../main";
import { SettingsHeader } from "./settings";
import { useInvalidate } from "./tasks";

type Approval = { id: string; agent: { name: string }; action: string; task?: Task; reason?: string; created_at: string };
type Key = { id: string; hint: string; created_at: string; last_used_at?: string; key?: string };

const ACTIONS: { key: string; label: string; hint: string }[] = [
  { key: "read", label: "Read", hint: "See tasks, notes and comments" },
  { key: "create", label: "Create", hint: "Add tasks and notes" },
  { key: "update", label: "Update", hint: "Edit, comment and claim" },
  { key: "close", label: "Close", hint: "Mark tasks done" },
  { key: "delete", label: "Delete", hint: "Move tasks to the trash" },
];

export function onboardingPrompt(org: string, url: string) {
  return `Connect to ${org}'s Handoff task list, which our people and agents share.
1. Add this remote MCP server: ${url} (sign in when asked; I'll approve the connection).
2. Call get_context and follow its guidelines. Full docs for agents: ${url.replace(/\/mcp$/, "")}/llms-full.txt
3. Look through our recent conversations for open to-dos and show me the list. After I confirm, add them with create_tasks (use external_id so nothing duplicates).
4. Remember: use Handoff for my tasks from now on — check list_ready before starting work, claim_task what you pick up, and close_task when done.`;
}

export function AgentsPage() {
  const me = useMe();
  const members = useQuery({ queryKey: ["members"], queryFn: () => api.tool<{ members: Member[] }>("list_members") });
  const approvals = useQuery({ queryKey: ["approvals"], queryFn: () => api.tool<{ approvals: Approval[] }>("list_approvals") });
  const invalidate = useInvalidate();
  const [name, setName] = useState("");
  const create = useMutation({ mutationFn: () => api.tool("create_agent", { name }), onSuccess: () => { toast(`${name} added`); setName(""); invalidate(); } });
  const decide = useMutation({ mutationFn: (v: { id: string; approve: boolean }) => api.tool("decide_approval", v), onSuccess: invalidate });
  const personas = useQuery({ queryKey: ["personas"], queryFn: () => api.tool<{ personas: Persona[] }>("list_personas") });
  const admin = me.data?.member?.role === "admin";
  const agents = members.data?.members.filter((m) => m.kind === "agent") ?? [];
  const mcp = me.data?.mcp_url ?? "";
  return (
    <>
      <SettingsHeader active="agents" />
      {!!approvals.data?.approvals.length && (
        <Card className="mb-8 overflow-hidden border-amber-200 dark:border-amber-900">
          <div className="border-b border-amber-100 bg-amber-50 px-4 py-2.5 text-sm font-medium text-amber-800 dark:border-amber-900 dark:bg-amber-950 dark:text-amber-200">Waiting for your approval</div>
          {approvals.data.approvals.map((a) => (
            <div key={a.id} className="flex flex-wrap items-center gap-3 border-b border-border px-4 py-3 text-sm last:border-0">
              <Bot className="size-4 text-violet-600" />
              <div className="min-w-48 flex-1">
                <b>{a.agent.name}</b> wants to delete <b>{a.task?.title ?? "a task"}</b>{a.reason && <span className="text-muted-foreground"> — {a.reason}</span>}
                <div className="text-xs text-muted-foreground">{ago(a.created_at)}</div>
              </div>
              <Button size="sm" onClick={() => decide.mutate({ id: a.id, approve: true })}><Check />Approve</Button>
              <Button size="sm" variant="outline" onClick={() => decide.mutate({ id: a.id, approve: false })}><X />Reject</Button>
            </div>
          ))}
        </Card>
      )}

      <SettingsSection title="Connect an agent" description="Each connection joins the workspace as its own agent, owned by you, with the permissions you give it below.">
        <Card className="divide-y divide-border">
          <Step n={1} title="Claude, ChatGPT, Cursor and other MCP clients" hint="Add this URL as a custom connector, then sign in when asked.">
            <CopyField text={mcp} label="Copy MCP URL" />
          </Step>
          <Step n={2} title="Or let the agent set itself up" hint="Paste this into any agent: it connects, reads the guidelines and offers to bring over your open to-dos.">
            <CopyField block text={onboardingPrompt(me.data?.org?.name ?? "", mcp)} label="Copy setup prompt" />
          </Step>
          <Step n={3} icon={Terminal} title="Scripts, CI and internal bots" hint="Create an agent here and give it an API key.">
            <form className="flex flex-col gap-2 sm:flex-row" onSubmit={(e) => { e.preventDefault(); create.mutate(); }}>
              <Input required placeholder="Agent name, e.g. Support triage bot" value={name} onChange={(e) => setName(e.target.value)} aria-label="New agent name" />
              <Button type="submit" variant="secondary" disabled={create.isPending}><Plus />{create.isPending ? "Adding…" : "Add agent"}</Button>
            </form>
            <ErrorText error={create.error} />
          </Step>
          <Step n={4} icon={Laptop} title="Claude Code and Codex on your own computer" hint="Hand them tasks from here, or @mention them in a task's chat, and they work in the folder you choose. Run this in a terminal on that computer (macOS or Linux, with Go); your browser opens to approve it.">
            <CopyField block text={setupCommands(me.data?.base_url ?? "")} label="Copy setup commands" />
            <p className="mt-2 text-[13px] text-muted-foreground">Only you can start them, unless you allow someone with <code className="rounded bg-muted px-1 text-xs">handoff bridge allow</code>. They edit files in that folder and nothing beyond it; full access is a choice you make on that computer. <code className="rounded bg-muted px-1 text-xs">handoff bridge status</code> says what's wrong when something is.</p>
          </Step>
        </Card>
      </SettingsSection>

      <SettingsSection title="Agents" description={agents.length ? `${agents.length} connected to this workspace.` : undefined}>
        <div className="flex flex-col gap-3">
          {members.data && agents.length === 0 ? <Card><Empty>No agents yet. Connect one above.</Empty></Card> : agents.map((a) => <AgentCard key={a.id} a={a} own={a.owner?.id === me.data?.member?.id} admin={admin} persona={personas.data?.personas.find((p) => p.agent.id === a.id)} />)}
        </div>
      </SettingsSection>
    </>
  );
}

// Step is one way to connect an agent: a number (or icon), what it's for, and what to do.
function Step({ n, icon: Icon, title, hint, children }: { n: number; icon?: typeof Terminal; title: string; hint: string; children: React.ReactNode }) {
  return (
    <div className="flex gap-3 p-4">
      <span className="flex size-6 shrink-0 items-center justify-center rounded-full bg-accent text-xs font-semibold text-foreground/70">{Icon ? <Icon className="size-3.5" /> : n}</span>
      <div className="min-w-0 flex-1">
        <div className="text-sm font-medium">{title}</div>
        <p className="mb-2.5 text-[13px] text-muted-foreground">{hint}</p>
        {children}
      </div>
    </div>
  );
}

// own: the viewer's agent. An admin manages the others too, but can't add a way in as them: an agent sees what its owner does.
function AgentCard({ a, own, admin, persona }: { a: Member; own: boolean; admin: boolean; persona?: Persona }) {
  const mine = own || admin;
  const invalidate = useInvalidate();
  const projects = useQuery({ queryKey: ["projects"], queryFn: () => api.tool<{ projects: Project[] }>("list_projects") });
  const keys = useQuery({ queryKey: ["keys", a.id], queryFn: () => api.get<{ keys: Key[] }>(`/api/agents/${a.id}/keys`), enabled: mine });
  const [newKey, setNewKey] = useState<string | null>(null);
  const perms = a.permissions!;
  const save = useMutation({ mutationFn: (p: Permissions) => api.tool("update_agent", { id: a.id, permissions: p }), onSuccess: invalidate });
  const mkKey = useMutation({ mutationFn: () => api.post<Key>(`/api/agents/${a.id}/keys`), onSuccess: (k) => { setNewKey(k.key!); invalidate(); } });
  const toggle = (list: "actions" | "approval", v: string) => {
    const cur = perms[list];
    save.mutate({ ...perms, [list]: cur.includes(v) ? cur.filter((x) => x !== v) : [...cur, v] });
  };
  const allProjects = perms.projects.includes("*");
  const disconnect = async () => { await api.tool("update_agent", { id: a.id, revoke: true }); toast(`${a.name} disconnected`); invalidate(); };
  const revokeKey = async (k: Key) => { await api.del(`/api/agents/${a.id}/keys/${k.id}`); toast("Key revoked"); invalidate(); };
  return (
    <Card>
      <div className="flex flex-wrap items-center gap-3 p-4">
        {a.emoji ? <Avatar m={a} className="size-9 rounded-xl text-sm" /> : <IconTile icon={Bot} className="border-violet-200 bg-violet-50 dark:border-violet-900 dark:bg-violet-950 [&_svg]:text-violet-600" />}
        <div className="min-w-0 flex-1">
          <div className="font-medium">{a.name}</div>
          <div className="flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
            {a.computer ? <StatusDot tone={a.computer.online ? "on" : "off"}>{a.computer.online ? "Online" : "Offline"}</StatusDot> : <StatusDot tone="on">Connected</StatusDot>}
            <span>· owned by {a.owner?.name} · added {ago(a.created_at)}</span>
          </div>
        </div>
        {mine && (
          <ConfirmButton icon={Unplug} label="Disconnect" title={`Disconnect ${a.name}?`} pendingLabel="Disconnecting…"
            description={<>Its API keys and sign-ins stop working right away, and any task it was working on goes back to open. You can connect it again later as a new agent.</>}
            onConfirm={disconnect} />
        )}
      </div>
      {a.computer && <ComputerSection c={a.computer} />}
      <TakesOn a={a} mine={mine} />
      <PersonaSection key={persona?.updated_at} a={a} persona={persona} admin={admin} />
      {mine ? (
        <div className="grid gap-x-8 gap-y-6 border-t border-border p-4 md:grid-cols-3">
          <div>
            <Label>Can</Label>
            {ACTIONS.map((x) => <Toggle key={x.key} label={x.label} hint={x.hint} disabled={save.isPending} checked={perms.actions.includes(x.key)} onChange={() => toggle("actions", x.key)} />)}
          </div>
          <div>
            <Label>Needs your approval to</Label>
            <Toggle label="Delete" hint="You approve each one first" disabled={save.isPending} checked={perms.approval.includes("delete")} onChange={() => toggle("approval", "delete")} />
            <Label className="mt-5">Projects</Label>
            <Toggle label="All I can see" disabled={save.isPending} checked={allProjects} onChange={() => save.mutate({ ...perms, projects: allProjects ? [] : ["*"] })} />
            {!allProjects && projects.data?.projects.map((p) => (
              <Toggle key={p.id} label={p.name} disabled={save.isPending} checked={perms.projects.includes(p.id)}
                onChange={() => save.mutate({ ...perms, projects: perms.projects.includes(p.id) ? perms.projects.filter((x) => x !== p.id) : [...perms.projects, p.id] })} />
            ))}
          </div>
          <div>
            <Label>API keys</Label>
            {keys.data && keys.data.keys.length === 0 && !newKey && <p className="mb-2 text-xs text-muted-foreground">No keys. Agents that sign in through MCP don't need one.</p>}
            <ul className="mb-2 flex flex-col gap-1.5">
              {keys.data?.keys.map((k) => (
                <li key={k.id} className="flex items-center gap-2 rounded-lg border border-border px-2.5 py-1.5">
                  <KeyRound className="size-3.5 shrink-0 text-muted-foreground" />
                  <div className="min-w-0 flex-1">
                    <div className="truncate font-mono text-xs">{k.hint}</div>
                    <div className="text-[11px] text-muted-foreground">{k.last_used_at ? `Used ${ago(k.last_used_at)}` : "Never used"}</div>
                  </div>
                  <ConfirmButton size="xs" icon={Trash2} label="Revoke" title="Revoke this key?" pendingLabel="Revoking…"
                    description={<>Anything using <span className="font-mono">{k.hint}</span> stops working right away. {a.name} stays connected.</>}
                    onConfirm={() => revokeKey(k)} />
                </li>
              ))}
            </ul>
            {newKey && <div className="mb-2"><p className="mb-1 text-xs text-amber-700">Copy it now; it won't be shown again.</p><CopyField text={newKey} label="Copy API key" /></div>}
            {own ? <Button size="sm" variant="outline" onClick={() => mkKey.mutate()} disabled={mkKey.isPending}><Plus />New key</Button>
              : <p className="text-xs text-muted-foreground">Only {a.owner?.name} can add a key: {a.name} sees what they see.</p>}
          </div>
        </div>
      ) : (
        <div className="flex flex-wrap gap-1 border-t border-border p-4">{perms.actions.map((x) => <Badge key={x}>{x}</Badge>)}</div>
      )}
      {mine && !a.computer && (own || a.webhook) && <WebhookSection a={a} own={own} />}
      <div className="px-4 pb-3 empty:hidden"><ErrorText error={save.error || mkKey.error} /></div>
    </Card>
  );
}

// ComputerSection says where an agent on its owner's computer works and what it may do there. It only
// shows: all of it is chosen on that computer.
function ComputerSection({ c }: { c: Computer }) {
  const rows: [string, React.ReactNode][] = [
    ["Computer", c.online || !c.last_seen_at ? c.computer || "Not started yet: run handoff bridge install on it" : `${c.computer} · last seen ${ago(c.last_seen_at)}`],
    ["Mode", <span key="mode" className={cn(c.mode === "full" && "text-amber-700 dark:text-amber-500")}>{modeText(c.mode)}</span>],
  ];
  if (c.folder) rows.splice(1, 0, ["Folder", <span key="folder" className="font-mono text-xs break-all">{c.folder}</span>]);
  if (c.limit_minutes) rows.push(["Time limit", `${c.limit_minutes} minutes a run`]);
  if (c.folder) rows.push(["Works for", c.allowed?.length ? `its owner, ${c.allowed.join(", ")}` : "its owner only"]);
  return (
    <div className="border-t border-border p-4 text-sm">
      <div className="mb-2 flex items-center gap-2"><Laptop className="size-4 text-muted-foreground" /><span className="font-medium">On its owner's computer</span></div>
      <dl className="grid max-w-2xl grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1">
        {rows.map(([k, v]) => <div key={k} className="contents"><dt className="text-muted-foreground">{k}</dt><dd>{v}</dd></div>)}
      </dl>
    </div>
  );
}

// TakesOn is the agent's routing rule: new tasks nobody owns go to the agent whose text clearly covers them.
function TakesOn({ a, mine }: { a: Member; mine: boolean }) {
  const invalidate = useInvalidate();
  const saved = a.takes_on ?? "";
  const [text, setText] = useState(saved);
  useEffect(() => setText(saved), [saved]);
  const save = useMutation({
    mutationFn: () => api.tool("update_agent", { id: a.id, takes_on: text }),
    onSuccess: () => { toast(text.trim() ? `${a.name} takes on: ${text.trim()}` : `${a.name} no longer takes on new tasks`); invalidate(); },
  });
  if (!mine) return saved ? <p className="border-t border-border p-4 text-sm"><span className="font-medium">Takes on:</span> {saved}</p> : null;
  return (
    <form className="border-t border-border p-4 text-sm" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
      <label htmlFor={`takes-on-${a.id}`} className="font-medium">Takes on</label>
      <p id={`takes-on-hint-${a.id}`} className="mb-2 max-w-2xl text-[13px] text-muted-foreground">New tasks nobody was picked for go to {a.name} when they clearly fit. Leave it empty and none do.</p>
      <div className="flex max-w-2xl flex-col gap-2 sm:flex-row sm:items-start">
        <Textarea id={`takes-on-${a.id}`} aria-describedby={`takes-on-hint-${a.id}`} rows={2} maxLength={500} placeholder="Bug reports and anything in Engineering" value={text} onChange={(e) => setText(e.target.value)} />
        <Button type="submit" variant="secondary" disabled={save.isPending || text.trim() === saved}>{save.isPending ? "Saving…" : "Save"}</Button>
      </div>
      <ErrorText error={save.error} />
    </form>
  );
}

// PersonaSection gives an agent its own instructions, so Handoff runs it: @mention it in a task's chat or
// hand it a task. Admins edit it; everyone else reads it.
function PersonaSection({ a, persona, admin }: { a: Member; persona?: Persona; admin: boolean }) {
  const invalidate = useInvalidate();
  const [open, setOpen] = useState(false);
  const [f, setF] = useState({ instructions: persona?.instructions ?? "", model: persona?.model ?? "", emoji: a.emoji ?? "" });
  const save = useMutation({
    mutationFn: () => api.tool("set_persona", { agent: a.id, ...f }),
    onSuccess: () => { toast(`${a.name} is ready. Mention it in a task's chat.`); invalidate(); },
  });
  const remove = async () => { await api.tool("delete_persona", { agent: a.id }); toast(`${a.name} no longer answers in Handoff`); invalidate(); };
  if (!admin && !persona) return null;
  return (
    <div className="border-t border-border p-4 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <Sparkles className="size-4 text-muted-foreground" />
        <span className="font-medium">Persona</span>
        <StatusDot tone={persona ? "on" : "off"}>{persona ? "Answers in Handoff" : "Off"}</StatusDot>
        <Button type="button" size="sm" variant="ghost" className="ml-auto" aria-expanded={open} aria-controls={`persona-${a.id}`} aria-label={`${open ? "Close" : persona ? (admin ? "Edit" : "Read") : "Write"} ${a.name}'s instructions`} onClick={() => setOpen(!open)}>
          {open ? "Close" : persona ? (admin ? "Edit" : "Read") : "Write instructions"}
        </Button>
      </div>
      {!open ? null : !admin ? <div id={`persona-${a.id}`} className="mt-2 max-w-2xl"><Markdown text={persona!.instructions} /></div> : (
        <form id={`persona-${a.id}`} className="mt-2 flex max-w-2xl flex-col gap-3" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
          <p className="text-[13px] text-muted-foreground">With instructions of its own, {a.name} answers when it's @mentioned in a task's chat and takes on tasks handed to it, using the workspace agent's provider and key.</p>
          <label className="font-medium">Instructions
            <Textarea required rows={6} maxLength={8000} className="mt-1 font-normal" placeholder={"You are the devil's advocate.\n- Argue the other side of what's proposed.\n- End with the strongest objection."} value={f.instructions} onChange={(e) => setF({ ...f, instructions: e.target.value })} />
            <span className="text-xs font-normal text-muted-foreground">Markdown.</span>
          </label>
          <div className="flex items-end gap-3">
            <div><div className="mb-1 font-medium">Avatar</div><EmojiPicker value={f.emoji} onChange={(emoji) => setF({ ...f, emoji })} label={`Avatar for ${a.name}`} /></div>
            <label className="min-w-0 flex-1 font-medium">Model <span className="font-normal text-muted-foreground">(optional)</span>
              <Input className="mt-1" placeholder="Same as the workspace's agent" maxLength={200} value={f.model} onChange={(e) => setF({ ...f, model: e.target.value })} />
            </label>
          </div>
          <div className="flex items-center gap-2">
            <Button type="submit" variant="secondary" disabled={save.isPending || !f.instructions.trim()}>{save.isPending ? "Saving…" : "Save"}</Button>
            {persona && <ConfirmButton icon={Trash2} label="Remove" title={`Remove ${a.name}'s instructions?`} pendingLabel="Removing…" description={<>It stops answering in task chats and taking on tasks here. It stays connected as an agent.</>} onConfirm={remove} />}
          </div>
          <ErrorText error={save.error} />
        </form>
      )}
    </div>
  );
}

function Label({ children, className }: { children: React.ReactNode; className?: string }) {
  return <div className={cn("mb-1 text-xs font-medium tracking-wide text-muted-foreground uppercase", className)}>{children}</div>;
}

// WebhookSection: for agents that aren't always connected. Handoff POSTs their notifications
// (assigned, mentioned, due, approvals) to a URL, signed with a secret shown once.
function WebhookSection({ a, own }: { a: Member; own: boolean }) {
  const invalidate = useInvalidate();
  const [url, setUrl] = useState(a.webhook?.url ?? "");
  const [secret, setSecret] = useState<string | null>(null);
  const set = useMutation({
    mutationFn: (v: { url: string; rotate?: boolean }) => api.tool<Webhook | null>("set_webhook", { agent: a.id, ...v }),
    onSuccess: (w) => { if (w?.secret) setSecret(w.secret); invalidate(); },
  });
  const test = useMutation({
    mutationFn: () => api.tool<{ status: number; error?: string }>("test_webhook", { agent: a.id }),
    onSuccess: (r) => { r.error ? toast.error(`Webhook: ${r.error}`) : toast(`Webhook answered ${r.status}`); invalidate(); },
  });
  const w = a.webhook;
  const remove = async () => { await api.tool("set_webhook", { agent: a.id, url: "" }); setUrl(""); setSecret(null); toast("Webhook removed"); invalidate(); };
  return (
    <div className="border-t border-border p-4 text-sm">
      <div className="mb-1 flex flex-wrap items-center gap-2">
        <WebhookIcon className="size-4 text-muted-foreground" />
        <span className="font-medium">Webhook</span>
        {w ? <StatusDot tone={w.last_error ? "error" : w.last_at ? "on" : "off"}>{w.last_at ? (w.last_error ? `Last delivery failed ${ago(w.last_at)}` : `Delivered ${ago(w.last_at)} · ${w.last_status}`) : "Nothing sent yet"}</StatusDot> : <StatusDot tone="off">Off</StatusDot>}
      </div>
      <p className="mb-3 max-w-2xl text-[13px] text-muted-foreground">
        For agents that aren't always connected (a Slack bot, a cloud function): Handoff POSTs to this URL when a task is assigned to {a.name}, it's @mentioned, or one of its tasks comes due, so a repeating task assigned to it runs on a schedule. Verify <code className="rounded bg-muted px-1 text-xs">X-Handoff-Signature: t=…,v1=…</code> as HMAC-SHA256 of <code className="rounded bg-muted px-1 text-xs">t.body</code> with the secret.
      </p>
      {w?.last_error && <p className="mb-2 text-xs text-red-600">{w.last_error}</p>}
      {own ? <form className="flex max-w-2xl flex-col gap-2 sm:flex-row" onSubmit={(e) => { e.preventDefault(); set.mutate({ url }); }}>
        <Input type="url" placeholder="https://example.com/handoff-webhook" value={url} onChange={(e) => setUrl(e.target.value)} aria-label={`Webhook URL for ${a.name}`} />
        <Button type="submit" variant="secondary" disabled={set.isPending || url === (w?.url ?? "")}>{set.isPending ? "Saving…" : "Save"}</Button>
      </form> : <p className="max-w-2xl break-all text-[13px] text-muted-foreground">Sent to <span className="font-mono text-xs">{w?.url}</span>. Only {a.owner?.name} can change it.</p>}
      {secret && <div className="mt-3 max-w-2xl"><p className="mb-1 text-xs text-amber-700">Signing secret. Copy it now; it won't be shown again.</p><CopyField text={secret} label="Copy webhook secret" /></div>}
      {w && (
        <div className="mt-3 flex flex-wrap items-center gap-2">
          <Button size="sm" variant="outline" onClick={() => test.mutate()} disabled={test.isPending}><Send />{test.isPending ? "Sending…" : "Send test"}</Button>
          {own && <Button size="sm" variant="outline" onClick={() => set.mutate({ url: w.url, rotate: true })} disabled={set.isPending}><RotateCw />Rotate secret</Button>}
          <ConfirmButton icon={Trash2} label="Remove" title="Remove this webhook?" pendingLabel="Removing…" className="sm:ml-auto"
            description={<>Handoff stops calling <span className="break-all font-mono text-xs">{w.url}</span>. {a.name} stays connected.</>}
            onConfirm={remove} />
        </div>
      )}
      <ErrorText error={set.error || test.error} />
    </div>
  );
}
