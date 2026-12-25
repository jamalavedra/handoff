import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useRouterState } from "@tanstack/react-router";
import { ListFilter, MoreHorizontal, Pencil, Sun, Trash2 } from "lucide-react";
import { api, cn, type SavedView } from "../lib";
import { useViews, type ListView } from "../hooks/use-list-view";
import { MoreRow, NavLink } from "../main";
import { NameView, useDeleteView, useSaveView } from "./views";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";

const usePages = () => useViews().data?.views.filter((v) => v.page) ?? [];

// SidebarPages is Today and the lists this person saved as pages.
export function SidebarPages() {
  return (
    <>
      <NavLink to="/today" icon={Sun}>Today</NavLink>
      {usePages().map((p) => (
        <div key={p.id} className="group/page relative">
          <NavLink to={`/pages/${p.id}`} icon={ListFilter}><span className="truncate pr-6">{p.name}</span></NavLink>
          <PageMenu page={p} className="absolute top-1/2 right-1 size-6 -translate-y-1/2 rounded-md opacity-0 group-hover/page:opacity-100 focus-visible:opacity-100 data-[state=open]:opacity-100" />
        </div>
      ))}
    </>
  );
}

// MorePages is the same list in the phone's More menu; a page's own header renames and deletes it.
export function MorePages({ onNavigate }: { onNavigate?: () => void }) {
  return (
    <>
      <MoreRow to="/today" icon={Sun} onNavigate={onNavigate}>Today</MoreRow>
      {usePages().map((p) => <MoreRow key={p.id} to={`/pages/${p.id}`} icon={ListFilter} onNavigate={onNavigate}>{p.name}</MoreRow>)}
    </>
  );
}

// PageMenu renames or deletes a saved page.
export function PageMenu({ page, className }: { page: SavedView; className?: string }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const here = useRouterState({ select: (s) => s.location.pathname }) === `/pages/${page.id}`;
  const [renaming, setRenaming] = useState(false);
  const rename = useMutation({ mutationFn: (name: string) => api.tool("save_view", { id: page.id, name }), onSuccess: () => { setRenaming(false); return qc.invalidateQueries({ queryKey: ["views"] }); } });
  const remove = useDeleteView(() => here && navigate({ to: "/" }));
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger aria-label={`Options for the page ${page.name}`} className={cn("flex size-9 items-center justify-center rounded-full text-foreground/60 outline-none transition-colors hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/40 data-[state=open]:bg-accent", className)}><MoreHorizontal className="size-4" /></DropdownMenuTrigger>
        <DropdownMenuContent align="start">
          <DropdownMenuItem onSelect={() => setRenaming(true)}><Pencil />Rename</DropdownMenuItem>
          <DropdownMenuItem onSelect={() => remove.mutate(page)}><Trash2 />Delete</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {renaming && <NameView title="Rename page" name={page.name} error={rename.error} pending={rename.isPending} onClose={() => { setRenaming(false); rename.reset(); }} onSave={(name) => rename.mutate(name)} />}
    </>
  );
}

// PageBar offers to keep changes made on a saved page.
export function PageBar({ page, view }: { page: SavedView; view: ListView }) {
  const save = useSaveView(view);
  if (!view.changed) return null;
  return (
    <div className="mb-4 flex items-center gap-1">
      <Button size="sm" variant="ghost" onClick={view.reset}>Reset</Button>
      <Button size="sm" variant="outline" disabled={save.isPending} onClick={() => save.mutate({ id: page.id, config: view.prefs })}>Save</Button>
    </div>
  );
}

// SavePage names a list and keeps it, as it looks now, as a page in the sidebar.
export function SavePage({ project, view, onClose }: { project?: string; view: ListView; onClose: () => void }) {
  const navigate = useNavigate();
  const save = useSaveView(view);
  return (
    <NameView
      title="Save as page"
      error={save.error}
      pending={save.isPending}
      onClose={onClose}
      onSave={(name) => save.mutate({ project, page: true, name, config: view.prefs }, { onSuccess: (v) => { onClose(); void navigate({ to: "/pages/$id", params: { id: v.id } }); } })}
    />
  );
}
