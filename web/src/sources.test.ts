import test from "node:test";
import assert from "node:assert/strict";
import { sourceStatus, type Source } from "./sources.ts";

const s: Source = { kind: "email", name: "Tasks from email", apps: ["Gmail"], state: "on", added: 0, closed: 0 };
const ago = (iso?: string) => (iso ? "5m ago" : "");

test("a source's status line", () => {
  assert.deepEqual(sourceStatus(s, ago), { tone: "on", text: "Not read yet" });
  assert.equal(sourceStatus({ ...s, last_run_at: "x" }, ago).text, "Last read 5m ago · nothing new");
  assert.equal(sourceStatus({ ...s, last_run_at: "x", added: 3, closed: 1 }, ago).text, "Last read 5m ago · 3 added, 1 closed");
  assert.equal(sourceStatus({ ...s, reading: true, last_error: "old" }, ago).text, "Reading…");
  assert.deepEqual(sourceStatus({ ...s, last_run_at: "x", last_error: "Gmail isn't connected" }, ago), { tone: "warn", text: "Last read 5m ago" });
  assert.deepEqual(sourceStatus({ ...s, state: "paused", reading: true, last_run_at: "x" }, ago), { tone: "off", text: "Paused · Last read 5m ago" });
});
