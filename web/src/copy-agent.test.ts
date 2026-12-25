import { test } from "node:test";
import assert from "node:assert/strict";
import { agentBlock } from "./copy-agent.ts";

const origin = "https://acme.example.com";

test("a task's block names it and the tool that reads it", () => {
  assert.equal(
    agentBlock({ kind: "task", id: "acme-7f3a", title: "Send the contract" }, origin),
    "Task: Send the contract\nURL: https://acme.example.com/tasks/acme-7f3a\nID: acme-7f3a\n\nUse the Handoff MCP tool get_task with id acme-7f3a to read it.",
  );
});

test("a note's block points at get_note", () => {
  const b = agentBlock({ kind: "note", id: "acme-n1", title: "Prefs" }, origin);
  assert.match(b, /^Note: Prefs\nURL: https:\/\/acme\.example\.com\/notes\/acme-n1\n/);
  assert.match(b, /get_note with id acme-n1/);
});

test("a message's block quotes it whole, with its id", () => {
  const b = agentBlock({ kind: "task", id: "acme-1", title: "T", message: { id: "c1", author: "Bob", body: "one\n\ntwo" } }, origin);
  assert.ok(b.includes("Message from Bob (comment id c1):\n> one\n>\n> two\n\nUse the Handoff MCP tool get_task"));
});
