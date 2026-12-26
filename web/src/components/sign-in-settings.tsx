import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { toast } from "sonner";
import { ago, api } from "../lib";
import { Card, ErrorText } from "./app";
import { ConfirmButton, CopyField, StatusDot, Toggle } from "./settings";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { NativeSelect } from "@/components/ui/native-select";

type Domain = { domain: string; verified: boolean; joining: "open" | "ask" | "closed"; record_name?: string; record_value?: string };
type SignIn = {
  domains: Domain[]; issuer?: string; client_id?: string; redirect_url: string; worked: boolean; required: boolean;
  requests: { id: string; email: string; name?: string; at: string }[];
};

const heading = "mb-2 text-sm font-medium text-muted-foreground";

// SignInSettings is how people get into the workspace besides an invite: who asks to join, the email
// domains the company proved it owns, and its own sign-in.
export function SignInSettings() {
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["sign-in"], queryFn: () => api.tool<SignIn>("get_sign_in") });
  const call = useMutation({
    mutationFn: ({ tool, input }: { tool: string; input: Record<string, unknown> }) => api.tool<SignIn>(tool, input),
    onSuccess: (r) => { qc.setQueryData(["sign-in"], r); qc.invalidateQueries({ queryKey: ["members"] }); qc.invalidateQueries({ queryKey: ["me"] }); },
  });
  const run = (tool: string, input: Record<string, unknown>) => call.mutateAsync({ tool, input });
  const s = q.data;
  const [domain, setDomain] = useState("");
  if (!s) return <ErrorText error={q.error} />;
  const shown = (tool: string) => (call.variables?.tool === tool ? call.error : null);
  const go = (tool: string, input: Record<string, unknown>, done?: () => void) => { run(tool, input).then(done, () => {}); };
  return (
    <>
      {s.requests.length > 0 && (
        <>
          <h2 className={heading}>Asking to join</h2>
          <Card className="mb-8">
            {s.requests.map((r) => (
              <div key={r.id} className="flex flex-wrap items-center gap-3 border-b border-border px-4 py-2.5 text-sm last:border-0">
                <div className="min-w-40 flex-1"><div className="font-medium">{r.name || r.email}</div><div className="text-xs text-muted-foreground">{r.name ? `${r.email} · ` : ""}{ago(r.at)}</div></div>
                <Button size="sm" variant="ghost" disabled={call.isPending} onClick={() => go("decide_join_request", { id: r.id, approve: false })} aria-label={`Decline ${r.email}`}>Decline</Button>
                <Button size="sm" disabled={call.isPending} onClick={() => go("decide_join_request", { id: r.id, approve: true }, () => toast(`${r.email} can sign in now`))} aria-label={`Let ${r.email} in`}>Let in</Button>
              </div>
            ))}
            <div className="px-4"><ErrorText error={shown("decide_join_request")} /></div>
          </Card>
        </>
      )}

      <h2 className={heading}>Email domains</h2>
      <Card className="mb-8">
        {s.domains.map((d) => (
          <div key={d.domain} className="border-b border-border px-4 py-3 text-sm">
            <div className="flex flex-wrap items-center gap-3">
              <div className="min-w-40 flex-1"><div className="font-medium">{d.domain}</div><StatusDot tone={d.verified ? "on" : "warn"}>{d.verified ? "Verified" : "Not verified yet"}</StatusDot></div>
              <NativeSelect value={d.joining} disabled={call.isPending} onChange={(e) => go("set_domain", { domain: d.domain, joining: e.target.value })} aria-label={`Who can join with ${d.domain}`}>
                <option value="open">Anyone can join</option>
                <option value="ask">Ask an admin</option>
                <option value="closed">Invite only</option>
              </NativeSelect>
              <ConfirmButton icon={Trash2} label="Remove" title={`Remove ${d.domain}?`} pendingLabel="Removing…" description="People with this email domain can't join on their own any more. Members stay." onConfirm={() => run("set_domain", { domain: d.domain, remove: true })} />
            </div>
            {!d.verified && (
              <div className="mt-3 flex flex-col gap-2 rounded-lg bg-muted p-3">
                <p className="text-foreground/70">To show that {d.domain} is yours, add this TXT record where you manage its DNS. Until it's found, nobody can join with it.</p>
                <CopyField text={d.record_name ?? ""} label="Copy the record's name" />
                <CopyField text={d.record_value ?? ""} label="Copy the record's value" />
                <Button className="self-start" size="sm" variant="secondary" disabled={call.isPending} onClick={() => go("verify_domain", { domain: d.domain }, () => toast(`${d.domain} is verified`))}>Check the record</Button>
                {call.variables?.input.domain === d.domain && <ErrorText error={shown("verify_domain")} />}
              </div>
            )}
          </div>
        ))}
        <form className="flex flex-col gap-2 p-3 sm:flex-row" onSubmit={(e) => { e.preventDefault(); go("set_domain", { domain }, () => setDomain("")); }}>
          <Input required placeholder="acme.com" aria-label="Email domain" value={domain} onChange={(e) => setDomain(e.target.value)} />
          <Button type="submit" variant="outline" disabled={call.isPending}>Add domain</Button>
        </form>
        <div className="px-4"><ErrorText error={shown("set_domain")} /></div>
      </Card>

      <h2 className={heading}>Company sign-in</h2>
      <Card className="mb-8 p-4 text-sm">
        <p className="mb-4 max-w-xl text-foreground/70">Let people sign in with your company's own accounts, through any OpenID Connect provider. It works for addresses on your verified domains.</p>
        <Provider s={s} busy={call.isPending} onSave={(v) => run("set_company_sign_in", v)} />
        <ErrorText error={shown("set_company_sign_in")} />
        {s.issuer && (
          <div className="mt-6 max-w-md border-t border-border pt-4">
            {!s.worked && <p className="mb-2 text-foreground/70">Try it before you rely on it: <a className="underline underline-offset-2" href="/auth/company?next=/settings">sign in with it now</a>. You come back here.</p>}
            <Toggle label="Require company sign-in" checked={s.required} disabled={call.isPending || (!s.required && !s.worked)} onChange={() => go("require_company_sign_in", { required: !s.required })}
              hint="Members with an address on your verified domains can only sign in this way, and those signed in by email sign in again. Admins, guests and people invited from other domains can still use an email link." />
            <ErrorText error={shown("require_company_sign_in")} />
          </div>
        )}
      </Card>
    </>
  );
}

