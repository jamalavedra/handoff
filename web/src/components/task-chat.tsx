import { useCallback, useContext, useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowUp, AtSign, Check, ChevronDown, Globe, MessageSquare, Paperclip, Search, SmilePlus, Sparkles } from "lucide-react";
import { sources } from "../checklist";
import type { RunNow } from "../computer";
import { Blocks } from "../blocks";
import { toast } from "sonner";
import type { Here, Viewed } from "../presence";
import { ago, api, cn, type Comment, type Event, type Lookup, type Member, type MemberRef, type Task } from "../lib";
import { mentionQuery } from "../quickadd";
import { insertAt, mentionText, replaceQuery, step } from "../mention";
import { MentionMenu, useMentionItems, type Item } from "./mention-menu";
import { useMe } from "../main";
import { Markdown } from "./markdown";
import { Avatar, ErrorText, Who } from "./app";
import { MicButton } from "./dictation";
import { useDictation } from "@/hooks/use-dictation";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { LiveTrail, Rows, agentAvatar } from "./activity-trail";
import { summary } from "../activity";
import { Trace } from "@/components/ui/trace";
import { useAgentLine, useChatInView } from "../agent-activity";
import { FilePicker, PendingFiles } from "./attachments";
import { sendPending, usePendingFiles, type PendingFile } from "@/hooks/use-files";
import { pastedFiles, withFiles } from "../files";
import { cleanQuote, replyArgs, snippet, type ReplyDraft } from "../reply";
import { Edited, EditMessage, LongPress, MessageContext, MessageMenu } from "./message-menu";
import { PassageChip, PassageQuote, setPassageDraft, usePassageDraft } from "./passage";
import type { Passage } from "../passage";
import { useAssistant } from "./assistant";
import { QuotedReply, ReplyAction, ReplyChip, ReplyContext, ReplyTarget, SelectionReply } from "./reply";

// A task's chat is its conversation with the team and its agents. It lives in the assistant panel
// ("This task"), beside the task it's about; the task itself shows a preview that opens it.

export type Detail = { task: Task; comments: Comment[]; events: Event[]; here?: Here[]; viewed?: Viewed[]; run?: RunNow };

export const names = (h: Here[]) => (h.length <= 2 ? h.map((x) => x.member.name).join(" and ") : `${h[0].member.name} and ${h.length - 1} others`);

export const taskQuery = (id: string) => ({ queryKey: ["task", id], queryFn: () => api.tool<Detail>("get_task", { id }) });

