import type { Block } from "./blocks";
import { clsx, type ClassValue } from "clsx";
import { twMerge } from "tailwind-merge";
import type { ActivityStep } from "./activity";
import type { Computer } from "./computer";
import type { Passage } from "./passage";
import type { Todo, TodoProgress } from "./todos";

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

async function req<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: { ...(body instanceof Blob ? {} : { "Content-Type": "application/json" }), "X-Handoff": "1" },
    body: body === undefined || body instanceof Blob ? body : JSON.stringify(body),
    credentials: "same-origin",
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, data.error ?? res.statusText);
  return data as T;
}

export const api = {
  get: <T>(path: string) => req<T>("GET", path),
  post: <T>(path: string, body?: unknown) => req<T>("POST", path, body),
  del: <T>(path: string) => req<T>("DELETE", path),
  tool: <T>(name: string, input: unknown = {}) => req<T>("POST", `/api/tools/${name}`, input),
};

// guest: someone from outside the workspace, who sees only the tasks shared with them.
export type MemberRef = { id: string; name: string; kind: "human" | "agent"; emoji?: string; guest?: boolean };

export type Task = {
  id: string;
  title: string;
  body?: string;
  // cancelled is shown as Archived: out of the lists, not a step of the work.
  status: "open" | "in_progress" | "done" | "cancelled";
  priority: number;
  project: string;
  project_id: string;
  assignee?: MemberRef;
  due?: string;
  labels: string[];
  claimed_by?: MemberRef;
  claim_expires_at?: string;
  // the person the workspace's agent handed this back to for their input
  waiting_on?: MemberRef;
  created_by?: MemberRef;
  on_behalf_of?: MemberRef;
  created_at: string;
  updated_at: string;
  closed_at?: string;
  close_reason?: string;
  deleted_at?: string;
  blocked_by: string[];
  blocks: string[];
  // linked as related, from either side (only from get_task)
  related?: TaskRef[];
  ready: boolean;
  unseen?: boolean;
  // pending while the workspace's triage agent evaluates a new task.
  triage?: "pending" | "done" | "failed";
  triage_error?: string;
  // The start of the newest comment an agent left: its one-line status.
  agent_note?: string;
  repeat?: "daily" | "weekdays" | "weekly" | "biweekly" | "monthly" | "yearly";
  // For a repeating task: when it starts on its due date (HH:MM, in timezone), and whether it waits to be turned on.
  run_at?: string;
  timezone?: string;
  paused?: boolean;
  // An automation whose maker has left: it doesn't run until someone takes it over.
  orphaned?: boolean;
  external_id?: string;
  // Its steps, in order (only from get_task), and how far along they are (in lists too).
  todos?: Todo[];
  todo_progress?: TodoProgress;
  // The project's own properties that are set, by name.
  props?: Record<string, PropValue>;
};

// A property a project adds to its tasks, and what a task can hold for it (a person as who they are).
export type Property = { id: string; name: string; type: "select" | "multi_select" | "person" | "date" | "text" | "number"; options?: string[] };
export type PropValue = string | number | string[] | MemberRef;

// A saved way to show a project's tasks: shared with everyone in it, or the reader's own.
// A page is a view in the reader's sidebar; without a project, it shows their own tasks.
export type SavedView = { id: string; name: string; project_id?: string; shared: boolean; page?: boolean; config: unknown };
export type TaskRef = Pick<Task, "id" | "title" | "status">;

// A note is a markdown document inside a project: the team's context for it, which the agent reads too.
export type Note = {
  id: string;
  title: string;
  body?: string;
  project: string;
  project_id: string;
  created_by?: MemberRef;
  on_behalf_of?: MemberRef;
  updated_by?: MemberRef;
  created_at: string;
  updated_at: string;
  deleted_at?: string;
  url: string;
};

export type Project = { id: string; name: string; description?: string; emoji?: string; visibility: string; open_tasks: number; personal?: boolean; members?: string[]; properties?: Property[] };

