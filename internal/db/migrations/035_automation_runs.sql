-- series_id is the first task of a repeating series, on every later occurrence of it.
ALTER TABLE tasks ADD COLUMN series_id text;
WITH RECURSIVE s(org_id, id, root) AS (
    SELECT t.org_id, t.id, t.id FROM tasks t
        WHERE t.next_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM tasks p WHERE p.org_id = t.org_id AND p.next_id = t.id)
    UNION ALL
    SELECT t.org_id, t.next_id, s.root FROM s JOIN tasks t ON t.org_id = s.org_id AND t.id = s.id WHERE t.next_id IS NOT NULL
)
UPDATE tasks t SET series_id = s.root FROM s WHERE t.org_id = s.org_id AND t.id = s.id AND s.id <> s.root;

-- What set off a take-on, for the run it becomes: schedule, run_now or assigned.
ALTER TABLE chat_replies ADD COLUMN trigger text NOT NULL DEFAULT '';

-- automation_runs: each time an agent ran an occurrence of an automation (a repeating task), and how it
-- ended. An agent Handoff runs writes its steps here; for another agent the run is the call to its webhook,
-- and how it went is read from that delivery.
CREATE TABLE automation_runs (
    org_id           uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    id               uuid NOT NULL DEFAULT gen_random_uuid(),
    series_id        text NOT NULL,
    task_id          text NOT NULL,
    agent_id         uuid NOT NULL,
    trigger          text NOT NULL CHECK (trigger IN ('schedule', 'run_now', 'assigned', 'webhook')),
    started_at       timestamptz NOT NULL DEFAULT now(),
    ended_at         timestamptz,
    status           text NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'done', 'asked_person', 'stopped', 'failed')),
    stop_reason      text NOT NULL DEFAULT '',
    note             text NOT NULL DEFAULT '',  -- where and why it stopped, in one line
    steps            jsonb NOT NULL DEFAULT '[]',
    touched_task_ids text[] NOT NULL DEFAULT '{}',
    reply_comment_id uuid REFERENCES comments(id) ON DELETE SET NULL,
    notification_id  bigint,                    -- the webhook call, when that's what the run is
    PRIMARY KEY (org_id, id),
    FOREIGN KEY (org_id, task_id) REFERENCES tasks(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, agent_id) REFERENCES members(org_id, id) ON DELETE CASCADE
);
CREATE INDEX automation_runs_series ON automation_runs (org_id, series_id, started_at DESC);
ALTER TABLE automation_runs ENABLE ROW LEVEL SECURITY;
ALTER TABLE automation_runs FORCE ROW LEVEL SECURITY;
CREATE POLICY org_isolation ON automation_runs
    USING (org_id = nullif(current_setting('app.org_id', true), '')::uuid)
    WITH CHECK (org_id = nullif(current_setting('app.org_id', true), '')::uuid);