// TaskChat is the thread and its composer, filling the panel it's in.
export function TaskChat({ id, focus, drawer, active = true }: { id: string; focus?: number; drawer?: boolean; active?: boolean }) {
  const qc = useQueryClient();
  const assistant = useAssistant();
  const q = useQuery({ ...taskQuery(id), refetchInterval: 10000 });
  const me = useMe().data?.member ?? undefined;
  const meId = me?.id;
  // Guests can't list the workspace's people or tasks, so they get no @ menu.
  const guest = me?.role === "guest";
  const members = useQuery({ queryKey: ["members"], queryFn: () => api.tool<{ members: Member[] }>("list_members"), enabled: !guest });
  const [menu, setMenu] = useState<string | null>(null);
  const [editing, setEditing] = useState<string | null>(null);
  const [comment, setComment] = useState("");
  // Counts edits to the draft, so a send only clears it if nothing was typed since (even the same text).
  const edits = useRef(0);
  useEffect(() => { edits.current++; }, [comment]);
  const [caret, setCaret] = useState(0);
  const [pick, setPick] = useState(0);
  // Esc closes the @ menu for the mention it was showing; typing another @ opens it again.
  const [dismissed, setDismissed] = useState<number | null>(null);
  const ref = useRef<HTMLTextAreaElement>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  // The message (or the part of one) the next message replies to.
  const [reply, setReply] = useState<ReplyDraft | null>(null);
  // The part of the task's text it's about, picked there.
  const about = usePassageDraft(id);
  const startReply = useCallback((c: Comment, quote?: string) => {
    setReply({ id: c.id, author: c.author?.name, quote: quote ? cleanQuote(quote) : undefined, excerpt: snippet(c.body) });
    ref.current?.focus();
  }, []);
  const { files, add, remove: removeFiles, clear: clearFiles } = usePendingFiles();
  const addFiles = (picked: File[]) => { if (!guest) add(picked); };
  const endRef = useRef<HTMLDivElement>(null);
  const lastTyping = useRef(0);
  const typing = () => {
    if (Date.now() - lastTyping.current < 3000) return;
    lastTyping.current = Date.now();
    api.tool("watch_task", { id, typing: true }).catch(() => {});
  };
  const dictation = useDictation((text) => { setComment(text); setCaret(text.length); typing(); });
  // Switching tasks drops the draft and dictation that belonged to the old one.
  const { cancel: cancelDictation } = dictation;
  useEffect(() => () => { cancelDictation(); setComment(""); setCaret(0); setReply(null); setEditing(null); clearFiles(); }, [id, cancelDictation, clearFiles]);
  useEffect(() => { if (active && (focus || !drawer)) ref.current?.focus(); }, [focus, id, drawer, active]);
  // Mounted only while the panel is open; active while it shows this chat.
  useChatInView(id, active);
  const count = q.data?.comments.length ?? 0;
  useEffect(() => {
    endRef.current?.scrollIntoView({ block: "end" });
  }, [count, id]);
  // A picture has no height until it loads: whoever was reading the end stays there.
  const keepAtEnd = (e: React.SyntheticEvent) => {
    const el = scrollRef.current;
    if (el && el.scrollHeight - el.scrollTop - el.clientHeight < (e.target as HTMLElement).clientHeight + 80) endRef.current?.scrollIntoView({ block: "end" });
  };
  const send = useMutation({
    // A quick answer stands alone: it drops the reply that was open (`drop`) instead of answering it.
    mutationFn: async (v: { body: string; at?: number; reply?: ReplyDraft | null; drop?: ReplyDraft | null; files?: PendingFile[]; about?: Passage | null }) =>
      api.tool("comment", { id, body: withFiles(v.body, await sendPending({ task: id }, v.files ?? [])), ...replyArgs(v.reply ?? null), passage: v.about?.text, before: v.about?.before }),
    onSuccess: (_, v) => { removeFiles(v.files ?? []); if (v.about) setPassageDraft(id, null); qc.invalidateQueries({ queryKey: ["attachments"] }); if (v.at === edits.current) setComment(""); const sent = v.reply ?? v.drop; if (sent) setReply((r) => (r === sent ? null : r)); lastTyping.current = 0; qc.invalidateQueries({ queryKey: ["task"] }); qc.invalidateQueries({ queryKey: ["tasks"] }); },
    onError: (e) => toast.error(e instanceof Error ? e.message : String(e)),
  });

  const people = members.data?.members.filter((m) => m.status !== "removed") ?? [];
  const memberNames = people.map((m) => m.name);
  const typed = guest ? null : mentionQuery(comment, caret);
  const mq = typed && typed.start !== dismissed ? typed : null;
  const suggestions = useMentionItems(mq?.query ?? null, people, id);
  const picked = step(pick, 0, suggestions.length);
  // edit writes the composer and puts the caret back where the change ends.
  const edit = (next: { text: string; caret: number }) => {
    setComment(next.text);
    setCaret(next.caret);
    setPick(0);
    requestAnimationFrame(() => {
      ref.current?.focus();
      ref.current?.setSelectionRange(next.caret, next.caret);
    });
  };
  const insertMention = (item: Item) => {
    if (mq) edit(replaceQuery(comment, mq.start, caret, mentionText(item)));
  };
  const t = q.data?.task;
  const comments = q.data?.comments ?? [];
  // An agent at work shows its live trail instead.
  const typers = (q.data?.here ?? []).filter((h) => h.typing && h.member.kind !== "agent");
  // Nothing to write into until the task has loaded, and never into the trash.
  const locked = !t || !!t.deleted_at;
  const sendable = (!!comment.trim() || files.length > 0) && !send.isPending;

  // On a phone the chat covers the text, so showing the passage closes it.
  const passageOf = (c: Comment) => <PassageQuote on={id} p={c.passage} onShow={drawer ? () => assistant.setOpen(false) : undefined} />;

  return (
    <ReplyContext.Provider value={locked ? null : startReply}>
    <MessageContext.Provider value={locked || guest ? null : { task: { id, title: t.title }, me, open: menu, setOpen: setMenu, editing, setEditing: (m) => { setEditing(m); if (!m) ref.current?.focus(); } }}>
      <div ref={scrollRef} className="relative min-h-0 flex-1 overflow-y-auto px-4 pt-4 pb-6" aria-live="polite" onLoadCapture={keepAtEnd}>
        {q.error && <ErrorText error={q.error} />}
        {q.data && comments.length === 0 && (
          <div className="mt-8 flex flex-col items-center gap-2 text-center text-sm text-muted-foreground">
            <MessageSquare className="size-5 opacity-60" />
            <p>No messages yet.</p>
            <p className="max-w-60 text-xs">{t?.assignee?.kind === "agent" ? `Ask ${t.assignee.name} anything about this task, or type @ to bring someone in.` : guest ? "Talk about this task here." : "Talk about this task here. Type @ to mention someone or an agent."}</p>
          </div>
        )}
        <section className="flex flex-col gap-3" aria-label="Comments">
          {comments.map((c, i) => (
            <ReplyTarget key={c.id} c={c}>
              <LongPress id={c.id}>
              <Bubble
                c={c} passage={passageOf(c)} mine={c.author?.id === meId} mentions={memberNames} locked={locked}
                // The agent's question, while the task waits on me: its answers are a tap away.
                answers={i === comments.length - 1 && t?.waiting_on?.id === meId && !send.isPending ? c.options : undefined}
                onAnswer={(a) => send.mutate({ body: a, drop: reply })}
              />
              </LongPress>
            </ReplyTarget>
          ))}
        </section>
        <SelectionReply scroller={scrollRef} comments={comments} />
        <LiveTrail task={id} />
        {typers.length > 0 && <p aria-live="polite" className="mt-3 animate-pulse text-xs text-muted-foreground">{names(typers)} {typers.length === 1 ? "is" : "are"} typing…</p>}
        <div ref={endRef} />
      </div>
      {!locked && (
        <form
          className={cn("relative mx-3 mt-1 flex flex-wrap items-end gap-2 rounded-2xl border border-border bg-card p-1.5 pl-3 shadow-sm focus-within:ring-2 focus-within:ring-input", drawer ? "mb-[calc(0.75rem+env(safe-area-inset-bottom))]" : "mb-3")}
          onSubmit={(e) => { e.preventDefault(); dictation.cancel(); if (sendable) send.mutate({ body: comment, at: edits.current, reply, files, about }); }}
          onDrop={(e) => { if (e.dataTransfer.files.length) { e.preventDefault(); addFiles(Array.from(e.dataTransfer.files)); } }}
          onDragOver={(e) => { if (e.dataTransfer.types.includes("Files")) e.preventDefault(); }}
        >
          {reply && <ReplyChip draft={reply} onCancel={() => { setReply(null); ref.current?.focus(); }} />}
          {about && <PassageChip p={about} onCancel={() => { setPassageDraft(id, null); ref.current?.focus(); }} />}
          <PendingFiles files={files} sending={send.isPending} onRemove={(f) => removeFiles([f])} />
          <MentionMenu items={suggestions} active={picked} onPick={insertMention} onHover={setPick} />
          <textarea
            rows={1}
            ref={ref}
            placeholder={t?.assignee?.kind === "agent" ? `Message ${t.assignee.name}…` : "Message…"}
            value={comment}
            role="combobox"
            aria-expanded={suggestions.length > 0}
            aria-controls={suggestions.length ? "mention-menu" : undefined}
            aria-activedescendant={suggestions.length ? `mention-${picked}` : undefined}
            onChange={(e) => {
              dictation.cancel();
              const at = e.target.selectionStart ?? 0;
              setComment(e.target.value);
              setCaret(at);
              setPick(0);
              // A dismissed menu stays closed while that same @ is being typed; a new @ reopens it.
              if (mentionQuery(e.target.value, at)?.start !== dismissed) setDismissed(null);
              typing();
            }}
            onPaste={(e) => { const pasted = pastedFiles(e.clipboardData); if (pasted.length) { e.preventDefault(); addFiles(pasted); } }}
            onSelect={(e) => setCaret(e.currentTarget.selectionStart ?? 0)}
            onKeyDown={(e) => {
              if (suggestions.length) {
                if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); setPick(step(picked, e.key === "ArrowDown" ? 1 : -1, suggestions.length)); return; }
                if ((e.key === "Enter" && !e.nativeEvent.isComposing) || e.key === "Tab") { e.preventDefault(); insertMention(suggestions[picked]); return; }
                if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); setDismissed(mq?.start ?? null); return; }
              }
              // Esc closes the @ menu first, then drops the reply.
              if (e.key === "Escape" && about) { e.preventDefault(); e.stopPropagation(); setPassageDraft(id, null); return; }
              if (e.key === "Escape" && reply) { e.preventDefault(); e.stopPropagation(); setReply(null); return; }
              if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); e.currentTarget.form?.requestSubmit(); }
              // ↑ in an empty composer edits the last thing I said.
              const mine = !guest && e.key === "ArrowUp" && !comment ? comments.filter((c) => c.author?.id === meId).at(-1) : undefined;
              if (mine) { e.preventDefault(); setEditing(mine.id); }
            }}
            aria-label="Comment"
            className="max-h-40 min-h-9 flex-1 resize-none bg-transparent py-1.5 text-base outline-none [field-sizing:content] placeholder:text-muted-foreground/70 sm:text-sm"
          />
          {!guest && <button type="button" onClick={() => { dictation.cancel(); setDismissed(null); edit(insertAt(comment, ref.current?.selectionStart ?? caret)); }} aria-label="Mention a person, agent or task" title="Mention a person, agent or task" className="flex size-9 shrink-0 items-center justify-center rounded-full text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none">
            <AtSign className="size-[18px]" />
          </button>}
          {!guest && <FilePicker label="Attach files" onPick={(fs) => { addFiles(fs); ref.current?.focus(); }}><Paperclip className="size-[18px]" /></FilePicker>}
          {dictation.supported && <MicButton listening={dictation.listening} onToggle={() => dictation.toggle(comment)} wave={dictation} />}
          <button disabled={!sendable} aria-label="Send comment" className="flex size-9 shrink-0 items-center justify-center rounded-full bg-primary text-primary-foreground disabled:bg-foreground/10 disabled:text-muted-foreground/70">
            <ArrowUp className="size-4" />
          </button>
        </form>
      )}
    </MessageContext.Provider>
    </ReplyContext.Provider>
  );
}

