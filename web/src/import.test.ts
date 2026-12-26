import test from "node:test";
import assert from "node:assert/strict";
import { importSummary, type ImportResult } from "./import.ts";

const r: ImportResult = { project: "Home", new_project: true, new: 3, existed: 0, open: 3, done: 0, archived: 0, dated: 0, sections: [], labels: [], notes: [], tasks: [] };

test("what an import will make, in words", () => {
  assert.equal(importSummary(r), "3 tasks will go into a new project, Home.");
  assert.equal(importSummary({ ...r, new: 1, new_project: false, done: 1, dated: 1, sections: ["A"], labels: ["x", "y"], existed: 1 }),
    "1 task (1 done, 1 with a due date), with 1 section and 2 labels, will go into Home. 1 task already there stays as it is.");
  assert.equal(importSummary({ ...r, new: 0, existed: 4 }), "Nothing new for Home. 4 tasks already there stay as they are.");
});
