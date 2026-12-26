import { test } from "node:test";
import assert from "node:assert/strict";
import { runStatus, took } from "./runs.ts";

test("a run's status reads for what ran it", () => {
  assert.deepEqual(runStatus({ status: "done", trigger: "schedule" }), { label: "Finished", tone: "on" });
  assert.deepEqual(runStatus({ status: "done", trigger: "webhook" }), { label: "Delivered", tone: "on" });
  assert.deepEqual(runStatus({ status: "failed", trigger: "webhook" }), { label: "Not delivered", tone: "error" });
  assert.equal(runStatus({ status: "stopped", trigger: "run_now" }).label, "Stopped at the limit");
});

test("how long a run took", () => {
  const at = "2026-01-01T08:00:00Z";
  assert.equal(took({ started_at: at }), "");
  assert.equal(took({ started_at: at, ended_at: "2026-01-01T08:00:29Z" }), "under a minute");
  assert.equal(took({ started_at: at, ended_at: "2026-01-01T08:04:00Z" }), "4 min");
  assert.equal(took({ started_at: at, ended_at: "2026-01-01T09:05:00Z" }), "1 h 5 min");
});