// Bubble is one person's message; an agent's is an AgentMessage.
function Bubble({ c, passage, mine, mentions, locked, answers, onAnswer }: { c: Comment; passage: React.ReactNode; mine: boolean; mentions: string[]; locked: boolean; answers?: string[]; onAnswer: (a: string) => void }) {
  const actions = useContext(MessageContext);
  if (c.author?.kind === "agent") return <AgentMessage c={c} passage={passage} mentions={mentions} locked={locked} answers={answers} onAnswer={onAnswer} />;
  return (
    <div className={cn("flex gap-2.5", mine && "flex-row-reverse")}>
      {!mine && <Avatar m={c.author} className="mt-0.5" />}
      <div className="flex min-w-0 max-w-[88%] flex-col gap-1.5">
        <div className={cn("min-w-0 rounded-2xl px-3 py-2 text-[15px] sm:text-sm", mine ? "rounded-tr-md bg-accent" : "rounded-tl-md bg-card")}>
          {!mine && <div className="mb-0.5 text-xs text-muted-foreground"><Who m={c.author} by={c.on_behalf_of} /> · {ago(c.created_at)}<Edited c={c} /></div>}
          {!c.activity?.length && c.lookups?.length ? <LookedUp lookups={c.lookups} /> : null}
          {passage}
          <QuotedReply r={c.reply_to} />
          {actions?.editing === c.id ? <EditMessage c={c} onDone={() => actions.setEditing(null)} /> : <Markdown text={c.body} mentions={mentions} openImages />}
          <Blocks blocks={c.blocks} />
          <Reactions c={c} disabled={locked} />
          {mine && <div className="mt-0.5 text-right text-[11px] text-muted-foreground/70">{ago(c.created_at)}<Edited c={c} /></div>}
        </div>
        <Answers answers={answers} onAnswer={onAnswer} />
      </div>
    </div>
  );
}

