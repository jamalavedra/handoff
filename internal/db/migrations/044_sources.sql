-- A project only one person sees, admins included: private_to is that person. What's read from their email
-- lands there. Its name is only unique among their own, so it never tells anyone it exists.
ALTER TABLE projects ADD COLUMN private_to uuid;
ALTER TABLE projects ADD FOREIGN KEY (org_id, private_to) REFERENCES members(org_id, id);
DROP INDEX projects_name;
CREATE UNIQUE INDEX projects_name ON projects (org_id, lower(name)) WHERE private_to IS NULL;
CREATE UNIQUE INDEX projects_private_name ON projects (org_id, private_to, lower(name)) WHERE private_to IS NOT NULL;

-- sources: the lists that fill themselves from a person's own apps. read_to is when everything up to then
-- was last read whole; NULL until the first time.
CREATE TABLE sources (
    org_id      uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    member_id   uuid NOT NULL,
    kind        text NOT NULL CHECK (kind IN ('email', 'meetings', 'messages')),
    state       text NOT NULL DEFAULT 'on' CHECK (state IN ('on', 'paused', 'stopped')),
    project_id  uuid NOT NULL,
    read_to     timestamptz,
    last_run_at timestamptz,
    last_error  text NOT NULL DEFAULT '',
    added       int NOT NULL DEFAULT 0,  -- by the last run
    closed      int NOT NULL DEFAULT 0,
    PRIMARY KEY (org_id, member_id, kind),
    FOREIGN KEY (org_id, member_id) REFERENCES members(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, project_id) REFERENCES projects(org_id, id) ON DELETE CASCADE
);

-- source_items: what was read already, and the task it became, so nothing is added twice and a deleted task
-- stays deleted. It outlives stopping the source. No content is kept, only the app's own ids.
CREATE TABLE source_items (
    org_id    uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    member_id uuid NOT NULL,
    kind      text NOT NULL,
    item_key  text NOT NULL,
    stamp     text NOT NULL,             -- the version read: the thread's last message, the page's last edit
    task_id   text NOT NULL DEFAULT '',
    PRIMARY KEY (org_id, member_id, kind, item_key),
    FOREIGN KEY (org_id, member_id) REFERENCES members(org_id, id) ON DELETE CASCADE
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['sources', 'source_items']
    LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY org_isolation ON %I
            USING (org_id = nullif(current_setting(''app.org_id'', true), '''')::uuid)
            WITH CHECK (org_id = nullif(current_setting(''app.org_id'', true), '''')::uuid)', t);
    END LOOP;
END $$;
