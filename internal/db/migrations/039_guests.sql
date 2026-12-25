-- Guests: people from outside who see only the tasks shared with them. A guest is a member with the
-- role guest, who sees no project; task_shares is what they can open. A share taken back keeps its row.
ALTER TABLE members DROP CONSTRAINT members_role_check;
ALTER TABLE members ADD CONSTRAINT members_role_check CHECK (role IN ('admin', 'member', 'guest'));

CREATE TABLE task_shares (
    org_id     uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    task_id    text NOT NULL,
    member_id  uuid NOT NULL,
    invited_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    revoked_at timestamptz,
    PRIMARY KEY (org_id, task_id, member_id),
    FOREIGN KEY (org_id, task_id) REFERENCES tasks(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, member_id) REFERENCES members(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, invited_by) REFERENCES members(org_id, id)
);
CREATE INDEX task_shares_member ON task_shares (org_id, member_id) WHERE revoked_at IS NULL;

-- note_presence: who has a note open right now (as presence does for tasks).
CREATE TABLE note_presence (
    org_id       uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    note_id      text NOT NULL,
    member_id    uuid NOT NULL,
    here_until   timestamptz NOT NULL,
    typing_until timestamptz NOT NULL DEFAULT '-infinity',
    PRIMARY KEY (org_id, note_id, member_id),
    FOREIGN KEY (org_id, note_id) REFERENCES notes(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, member_id) REFERENCES members(org_id, id) ON DELETE CASCADE
);

CREATE FUNCTION notify_note_presence() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND (OLD.here_until > now()) = (NEW.here_until > now()) THEN
        RETURN NULL;
    END IF;
    PERFORM pg_notify('handoff_live', json_build_object('org', NEW.org_id, 'kind', 'presence', 'note', NEW.note_id,
        'actor', NEW.member_id, 'project', (SELECT project_id FROM notes WHERE org_id = NEW.org_id AND id = NEW.note_id))::text);
    RETURN NULL;
END $$;
CREATE TRIGGER note_presence_notify AFTER INSERT OR UPDATE ON note_presence FOR EACH ROW EXECUTE FUNCTION notify_note_presence();

-- related_tasks: two tasks worth seeing together, neither waiting on the other. One row per pair.
CREATE TABLE related_tasks (
    org_id     uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    a_id       text NOT NULL,
    b_id       text NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, a_id, b_id),
    CHECK (a_id COLLATE "C" < b_id COLLATE "C"),
    FOREIGN KEY (org_id, a_id) REFERENCES tasks(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, b_id) REFERENCES tasks(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, created_by) REFERENCES members(org_id, id)
);
CREATE INDEX related_tasks_b ON related_tasks (org_id, b_id);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['task_shares', 'note_presence', 'related_tasks']
    LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY org_isolation ON %I
            USING (org_id = nullif(current_setting(''app.org_id'', true), '''')::uuid)
            WITH CHECK (org_id = nullif(current_setting(''app.org_id'', true), '''')::uuid)', t);
    END LOOP;
END $$;
