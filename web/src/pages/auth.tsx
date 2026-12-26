import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Bot, Laptop } from "lucide-react";
import { api, type Me, type MemberRef } from "../lib";
import { Card, ErrorText } from "../components/app";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useMe } from "../main";
import { safeNext } from "../next";

function Centered({ children }: { children: React.ReactNode }) {
  return <div className="flex min-h-screen items-center justify-center p-4"><Card className="w-full max-w-sm p-6">{children}</Card></div>;
}

function DevLink({ link }: { link?: string }) {
  if (!link) return null;
  return (
    <p className="mt-3 rounded-md bg-amber-50 p-2 text-xs text-amber-800">
      Dev mode: <a className="underline" href={link}>open the sign-in link</a>
    </p>
  );
}

const loginErrors: Record<string, string> = {
  expired: "That link expired or was already used. Ask for a new one.",
  denied: "That account isn't a member of this workspace.",
  company: "Your company's sign-in didn't work. Try again, or ask an admin to check it.",
};

export function LoginPage() {
  const me = useMe();
  const params = new URLSearchParams(window.location.search);
  const next = safeNext(params.get("next"));
  const [email, setEmail] = useState("");
  const [sent, setSent] = useState<{ dev_link?: string } | null>(null);
  const [error, setError] = useState<unknown>(loginErrors[params.get("error") ?? ""] ?? null);
  // Where the company's sign-in is required, email is only for admins and guests, a click away.
  const [byEmail, setByEmail] = useState(false);
  const company = me.data?.company_sign_in && (
    <Button type="button" variant={me.data.company_required ? "default" : "outline"} onClick={() => (window.location.href = `/auth/company?next=${encodeURIComponent(next)}`)}>
      Continue with your company account
    </Button>
  );
  const asked = params.get("error") === "asked";
  useEffect(() => {
    if (me.data?.member) window.location.replace(next);
  }, [me.data, next]);
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    try {
      setSent(await api.post("/api/login", { email, next }));
    } catch (err) {
      setError(err);
    }
  };
  return (
    <Centered>
      <h1 className="text-lg font-semibold">Sign in to {me.data?.org?.name}</h1>
      <p className="mb-4 text-sm text-muted-foreground">Handoff · {window.location.host}</p>
      {asked && !sent && <p className="mb-4 rounded-lg bg-muted px-3 py-2 text-sm">We asked an admin to let you in. You get an email when they do; then sign in here.</p>}
      {me.data?.company_required && !byEmail ? (
        <div className="flex flex-col gap-3">
          {company}
          <button type="button" onClick={() => setByEmail(true)} className="text-xs text-muted-foreground underline-offset-2 hover:text-foreground hover:underline">Admins and guests: sign in by email</button>
          <ErrorText error={error} />
        </div>
      ) : sent ? (
        <>
          <p className="text-sm">If <b>{email}</b> is a member, a sign-in link is on its way.</p>
          <DevLink link={sent.dev_link} />
        </>
      ) : (
        <form onSubmit={submit} className="flex flex-col gap-3">
          <Input type="email" required placeholder="you@company.com" value={email} onChange={(e) => setEmail(e.target.value)} autoFocus aria-label="Email" />
          <Button type="submit">Email me a link</Button>
          {company}
          {me.data?.google && (
            <Button type="button" variant="outline" onClick={() => (window.location.href = `/auth/google?next=${encodeURIComponent(next)}`)}>
              Continue with Google
            </Button>
          )}
          <ErrorText error={error} />
        </form>
      )}
    </Centered>
  );
}

