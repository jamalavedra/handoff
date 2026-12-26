import assert from "node:assert/strict";
import { test } from "node:test";
import { ranked, score } from "./fuzzy.ts";

const pages = ["My tasks", "Notifications", "Team", "Projects", "Automations", "Agents", "Activity", "Trash", "Settings"];
const find = (q: string) => ranked(pages, q, (p) => p);

test("typos, swapped and missing letters still find the page", () => {
  assert.equal(find("setings")[0], "Settings");
  assert.equal(find("porjects")[0], "Projects");
  assert.equal(find("notificatons")[0], "Notifications");
  assert.equal(find("autmo")[0], "Automations"); // while still typing
});

test("initials and words in any order", () => {
  assert.equal(score("tm", "Theme: match device") > 0, true);
  assert.equal(score("dark theme", "Theme: dark") > 0, true);
  assert.equal(score("mt", "My tasks") > 0, true);
});

test("the start of the text beats the start of a word, then the middle, then a typo", () => {
  const s = [score("task", "Task list"), score("task", "My tasks"), score("ask", "My tasks"), score("tsak", "My tasks")];
  assert.deepEqual([...s].sort((a, b) => b - a), s);
  assert.equal(new Set(s).size, 4);
});

test("no match, short typos and half-matching queries are left out", () => {
  assert.deepEqual(find("zebra"), []);
  assert.equal(score("taem", "Trash"), 0);
  assert.equal(score("tex", "Team"), 0);
  assert.equal(score("my zebra", "My tasks"), 0);
  assert.equal(score("!!", "My tasks"), 0);
});

test("an empty query keeps everything in order", () => {
  assert.deepEqual(find("  "), pages);
  assert.deepEqual(ranked([], "x", String), []);
});
