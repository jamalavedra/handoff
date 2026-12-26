import { useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { MessageSquarePlus, TextQuote, X } from "lucide-react";
import { toast } from "sonner";
import { locate, picked, type Passage } from "../passage";

// Commenting on part of a task's text or a note: PassageText offers it over a selection, PassageChip
// shows it while writing, and PassageQuote in the comment leads back to it.

// The passage picked on a task waits here for its chat, which may only open now.
let draft: { on: string; passage: Passage } | null = null;
const heard = new Set<() => void>();
export function setPassageDraft(on: string, passage: Passage | null) {
  draft = passage && { on, passage };
  heard.forEach((f) => f());
}
export const usePassageDraft = (on: string) => {
  const d = useSyncExternalStore((f) => { heard.add(f); return () => { heard.delete(f); }; }, () => draft);
  return d?.on === on ? d.passage : null;
};

const textNodes = (el: Node) => {
  const walk = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
  const out: Text[] = [];
  while (walk.nextNode()) out.push(walk.currentNode as Text);
  return out;
};

// PassageText wraps the text of a task or note (on is its id): select part of it to comment on that.
export function PassageText({ on, onPick, children }: { on: string; onPick?: (p: Passage) => void; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  const [spot, setSpot] = useState<{ p: Passage; top: number; left: number } | null>(null);
  const enabled = !!onPick;
  useEffect(() => {
    if (!enabled) return;
    let timer = 0;
    // On selectionchange, so a mouse, a finger and the keyboard all work; once it has settled.
    const check = () => {
      clearTimeout(timer);
      timer = window.setTimeout(() => {
        const el = ref.current, sel = window.getSelection();
        // Text being edited has its own selection: it isn't saved yet.
        const editing = (n: Node | null) => !!(n instanceof Element ? n : n?.parentElement)?.closest("[contenteditable=true], input, textarea");
        if (!el || !sel?.rangeCount || sel.isCollapsed || !el.contains(sel.anchorNode) || !el.contains(sel.focusNode) || editing(sel.anchorNode)) return setSpot(null);
        const range = sel.getRangeAt(0);
        const lead = document.createRange();
        lead.selectNodeContents(el);
        lead.setEnd(range.startContainer, range.startOffset);
        const p = picked(sel.toString(), lead.toString());
        if (!p) return setSpot(null);
        const r = range.getBoundingClientRect(), box = el.getBoundingClientRect();
        // Under it: a phone's own menu goes above.
        setSpot({ p, top: r.bottom - box.top + 8, left: Math.min(Math.max(r.left + r.width / 2 - box.left, 56), Math.max(box.width - 56, 56)) });
      }, 200);
    };
    document.addEventListener("selectionchange", check);
    return () => { clearTimeout(timer); document.removeEventListener("selectionchange", check); };
  }, [enabled]);
  return (
    <div ref={ref} data-passage-of={on} className="relative">
      {children}
      {spot && onPick && (
        <button
          type="button"
          style={{ top: spot.top, left: spot.left }}
          // Keep the selection while clicking.
          onPointerDown={(e) => e.preventDefault()}
          onClick={() => { onPick(spot.p); window.getSelection()?.removeAllRanges(); setSpot(null); }}
          className="absolute z-20 flex h-8 -translate-x-1/2 items-center gap-1.5 rounded-full border border-border bg-popover px-3 text-xs font-medium text-popover-foreground shadow-md outline-none select-none hover:bg-accent focus-visible:ring-[3px] focus-visible:ring-ring/50"
        >
          <MessageSquarePlus className="size-3.5" />Comment
        </button>
      )}
    </div>
  );
}

// showPassage scrolls to a passage and selects it. False when the text isn't on screen or doesn't say it.
function showPassage(on: string, p: Passage): boolean {
  const el = [...document.querySelectorAll<HTMLElement>("[data-passage-of]")].find((e) => e.dataset.passageOf === on);
  if (!el) return false;
  const nodes = textNodes(el);
  const at = locate(nodes.map((n) => n.data), p);
  if (!at) return false;
  const range = document.createRange();
  range.setStart(nodes[at.start.node], at.start.offset);
  range.setEnd(nodes[at.end.node], at.end.offset);
  const still = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
  range.startContainer.parentElement?.scrollIntoView({ block: "center", behavior: still ? "auto" : "smooth" });
  const sel = window.getSelection();
  sel?.removeAllRanges();
  sel?.addRange(range);
  return true;
}

// PassageQuote heads a comment about a passage. onShow makes the text visible first (a drawer over it).
export function PassageQuote({ on, p, onShow }: { on: string; p?: Passage; onShow?: () => void }) {
  if (!p) return null;
  const words = <span className="line-clamp-3">“{p.text}”</span>;
  if (p.changed) {
    return (
      <div className="mb-1 border-l-2 border-amber-400 pl-2 text-xs text-muted-foreground">
        {words}
        <span className="mt-0.5 block text-amber-700 dark:text-amber-400">The text has changed since.</span>
      </div>
    );
  }
  return (
    <button
      type="button"
      title="Show it in the text"
      onClick={() => {
        onShow?.();
        // A closing drawer gives the focus back first, which would drop the selection.
        window.setTimeout(() => { if (!showPassage(on, p)) toast("That part of the text isn't shown here"); }, onShow ? 350 : 0);
      }}
      className="mb-1 block w-full rounded-r-sm border-l-2 border-primary/40 pl-2 text-left text-xs text-muted-foreground outline-none transition-colors hover:border-primary hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/50"
    >
      {words}
    </button>
  );
}

// PassageChip sits above the composer while writing about a passage.
export function PassageChip({ p, onCancel }: { p: Passage; onCancel: () => void }) {
  return (
    <div className="flex w-full min-w-0 basis-full items-center gap-1.5 border-l-2 border-primary/40 py-0.5 pl-2 text-xs text-muted-foreground">
      <TextQuote className="size-3.5 shrink-0" />
      <span className="min-w-0 flex-1 truncate">About “{p.text}”</span>
      <button type="button" onClick={onCancel} aria-label="Comment on the whole text instead" title="Comment on the whole text instead" className="flex size-6 shrink-0 items-center justify-center rounded-full hover:bg-muted hover:text-foreground">
        <X className="size-3.5" />
      </button>
    </div>
  );
}
