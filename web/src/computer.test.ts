import { test } from "node:test";
import assert from "node:assert/strict";
import { modeText, runText, setupCommands, type RunNow } from "./computer.ts";

const run: RunNow = { id: "r", agent: { id: "a", name: "CC", kind: "agent" }, for: { id: "j", name: "Joan", kind: "human" }, state: "running", computer: "Mac", online: true };

test("a run says where it is, and what it waits for", () => {
  assert.equal(runText(run), "is working on Mac");
  assert.equal(runText({ ...run, online: false }), "was working on Mac, which went offline");
  assert.equal(runText({ ...run, state: "queued" }), "starts soon on Mac");
  assert.equal(runText({ ...run, state: "queued", online: false }), "starts when Mac is back online");
  assert.equal(runText({ ...run, state: "queued", online: false, computer: "" }), "starts when its computer is back online");
  assert.equal(runText({ ...run, stopping: true, online: false }), "is stopping…");
});

test("full access never reads like the safe mode", () => {
  assert.match(modeText("full"), /any command/);
  assert.match(modeText("edit"), /only/);
});

test("setup names this workspace", () => {
  assert.match(setupCommands("https://acme.example.com"), /pair https:\/\/acme\.example\.com\n/);
});
