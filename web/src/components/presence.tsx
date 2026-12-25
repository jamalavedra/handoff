import { ago, cn } from "../lib";
import { onlookers, type Here, type Viewed } from "../presence";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Avatar } from "./app";

// Presence shows who else is on a task or note: in colour while they're looking at it, grey for who
// opened it before. Pressing it lists everyone with when they last did.
export function Presence({ here, viewed }: { here?: Here[]; viewed?: Viewed[] }) {
  const all = onlookers(here, viewed);
  if (!all.length) return null;
  const now = all.filter((o) => o.here).map((o) => o.member.name);
  const last = all.find((o) => !o.here);
  const line = now.length ? `${now.length > 2 ? `${now[0]} and ${now.length - 1} others` : now.join(" and ")} ${now.length === 1 ? "is" : "are"} here` : `Viewed by ${last!.member.name} · ${ago(last!.at)}`;
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button type="button" aria-label={`${line}. Show who viewed this`} title={line} className="mr-1 flex min-h-9 min-w-0 items-center gap-2 rounded-full px-1.5 text-xs text-muted-foreground outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring">
          <span className="hidden truncate sm:inline">{line}</span>
          <span className="flex shrink-0 items-center -space-x-1.5">
            {all.slice(0, 3).map((o) => <Avatar key={o.member.id} m={o.member} className={cn("ring-2 ring-background", o.here ? "bg-blue-100 text-blue-800 dark:bg-blue-500/30 dark:text-blue-200" : "opacity-50 grayscale")} />)}
            {all.length > 3 && <span className="inline-flex size-6 items-center justify-center rounded-full bg-accent text-[10px] font-semibold text-foreground/70 ring-2 ring-background">+{all.length - 3}</span>}
          </span>
        </button>
      </PopoverTrigger>
      <PopoverContent align="end" className="max-h-80 w-64 overflow-y-auto p-2">
        <ul aria-label="Viewed by" className="flex flex-col">
          {all.map((o) => (
            <li key={o.member.id} className="flex items-center gap-2 px-1.5 py-1.5 text-sm">
              <Avatar m={o.member} className={o.here ? "" : "opacity-50 grayscale"} />
              <span className="min-w-0 flex-1 truncate">{o.member.name}{o.member.guest && <span className="text-muted-foreground"> (guest)</span>}</span>
              <span className="shrink-0 text-xs text-muted-foreground">{o.here ? "Here now" : ago(o.at)}</span>
            </li>
          ))}
        </ul>
      </PopoverContent>
    </Popover>
  );
}
