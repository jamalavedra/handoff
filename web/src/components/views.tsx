import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { ChevronDown, Pencil, Trash2, Users } from "lucide-react";
import { toast } from "sonner";
import { api, cn, type SavedView } from "../lib";
import type { ListView } from "../hooks/use-list-view";
import { ErrorText } from "./app";
import { undoable } from "./feedback";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";

// useSaveView saves how a list looks now to the view that's open, or as a new one.
export function useSaveView(view: ListView) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { id?: string; project?: string; page?: boolean; name?: string; shared?: boolean; config?: unknown }) => api.tool<SavedView>("save_view", v),
    onSuccess: async (saved, v) => {
      await qc.invalidateQueries({ queryKey: ["views"] });
      if (v.config) view.reset();
      if (v.config) toast(saved.shared ? `“${saved.name}” saved for everyone` : `“${saved.name}” saved`);
    },
    onError: (e) => toast.error(e.message),
  });
}

// useDeleteView deletes a view or page. Undo saves it again as it was.
export function useDeleteView(leave: () => unknown) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: SavedView) => api.tool("delete_view", { id: v.id }),
    onSuccess: async (_r, v) => {
      await leave();
      await qc.invalidateQueries({ queryKey: ["views"] });
      undoable(qc, `Deleted “${v.name}”`, () => api.tool("save_view", { project: v.project_id, page: v.page, name: v.name, shared: v.shared, config: v.config }));
    },
    onError: (e) => toast.error(e.message),
  });
}

// ViewBar is a project's saved views as pills, and what to do with changes nobody else sees yet. It
// stays out of the way until there's a view or a change.
// all is what the address says for "All" where a view opens by default.
export function ViewBar({ project, views, active, view, all }: { project: string; views: SavedView[]; active?: SavedView; view: ListView; all?: string }) {
  const navigate = useNavigate();
  const save = useSaveView(view);
  const [naming, setNaming] = useState<{ id?: string; shared: boolean } | null>(null);
  const open = (id: string | undefined = all) => navigate({ to: ".", search: (s) => ({ ...s, view: id, filter: undefined }) });
  const remove = useDeleteView(() => open());
  if (!views.length && !view.changed) return null;
  const pill = (on: boolean) => cn("flex h-8 shrink-0 items-center gap-1.5 rounded-full border px-3 text-[13px] font-medium whitespace-nowrap outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring/40", on ? "border-foreground/25 bg-card text-foreground" : "border-border text-foreground/60 hover:text-foreground");
  return (
    <div className="mb-4 flex flex-wrap items-center gap-x-3 gap-y-2">
      {views.length > 0 && (
        <div role="group" aria-label="Views" className="-mx-4 flex max-w-[100vw] gap-1.5 overflow-x-auto px-4 py-0.5 [scrollbar-width:none] md:mx-0 md:max-w-full md:px-0.5">
          <button type="button" aria-pressed={!active} onClick={() => open()} className={pill(!active)}>All</button>
          {views.map((v) => v.id !== active?.id ? (
            <button key={v.id} type="button" aria-pressed={false} onClick={() => open(v.id)} className={pill(false)}>{v.name}</button>
          ) : (
            <DropdownMenu key={v.id}>
              <DropdownMenuTrigger aria-label={`${v.name}, open view. View options`} className={pill(true)}>{v.name}<ChevronDown className="size-3.5 opacity-50" /></DropdownMenuTrigger>
              <DropdownMenuContent align="start">
                <DropdownMenuItem onSelect={() => setNaming({ id: v.id, shared: v.shared })}><Pencil />Rename</DropdownMenuItem>
                {!v.shared && <DropdownMenuItem onSelect={() => save.mutate({ id: v.id, shared: true })}><Users />Share with everyone</DropdownMenuItem>}
                <DropdownMenuItem onSelect={() => remove.mutate(v)}><Trash2 />{v.shared ? "Delete for everyone" : "Delete"}</DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          ))}
        </div>
      )}
      {view.changed && (
        <div className="flex flex-wrap items-center gap-1">
          <Button size="sm" variant="ghost" onClick={view.reset}>Reset</Button>
          <Button size="sm" variant="ghost" onClick={() => setNaming({ shared: false })}>Save as new view</Button>
          {active && !active.shared
            ? <Button size="sm" variant="outline" disabled={save.isPending} onClick={() => save.mutate({ id: active.id, config: view.prefs })}>Save</Button>
            : <Button size="sm" variant="outline" disabled={save.isPending} onClick={() => (active ? save.mutate({ id: active.id, config: view.prefs }) : setNaming({ shared: true }))}>Save for everyone</Button>}
        </div>
      )}
      {naming && (
        <NameView
          title={naming.id ? "Rename view" : "Save as new view"}
          name={naming.id ? active?.name : undefined}
          shared={naming.id ? undefined : naming.shared}
          error={save.error}
          pending={save.isPending}
          onClose={() => { setNaming(null); save.reset(); }}
          onSave={(name, shared) => save.mutate(naming.id ? { id: naming.id, name } : { project, name, shared, config: view.prefs }, {
            onSuccess: (v) => { setNaming(null); if (!naming.id) void open(v.id); },
          })}
        />
      )}
    </div>
  );
}

// NameView asks for a view's name, and whether it's for everyone when that's a choice (shared is set).
export function NameView({ title, name = "", shared: share, error, pending, onClose, onSave }: { title: string; name?: string; shared?: boolean; error: unknown; pending: boolean; onClose: () => void; onSave: (name: string, shared: boolean) => void }) {
  const [v, setV] = useState(name);
  const [shared, setShared] = useState(!!share);
  return (
    <Dialog open onOpenChange={(o) => { if (!o) onClose(); }}>
      <DialogContent className="rounded-2xl sm:max-w-sm">
        <DialogTitle>{title}</DialogTitle>
        <DialogDescription className="sr-only">It keeps the layout, grouping, sort, filters and properties shown</DialogDescription>
        <form className="flex flex-col gap-3" onSubmit={(e) => { e.preventDefault(); if (v.trim()) onSave(v.trim(), shared); }}>
          <Input autoFocus value={v} onChange={(e) => setV(e.target.value)} placeholder="Name" aria-label="Name" maxLength={60} />
          {share !== undefined && (
            <label className="flex items-center gap-2 text-sm">
              <input type="checkbox" checked={shared} onChange={(e) => setShared(e.target.checked)} className="size-4 accent-foreground" />
              Everyone in the project sees it
            </label>
          )}
          <ErrorText error={error} />
          <div className="flex justify-end gap-2">
            <Button type="button" variant="ghost" onClick={onClose}>Cancel</Button>
            <Button type="submit" disabled={!v.trim() || pending}>Save</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}
