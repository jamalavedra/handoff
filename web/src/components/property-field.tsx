import { useRef, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Bot, Check, Plus } from "lucide-react";
import { toast } from "sonner";
import { api, cn, type Member, type MemberRef, type Property, type PropValue, type Task } from "../lib";
import { propText } from "../tasklist";
import { Command, CommandEmpty, CommandInput, CommandItem, CommandList } from "@/components/ui/command";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";

// usePeople are the members work can be given to.
export function usePeople(): MemberRef[] {
  const q = useQuery({ queryKey: ["members"], queryFn: () => api.tool<{ members: Member[] }>("list_members") });
  return q.data?.members.filter((m) => m.status !== "removed" && m.status !== "revoked") ?? [];
}

type Choice = { value: string; label: string; icon?: ReactNode };

// Picker is a button that opens its choices with a field to find one; typing a new one offers to add
// it when onCreate is given. With many, picks toggle and the list stays open.
export function Picker({ label, choices, value, many, onPick, onCreate, disabled, className, children }: {
  label: string;
  choices: Choice[];
  value: string[];
  many?: boolean;
  onPick: (value: string[]) => void;
  onCreate?: (label: string) => Promise<unknown>;
  disabled?: boolean;
  className?: string;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const q = query.trim();
  const shown = choices.filter((c) => c.label.toLowerCase().includes(q.toLowerCase()));
  const close = () => { setOpen(false); setQuery(""); };
  const pick = (v: string) => {
    const on = value.includes(v);
    onPick(many ? (on ? value.filter((x) => x !== v) : [...value, v]) : on ? [] : [v]);
    if (!many) close();
  };
  const create = () => onCreate!(q).then(() => { setQuery(""); pick(q); }, (e: Error) => toast.error(e.message));
  return (
    <Popover open={open} onOpenChange={(o) => (o ? setOpen(true) : close())}>
      <PopoverTrigger asChild>
        <button type="button" disabled={disabled} aria-label={`${label}: ${choices.filter((c) => value.includes(c.value)).map((c) => c.label).join(", ") || "not set"}`} className={className}>{children}</button>
      </PopoverTrigger>
      <PopoverContent align="start" className="w-60 rounded-xl p-0">
        <Command shouldFilter={false} label={label}>
          <CommandInput placeholder={onCreate ? "Find or add…" : "Find…"} value={query} onValueChange={setQuery} maxLength={60} />
          <CommandList className="max-h-64 p-1">
            <CommandEmpty>{onCreate ? "Type a name to add the first one." : "No matches."}</CommandEmpty>
            {shown.map((c) => (
              <CommandItem key={c.value} value={c.value} onSelect={() => pick(c.value)} className="rounded-lg">
                {c.icon}<span className="truncate">{c.label}</span>
                {value.includes(c.value) && <Check aria-label="Chosen" className="ml-auto" />}
              </CommandItem>
            ))}
            {onCreate && q && !choices.some((c) => c.label.toLowerCase() === q.toLowerCase()) && (
              <CommandItem value={`add ${q}`} onSelect={create} className="rounded-lg"><Plus />Add “{q}”</CommandItem>
            )}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  );
}

const box = "flex min-h-8 w-full min-w-0 items-center rounded-lg px-2 text-left text-sm outline-none transition-colors hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring/40 disabled:pointer-events-none";

// DateField shows a date as text, with the browser's picker over it.
export function DateField({ label, value, text, onChange, disabled, className }: { label: string; value: string; text: ReactNode; onChange: (v: string) => void; disabled?: boolean; className?: string }) {
  const ref = useRef<HTMLInputElement>(null);
  return (
    <span className={cn(box, "relative focus-within:ring-2 focus-within:ring-ring/40", className)}>
      {text}
      <input
        ref={ref}
        type="date"
        aria-label={label}
        disabled={disabled}
        value={value}
        onClick={() => { try { ref.current?.showPicker(); } catch { /* not supported */ } }}
        // While a year is being typed it's 0002, 0020…: only a whole one counts.
        onChange={(e) => { if (!e.target.value || e.target.value >= "1000") onChange(e.target.value); }}
        className="absolute inset-0 size-full cursor-pointer appearance-none opacity-0"
      />
    </span>
  );
}

// PropertyField shows a task's value for one property and edits it in place.
export function PropertyField({ property: p, value, onChange, disabled, className }: { property: Property; value?: PropValue; onChange: (v: string | string[] | number | null) => void; disabled?: boolean; className?: string }) {
  const people = usePeople();
  const qc = useQueryClient();
  const text = propText(p.type, value);
  const shown = text ? <span className="truncate">{text}</span> : <span aria-hidden className="text-muted-foreground/50">Empty</span>;
  if (p.type === "date") return <DateField label={p.name} value={text ? String(value) : ""} text={shown} onChange={(v) => onChange(v || null)} disabled={disabled} className={className} />;
  if (p.type === "text" || p.type === "number") {
    const now = value === undefined ? "" : String(value);
    return (
      <input
        // A new value from elsewhere replaces what's shown.
        key={now}
        type={p.type === "number" ? "number" : "text"}
        step="any"
        aria-label={p.name}
        placeholder="Empty"
        disabled={disabled}
        defaultValue={now}
        maxLength={2000}
        onBlur={(e) => { const v = e.target.value.trim(); if (v !== now.replace(/[\r\n]/g, "").trim() && !e.target.validity.badInput) onChange(!v ? null : p.type === "number" ? Number(v) : v); }}
        onKeyDown={(e) => {
          if (e.key === "Enter") e.currentTarget.blur();
          if (e.key === "Escape") { e.currentTarget.value = now; e.currentTarget.blur(); }
        }}
        className={cn(box, "bg-transparent placeholder:text-muted-foreground/50 focus:bg-card focus:ring-2 focus:ring-ring/40", className)}
      />
    );
  }
  const choices: Choice[] = p.type === "person"
    ? people.map((m) => ({ value: m.id, label: m.name, icon: m.kind === "agent" ? <Bot /> : undefined }))
    : (p.options ?? []).map((o) => ({ value: o, label: o }));
  const many = p.type === "multi_select";
  const chosen = value === undefined ? [] : Array.isArray(value) ? value : [typeof value === "object" ? value.id : String(value)];
  return (
    <Picker
      label={p.name}
      choices={choices}
      value={chosen}
      many={many}
      onPick={(vs) => onChange(many ? vs : vs[0] ?? null)}
      onCreate={p.type === "person" ? undefined : (add_option) => api.tool("update_property", { id: p.id, add_option }).then(() => qc.invalidateQueries({ queryKey: ["projects"] }))}
      disabled={disabled}
      className={cn(box, className)}
    >
      {text ? (Array.isArray(value) ? <span className="flex min-w-0 gap-1 overflow-hidden">{value.map((v) => <PropChip key={v}>{v}</PropChip>)}</span> : p.type === "select" ? <PropChip>{text}</PropChip> : shown) : shown}
    </Picker>
  );
}

export const PropChip = ({ children, title }: { children: ReactNode; title?: string }) => <span title={title} className="max-w-full shrink-0 truncate rounded-full bg-accent px-2 py-0.5 text-xs font-medium text-foreground/80">{children}</span>;

// TaskProperties is the list of a task's project's own properties, on its page.
export function TaskProperties({ task, properties, disabled, onChange }: { task: Task; properties?: Property[]; disabled: boolean; onChange: (props: Record<string, unknown>) => void }) {
  if (!properties?.length) return null;
  return (
    <dl aria-label="Properties" className="mb-4 grid grid-cols-[minmax(6rem,auto)_minmax(0,1fr)] items-center gap-x-3 gap-y-0.5 sm:max-w-md">
      {properties.map((p) => (
        <div key={p.id} className="contents">
          <dt className="truncate text-[13px] text-muted-foreground">{p.name}</dt>
          <dd className="min-w-0"><PropertyField property={p} value={task.props?.[p.name]} disabled={disabled} onChange={(v) => onChange({ [p.name]: v })} /></dd>
        </div>
      ))}
    </dl>
  );
}
