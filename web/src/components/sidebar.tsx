import { useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowDown, ArrowUp, ChevronDown, FolderInput, FolderKanban, MoreHorizontal, Pencil, Pin, PinOff, Plus, Trash2 } from "lucide-react";
import { api, cn, projectName, type Project } from "../lib";
import { addSection, editSection, isPinned, moveSection, nudge, nudgeSection, pin, place, projectsSection, removeSection, sectionOf, shown, unpin, type SidebarItem } from "../sidebar";
import { useSidebar } from "../hooks/use-sidebar";
import { useTaskDrop } from "../hooks/use-selection";
import { useBulkActions } from "../hooks/use-bulk";
import { DropdownMenu, DropdownMenuCheckItem, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuSub, DropdownMenuSubContent, DropdownMenuSubTrigger, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Button } from "@/components/ui/button";
import { undoable } from "./feedback";
import { useOpenInTab } from "./tabs";

// The part of the sidebar each member arranges: pinned projects, then sections of projects. The desktop
// sidebar (SidebarSections) and the phone's More menu (MoreSections) draw the same layout.

const itemMime = "application/x-handoff-sidebar-item";
const sectionMime = "application/x-handoff-sidebar-section";
const item = (p: Project): SidebarItem => ({ kind: "project", id: p.id });
const newId = () => (typeof crypto.randomUUID === "function" ? crypto.randomUUID() : `s-${Date.now()}`);

type Drop = { item?: (it: SidebarItem) => void; section?: (id: string) => void };

// useArrangeDrop takes projects and sections dragged within the sidebar.
function useArrangeDrop(drop: Drop) {
  const [over, setOver] = useState(false);
  const mime = (e: React.DragEvent) => (drop.item && e.dataTransfer.types.includes(itemMime) ? itemMime : drop.section && e.dataTransfer.types.includes(sectionMime) ? sectionMime : undefined);
  return {
    over,
    props: {
      onDragOver: (e: React.DragEvent) => {
        if (!mime(e)) return;
        e.preventDefault();
        e.stopPropagation();
        e.dataTransfer.dropEffect = "move";
        setOver(true);
      },
      onDragLeave: (e: React.DragEvent) => { if (!e.currentTarget.contains(e.relatedTarget as Node)) setOver(false); },
      onDrop: (e: React.DragEvent) => {
        setOver(false);
        const m = mime(e);
        if (!m) return;
        e.preventDefault();
        e.stopPropagation();
        const id = e.dataTransfer.getData(m);
        if (m === itemMime) drop.item?.({ kind: "project", id });
        else drop.section?.(id);
      },
    },
  };
}

type Arrange = ReturnType<typeof useArrange>;

// useArrange is the layout plus which section's name is being typed.
function useArrange() {
  const { layout, projects, edit } = useSidebar();
  const qc = useQueryClient();
  const [naming, setNaming] = useState<string | null>(null);
  const create = (p?: Project) => {
    const id = newId();
    edit((l) => { const next = addSection(l, id, "New section"); return p ? place(next, item(p), id) : next; });
    setNaming(id);
  };
  const remove = (id: string, name: string) => {
    const before = layout;
    edit((l) => removeSection(l, id));
    undoable(qc, `Deleted section “${name}”`, () => api.tool("set_sidebar", before));
  };
  return { layout, view: shown(layout, projects), edit, naming, setNaming, create, remove };
}

const menuButton = "flex size-6 items-center justify-center rounded-md text-foreground/50 outline-none hover:bg-sidebar-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-[state=open]:bg-sidebar-accent data-[state=open]:text-foreground";
// On the desktop a row's button waits for the pointer or the keyboard; phones have neither, so it stays.
const onHover = "opacity-0 group-hover/row:opacity-100 focus-visible:opacity-100 data-[state=open]:opacity-100";