// AgentMessage is an agent's message laid out like a thread post, not a bubble: name, time and its
// steps (folded to one line) on top, then the answer, its blocks and its sources.
function AgentMessage({ c, passage, mentions, locked, answers, onAnswer }: { c: Comment; passage: React.ReactNode; mentions: string[]; locked: boolean; answers?: string[]; onAnswer: (a: string) => void }) {
  const [open, setOpen] = useState(false);
  const steps = c.activity ?? [];
  const s = steps.length ? summary(steps) : null;
  const cited = sources(c.body);
  const Icon = c.lookups?.length ? Search : Sparkles;
  return (
    <div className="flex gap-3">
      {c.author && <Avatar m={c.author} className={agentAvatar} />}
      <div className="flex min-w-0 flex-1 flex-col gap-1.5 text-[15px] sm:text-sm">
        <div className="flex flex-wrap items-baseline gap-x-1.5 text-xs text-muted-foreground">
          <span className="text-sm font-semibold text-foreground">{c.author?.name ?? "Agent"}</span>
          {c.on_behalf_of && <span>for {c.on_behalf_of.name}</span>}
          <span>{ago(c.created_at)}<Edited c={c} /></span>
          {s && <>
            <span aria-hidden>·</span>
            <button type="button" aria-expanded={open} onClick={() => setOpen((o) => !o)} className="inline-flex items-center gap-0.5 hover:text-foreground">
              {s.label}{s.failed > 0 && ` · ${s.failed} failed`}<ChevronDown className={cn("size-3 transition-transform", open && "rotate-180")} />
            </button>
          </>}
        </div>
        {s && (open
          ? <Trace><Rows steps={steps} /></Trace>
          : <div className="flex items-center gap-1.5 text-[13px] text-muted-foreground"><Icon className="size-3.5" />{s.headline}{!s.failed && <Check className="size-3" />}</div>)}
        {!s && c.lookups?.length ? <LookedUp lookups={c.lookups} /> : null}
        <div>
          {passage}
          <QuotedReply r={c.reply_to} />
          <Markdown text={c.body} mentions={mentions} openImages />
        </div>
        <Blocks blocks={c.blocks} />
        {cited.length > 0 && (
          <div className="-mr-4 flex items-center gap-1.5 overflow-x-auto pr-4 text-xs text-muted-foreground [scrollbar-width:none]">
            <span className="shrink-0">Sources</span>
            {cited.map((s) => (
              <a key={s.host} href={s.url} target="_blank" rel="noreferrer noopener" className="flex shrink-0 items-center gap-1 rounded-full border border-border px-2.5 py-1 hover:bg-muted hover:text-foreground">
                <Globe className="size-3 shrink-0" />{s.host}
              </a>
            ))}
          </div>
        )}
        <Reactions c={c} disabled={locked} />
        <Answers answers={answers} onAnswer={onAnswer} />
      </div>
    </div>
  );
}

