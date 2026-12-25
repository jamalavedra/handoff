import { Extension, type Editor, type Extensions } from "@tiptap/core";
import StarterKit from "@tiptap/starter-kit";
import Text from "@tiptap/extension-text";
import HardBreak from "@tiptap/extension-hard-break";
import BulletList from "@tiptap/extension-bullet-list";
import Image from "@tiptap/extension-image";
import Link from "@tiptap/extension-link";
import Placeholder from "@tiptap/extension-placeholder";
import TaskList from "@tiptap/extension-task-list";
import TaskItem from "@tiptap/extension-task-item";
import Table from "@tiptap/extension-table";
import TableRow from "@tiptap/extension-table-row";
import TableCell from "@tiptap/extension-table-cell";
import TableHeader from "@tiptap/extension-table-header";
import { Plugin, PluginKey } from "@tiptap/pm/state";
import { Decoration, DecorationSet } from "@tiptap/pm/view";
import { Markdown } from "tiptap-markdown";
import { fileUrl, isImage, pastedFiles, type AttachedFile } from "./files.ts";

// The task body is stored as plain markdown (agents read and write it over the API); the editor is a
// view on it. Everything here is about keeping load -> edit -> save lossless for what agents write:
// GFM tables, task lists, headings, code, quotes and links.

type PMNode = { type: { name: string }; text?: string };
type Parent = { childCount: number; child: (i: number) => PMNode };
type State = {
  text: (s: string) => void;
  write: (s: string) => void;
  esc: (s: string) => string;
  renderList: (node: PMNode, indent: string, marker: () => string) => void;
  inTable?: boolean;
};

// tiptap-markdown turns < and > in text into &lt; &gt; (it assumes HTML rendering). Bodies never
// render raw HTML, so keep them as typed: "a < b" stays readable for agents. In a table cell a bare
// | would start a new column.
const PlainText = Text.extend({
  addStorage: () => ({
    markdown: {
      serialize: (state: State, node: PMNode) => (state.inTable ? state.write(state.esc(node.text ?? "").replace(/\|/g, "\\|")) : state.text(node.text ?? "")),
    },
  }),
});

// Two bullet lists in a row (say, notes then a checklist) would merge into one when read back, so
// alternate the marker between neighbours: - then * then - again.
const bullets = (n: PMNode) => n.type.name === "bulletList" || n.type.name === "taskList";
function serializeBullets(state: State, node: PMNode, parent: Parent, index: number) {
  let n = 0;
  for (let i = index - 1; i >= 0 && bullets(parent.child(i)); i--) n++;
  state.renderList(node, "  ", () => (n % 2 ? "* " : "- "));
}
const Bullets = BulletList.extend({ addStorage: () => ({ markdown: { serialize: serializeBullets } }) });
const Tasks = TaskList.extend({ addStorage: () => ({ markdown: { serialize: serializeBullets } }) });

// A line break inside a table cell would end the row in GFM; write a space there instead. With
// `breaks` (a task's text, where every line break counts) a break is just a new line.
const lineBreak = (breaks: boolean) => HardBreak.extend({
  addStorage: () => ({
    markdown: {
      serialize(state: State, _node: unknown, parent: { childCount: number; child: (i: number) => unknown }, index: number) {
        if (state.inTable) return state.write(" ");
        for (let i = index + 1; i < parent.childCount; i++) if ((parent.child(i) as { type: { name: string } }).type.name !== "hardBreak") return state.write(breaks ? "\n" : "\\\n");
      },
    },
  }),
});

// GFM cells hold one line, so cells hold one paragraph (Enter in a cell can't split it). Anything
// richer would fall back to an HTML table, which bodies don't render.
const Cell = TableCell.extend({ content: "paragraph" });
const HeaderCell = TableHeader.extend({ content: "paragraph" });

// Checklists: they go loose (blank line between items) without a "tight" attribute, which
// tiptap-markdown only adds to bullet and ordered lists. And a list that mixes "- [ ] task" and
// "- plain" items is split into a checklist and a bullet list, which the editor can hold.
const Checklists = Extension.create({
  name: "checklists",
  addGlobalAttributes: () => [{ types: ["taskList"], attributes: { tight: { default: true, rendered: false } } }],
  addStorage: () => ({
    markdown: {
      parse: {
        updateDOM(root: HTMLElement) {
          root.querySelectorAll("ul.contains-task-list").forEach((ul) => {
            const runs: HTMLElement[][] = [];
            for (const li of [...ul.children] as HTMLElement[]) {
              const last = runs.at(-1);
              if (last && last[0].classList.contains("task-list-item") === li.classList.contains("task-list-item")) last.push(li);
              else runs.push([li]);
            }
            if (runs.length < 2) return;
            for (const run of runs) {
              const list = document.createElement("ul");
              list.setAttribute("data-tight", "true");
              if (run[0].classList.contains("task-list-item")) { list.className = "contains-task-list"; list.setAttribute("data-type", "taskList"); }
              list.append(...run);
              ul.before(list);
            }
            ul.remove();
          });
        },
      },
    },
  }),
});

// Keep a paragraph after a closing table, code block, list or quote so there's always somewhere to
// click and keep writing. An empty one serializes to nothing.
const TrailingParagraph = Extension.create({
  name: "trailingParagraph",
  addProseMirrorPlugins: () => [
    new Plugin({
      appendTransaction: (_trs, _old, state) =>
        state.doc.lastChild?.type.name === "paragraph" ? null : state.tr.insert(state.doc.content.size, state.schema.nodes.paragraph.create()),
    }),
  ],
});