// NamingMenu keeps the menu from taking focus back when it closes into a name field.
function NamingMenu({ trigger, children }: { trigger: React.ReactNode; children: (naming: () => void) => React.ReactNode }) {
  const naming = useRef(false);
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>{trigger}</DropdownMenuTrigger>
      <DropdownMenuContent align="start" onCloseAutoFocus={(e) => { if (naming.current) e.preventDefault(); naming.current = false; }}>
        {children(() => { naming.current = true; })}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function ProjectMenu({ p, a, className }: { p: Project; a: Arrange; className?: string }) {
  const pinned = isPinned(a.layout, p.id);
  const section = sectionOf(a.layout, p.id);
  return (
    <NamingMenu trigger={<button type="button" aria-label={`Arrange ${p.name}`} className={cn(menuButton, className)}><MoreHorizontal className="size-4" /></button>}>
      {(naming) => (
        <>
          <DropdownMenuItem onSelect={() => a.edit((l) => (pinned ? unpin(l, p.id) : pin(l, item(p))))}>{pinned ? <PinOff /> : <Pin />}{pinned ? "Unpin" : "Pin to top"}</DropdownMenuItem>
          <DropdownMenuSub>
            <DropdownMenuSubTrigger><FolderInput />Move to section</DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              {a.layout.sections.map((s) => (
                <DropdownMenuCheckItem key={s.id} checked={!pinned && s.id === section} onSelect={() => a.edit((l) => place(l, item(p), s.id))}><span className="max-w-48 truncate">{s.name}</span></DropdownMenuCheckItem>
              ))}
              <DropdownMenuSeparator />
              <DropdownMenuItem onSelect={() => { naming(); a.create(p); }}><Plus />New section</DropdownMenuItem>
            </DropdownMenuSubContent>
          </DropdownMenuSub>
          <DropdownMenuSeparator />
          <DropdownMenuItem onSelect={() => a.edit((l) => nudge(l, p.id, -1))}><ArrowUp />Move up</DropdownMenuItem>
          <DropdownMenuItem onSelect={() => a.edit((l) => nudge(l, p.id, 1))}><ArrowDown />Move down</DropdownMenuItem>
        </>
      )}
    </NamingMenu>
  );
}

function SectionMenu({ id, name, a, className }: { id: string; name: string; a: Arrange; className?: string }) {
  const own = id !== projectsSection;
  return (
    <NamingMenu trigger={<button type="button" aria-label={`Section ${name}`} className={cn(menuButton, className)}><MoreHorizontal className="size-4" /></button>}>
      {(naming) => (
        <>
          <DropdownMenuItem onSelect={() => { naming(); a.create(); }}><Plus />New section</DropdownMenuItem>
          {own && <DropdownMenuItem onSelect={() => { naming(); a.setNaming(id); }}><Pencil />Rename</DropdownMenuItem>}
          <DropdownMenuItem onSelect={() => a.edit((l) => nudgeSection(l, id, -1))}><ArrowUp />Move up</DropdownMenuItem>
          <DropdownMenuItem onSelect={() => a.edit((l) => nudgeSection(l, id, 1))}><ArrowDown />Move down</DropdownMenuItem>
          {own && <><DropdownMenuSeparator /><DropdownMenuItem onSelect={() => a.remove(id, name)}><Trash2 />Delete section</DropdownMenuItem></>}
        </>
      )}
    </NamingMenu>
  );
}

function NameField({ id, name, a, className }: { id: string; name: string; a: Arrange; className?: string }) {
  const [v, setV] = useState(name);
  const discard = useRef(false);
  return (
    <input
      autoFocus
      aria-label="Section name"
      value={v}
      maxLength={60}
      onFocus={(e) => e.currentTarget.select()}
      onChange={(e) => setV(e.target.value)}
      onBlur={() => {
        a.setNaming(null);
        const next = v.replace(/\s+/g, " ").trim();
        if (!discard.current && next && next !== name) a.edit((l) => editSection(l, id, { name: next }));
      }}
      onKeyDown={(e) => {
        if (e.key === "Enter") { e.preventDefault(); e.currentTarget.blur(); }
        if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); discard.current = true; e.currentTarget.blur(); }
      }}
      className={cn("min-w-0 flex-1 rounded-md bg-background px-1.5 text-foreground outline-none ring-2 ring-ring", className)}
    />
  );
}

