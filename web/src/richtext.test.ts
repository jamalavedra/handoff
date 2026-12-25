import { test } from "node:test";
import assert from "node:assert/strict";
import { Window } from "happy-dom";

// Tiptap parses markdown through the DOM, so give node one before loading the editor.
const win = new Window();
const g = globalThis as Record<string, unknown>;
for (const k of ["window", "document", "navigator", "DOMParser", "Node", "HTMLElement", "Element", "getComputedStyle", "MutationObserver"]) g[k] ??= (win as unknown as Record<string, unknown>)[k];
const { Editor } = await import("@tiptap/core");
const { insertFile, richExtensions, toMarkdown, uploadsDone } = await import("./richtext.ts");

const load = (md: string) => new Editor({ extensions: richExtensions(), content: md });
const roundTrip = (md: string) => toMarkdown(load(md));

// What an agent typically leaves on a task: headings, a GFM comparison table, a checklist, lists,
// code, quotes and links. It must come back byte for byte.
const agentDoc = `# Research: vector databases

Compared **three** options for *our* use case. See [the docs](https://example.com/a_b) and \`pgvector\`.

## Comparison

| Option | Cost | Notes |
| --- | --- | --- |
| pgvector | $0 | Runs in **Postgres** |
| Pinecone | $70/mo | Managed, \`p1\` pods |
| Qdrant | $25/mo | Rust, [self-host](https://qdrant.tech) |

## Next steps

- [x] Benchmark recall
- [ ] Ask @Joan about the budget
  - [ ] Nested check

1. First
2. Second
   - nested bullet

> Quote with *emphasis*

#### Details

~~Dropped~~ Weaviate. ![chart](https://example.com/chart.png)

\`\`\`sql
select * from items where a < 3;
\`\`\`

---

Plain line with snake_case_name, 50% off, a < b and a URL https://x.com/a_b_c`;

test("an agent-written document survives load and save unchanged", () => {
  assert.equal(roundTrip(agentDoc), agentDoc);
});

test("saving twice is stable", () => {
  const once = roundTrip("Some _italic_ and __bold__\n\n* star bullet\n* another\n\n- [ ] a\n- [x] b");
  // A checklist right after a bullet list gets the other marker, or the two would merge when read back.
  assert.equal(once, "Some *italic* and **bold**\n\n- star bullet\n- another\n\n* [ ] a\n* [x] b");
  assert.equal(roundTrip(once), once);
});

test("edits serialize to markdown", () => {
  const e = load("- [ ] ship it\n\nhello");
  // Tick the checkbox the way a click does.
  e.state.doc.descendants((node, pos) => {
    if (node.type.name === "taskItem") e.commands.command(({ tr }) => { tr.setNodeMarkup(pos, undefined, { ...node.attrs, checked: true }); return true; });
  });
  e.commands.setTextSelection({ from: e.state.doc.content.size - 1, to: e.state.doc.content.size - 1 });
  e.commands.insertContent(" world");
  e.commands.setTextSelection({ from: e.state.doc.content.size - 6, to: e.state.doc.content.size - 1 });
  e.commands.toggleBold();
  assert.equal(toMarkdown(e), "- [x] ship it\n\nhello **world**");
});

test("tables keep pipes and line breaks inside one row", () => {
  const e = load("| a | b |\n| --- | --- |\n| x \\| y | z |");
  assert.equal(toMarkdown(e), "| a | b |\n| --- | --- |\n| x \\| y | z |");
  e.commands.setTextSelection(5); // after "a" in the first header cell
  e.commands.setHardBreak();
  e.commands.insertContent("c");
  assert.equal(toMarkdown(e), "| a c | b |\n| --- | --- |\n| x \\| y | z |");
});

test("a list mixing tasks and plain items becomes separate lists", () => {
  const once = roundTrip("- a\n- [ ] b\n- [x] c\n- d");
  assert.equal(once, "- a\n\n* [ ] b\n* [x] c\n\n- d");
  assert.equal(roundTrip(once), once);
});

