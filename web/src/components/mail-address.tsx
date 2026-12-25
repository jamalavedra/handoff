import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { MailPlus, PowerOff, RefreshCw } from "lucide-react";
import { toast } from "sonner";
import { api } from "../lib";
import { Card, ErrorText } from "./app";
import { ConfirmButton, CopyField, SettingsSection } from "./settings";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";

type Mail = { enabled: boolean; address?: string; trusted: string[]; project_id?: string };

// MailAddress is the reader's own secret address: mail forwarded to it becomes a task of theirs.
export function MailAddress() {
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["mail_address"], queryFn: () => api.tool<Mail>("get_mail_address"), refetchInterval: false });
  const [draft, setDraft] = useState<string | null>(null);
  const set = useMutation({
    mutationFn: (v: { action: string; trusted?: string[] }) => api.tool<Mail>("set_mail_address", v),
    onSuccess: (r, v) => {
      qc.setQueryData(["mail_address"], r);
      qc.invalidateQueries({ queryKey: ["projects"] });
      if (v.action === "trust") { setDraft(null); toast("Trusted senders saved"); }
    },
  });
  const m = q.data;
  if (!m?.enabled) return <ErrorText error={q.error} />;
  return (
    <SettingsSection title="Forward mail to Handoff" description="Forward a mail to your own secret address and it becomes a task only you see, with its text and attachments.">
      <Card className="flex flex-col gap-3 p-4">
        {!m.address ? (
          <Button size="sm" className="self-start" disabled={set.isPending} onClick={() => set.mutate({ action: "on" })}><MailPlus />Get my address</Button>
        ) : (
          <>
            <CopyField text={m.address} label="Copy your address" />
            <p className="text-xs text-muted-foreground">Only mail from your own email, or from senders you trust, is accepted. {m.project_id && <Link to="/projects/$id" params={{ id: m.project_id }} className="underline underline-offset-2 hover:text-foreground">See your forwarded mail</Link>}</p>
            <form className="flex flex-col gap-2" onSubmit={(e) => { e.preventDefault(); set.mutate({ action: "trust", trusted: (draft ?? "").split(/[\s,;]+/).filter(Boolean) }); }}>
              <label htmlFor="mail-trusted" className="text-sm font-medium">Trusted senders</label>
              <Textarea id="mail-trusted" rows={2} placeholder="ana@example.com, @example.com" value={draft ?? m.trusted.join("\n")} onChange={(e) => setDraft(e.target.value)} />
              {draft !== null && <Button type="submit" size="sm" className="self-start" disabled={set.isPending}>Save</Button>}
            </form>
            <div className="flex flex-wrap gap-1.5">
              <ConfirmButton icon={RefreshCw} label="Replace address" title="Replace your address?" pendingLabel="Replacing…" description="You get a new one, and mail to the old one stops arriving." onConfirm={() => set.mutateAsync({ action: "replace" })} />
              <ConfirmButton icon={PowerOff} label="Turn off" title="Turn off your address?" pendingLabel="Turning off…" description="Mail to it stops arriving. The tasks you have stay." onConfirm={() => set.mutateAsync({ action: "off" })} />
            </div>
          </>
        )}
        <ErrorText error={set.error} />
      </Card>
    </SettingsSection>
  );
}
