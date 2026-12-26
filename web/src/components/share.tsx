import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link2, UserMinus, Users } from "lucide-react";
import { toast } from "sonner";
import { api, type MemberRef } from "../lib";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Avatar, Badge, ErrorText } from "./app";

export type Guest = { member: MemberRef; email: string; status: string; task_id: string; task_title: string; shared_by?: MemberRef; shared_at: string };
type Guests = { guests: Guest[] };

// useGuests is who a task is shared with, or every guest for an admin.
export const useGuests = (task?: string) => useQuery({ queryKey: ["guests", task ?? ""], queryFn: () => api.tool<Guests>("list_guests", { task }) });

export function useUnshare() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (g: Guest) => api.tool("unshare_task", { task: g.task_id, member: g.member.id }),
    onSuccess: (_r, g) => { qc.invalidateQueries(); toast(`${g.email} can't open this task any more`); },
    onError: (e) => toast.error(e.message),
  });
}

// SharedWith says on the task that people from outside read it, and opens the sharing dialog.
export function SharedWith({ task, onOpen }: { task: string; onOpen: () => void }) {
  const guests = useGuests(task).data?.guests ?? [];
  if (!guests.length) return null;
  return (
    <button type="button" onClick={onOpen} className="inline-flex h-7 max-w-full shrink-0 items-center gap-1.5 rounded-full bg-blue-50 px-2.5 text-[13px] font-medium text-blue-700 outline-none hover:brightness-95 focus-visible:ring-2 focus-visible:ring-foreground/40">
      <Users className="size-3 shrink-0" />
      <span className="truncate">Shared with {guests.length === 1 ? guests[0].email : `${guests.length} guests`}</span>
    </button>
  );
}

// ShareDialog invites people from outside to one task, and takes it back.
export function ShareDialog({ task, open, onClose, onCopy }: { task: string; open: boolean; onClose: () => void; onCopy: () => void }) {
  const qc = useQueryClient();
  const q = useGuests(task);
  const unshare = useUnshare();
  const [email, setEmail] = useState("");
  const share = useMutation({
    mutationFn: async (to: string) => {
      await api.tool("share_task", { task, email: to });
      // The ordinary sign-in link, landing on the task. They can always ask for another at the link.
      return api.post<{ dev_link?: string }>("/api/login", { email: to, next: `/tasks/${task}` }).catch(() => null);
    },
    onSuccess: (r, to) => {
      setEmail("");
      qc.invalidateQueries();
      if (r) toast(`Shared with ${to}`, { description: r.dev_link ? `Dev mode sign-in link: ${r.dev_link}` : "They got an email with a link to sign in." });
      else toast.warning(`Shared with ${to}, but the email didn't go out`, { description: "Send them the link instead." });
    },
  });
  const guests = q.data?.guests ?? [];
  return (
    <Dialog open={open} onOpenChange={(o) => { if (!o) { share.reset(); onClose(); } }}>
      <DialogContent className="max-h-[80dvh] overflow-y-auto rounded-2xl sm:max-w-md">
        <DialogTitle>Share this task</DialogTitle>
        <DialogDescription>Guests see this task's text, todos and chat, with the files shown there, and can write in the chat. They see nothing else in the workspace.</DialogDescription>
        <form className="flex gap-2" onSubmit={(e) => { e.preventDefault(); share.mutate(email.trim()); }}>
          <Input required type="email" autoFocus placeholder="name@example.com" aria-label="Guest's email" value={email} onChange={(e) => setEmail(e.target.value)} />
          <Button type="submit" disabled={share.isPending}>{share.isPending ? "Sharing…" : "Share"}</Button>
        </form>
        <ErrorText error={share.error || q.error} />
        {guests.length > 0 && (
          <ul aria-label="Guests" className="flex flex-col">
            {guests.map((g) => (
              <li key={g.member.id} className="flex min-h-11 items-center gap-2.5 border-b border-border text-sm last:border-0">
                <Avatar m={g.member} />
                <span className="min-w-0 flex-1 truncate">{g.email}</span>
                {g.status === "invited" && <Badge>invited</Badge>}
                <Button type="button" variant="ghost" size="icon-sm" aria-label={`Stop sharing with ${g.email}`} title="Stop sharing" disabled={unshare.isPending} onClick={() => unshare.mutate(g)}><UserMinus className="size-4" /></Button>
              </li>
            ))}
          </ul>
        )}
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-3">
          <p className="min-w-0 flex-1 text-xs text-muted-foreground">The link only opens for people you shared the task with, after they sign in.</p>
          <Button type="button" variant="outline" size="sm" onClick={onCopy}><Link2 className="size-4" />Copy link</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