const rowClass = "flex min-h-7 items-center justify-between gap-2 rounded-[10px] px-2 py-1 text-[13px] text-foreground/70 outline-none transition-colors hover:bg-sidebar-accent/60 focus-visible:ring-2 focus-visible:ring-ring data-[status=active]:bg-sidebar-accent data-[status=active]:text-foreground data-[status=active]:shadow-[0_1px_2px_rgba(0,0,0,0.06)]";
const dropLine = "shadow-[0_-2px_0_0_var(--ring)]";

// ProjectRow opens a project. Drag it to arrange the sidebar; tasks dropped on it move there.
function ProjectRow({ p, a, onItem, pinned }: { p: Project; a: Arrange; onItem: (it: SidebarItem) => void; pinned?: boolean }) {
  const tab = useOpenInTab(`/projects/${p.id}`);
  const bulk = useBulkActions();
  const tasks = useTaskDrop((ids) => bulk.move(ids, p.id, projectName(p)));
  const arrange = useArrangeDrop({ item: onItem });
  return (
    <div {...arrange.props} className={cn("group/row relative rounded-[10px]", arrange.over && dropLine)}>
      <Link
        to="/projects/$id"
        params={{ id: p.id }}
        {...tab}
        {...tasks.props}
        onDragStart={(e) => { e.dataTransfer.setData(itemMime, p.id); e.dataTransfer.effectAllowed = "move"; }}
        className={cn(rowClass, "pr-8", tasks.over && "ring-2 ring-ring")}
      >
        {pinned && <Pin aria-label="Pinned" className="size-3.5 shrink-0 text-foreground/50" />}
        <span className="flex-1 truncate">{projectName(p)}</span>
      </Link>
      <span className="pointer-events-none absolute top-1/2 right-2 -translate-y-1/2 text-xs text-foreground/40 tabular-nums group-focus-within/row:opacity-0 group-hover/row:opacity-0">{p.open_tasks}</span>
      <ProjectMenu p={p} a={a} className={cn("absolute top-1/2 right-1 -translate-y-1/2", onHover)} />
    </div>
  );
}

type SectionView = Arrange["view"]["sections"][number];

function Section({ s, a }: { s: SectionView; a: Arrange }) {
  const projects = s.id === projectsSection;
  const tab = useOpenInTab("/projects");
  const drop = useArrangeDrop({
    item: (it) => a.edit((l) => place(l, it, s.id)),
    section: (id) => a.edit((l) => moveSection(l, id, s.id)),
  });
  const fold = () => a.edit((l) => editSection(l, s.id, { collapsed: !s.collapsed }));
  const list = `section-${s.id}`;
  const heading = "flex min-h-8 items-center gap-2 rounded-[10px] px-2 py-1 pr-14 text-left text-[14px] font-medium text-foreground/70 outline-none transition-colors hover:bg-sidebar-accent/60 focus-visible:ring-2 focus-visible:ring-ring data-[status=active]:bg-sidebar-accent data-[status=active]:text-foreground";
  const drag = { draggable: true, onDragStart: (e: React.DragEvent) => { e.dataTransfer.setData(sectionMime, s.id); e.dataTransfer.effectAllowed = "move"; } };
  return (
    <section aria-label={s.name} {...drop.props} className={cn("rounded-[10px]", drop.over && dropLine)}>
      <div className="group/row relative flex flex-col">
        {a.naming === s.id ? (
          <NameField id={s.id} name={s.name} a={a} className="h-8 text-[14px] font-medium" />
        ) : projects ? (
          <Link to="/projects" activeOptions={{ exact: true }} {...tab} {...drag} className={heading}><FolderKanban className="size-4 shrink-0 text-foreground/50" /><span className="truncate">{s.name}</span></Link>
        ) : (
          <button type="button" onClick={fold} aria-expanded={!s.collapsed} aria-controls={list} {...drag} className={heading}><span className="truncate">{s.name}</span></button>
        )}
        {a.naming !== s.id && (
          <span className="absolute top-1/2 right-1 flex -translate-y-1/2 items-center">
            <SectionMenu id={s.id} name={s.name} a={a} className={onHover} />
            <button type="button" onClick={fold} aria-label={`${s.collapsed ? "Show" : "Hide"} ${s.name}`} aria-expanded={!s.collapsed} aria-controls={list} className={menuButton}>
              <ChevronDown className={cn("size-3.5 transition-transform", s.collapsed && "-rotate-90")} />
            </button>
          </span>
        )}
      </div>
      <div id={list} hidden={s.collapsed} className="mt-0.5 ml-[1.125rem] border-l border-sidebar-border pl-2">
        {s.items.map((p) => <ProjectRow key={p.id} p={p} a={a} onItem={(it) => a.edit((l) => place(l, it, s.id, p.id))} />)}
        {s.items.length === 0 && <p className="px-2 py-1 text-xs text-muted-foreground">{projects ? "No other projects" : "Drag a project here"}</p>}
      </div>
    </section>
  );
}