test("empty body stays empty", () => {
  assert.equal(roundTrip(""), "");
});

test("blank lines inside a code fence are kept", () => {
  const doc = "Intro\n\n```\na\n\n\n\nb\n```\n\n- item\n\n  ```js\n  x\n  \n  \n  y\n  ```";
  assert.equal(roundTrip(doc), doc);
  const e = load(doc);
  e.commands.setTextSelection(6); // after "Intro"
  e.commands.insertContent("!");
  assert.equal(toMarkdown(e), doc.replace("Intro", "Intro!"));
});

test("with breaks, a task's plain lines stay lines and its markdown stays as written", () => {
  const loadB = (md: string) => new Editor({ extensions: richExtensions("", { breaks: true }), content: md });
  const rt = (md: string) => toMarkdown(loadB(md));
  const doc = "A relaxed launch party for **40–60 guests**.\nBudget first.\n\n## Venue shortlist\n\n- Pierlight Studio · Dogpatch\n- Juniper Gallery · Mission\n\nSee [the brief](https://example.com).";
  assert.equal(rt(doc), doc);
  assert.equal(rt(rt(doc)), doc);
  // Shift+Enter in the editor writes a plain new line, not a backslash break.
  const e = loadB("one");
  e.commands.setTextSelection(4);
  e.commands.setHardBreak();
  e.commands.insertContent("two");
  assert.equal(toMarkdown(e), "one\ntwo");
});

const settle = () => new Promise((r) => setTimeout(r));
const withUploads = (md: string) => {
  const sent: { file: File; finish: (f?: { id: string; name: string; content_type: string }) => void }[] = [];
  const upload = (file: File) => new Promise<{ id: string; name: string; content_type: string } | undefined>((finish) => sent.push({ file, finish }));
  const e = new Editor({ extensions: richExtensions("", { upload }), content: md });
  return { e, upload, sent, shown: () => e.view.dom.querySelectorAll(".upload-placeholder").length };
};

test("an uploaded image lands where it was put, even if the text moved meanwhile", async () => {
  const { e, upload, sent, shown } = withUploads("one two");
  assert.equal(uploadsDone(e), undefined);
  insertFile(e, upload, new File(["x"], "shot.png"), 5); // before "two"
  assert.equal(shown(), 1);
  assert.equal(toMarkdown(e), "one two"); // the placeholder is never saved
  e.commands.insertContentAt(1, "zero ");
  const done = uploadsDone(e);
  sent[0].finish({ id: "7", name: "shot.png", content_type: "image/png" });
  await done;
  assert.equal(toMarkdown(e), "zero one ![shot.png](/api/files/7)two");
  assert.equal(shown(), 0);
  await settle();
  assert.equal(uploadsDone(e), undefined);
});

test("other files and failed uploads leave the text alone", async () => {
  const { e, upload, sent, shown } = withUploads("text");
  for (const n of ["plan.pdf", "big.png"]) insertFile(e, upload, new File(["x"], n), 1);
  const done = uploadsDone(e);
  sent[0].finish({ id: "8", name: "plan.pdf", content_type: "application/pdf" });
  sent[1].finish();
  await done;
  assert.equal(toMarkdown(e), "text");
  assert.equal(shown(), 0);
});

test("pasting a picture uploads it; an editor closed meanwhile is left alone", async () => {
  const { e, sent } = withUploads("text");
  const paste = (types: string[]) => e.view.someProp("handlePaste", (f) => f(e.view, { clipboardData: { files: [new File(["x"], "image.png")], types, getData: () => "" } } as unknown as ClipboardEvent, null as never)) ?? false;
  assert.equal(paste(["text/plain", "text/html", "Files"]), false);
  assert.equal(paste(["Files"]), true);
  assert.equal(sent.length, 1);
  const done = uploadsDone(e);
  e.destroy();
  sent[0].finish({ id: "9", name: "image.png", content_type: "image/png" });
  await done;
});
