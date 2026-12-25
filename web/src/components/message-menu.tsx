import { createContext, useContext, useRef, useState, type PointerEvent, type ReactNode } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Bot, Copy, MoreHorizontal, Pencil, Reply, Trash2 } from "lucide-react";
import { ago, api, type Comment } from "../lib";
import { copyForAgent, copyText } from "./feedback";
import { ErrorText } from "./app";
import { ReplyContext } from "./reply";
import { ConfirmDialog } from "./settings";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";

// What can be done with one message in a task's chat: copy, reply, edit, delete. TaskChat provides
// the context; outside a chat (or in the trash) there is no menu.
export type MessageActions = {
  task: { id: string; title: string };
  me?: { id: string; role: string };
  open: string | null; // the message whose menu is open
  setOpen: (id: string | null) => void;
  editing: string | null;
  setEditing: (id: string | null) => void;
};
export const MessageContext = createContext<MessageActions | null>(null);

// LongPress opens a message's menu when it's held on a touch screen, where nothing hovers.
export function LongPress({ id, children }: { id: string; children: ReactNode }) {
  const actions = useContext(MessageContext);
  const hold = useRef<{ timer: number; x: number; y: number } | null>(null);
  const cancel = () => { clearTimeout(hold.current?.timer); hold.current = null; };
  if (!actions || actions.editing === id) return children;
  const start = (e: PointerEvent) => {
    cancel();
    // A dialog opened from the message isn't the message.
    if (!e.currentTarget.contains(e.target as Node)) return;
    if (e.pointerType !== "touch" || (e.target as Element).closest("a, button, summary, input, textarea")) return;
    hold.current = { timer: window.setTimeout(() => actions.setOpen(id), 500), x: e.clientX, y: e.clientY };
  };
  const move = (e: PointerEvent) => {
    if (hold.current && Math.hypot(e.clientX - hold.current.x, e.clientY - hold.current.y) > 10) cancel();
  };
  return (
    // Holding would otherwise select the text; Copy text is in the menu.
    <div onPointerDown={start} onPointerMove={move} onPointerUp={cancel} onPointerCancel={cancel} className="pointer-coarse:select-none [-webkit-touch-callout:none]">
      {children}
    </div>
  );
}

// MessageMenu sits with a message's reactions: shown on hover, always on touch screens.
export function MessageMenu({ c }: { c: Comment }) {
  const actions = useContext(MessageContext);
  const reply = useContext(ReplyContext);
  const qc = useQueryClient();
  const [deleting, setDeleting] = useState(false);
  // What was picked runs once the menu has closed: open, it would pull the focus back to itself from
  // the field or dialog the action opens.
  const next = useRef<(() => void) | null>(null);
  if (!actions) return null;
  const { task, me } = actions;
  const mine = c.author?.id === me?.id;
  const pick = (f: () => void) => () => { next.current = f; };
  return (
    <>
      <DropdownMenu open={actions.open === c.id} onOpenChange={(o) => actions.setOpen(o ? c.id : null)}>
        <DropdownMenuTrigger asChild>
          <button
            type="button"
            aria-label="Message actions"
            title="Message actions"
            className="flex size-6 items-center justify-center rounded-full text-muted-foreground/70 opacity-0 transition hover:bg-muted hover:text-foreground focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none group-hover/msg:opacity-100 data-[state=open]:opacity-100 pointer-coarse:opacity-100"
          >
            <MoreHorizontal className="size-3.5" />
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start" onCloseAutoFocus={(e) => { if (!next.current) return; e.preventDefault(); next.current(); next.current = null; }}>
          {reply && <DropdownMenuItem onSelect={pick(() => reply(c))}><Reply />Reply</DropdownMenuItem>}
          <DropdownMenuItem onSelect={() => copyText(c.body, "Message copied")}><Copy />Copy text</DropdownMenuItem>
          <DropdownMenuItem onSelect={() => copyForAgent({ kind: "task", ...task, message: { id: c.id, author: c.author?.name, body: c.body } })}><Bot />Copy for agent</DropdownMenuItem>
          {(mine || me?.role === "admin") && <DropdownMenuSeparator />}
          {mine && <DropdownMenuItem onSelect={pick(() => actions.setEditing(c.id))}><Pencil />Edit</DropdownMenuItem>}
          {(mine || me?.role === "admin") && <DropdownMenuItem onSelect={pick(() => setDeleting(true))} className="text-red-600 [&>svg:first-child]:text-red-600"><Trash2 />Delete…</DropdownMenuItem>}
        </DropdownMenuContent>
      </DropdownMenu>
      <ConfirmDialog
        open={deleting}
        onOpenChange={setDeleting}
        title="Delete this message?"
        description="It disappears from the chat for everyone and can't be brought back. Replies to it show “Message deleted”."
        confirmLabel="Delete"
        pendingLabel="Deleting…"
        onConfirm={() => api.tool("delete_comment", { comment: c.id }).then(() => qc.invalidateQueries())}
      />
    </>
  );
}

// EditMessage is a message's text while its author changes it: Enter saves, Esc puts it back.
export function EditMessage({ c, onDone }: { c: Comment; onDone: () => void }) {
  const qc = useQueryClient();
  const [text, setText] = useState(c.body);
  const save = useMutation({
    mutationFn: () => api.tool("edit_comment", { comment: c.id, body: text }),
    onSuccess: () => { qc.invalidateQueries(); onDone(); },
  });
  const submit = () => {
    if (save.isPending || !text.trim()) return;
    if (text.trim() === c.body) onDone();
    else save.mutate();
  };
  return (
    <form className="flex min-w-56 flex-col gap-1.5" onSubmit={(e) => { e.preventDefault(); submit(); }}>
      <textarea
        autoFocus
        rows={1}
        value={text}
        aria-label="Edit message"
        onFocus={(e) => e.currentTarget.setSelectionRange(text.length, text.length)}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); onDone(); }
          if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); submit(); }
        }}
        className="max-h-60 w-full resize-none rounded-lg bg-background px-2 py-1.5 text-base ring-1 ring-border outline-none [field-sizing:content] focus:ring-2 focus:ring-input sm:text-sm"
      />
      <ErrorText error={save.error} />
      <div className="flex justify-end gap-1">
        <Button type="button" size="xs" variant="ghost" onClick={onDone}>Cancel</Button>
        <Button type="submit" size="xs" disabled={!text.trim() || save.isPending}>Save</Button>
      </div>
    </form>
  );
}

// Edited marks a message its author changed.
export function Edited({ c }: { c: Comment }) {
  if (!c.edited_at) return null;
  return <span title={`Edited ${ago(c.edited_at)}`}> · Edited</span>;
}
