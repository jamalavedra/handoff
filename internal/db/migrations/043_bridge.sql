-- agent_bridges: agents that are a coding tool on their owner's own computer, kept on the line by
-- `handoff bridge`. key_id is the key that computer holds; it works only for the bridge and its runs.
-- computer, folder, mode, limit_minutes and allowed are what the computer last reported: they are
-- chosen there, and nothing here changes them.
CREATE TABLE agent_bridges (
    org_id        uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    agent_id      uuid NOT NULL,
    key_id        uuid NOT NULL REFERENCES api_keys(id) ON DELETE CASCADE,
    tool          text NOT NULL CHECK (tool IN ('claude', 'codex')),
    computer      text NOT NULL DEFAULT '',
    folder        text NOT NULL DEFAULT '',
    mode          text NOT NULL DEFAULT 'edit' CHECK (mode IN ('edit', 'full')),
    limit_minutes int  NOT NULL DEFAULT 0,
    allowed       text[] NOT NULL DEFAULT '{}',  -- emails of the people besides the owner who may start it
    last_seen_at  timestamptz,
    paired_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, agent_id),
    FOREIGN KEY (org_id, agent_id) REFERENCES members(org_id, id) ON DELETE CASCADE
);

-- bridge_runs: each time someone asked such an agent to work. A refused one is kept so that it's
-- answered once, not every time the same person writes.
CREATE TABLE bridge_runs (
    org_id         uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    id             uuid NOT NULL DEFAULT gen_random_uuid(),
    agent_id       uuid NOT NULL,
    task_id        text NOT NULL,
    requester_id   uuid NOT NULL,  -- who asked last
    comment_ids    uuid[] NOT NULL DEFAULT '{}',  -- the messages that asked: more may join before it starts
    kind           text NOT NULL CHECK (kind IN ('assigned', 'message', 'run_now')),
    state          text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'done', 'asked', 'failed', 'limit', 'stopped', 'cut_off', 'dropped', 'refused')),
    stop_requested bool NOT NULL DEFAULT false,
    stopped_by     uuid,
    lease_until    timestamptz,  -- the bridge renews it while the run goes on; past it, the run was cut off
    created_at     timestamptz NOT NULL DEFAULT now(),
    started_at     timestamptz,
    ended_at       timestamptz,
    PRIMARY KEY (org_id, id),
    FOREIGN KEY (org_id, agent_id) REFERENCES members(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, requester_id) REFERENCES members(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, task_id) REFERENCES tasks(org_id, id) ON DELETE CASCADE
);
-- Asked twice before it starts is one run (it reads the whole chat), and an agent does one at a time.
CREATE UNIQUE INDEX bridge_runs_queued ON bridge_runs (org_id, agent_id, task_id) WHERE state = 'queued';
CREATE UNIQUE INDEX bridge_runs_running ON bridge_runs (org_id, agent_id) WHERE state = 'running';
CREATE INDEX bridge_runs_task ON bridge_runs (org_id, task_id, created_at);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['agent_bridges', 'bridge_runs']
    LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY org_isolation ON %I
            USING (org_id = nullif(current_setting(''app.org_id'', true), '''')::uuid)
            WITH CHECK (org_id = nullif(current_setting(''app.org_id'', true), '''')::uuid)', t);
    END LOOP;
END $$;

-- A run that is queued, starts, ends or is asked to stop reaches the computer, and the screens showing its task.
CREATE FUNCTION notify_bridge_run() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_notify('handoff_live', json_build_object('org', NEW.org_id, 'kind', 'work', 'member', NEW.agent_id)::text);
    PERFORM pg_notify('handoff_live', json_build_object('org', NEW.org_id, 'kind', 'event', 'task', NEW.task_id, 'actor', NEW.agent_id,
        'project', (SELECT project_id FROM tasks WHERE org_id = NEW.org_id AND id = NEW.task_id))::text);
    RETURN NULL;
END $$;
CREATE TRIGGER bridge_runs_notify AFTER INSERT OR UPDATE OF state, stop_requested ON bridge_runs FOR EACH ROW EXECUTE FUNCTION notify_bridge_run();

-- The agents a sign-in for `handoff bridge` approved, by tool: redeeming the code gives each its key.
ALTER TABLE oauth_codes ADD COLUMN bridge jsonb;