// SidebarSections is the pins and sections of the desktop sidebar.
export function SidebarSections() {
  const a = useArrange();
  return (
    <>
      {a.view.pins.length > 0 && (
        <div role="group" aria-label="Pinned">
          {a.view.pins.map((p) => <ProjectRow key={p.id} p={p} a={a} pinned onItem={(it) => a.edit((l) => pin(l, it, p.id))} />)}
        </div>
      )}
      {a.view.sections.map((s) => <Section key={s.id} s={s} a={a} />)}
    </>
  );
}

function MoreList({ items, a, onNavigate }: { items: Project[]; a: Arrange; onNavigate?: () => void }) {
  return (
    <div className="mb-6 overflow-hidden rounded-xl border border-border bg-card">
      {items.map((p) => (
        <div key={p.id} className="flex items-center border-b border-border pr-2 last:border-0">
          <Link to="/projects/$id" params={{ id: p.id }} onClick={onNavigate} className="flex min-h-12 min-w-0 flex-1 items-center justify-between gap-2 px-4 text-[15px] active:bg-muted">
            <span className="truncate">{projectName(p)}</span>
            <span className="text-sm text-muted-foreground/70">{p.open_tasks}</span>
          </Link>
          <ProjectMenu p={p} a={a} className="size-10" />
        </div>
      ))}
      {items.length === 0 && <p className="px-4 py-3 text-sm text-muted-foreground">Nothing here yet.</p>}
    </div>
  );
}

// MoreSections is the same pins and sections in the phone's More menu.
export function MoreSections({ onNavigate }: { onNavigate?: () => void }) {
  const a = useArrange();
  const title = "text-[13px] font-medium text-muted-foreground";
  return (
    <>
      {a.view.pins.length > 0 && <><h2 className={cn("mb-2 px-1", title)}>Pinned</h2><MoreList items={a.view.pins} a={a} onNavigate={onNavigate} /></>}
      {a.view.sections.map((s) => (
        <section key={s.id} aria-label={s.name}>
          <div className="mb-1 flex min-h-10 items-center gap-1 px-1">
            {a.naming === s.id ? <NameField id={s.id} name={s.name} a={a} className="h-10 text-base" /> : (
              <>
                <h2 className="min-w-0 flex-1">
                  <button type="button" aria-expanded={!s.collapsed} onClick={() => a.edit((l) => editSection(l, s.id, { collapsed: !s.collapsed }))} className={cn("flex min-h-10 max-w-full items-center gap-1", title)}>
                    <span className="truncate">{s.name}</span><ChevronDown className={cn("size-3.5 shrink-0 transition-transform", s.collapsed && "-rotate-90")} />
                  </button>
                </h2>
                <SectionMenu id={s.id} name={s.name} a={a} className="size-10" />
              </>
            )}
          </div>
          {!s.collapsed && <MoreList items={s.items} a={a} onNavigate={onNavigate} />}
        </section>
      ))}
    </>
  );
}

// PinProject is the pin on a project's own page.
export function PinProject({ p }: { p: Project }) {
  const { layout, edit } = useSidebar();
  const pinned = isPinned(layout, p.id);
  const label = pinned ? "Unpin from sidebar" : "Pin to sidebar";
  return (
    <Button type="button" variant="ghost" size="icon" aria-label={label} title={label} aria-pressed={pinned} onClick={() => edit((l) => (pinned ? unpin(l, p.id) : pin(l, item(p))))}>
      <Pin className={cn("size-4", pinned && "fill-current")} />
    </Button>
  );
}
