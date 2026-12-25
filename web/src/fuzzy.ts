// Fuzzy matching for what the browser already has: the command menu's pages, actions and pickers.
// Tasks, notes, people and projects are matched by the server (internal/core/search.go).

// within1 reports whether one edit (a wrong, missing, extra or swapped letter) turns a into b.
function within1(a: string, b: string): boolean {
  if (Math.abs(a.length - b.length) > 1) return false;
  let i = 0;
  while (i < a.length && a[i] === b[i]) i++;
  const [ra, rb] = [a.slice(i), b.slice(i)];
  return ra.slice(1) === rb.slice(1) || ra === rb.slice(1) || ra.slice(1) === rb
    || (ra.length > 1 && ra[0] === rb[1] && ra[1] === rb[0] && ra.slice(2) === rb.slice(2));
}

const words = (s: string) => s.toLowerCase().split(/[^\p{L}\p{N}]+/u).filter(Boolean);

function wordScore(q: string, ws: string[]): number {
  let best = 0;
  for (const w of ws) {
    if (w.startsWith(q)) return 1;
    // Typing isn't finished: compare with as much of the word as could be there by now.
    if (q.length >= 4 && [q.length - 1, q.length, q.length + 1].some((n) => within1(q, w.slice(0, n)))) best = 0.7;
  }
  return best;
}

// score is how well text answers query, from 0 (no match) to 1. Every word of the query has to match.
export function score(query: string, text: string): number {
  const q = query.trim().toLowerCase();
  if (!q) return 1;
  const at = text.toLowerCase().indexOf(q);
  if (at === 0) return 1;
  const ws = words(text);
  if (at > 0) return ws.some((w) => w.startsWith(q)) ? 0.95 : 0.8;
  const initials = q.length > 1 && ws.map((w) => w[0]).join("").startsWith(q) ? 0.75 : 0;
  const each = words(q).map((w) => wordScore(w, ws));
  const all = each.length && each.every(Boolean) ? 0.9 * (each.reduce((a, b) => a + b, 0) / each.length) : 0;
  return Math.max(initials, all);
}

// ranked keeps the items that match, best first; equal ones keep their order.
export function ranked<T>(items: T[], query: string, label: (t: T) => string): T[] {
  return items
    .map((item) => ({ item, s: score(query, label(item)) }))
    .filter((x) => x.s > 0)
    .sort((a, b) => b.s - a.s)
    .map((x) => x.item);
}