export type Permissions = { projects: string[]; actions: string[]; approval: string[] };

export type Webhook = { url: string; secret?: string; last_at?: string; last_status?: number; last_error?: string };

export type Member = {
  id: string;
  kind: "human" | "agent";
  name: string;
  emoji?: string;
  email?: string;
  role: string;
  status: string;
  owner?: MemberRef;
  permissions?: Permissions;
  // What an agent takes on, in plain words: new tasks that fit are handed to it.
  takes_on?: string;
  // Handoff runs it: the workspace's agent, or one with its own instructions.
  hosted?: boolean;
  // It's a coding tool on its owner's own computer.
  computer?: Computer;
  created_at: string;
  webhook?: Webhook;
};

// A persona is an agent with its own instructions, which Handoff runs itself.
export type Persona = { agent: MemberRef; instructions: string; model?: string; updated_at: string };

export type Event = {
  id: number;
  task_id?: string;
  task_title?: string;
  actor: MemberRef;
  on_behalf_of?: MemberRef;
  via: string;
  kind: string;
  data: Record<string, unknown>;
  at: string;
};

export type Reaction = { emoji: string; count: number; mine?: boolean; by: string[] };

// Lookup is one call the agent made to a connected service (web search, an internal tool…) for a message.
export type Lookup = { source: string; tool: string; query?: string; failed?: boolean };
// ReplyRef is the message a comment replies to: the quoted part, or its start.
export type ReplyRef = { id: string; author?: MemberRef; excerpt: string; quoted?: boolean; deleted?: boolean };
export type Comment = { id: string; author: MemberRef; on_behalf_of?: MemberRef; body: string; created_at: string; edited_at?: string; reactions?: Reaction[]; lookups?: Lookup[]; activity?: ActivityStep[]; options?: string[]; blocks?: Block[]; reply_to?: ReplyRef; passage?: Passage };

// Attachment is a file on a task or note; its bytes are at /api/files/{id}.
export type Attachment = { id: string; name: string; content_type: string; size: number; created_by?: MemberRef; created_at: string };

export type Me = {
  apex?: boolean;
  base_host?: string;
  signup?: boolean;
  org?: { id?: string; name: string; slug: string; custom_domain?: string };
  member: { id: string; name: string; email: string; role: string; timezone?: string } | null;
  mcp_url?: string;
  base_url?: string;
  google?: boolean;
  // The company's own sign-in is set up here, and members have to use it.
  company_sign_in?: boolean;
  company_required?: boolean;
};

export function ago(iso?: string) {
  if (!iso) return "";
  const s = (Date.now() - new Date(iso).getTime()) / 1000;
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  if (s < 86400 * 7) return `${Math.floor(s / 86400)}d ago`;
  return new Date(iso).toLocaleDateString();
}

export const statusLabel: Record<Task["status"], string> = {
  open: "Open",
  in_progress: "In progress",
  done: "Done",
  cancelled: "Archived",
};

export const projectName = (p: { name: string; emoji?: string }) => (p.emoji ? `${p.emoji} ${p.name}` : p.name);

export type Notification = {
  id: number;
  kind: "mention" | "assigned" | "approval" | "agent_done" | "followed";
  task_id: string; // empty when it is about a note
  note_id?: string;
  task_title: string;
  actor?: MemberRef;
  excerpt?: string;
  read: boolean;
  at: string;
};

// localDrafts keeps unsaved text per document in localStorage, so a failed or interrupted save never loses it.
export const localDrafts = (prefix: string) => ({
  get: (id: string) => { try { return localStorage.getItem(prefix + id); } catch { return null; } },
  set: (id: string, text: string) => { try { localStorage.setItem(prefix + id, text); } catch { /* private mode */ } },
  drop: (id: string) => { try { localStorage.removeItem(prefix + id); } catch { /* private mode */ } },
});
