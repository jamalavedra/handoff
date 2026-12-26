import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowUp, Trash2 } from "lucide-react";
import { ago, api, type Member, type MemberRef } from "../lib";
import type { Passage } from "../passage";
import { useMe } from "../main";
import { Avatar, ErrorText } from "./app";
import { Markdown } from "./markdown";
import { MentionMenu, useMentionItems } from "./mention-menu";
import { PassageChip, PassageQuote } from "./passage";
import { ConfirmDialog } from "./settings";
import { mentionQuery } from "../quickadd";
import { mentionText, replaceQuery, step } from "../mention";

export type NoteComment = { id: string; author: MemberRef; body: string; passage?: Passage; created_at: string };

// NoteComments is the conversation under a note, each comment about all of it or about a passage.
export function NoteComments({ note, comments, about, setAbout, locked }: { note: string; comments: NoteComment[]; about: Passage | null; setAbout: (p: Passage | null) => void; locked: boolean }) {
  const qc = useQueryClient();
  const me = useMe().data?.member;
  const members = useQuery({ queryKey: ["members"], queryFn: () => api.tool<{ members: Member[] }>("list_members") });
  // Agents work in tasks' chats; a note's comments are between people.
  const people = members.data?.members.filter((m) => m.kind === "human") ?? [];
  const [body, setBody] = useState("");
  const [caret, setCaret] = useState(0);
  const [pick, setPick] = useState(0);
  const [deleting, setDeleting] = useState<string | null>(null);
  const ref = useRef<HTMLTextAreaElement>(null);
  useEffect(() => { if (about) ref.current?.focus(); }, [about]);
  const changed = () => { qc.invalidateQueries({ queryKey: ["note", note] }); };
  const send = useMutation({
    mutationFn: () => api.tool("comment_note", { note, body, passage: about?.text, before: about?.before }),
    onSuccess: () => { setBody(""); setAbout(null); changed(); },
  });
  const mq = mentionQuery(body, caret);
  const items = useMentionItems(mq?.query ?? null, people);
  const active = step(pick, 0, items.length);
  const insert = (i: number) => {
    if (!mq) return;
    const next = replaceQuery(body, mq.start, caret, mentionText(items[i]));
    setBody(next.text);
    setCaret(next.caret);
    setPick(0);
    requestAnimationFrame(() => { ref.current?.focus(); ref.current?.setSelectionRange(next.caret, next.caret); });
  };
  if (locked && !comments.length) return null;
  return (
    <section aria-label="Comments" className="mb-10 border-t border-border pt-5">
      <h2 className="mb-3 text-[13px] font-medium text-muted-foreground">Comments</h2>
      <div className="flex flex-col gap-4">
        {comments.map((c) => (
          <div key={c.id} className="group flex gap-2.5 text-[15px] sm:text-sm">
            <Avatar m={c.author} className="mt-0.5" />
            <div className="min-w-0 flex-1">
              <div className="flex min-h-6 items-center gap-1.5 text-xs text-muted-foreground">
                <span className="font-medium text-foreground">{c.author.name}</span>{ago(c.created_at)}
                {!locked && (c.author.id === me?.id || me?.role === "admin") && (
                  <button type="button" aria-label="Delete comment" title="Delete comment" onClick={() => setDeleting(c.id)} className="ml-auto flex size-6 items-center justify-center rounded-full opacity-0 transition hover:bg-muted hover:text-red-600 focus-visible:opacity-100 group-hover:opacity-100 pointer-coarse:opacity-100">
                    <Trash2 className="size-3.5" />
                  </button>
                )}
              </div>
              <PassageQuote on={note} p={c.passage} />
              <Markdown text={c.body} mentions={people.map((m) => m.name)} />
            </div>
          </div>
        ))}
      </div>
      {!locked && (
        <form className="relative mt-4 flex flex-wrap items-end gap-2 rounded-2xl border border-border bg-card p-1.5 pl-3 focus-within:ring-2 focus-within:ring-input" onSubmit={(e) => { e.preventDefault(); if (body.trim() && !send.isPending) send.mutate(); }}>
          {about && <PassageChip p={about} onCancel={() => { setAbout(null); ref.current?.focus(); }} />}
          <MentionMenu items={items} active={active} onPick={(i) => insert(items.indexOf(i))} onHover={setPick} />
          <textarea
            ref={ref}
            rows={1}
            aria-label="Comment on this note"
            placeholder={comments.length ? "Comment…" : "Comment, or select part of the note to comment on it…"}
            value={body}
            onChange={(e) => { setBody(e.target.value); setCaret(e.target.selectionStart ?? 0); setPick(0); }}
            onSelect={(e) => setCaret(e.currentTarget.selectionStart ?? 0)}
            onKeyDown={(e) => {
              if (items.length) {
                if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); setPick(step(active, e.key === "ArrowDown" ? 1 : -1, items.length)); return; }
                if ((e.key === "Enter" && !e.nativeEvent.isComposing) || e.key === "Tab") { e.preventDefault(); insert(active); return; }
              }
              if (e.key === "Escape" && about) { e.preventDefault(); setAbout(null); return; }
              if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); e.currentTarget.form?.requestSubmit(); }
            }}
            className="max-h-40 min-h-9 flex-1 resize-none bg-transparent py-1.5 text-base outline-none [field-sizing:content] placeholder:text-muted-foreground/70 sm:text-sm"
          />
          <button disabled={!body.trim() || send.isPending} aria-label="Send comment" className="flex size-9 shrink-0 items-center justify-center rounded-full bg-primary text-primary-foreground disabled:bg-foreground/10 disabled:text-muted-foreground/70">
            <ArrowUp className="size-4" />
          </button>
        </form>
      )}
      <ErrorText error={send.error} />
      <ConfirmDialog open={!!deleting} onOpenChange={(o) => { if (!o) setDeleting(null); }} title="Delete this comment?" description="It can't be brought back." confirmLabel="Delete" pendingLabel="Deleting…"
        onConfirm={async () => { await api.tool("delete_note_comment", { comment: deleting }); changed(); }} />
    </section>
  );
}
