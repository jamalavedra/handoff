import { useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Upload } from "lucide-react";
import { toast } from "sonner";
import { api, projectName, statusLabel, type Project, type Task } from "../lib";
import { importSummary, type ImportResult } from "../import";
import { ErrorText } from "./app";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { NativeSelect } from "@/components/ui/native-select";

const targets = { private: "New project, only for you", company: "New project, for the whole company" };

// ImportTasks brings in the tasks of a file: it shows what would be made, and makes it on Import.
export function ImportTasks({ projects }: { projects: Project[] }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  const [file, setFile] = useState<File | null>(null);
  const [target, setTarget] = useState("private");
  const input = useRef<HTMLInputElement>(null);
  const send = (f: File, to: string, apply: boolean) => {
    const q = new URLSearchParams({ name: f.name, ...(to in targets ? { visibility: to } : { project: to }), ...(apply ? { apply: "1" } : {}) });
    return api.post<ImportResult>(`/api/import?${q}`, f);
  };
  const preview = useMutation({ mutationFn: (v: { file: File; target: string }) => send(v.file, v.target, false) });
  const run = useMutation({
    mutationFn: () => send(file!, target, true),
    onSuccess: async (r) => {
      setOpen(false);
      await qc.invalidateQueries();
      toast(`${r.new === 1 ? "1 task" : `${r.new} tasks`} imported into ${r.project}`);
      navigate({ to: "/projects/$id", params: { id: r.project_id! } });
    },
  });
  const look = (f: File | null, to: string) => { setFile(f); setTarget(to); run.reset(); if (f) preview.mutate({ file: f, target: to }); else preview.reset(); };
  const p = preview.data;
  return (
    <>
      <Button size="sm" variant="outline" onClick={() => { look(null, "private"); setOpen(true); }}><Upload />Import</Button>
      <Dialog open={open} onOpenChange={(o) => { if (!run.isPending) setOpen(o); }}>
        <DialogContent className="flex max-h-[85dvh] flex-col gap-4 rounded-2xl sm:max-w-lg">
          <DialogTitle>Import tasks</DialogTitle>
          <DialogDescription>From a CSV file, a to-do list app's project export (CSV) or a board app's export (JSON). You see what it makes first, and importing the same file again adds nothing twice.</DialogDescription>
          <input ref={input} type="file" accept=".csv,.tsv,.txt,.json,text/csv,application/json" aria-label="File to import" className="sr-only" tabIndex={-1} onChange={(e) => { const f = e.target.files?.[0]; e.target.value = ""; if (f) look(f, target); }} />
          <div className="flex flex-col gap-2 sm:flex-row">
            <Button type="button" variant="outline" className="min-w-0 justify-start sm:flex-1" disabled={run.isPending} onClick={() => input.current?.click()}><Upload /><span className="truncate">{file?.name ?? "Choose a file"}</span></Button>
            <NativeSelect aria-label="Import into" value={target} disabled={run.isPending} onChange={(e) => look(file, e.target.value)} className="sm:w-56">
              {Object.entries(targets).map(([v, label]) => <option key={v} value={v}>{label}</option>)}
              {projects.map((x) => <option key={x.id} value={x.id}>{projectName(x)}</option>)}
            </NativeSelect>
          </div>
          <div aria-live="polite" className="min-h-0 overflow-y-auto">
            {preview.isPending && <p className="text-sm text-muted-foreground">Reading the file…</p>}
            <ErrorText error={preview.error ?? run.error} />
            {p && !preview.isPending && (
              <div className="flex flex-col gap-3 text-sm">
                <p>{importSummary(p)}</p>
                {p.notes.length > 0 && <ul className="list-disc pl-5 text-muted-foreground">{p.notes.map((n) => <li key={n}>{n}</li>)}</ul>}
                <ul aria-label="Tasks in the file" className="divide-y divide-border rounded-xl border border-border">
                  {p.tasks.map((t, i) => (
                    <li key={i} className={t.exists ? "px-3 py-2 opacity-50" : "px-3 py-2"}>
                      <div className="break-words">{t.title}</div>
                      <div className="text-xs text-muted-foreground">{[t.exists ? "Already there" : statusLabel[t.status as Task["status"]], t.section, t.due && `Due ${t.due}`, t.repeat && `Repeats ${t.repeat}`, t.todos && `${t.todos} ${t.todos === 1 ? "todo" : "todos"}`, ...t.labels].filter(Boolean).join(" · ")}</div>
                    </li>
                  ))}
                  {p.new + p.existed > p.tasks.length && <li className="px-3 py-2 text-xs text-muted-foreground">and {p.new + p.existed - p.tasks.length} more</li>}
                </ul>
              </div>
            )}
          </div>
          <div className="flex justify-end gap-2">
            <Button type="button" variant="ghost" disabled={run.isPending} onClick={() => setOpen(false)}>Cancel</Button>
            <Button type="button" disabled={!p?.new || preview.isPending || run.isPending} onClick={() => run.mutate()}>{run.isPending ? "Importing…" : p?.new ? `Import ${p.new}` : "Import"}</Button>
          </div>
        </DialogContent>
      </Dialog>
    </>
  );
}
