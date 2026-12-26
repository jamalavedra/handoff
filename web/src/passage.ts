// Finding the passage a comment is about in the text as it's shown: by its letters and digits alone, as
// the server matches it (core/passages.go), so spacing, marks and line breaks make no difference.

export type Passage = { text: string; before?: string; changed?: boolean };

// maxPassage is the most the server takes.
export const maxPassage = 500;
const maxBefore = 60;

const isKey = (ch: string) => /[\p{L}\p{Nd}]/u.test(ch);
const keyOf = (s: string) => [...s].filter(isKey).join("").toLowerCase();

export type Spot = { node: number; offset: number };

// locate finds a passage in a run of text nodes: where it starts and ends, or null when it isn't there.
// When it's there more than once, the one with the right words before it.
export function locate(nodes: string[], p: Passage): { start: Spot; end: Spot } | null {
  const want = keyOf(p.text);
  if (!want) return null;
  let key = "";
  const at: { node: number; offset: number; size: number }[] = []; // where each character of key is
  nodes.forEach((text, node) => {
    let offset = 0;
    for (const ch of text) {
      if (isKey(ch)) for (const k of ch.toLowerCase()) for (let i = 0; i < k.length; i++) { key += k[i]; at.push({ node, offset, size: ch.length }); }
      offset += ch.length;
    }
  });
  const before = keyOf(p.before ?? "");
  let found = -1;
  for (let i = key.indexOf(want); i >= 0; i = key.indexOf(want, i + 1)) {
    if (found < 0) found = i;
    if (key.slice(0, i).endsWith(before)) { found = i; break; }
  }
  if (found < 0) return null;
  const a = at[found], b = at[found + want.length - 1];
  return { start: { node: a.node, offset: a.offset }, end: { node: b.node, offset: b.offset + b.size } };
}

// picked is what a selection says about itself: the words, and a few before them. Null when there is
// nothing to comment on, or too much.
export function picked(text: string, before: string): Passage | null {
  const t = text.replace(/\s+/g, " ").trim();
  if (!keyOf(t) || [...t].length > maxPassage) return null;
  return { text: t, before: [...before.replace(/\s+/g, " ").trim()].slice(-maxBefore).join("") };
}
