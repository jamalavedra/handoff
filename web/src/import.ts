// What the server says an import makes, or made (internal/core/importer.go).
export type ImportResult = {
  project: string; project_id?: string; new_project: boolean; new: number; existed: number; open: number; done: number; archived: number; dated: number;
  sections: string[]; labels: string[]; notes: string[];
  tasks: { title: string; section?: string; due?: string; repeat?: string; labels: string[]; status: string; todos?: number; exists?: boolean }[];
};

const count = (n: number, one: string) => `${n} ${one}${n === 1 ? "" : "s"}`;

// importSummary says in words what an import will make.
export function importSummary(r: ImportResult): string {
  const there = r.existed ? ` ${count(r.existed, "task")} already there ${r.existed === 1 ? "stays" : "stay"} as ${r.existed === 1 ? "it is" : "they are"}.` : "";
  if (!r.new) return `Nothing new for ${r.project}.${there}`;
  const kinds = [r.done && `${r.done} done`, r.archived && `${r.archived} archived`, r.dated && `${r.dated} with a due date`].filter(Boolean).join(", ");
  const extra = [r.sections.length && count(r.sections.length, "section"), r.labels.length && count(r.labels.length, "label")].filter(Boolean).join(" and ");
  return `${count(r.new, "task")}${kinds ? ` (${kinds})` : ""}${extra ? `, with ${extra},` : ""} will go into ${r.new_project ? "a new project, " : ""}${r.project}.${there}`;
}
