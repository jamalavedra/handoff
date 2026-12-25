import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ChevronDown, ChevronUp, Trash2, X } from "lucide-react";
import { api, type Property } from "../lib";
import { ErrorText } from "./app";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { NativeSelect } from "@/components/ui/native-select";

const typeLabel: Record<Property["type"], string> = { select: "Select", multi_select: "Multi-select", person: "Person", date: "Date", text: "Text", number: "Number" };

// PropertiesDialog adds, renames, reorders and removes a project's own properties, and their options.
export function PropertiesDialog({ open, project, properties, onClose, onAdded }: { open: boolean; project: string; properties: Property[]; onClose: () => void; onAdded: (id: string) => void }) {
  const qc = useQueryClient();
  const [name, setName] = useState("");
  const [type, setType] = useState<Property["type"]>("select");
  const [removing, setRemoving] = useState<string>();
  const run = useMutation({
    mutationFn: ({ tool, ...input }: { tool: string } & Record<string, unknown>) => api.tool<{ properties: Property[] }>(tool, input),
    onSuccess: (r, v) => {
      if (v.tool !== "create_property") return;
      setName("");
      const added = r.properties.at(-1);
      if (added) onAdded(added.id);
    },
    // Also after a refusal, so a field that was edited goes back to what's saved.
    onSettled: () => qc.invalidateQueries(),
  });
  const update = (id: string, patch: Record<string, unknown>) => run.mutate({ tool: "update_property", id, ...patch });
  const icon = { size: "icon-sm", variant: "ghost", type: "button" } as const;
  return (
    <Dialog open={open} onOpenChange={(o) => { if (!o) onClose(); }}>
      <DialogContent className="max-h-[85dvh] overflow-y-auto rounded-2xl sm:max-w-md">
        <DialogTitle>Edit properties</DialogTitle>
        <DialogDescription>What each task in this project keeps track of. Agents see these too.</DialogDescription>
        {properties.length > 0 && (
          <ul className="flex flex-col gap-3">
            {properties.map((p, i) => (
              <li key={p.id} className="flex flex-col gap-1.5">
                <div className="flex items-center gap-1">
                  <Input
                    key={`${p.name} ${run.submittedAt}`}
                    defaultValue={p.name}
                    aria-label={`Name of ${p.name}`}
                    maxLength={60}
                    onBlur={(e) => { const v = e.target.value.trim(); if (v && v !== p.name) update(p.id, { name: v }); else e.target.value = p.name; }}
                    onKeyDown={(e) => { if (e.key === "Enter") e.currentTarget.blur(); }}
                  />
                  <span className="w-24 shrink-0 px-2 text-xs text-muted-foreground">{typeLabel[p.type]}</span>
                  <Button {...icon} aria-label={`Move ${p.name} up`} disabled={i === 0 || run.isPending} onClick={() => update(p.id, { position: i - 1 })}><ChevronUp /></Button>
                  <Button {...icon} aria-label={`Move ${p.name} down`} disabled={i === properties.length - 1 || run.isPending} onClick={() => update(p.id, { position: i + 1 })}><ChevronDown /></Button>
                  <Button {...icon} aria-label={`Delete ${p.name}`} onClick={() => setRemoving(p.id)}><Trash2 /></Button>
                </div>
                {removing === p.id && (
                  <div role="alert" className="flex flex-wrap items-center gap-2 rounded-lg bg-red-50 px-3 py-2 text-sm text-red-700">
                    <span className="min-w-0 flex-1">Delete {p.name} and its value on every task?</span>
                    <Button size="sm" variant="ghost" autoFocus onClick={() => setRemoving(undefined)}>Keep</Button>
                    <Button size="sm" variant="destructive" onClick={() => { setRemoving(undefined); run.mutate({ tool: "delete_property", id: p.id }); }}>Delete</Button>
                  </div>
                )}
                {(p.type === "select" || p.type === "multi_select") && <Options property={p} update={update} />}
              </li>
            ))}
          </ul>
        )}
        <form className="flex gap-2" onSubmit={(e) => { e.preventDefault(); if (name.trim()) run.mutate({ tool: "create_property", project, name: name.trim(), type }); }}>
          <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="New property" aria-label="New property" maxLength={60} />
          <NativeSelect value={type} onChange={(e) => setType(e.target.value as Property["type"])} aria-label="Type">
            {Object.entries(typeLabel).map(([k, label]) => <option key={k} value={k}>{label}</option>)}
          </NativeSelect>
          <Button type="submit" disabled={!name.trim() || run.isPending}>Add</Button>
        </form>
        <ErrorText error={run.error} />
      </DialogContent>
    </Dialog>
  );
}

function Options({ property: p, update }: { property: Property; update: (id: string, patch: Record<string, unknown>) => void }) {
  const [text, setText] = useState("");
  const options = p.options ?? [];
  return (
    <form className="flex flex-wrap items-center gap-1.5 pl-3" onSubmit={(e) => { e.preventDefault(); if (text.trim()) { update(p.id, { add_option: text.trim() }); setText(""); } }}>
      {options.map((o) => (
        <span key={o} className="inline-flex h-7 max-w-full items-center gap-1 rounded-full bg-accent pr-1 pl-2.5 text-xs font-medium">
          <span className="truncate">{o}</span>
          <button type="button" aria-label={`Remove ${o}`} onClick={() => update(p.id, { options: options.filter((x) => x !== o) })} className="flex size-5 items-center justify-center rounded-full text-muted-foreground outline-none hover:bg-foreground/10 focus-visible:ring-2 focus-visible:ring-ring/40"><X className="size-3" /></button>
        </span>
      ))}
      <input value={text} onChange={(e) => setText(e.target.value)} placeholder="Add option" aria-label={`Add an option to ${p.name}`} maxLength={60} className="h-7 w-28 rounded-full bg-transparent px-2 text-xs outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring/40" />
    </form>
  );
}