function Provider({ s, busy, onSave }: { s: SignIn; busy: boolean; onSave: (v: Record<string, unknown>) => Promise<unknown> }) {
  const [f, setF] = useState({ issuer: "", client_id: "", client_secret: "" });
  useEffect(() => setF({ issuer: s.issuer ?? "", client_id: s.client_id ?? "", client_secret: "" }), [s.issuer, s.client_id]);
  const kept = !!s.issuer && s.issuer === f.issuer;
  return (
    <form className="flex max-w-md flex-col gap-3" onSubmit={(e) => { e.preventDefault(); onSave(f).then(() => { setF((x) => ({ ...x, client_secret: "" })); toast("Company sign-in saved"); }, () => {}); }}>
      <div className="font-medium">Redirect URL<span className="mb-1 block text-xs font-normal text-muted-foreground">Register this with the provider, as a web app.</span><CopyField text={s.redirect_url} label="Copy the redirect URL" /></div>
      <label className="font-medium">Issuer<Input required placeholder="https://login.acme.com" value={f.issuer} onChange={(e) => setF({ ...f, issuer: e.target.value })} /></label>
      <label className="font-medium">Client ID<Input required value={f.client_id} onChange={(e) => setF({ ...f, client_id: e.target.value })} /></label>
      <label className="font-medium">Client secret
        <Input type="password" autoComplete="off" required={!kept} placeholder={kept ? "Saved · leave empty to keep it" : ""} value={f.client_secret} onChange={(e) => setF({ ...f, client_secret: e.target.value })} />
      </label>
      <div className="flex items-center gap-2">
        <Button type="submit" disabled={busy}>Save</Button>
        {s.issuer && <ConfirmButton icon={Trash2} label="Remove" title="Remove company sign-in?" pendingLabel="Removing…" description="People sign in by email link again." onConfirm={() => onSave({ remove: true })} />}
      </div>
    </form>
  );
}