function Answers({ answers, onAnswer }: { answers?: string[]; onAnswer: (a: string) => void }) {
  if (!answers?.length) return null;
  return (
    <div className="flex flex-wrap gap-1.5" role="group" aria-label="Quick answers">
      {answers.map((a) => (
        <button key={a} type="button" onClick={() => onAnswer(a)} className="rounded-full border border-border bg-card px-3 py-1 text-sm hover:bg-[linear-gradient(var(--accent),var(--accent))]">
          {a}
        </button>
      ))}
    </div>
  );
}

// ChatPreview sits at the bottom of a task: the latest message and a way into the chat.
// While the workspace's agent works on the task, it shows its latest step instead.
export function ChatPreview({ task, comments, agent, typing, onOpen }: { task?: string; comments: Comment[]; agent?: MemberRef; typing?: string; onOpen: () => void }) {
  const last = comments.at(-1);
  typing = useAgentLine(task) ?? typing;
  return (
    <button
      type="button"
      onClick={onOpen}
      aria-label={`Open chat${comments.length ? `, ${comments.length} messages` : ""}`}
      className="sticky bottom-[calc(0.75rem+env(safe-area-inset-bottom))] z-10 mt-auto flex w-full items-center gap-2.5 rounded-2xl border border-border bg-card p-1.5 pl-3 text-left shadow-lg transition-colors hover:bg-[linear-gradient(var(--accent),var(--accent))] md:bottom-4"
    >
      <MessageSquare className="size-4 shrink-0 text-muted-foreground" />
      <span className="min-w-0 flex-1 py-1.5 text-sm">
        {typing ? (
          <span className="animate-pulse text-muted-foreground">{typing}</span>
        ) : last ? (
          <span className="flex min-w-0 gap-1"><span className="shrink-0 font-medium">{last.author?.name ?? "Someone"}:</span><span className="truncate text-foreground/70">{snippet(last.body)}</span></span>
        ) : (
          <span className="text-muted-foreground/70">{agent ? `Message ${agent.name}…` : "Message…"}</span>
        )}
      </span>
      {comments.length > 0 && <span className="shrink-0 rounded-full bg-accent px-2 py-0.5 text-xs tabular-nums text-muted-foreground">{comments.length}</span>}
      <span className="flex size-9 shrink-0 items-center justify-center rounded-full bg-primary text-primary-foreground"><ArrowUp className="size-4" /></span>
    </button>
  );
}

