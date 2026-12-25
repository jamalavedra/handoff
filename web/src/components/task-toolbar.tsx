import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { ArrowUpDown, Calendar, CalendarCheck, Circle, Clock, Columns3, Eye, Flag, Grip, Group, Link2, List, ListFilter, ListPlus, PanelLeft, Pencil, Plus, Rows3, Search, SlidersHorizontal, SquarePlus, Table2, Tag, ToggleRight, Type, UserRound, X } from "lucide-react";
import { cn, type MemberRef, type Property } from "../lib";
import { activeFilters, builtinLabel, choosable, dateUnits, defaultPrefs, dueFilterLabel, emptyFilter, groupChoices, layoutLabel, noValue, rowsLabel, shownProps, sortLabel, statusFilterLabel, type Builtin, type DateUnit, type DueFilter, type Filter, type Layout, type ListPrefs, type Rows, type Sort } from "../tasklist";
import { useRows, type ListView } from "../hooks/use-list-view";
import { DropdownMenu, DropdownMenuCheckItem, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuSub, DropdownMenuSubContent, DropdownMenuSubTrigger, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { useTabs } from "./tabs";
import { useQuickAdd } from "./quickadd";

const priorityText = ["Urgent", "High", "Normal", "Low", "Someday"];
const toggle = <X,>(xs: X[], x: X) => (xs.includes(x) ? xs.filter((y) => y !== x) : [...xs, x]);

const sortIcon: Record<Sort, typeof Grip> = { manual: Grip, title: Type, status: Circle, due: CalendarCheck, created: Calendar, updated: Clock };

const layoutIcon: Record<Layout, typeof Grip> = { list: List, board: Columns3, table: Table2 };
const unitLabel: Record<DateUnit, string> = { day: "Day", week: "Week", month: "Month" };

const iconButton = "relative flex size-9 items-center justify-center rounded-full text-foreground/70 outline-none transition-colors hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/40 data-[state=open]:bg-accent data-[state=open]:text-foreground [&_svg]:size-[18px]";

// Menus of a project's own things can outgrow the screen.
const scrolls = "max-h-80 overflow-y-auto";

function Dot() {
  return <span aria-hidden className="absolute top-1.5 right-1.5 size-1.5 rounded-full bg-foreground" />;
}

// The sort choices, shared by the Sort button and Settings → Sort.
function SortItems({ prefs, onChange }: { prefs: ListPrefs; onChange: (p: Partial<ListPrefs>) => void }) {
  return (
    <>
      {(Object.keys(sortLabel) as Sort[]).map((s) => {
        const Icon = sortIcon[s];
        return <DropdownMenuCheckItem key={s} checked={prefs.sort === s} onSelect={() => onChange({ sort: s })}><Icon />{sortLabel[s]}</DropdownMenuCheckItem>;
      })}
    </>
  );
}

// The filters, shared by the Filter button and Settings → Filter: each kind opens its values to the
// side, and picking one keeps the menu open to pick more.
function FilterItems({ prefs, onChange, properties, people }: { prefs: ListPrefs; onChange: (p: Partial<ListPrefs>) => void; properties: Property[]; people: MemberRef[] }) {
  const f = prefs.filter;
  const set = (patch: Partial<Filter>) => onChange({ filter: { ...f, ...patch } });
  const count = (n: number) => (n ? <span className="tabular-nums">{n}</span> : undefined);
  return (
    <>
      <DropdownMenuSub>
        <DropdownMenuSubTrigger value={count(f.status.length)}><Circle />Status</DropdownMenuSubTrigger>
        <DropdownMenuSubContent>
          {(["open", "in_progress"] as const).map((s) => <DropdownMenuCheckItem key={s} keepOpen checked={f.status.includes(s)} onSelect={() => set({ status: toggle(f.status, s) })}>{statusFilterLabel[s]}</DropdownMenuCheckItem>)}
        </DropdownMenuSubContent>
      </DropdownMenuSub>
      <DropdownMenuSub>
        <DropdownMenuSubTrigger value={count(f.due.length)}><CalendarCheck />Due date</DropdownMenuSubTrigger>
        <DropdownMenuSubContent>
          {(Object.keys(dueFilterLabel) as DueFilter[]).map((d) => <DropdownMenuCheckItem key={d} keepOpen checked={f.due.includes(d)} onSelect={() => set({ due: toggle(f.due, d) })}>{dueFilterLabel[d]}</DropdownMenuCheckItem>)}
        </DropdownMenuSubContent>
      </DropdownMenuSub>
      <DropdownMenuSub>
        <DropdownMenuSubTrigger value={count(f.priority.length)}><Flag />Priority</DropdownMenuSubTrigger>
        <DropdownMenuSubContent>
          {priorityText.map((label, i) => <DropdownMenuCheckItem key={i} keepOpen checked={f.priority.includes(i)} onSelect={() => set({ priority: toggle(f.priority, i) })}>{label}</DropdownMenuCheckItem>)}
        </DropdownMenuSubContent>
      </DropdownMenuSub>
      {properties.filter((p) => p.type === "person" || p.options?.length).map((p) => {
        const picked = f.props[p.id] ?? [];
        const choices = p.type === "person" ? people.map((m) => ({ key: m.id, label: m.name })) : p.options!.map((o) => ({ key: o, label: o }));
        return (
          <DropdownMenuSub key={p.id}>
            <DropdownMenuSubTrigger value={count(picked.length)}>{p.type === "person" ? <UserRound /> : <Tag />}<span className="truncate">{p.name}</span></DropdownMenuSubTrigger>
            <DropdownMenuSubContent className={scrolls}>
              {[...choices, { key: noValue, label: "Not set" }].map((c) => <DropdownMenuCheckItem key={c.key} keepOpen checked={picked.includes(c.key)} onSelect={() => set({ props: { ...f.props, [p.id]: toggle(picked, c.key) } })}><span className="truncate">{c.label}</span></DropdownMenuCheckItem>)}
            </DropdownMenuSubContent>
          </DropdownMenuSub>
        );
      })}
      {activeFilters(f) > 0 && (
        <>
          <DropdownMenuSeparator />
          <DropdownMenuItem onSelect={() => onChange({ filter: emptyFilter })}><X />Clear filters</DropdownMenuItem>
        </>
      )}
    </>
  );
}

// The ways to group: a date also chooses how much time a group covers.
function GroupItems({ prefs, onChange, properties }: { prefs: ListPrefs; onChange: (p: Partial<ListPrefs>) => void; properties: Property[] }) {
  const [key, unit] = prefs.group_by.split(":");
  const choices = groupChoices(properties);
  // The order of the groups belongs to what they were grouped by.
  const set = (group_by: string) => { if (group_by !== prefs.group_by) onChange({ group_by, columns: [] }); };
  const byDate = choices.find((c) => c.key === key)?.date;
  return (
    <>
      {prefs.layout !== "board" && <DropdownMenuCheckItem checked={!key} onSelect={() => set("")}>None</DropdownMenuCheckItem>}
      {choices.map((c) => <DropdownMenuCheckItem key={c.key} keepOpen={c.date} checked={(key || (prefs.layout === "board" ? "status" : "")) === c.key} onSelect={() => { if (c.key !== key) set(c.date && c.key !== "due" ? `${c.key}:week` : c.key); }}><span className="truncate">{c.label}</span></DropdownMenuCheckItem>)}
      {byDate && (
        <>
          <DropdownMenuSeparator />
          {key === "due" && <DropdownMenuCheckItem checked={!unit} onSelect={() => set("due")}>Overdue, today, upcoming</DropdownMenuCheckItem>}
          {dateUnits.map((u) => <DropdownMenuCheckItem key={u} checked={unit === u} onSelect={() => set(`${key}:${u}`)}>{unitLabel[u]}</DropdownMenuCheckItem>)}
        </>
      )}
    </>
  );
}

// TaskToolbar is the top right of a task list: search, Sort, Filter, View settings, Copy link and
// New. A project's list passes its properties, and onEdit and onEditProperties to change the project.
export function TaskToolbar({ view, layouts, query, onQuery, properties = [], people, onEdit, onEditProperties, onSavePage }: {
  view: ListView;
  layouts: Layout[];
  query: string;
  onQuery: (q: string) => void;
  properties?: Property[];
  people: MemberRef[];
  onEdit?: () => void;
  onEditProperties?: () => void;
  onSavePage?: () => void;
}) {
  const { prefs, change: onChange, link } = view;
  const [rows, setRows] = useRows();
  const LayoutIcon = layoutIcon[prefs.layout];
  const n = activeFilters(prefs.filter);
  const tabs = useTabs();
  const quick = useQuickAdd();
  const [searching, setSearching] = useState(!!query);
  const search = useRef<HTMLInputElement>(null);
  useEffect(() => { if (searching) search.current?.focus(); }, [searching]);
  const copyLink = () => {
    const url = `${window.location.origin}${link}`;
    navigator.clipboard?.writeText(url).then(() => toast("Link copied", { description: url }), () => toast.error("Couldn't copy the link"));
  };
  const shown = shownProps(prefs, properties);
  const label = (k: string) => builtinLabel[k as Builtin] ?? properties.find((p) => p.id === k)?.name;
  const groupedBy = groupChoices(properties).find((c) => c.key === (prefs.group_by.split(":")[0] || (prefs.layout === "board" ? "status" : "")))?.label;

  return (
    <div className="flex items-center gap-0.5">
      {searching ? (
        <div className="mr-1 flex h-9 items-center gap-1.5 rounded-full bg-accent pr-1 pl-3 motion-safe:animate-in motion-safe:fade-in-0">
          <Search className="size-4 shrink-0 text-muted-foreground" />
          <input
            ref={search}
            value={query}
            onChange={(e) => onQuery(e.target.value)}
            onKeyDown={(e) => { if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); onQuery(""); setSearching(false); } }}
            onBlur={() => { if (!query) setSearching(false); }}
            placeholder="Search tasks"
            aria-label="Search tasks"
            className="w-32 bg-transparent text-sm outline-none placeholder:text-muted-foreground/70 sm:w-44"
          />
          <button type="button" aria-label="Close search" onClick={() => { onQuery(""); setSearching(false); }} className="flex size-7 items-center justify-center rounded-full text-muted-foreground hover:bg-foreground/10"><X className="size-3.5" /></button>
        </div>
      ) : (
        <button type="button" aria-label="Search" title="Search" onClick={() => setSearching(true)} className={iconButton}><Search /></button>
      )}

      <DropdownMenu>
        <DropdownMenuTrigger aria-label={`Sort: ${sortLabel[prefs.sort]}`} title="Sort" className={iconButton}><ArrowUpDown />{prefs.sort !== defaultPrefs.sort && <Dot />}</DropdownMenuTrigger>
        <DropdownMenuContent className="w-60"><SortItems prefs={prefs} onChange={onChange} /></DropdownMenuContent>
      </DropdownMenu>

      <DropdownMenu>
        <DropdownMenuTrigger aria-label={n ? `Filter, ${n} on` : "Filter"} title="Filter" className={iconButton}>
          <ListFilter />
          {n > 0 && <span className="absolute top-0.5 right-0.5 flex h-4 min-w-4 items-center justify-center rounded-full bg-foreground px-1 text-[10px] font-semibold text-background tabular-nums">{n}</span>}
        </DropdownMenuTrigger>
        <DropdownMenuContent className="w-56"><FilterItems prefs={prefs} onChange={onChange} properties={properties} people={people} /></DropdownMenuContent>
      </DropdownMenu>

      <DropdownMenu>
        <DropdownMenuTrigger aria-label="View settings" title="View settings" className={iconButton}><SlidersHorizontal /></DropdownMenuTrigger>
        <DropdownMenuContent className="w-64">
          <DropdownMenuLabel>View settings</DropdownMenuLabel>
          <DropdownMenuSub>
            <DropdownMenuSubTrigger value={layoutLabel[prefs.layout]}><LayoutIcon />Layout</DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              {layouts.map((l) => {
                const Icon = layoutIcon[l];
                // Each layout has its own idea of what to show, so a choice made for one doesn't carry over.
                return <DropdownMenuCheckItem key={l} checked={prefs.layout === l} onSelect={() => onChange({ layout: l, visible: null })}><Icon />{layoutLabel[l]}</DropdownMenuCheckItem>;
              })}
            </DropdownMenuSubContent>
          </DropdownMenuSub>
          <DropdownMenuSub>
            <DropdownMenuSubTrigger value={<span className="max-w-24 truncate">{groupedBy ?? "None"}</span>}><Group />Group by</DropdownMenuSubTrigger>
            <DropdownMenuSubContent className={cn("w-60", scrolls)}><GroupItems prefs={prefs} onChange={onChange} properties={properties} /></DropdownMenuSubContent>
          </DropdownMenuSub>
          <DropdownMenuSub>
            <DropdownMenuSubTrigger value={rowsLabel[rows]}><Rows3 />Rows</DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              {(Object.keys(rowsLabel) as Rows[]).map((r) => <DropdownMenuCheckItem key={r} checked={rows === r} onSelect={() => setRows(r)}>{rowsLabel[r]}</DropdownMenuCheckItem>)}
            </DropdownMenuSubContent>
          </DropdownMenuSub>
          <DropdownMenuSub>
            <DropdownMenuSubTrigger value={prefs.visible ? `${shown.length} shown` : undefined}><ToggleRight />Properties</DropdownMenuSubTrigger>
            <DropdownMenuSubContent className={scrolls}>
              {choosable(prefs.layout, properties).map((k) => <DropdownMenuCheckItem key={k} keepOpen checked={shown.includes(k)} onSelect={() => onChange({ visible: toggle(shown, k) })}><span className="truncate">{label(k)}</span></DropdownMenuCheckItem>)}
            </DropdownMenuSubContent>
          </DropdownMenuSub>
          <DropdownMenuSub>
            <DropdownMenuSubTrigger value={n ? <span className="tabular-nums">{n}</span> : undefined}><ListFilter />Filter</DropdownMenuSubTrigger>
            <DropdownMenuSubContent className="w-56"><FilterItems prefs={prefs} onChange={onChange} properties={properties} people={people} /></DropdownMenuSubContent>
          </DropdownMenuSub>
          <DropdownMenuSub>
            <DropdownMenuSubTrigger value={sortLabel[prefs.sort]}><ArrowUpDown />Sort</DropdownMenuSubTrigger>
            <DropdownMenuSubContent className="w-60"><SortItems prefs={prefs} onChange={onChange} /></DropdownMenuSubContent>
          </DropdownMenuSub>
          <DropdownMenuCheckItem keepOpen checked={prefs.show_done} onSelect={() => onChange({ show_done: !prefs.show_done })}><Eye />Completed tasks</DropdownMenuCheckItem>
          <DropdownMenuSeparator />
          <DropdownMenuLabel>List settings</DropdownMenuLabel>
          {onEdit && <DropdownMenuItem onSelect={onEdit}><Pencil />Edit list</DropdownMenuItem>}
          {onEditProperties && <DropdownMenuItem onSelect={onEditProperties}><ListPlus />Edit properties</DropdownMenuItem>}
          {onSavePage && <DropdownMenuItem onSelect={onSavePage}><PanelLeft />Save as page</DropdownMenuItem>}
          <DropdownMenuItem onSelect={copyLink}><Link2 />Copy link</DropdownMenuItem>
          {tabs && <DropdownMenuItem onSelect={() => tabs.openInTab(link)}><SquarePlus />Open in new tab</DropdownMenuItem>}
        </DropdownMenuContent>
      </DropdownMenu>

      <button type="button" aria-label="Copy link" title="Copy link" onClick={copyLink} className={cn(iconButton, "max-sm:hidden")}><Link2 /></button>
      <button type="button" onClick={() => quick.open()} title="New task (N)" className="ml-1 flex h-9 items-center gap-1.5 rounded-full px-3 text-sm font-medium text-foreground transition-colors hover:bg-accent max-md:hidden">
        <Plus className="size-4" />New
      </button>
    </div>
  );
}