// Pictures from elsewhere show as links while editing too: loading them would tell their host who
// read the text. The markdown keeps the image as written.
const OwnImages = Image.extend({
  renderHTML({ node, HTMLAttributes }) {
    const src = String(node.attrs.src ?? "");
    if (/^\/(?!\/)/.test(src)) return ["img", HTMLAttributes];
    return ["a", { href: src, target: "_blank", rel: "noreferrer noopener" }, String(node.attrs.alt || "Image")];
  },
});

// FileUpload attaches a file and says what it became, or undefined if that failed.
export type FileUpload = (file: File) => Promise<AttachedFile | undefined>;

type Mark = { add?: { id: object; pos: number; name: string }; remove?: object };
const placeholders = new PluginKey<DecorationSet>("uploads");

// Files pasted into or dropped on the text are uploaded; images show where they landed, with a
// placeholder there meanwhile that moves along with the text around it.
const FileUploads = Extension.create<{ upload?: FileUpload }, { pending: Set<Promise<void>> }>({
  name: "fileUploads",
  addStorage: () => ({ pending: new Set() }),
  addProseMirrorPlugins() {
    const { editor } = this;
    const { upload } = this.options;
    if (!upload) return [];
    return [
      new Plugin<DecorationSet>({
        key: placeholders,
        state: {
          init: () => DecorationSet.empty,
          apply(tr, set) {
            const { add, remove } = (tr.getMeta(placeholders) ?? {}) as Mark;
            let next = set.map(tr.mapping, tr.doc);
            if (add) {
              const el = document.createElement("span");
              el.className = "upload-placeholder";
              el.textContent = `Uploading ${add.name}…`;
              next = next.add(tr.doc, [Decoration.widget(add.pos, el, { id: add.id })]);
            }
            return remove ? next.remove(next.find(undefined, undefined, (s) => s.id === remove)) : next;
          },
        },
        props: {
          decorations: (state) => placeholders.getState(state),
          handlePaste(view, e) {
            const files = pastedFiles(e.clipboardData);
            files.forEach((f) => insertFile(editor, upload, f, view.state.selection.from));
            return files.length > 0;
          },
          handleDrop(view, e, _slice, moved) {
            const files = moved ? [] : Array.from(e.dataTransfer?.files ?? []);
            const pos = view.posAtCoords({ left: e.clientX, top: e.clientY })?.pos ?? view.state.selection.from;
            files.forEach((f) => insertFile(editor, upload, f, pos));
            return files.length > 0;
          },
        },
      }),
    ];
  },
});

const pendingUploads = (editor: Editor) => (editor.storage as { fileUploads: { pending: Set<Promise<void>> } }).fileUploads.pending;

// insertFile uploads a file and puts it at pos if it's an image; other files are only attached.
export function insertFile(editor: Editor, upload: FileUpload, file: File, pos: number) {
  const id = {};
  const mark = (m: Mark) => editor.state.tr.setMeta(placeholders, m);
  editor.view.dispatch(mark({ add: { id, pos, name: file.name } }));
  const pending = pendingUploads(editor);
  const done = upload(file).then((f) => {
    if (editor.isDestroyed) return;
    const at = placeholders.getState(editor.state)?.find(undefined, undefined, (s) => s.id === id)[0]?.from;
    const tr = mark({ remove: id });
    // Nowhere to put it if the text around it was deleted meanwhile.
    if (f && isImage(f) && at !== undefined) tr.replaceRangeWith(at, at, editor.schema.nodes.image.create({ src: fileUrl(f.id), alt: f.name }));
    editor.view.dispatch(tr);
  }).finally(() => pending.delete(done));
  pending.add(done);
}

// uploadsDone waits for the files on their way into the text; undefined when there are none.
export function uploadsDone(editor: Editor): Promise<unknown> | undefined {
  const pending = pendingUploads(editor);
  return pending.size ? Promise.all(pending) : undefined;
}

// breaks: a single line break is a line break, read and written as one (a task's text is often
// plain lines). Without it, markdown's own rule: lines in a paragraph run together.
export function richExtensions(placeholder = "", { breaks = false, upload }: { breaks?: boolean; upload?: FileUpload } = {}): Extensions {
  return [
    StarterKit.configure({ text: false, hardBreak: false, bulletList: false }),
    PlainText,
    lineBreak(breaks),
    Bullets,
    Link.configure({ openOnClick: false, autolink: true, linkOnPaste: true, HTMLAttributes: { rel: "noreferrer noopener", target: "_blank" } }),
    OwnImages.configure({ inline: true }),
    FileUploads.configure({ upload }),
    Placeholder.configure({ placeholder }),
    Tasks,
    TaskItem.configure({ nested: true }),
    Checklists,
    Table.configure({ resizable: false }),
    TableRow,
    HeaderCell,
    Cell,
    TrailingParagraph,
    Markdown.configure({ html: false, tightLists: true, bulletListMarker: "-", linkify: false, breaks, transformPastedText: true, transformCopiedText: true }),
  ];
}

// toMarkdown reads the editor back as the markdown we store. Runs of blank lines between blocks
// collapse to one; inside a code fence they're content and stay as they are.
export function toMarkdown(editor: Editor): string {
  const md = (editor.storage as { markdown: { getMarkdown: () => string } }).markdown.getMarkdown();
  const out: string[] = [];
  let fence = "";
  for (const line of md.split("\n")) {
    const m = /^\s*(`{3,}|~{3,})(.*)$/.exec(line);
    if (fence) {
      if (m && m[1][0] === fence[0] && m[1].length >= fence.length && !m[2].trim()) fence = "";
    } else if (m) fence = m[1];
    else if (line === "" && out.at(-1) === "" && out.at(-2) === "") continue;
    out.push(line);
  }
  return out.join("\n").trim();
}