const quickReactions = ["👍", "✅", "👀", "🎉", "❤️", "🙏", "😄", "🚀"];

// LookedUp shows what the agent checked in connected services before answering: the services at a
// glance, each call when opened.
function LookedUp({ lookups }: { lookups: Lookup[] }) {
  const sources = [...new Set(lookups.map((l) => l.source))];
  return (
    <details className="group mb-1 text-xs text-muted-foreground">
      <summary className="flex cursor-pointer list-none items-center gap-1 hover:text-foreground [&::-webkit-details-marker]:hidden">
        <Search className="size-3" />Looked up {sources.join(", ")}
        <ChevronDown className="size-3 transition-transform group-open:rotate-180" />
      </summary>
      <ul className="mt-1 flex flex-col gap-0.5 border-l border-border pl-2">
        {lookups.map((l, i) => (
          <li key={i} className={cn("truncate", l.failed && "line-through opacity-70")} title={l.failed ? "This lookup failed" : undefined}>
            <span className="text-foreground/70">{l.source}</span> · {l.query ? `“${l.query}”` : l.tool}
          </li>
        ))}
      </ul>
    </details>
  );
}

// Reactions are the light way to answer in a thread: ✅ "done", 👀 "looking", 👍 "agreed". Agents use them too.
function Reactions({ c, disabled }: { c: Comment; disabled: boolean }) {
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const react = useMutation({
    mutationFn: (emoji: string) => api.tool("react", { comment: c.id, emoji }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["task"] }),
    onError: (e) => toast.error(e instanceof Error ? e.message : String(e)),
  });
  const reactions = c.reactions ?? [];
  if (disabled && !reactions.length) return null;
  return (
    <div className="mt-1.5 flex flex-wrap items-center gap-1">
      {reactions.map((r) => (
        <button
          key={r.emoji}
          type="button"
          disabled={disabled || react.isPending}
          title={r.by.join(", ")}
          aria-pressed={!!r.mine}
          aria-label={`${r.emoji} ${r.count}, ${r.mine ? "remove yours" : "react"}`}
          onClick={() => react.mutate(r.emoji)}
          className={cn("flex h-6 items-center gap-1 rounded-full border px-1.5 text-xs tabular-nums transition-colors", r.mine ? "border-ring bg-accent text-foreground" : "border-border text-muted-foreground hover:bg-muted")}
        >
          <span className="text-sm leading-none">{r.emoji}</span>{r.count}
        </button>
      ))}
      {!disabled && (
        <Popover open={open} onOpenChange={setOpen}>
          <PopoverTrigger asChild>
            <button type="button" aria-label="Add reaction" className="flex size-6 items-center justify-center rounded-full text-muted-foreground/70 transition-colors hover:bg-muted hover:text-foreground">
              <SmilePlus className="size-3.5" />
            </button>
          </PopoverTrigger>
          <PopoverContent align="start" className="flex w-auto gap-0.5 rounded-full p-1">
            {quickReactions.map((e) => (
              <button key={e} type="button" disabled={react.isPending} aria-label={`React ${e}`} onClick={() => { setOpen(false); react.mutate(e); }} className="flex size-8 items-center justify-center rounded-full text-lg transition-transform hover:scale-110 hover:bg-muted">
                {e}
              </button>
            ))}
          </PopoverContent>
        </Popover>
      )}
      {!disabled && <ReplyAction c={c} />}
      {!disabled && <MessageMenu c={c} />}
    </div>
  );
}