export function SignupPage({ me }: { me: Me }) {
  const [f, setF] = useState({ name: "", slug: "", email: "" });
  const [done, setDone] = useState<{ url: string; dev_link?: string } | null>(null);
  const [error, setError] = useState<unknown>(null);
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    try {
      setDone(await api.post("/api/signup", f));
    } catch (err) {
      setError(err);
    }
  };
  return (
    <Centered>
      <h1 className="text-lg font-semibold">Handoff</h1>
      <p className="mb-4 text-sm text-muted-foreground">One task list for your company's people and agents.</p>
      {!me.signup ? (
        <p className="text-sm">Signup is closed on this server. Ask your admin for your workspace address.</p>
      ) : done ? (
        <>
          <p className="text-sm">Your workspace is ready at <a className="font-medium underline" href={done.url}>{done.url.replace(/^https?:\/\//, "")}</a>. Check your email for the sign-in link.</p>
          <DevLink link={done.dev_link} />
        </>
      ) : (
        <form onSubmit={submit} className="flex flex-col gap-3">
          <label className="text-sm font-medium">Company name
            <Input required value={f.name} onChange={(e) => setF({ ...f, name: e.target.value, slug: f.slug || "" })} placeholder="Acme" />
          </label>
          <label className="text-sm font-medium">Address
            <div className="flex items-center gap-1">
              <Input required value={f.slug} onChange={(e) => setF({ ...f, slug: e.target.value.toLowerCase().replace(/[^a-z0-9-]/g, "") })} placeholder="acme" />
              <span className="text-sm text-muted-foreground">.{me.base_host}</span>
            </div>
          </label>
          <label className="text-sm font-medium">Your work email
            <Input required type="email" value={f.email} onChange={(e) => setF({ ...f, email: e.target.value })} placeholder="you@acme.com" />
          </label>
          <Button type="submit">Create workspace</Button>
          <ErrorText error={error} />
        </form>
      )}
    </Centered>
  );
}

type PairInfo = { code: string; computer: string; tools: { tool: string; name: string; agent: string; options: MemberRef[] }[] };

// PairComputer approves `handoff bridge`: the person compares a code with their terminal, and each tool
// found on the computer becomes an agent of theirs.
function PairComputer({ info, org, decide, error }: { info: PairInfo; org: string; decide: (approve: boolean, agents?: Record<string, string>) => void; error: unknown }) {
  const [agents, setAgents] = useState(() => Object.fromEntries(info.tools.map((t) => [t.tool, t.agent])));
  return (
    <Centered>
      <div className="mb-3 flex size-10 items-center justify-center rounded-full bg-violet-100 dark:bg-violet-950"><Laptop className="size-5 text-violet-700 dark:text-violet-300" /></div>
      <h1 className="text-lg font-semibold">Connect {info.computer} to {org}?</h1>
      <p className="mt-1 text-sm text-foreground/70">Go on only if your terminal shows this same code:</p>
      <div className="my-3 text-center font-mono text-3xl font-semibold tracking-[0.15em]">{info.code}</div>
      <p className="text-sm text-foreground/70">Tasks you hand to these agents run on that computer, in the folder you chose there. Only you can start them.</p>
      {info.tools.map((t) => (
        <label key={t.tool} className="mt-3 block text-sm font-medium">{t.name}
          <select value={agents[t.tool]} onChange={(e) => setAgents({ ...agents, [t.tool]: e.target.value })} className="mt-1 h-9 w-full rounded-md border border-input bg-background px-2 text-sm font-normal outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50">
            <option value="">A new agent</option>
            {t.options.map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}
          </select>
        </label>
      ))}
      <div className="mt-4 flex gap-2">
        <Button className="flex-1" onClick={() => decide(true, agents)}>The codes match</Button>
        <Button className="flex-1" variant="outline" onClick={() => decide(false)}>Cancel</Button>
      </div>
      <ErrorText error={error} />
    </Centered>
  );
}

export function AuthorizePage() {
  const id = new URLSearchParams(window.location.search).get("request") ?? "";
  const info = useQuery({ queryKey: ["oauth", id], queryFn: () => api.get<{ client_name: string; redirect_host: string; org: string; bridge?: PairInfo }>(`/api/oauth/request/${id}`), refetchInterval: false });
  const me = useMe();
  const [name, setName] = useState("");
  const [error, setError] = useState<unknown>(null);
  useEffect(() => {
    if (info.data && me.data?.member) setName(`${info.data.client_name} (${me.data.member.name})`);
  }, [info.data, me.data]);
  const decide = async (approve: boolean, agents?: Record<string, string>) => {
    try {
      const r = await api.post<{ redirect: string }>("/api/oauth/consent", { request: id, approve, name, agents });
      window.location.href = r.redirect;
    } catch (err) {
      setError(err);
    }
  };
  if (info.error) return <Centered><ErrorText error={info.error} /></Centered>;
  if (!info.data) return null;
  if (info.data.bridge) return <PairComputer info={info.data.bridge} org={info.data.org} decide={decide} error={error} />;
  return (
    <Centered>
      <div className="mb-3 flex size-10 items-center justify-center rounded-full bg-violet-100"><Bot className="size-5 text-violet-700" /></div>
      <h1 className="text-lg font-semibold">Connect {info.data.client_name} to {info.data.org}?</h1>
      <p className="mt-1 text-sm text-foreground/70">
        It will join Handoff as an agent owned by you, and can read and change tasks you can see. Deleting needs your approval. You can change its permissions or disconnect it any time on the Agents page.
      </p>
      <p className="mt-2 text-xs text-muted-foreground">Returns to {info.data.redirect_host}</p>
      <label className="mt-4 block text-sm font-medium">Agent name
        <Input value={name} onChange={(e) => setName(e.target.value)} />
      </label>
      <div className="mt-4 flex gap-2">
        <Button className="flex-1" onClick={() => decide(true)}>Allow</Button>
        <Button className="flex-1" variant="outline" onClick={() => decide(false)}>Deny</Button>
      </div>
      <ErrorText error={error} />
    </Centered>
  );
}
