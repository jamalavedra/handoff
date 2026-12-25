-- Search scores titles with pg_trgm. It ships with Postgres (contrib) and the database's owner may
-- create it; where the server's role may not, say what to run instead of a bare permission error.
-- No trigram indexes: their operators aren't leakproof, so row-level security keeps the planner from
-- ever using them; a search reads one workspace's rows through that table's org_id index.
DO $$
BEGIN
    CREATE EXTENSION IF NOT EXISTS pg_trgm;
EXCEPTION WHEN insufficient_privilege OR undefined_file OR feature_not_supported THEN
    RAISE EXCEPTION 'search needs the pg_trgm extension, and this role can''t create it (%). Run "CREATE EXTENSION pg_trgm;" once in this database as its owner or a superuser, then start Handoff again.', SQLERRM;
END $$;

-- opens counts visits, so search can put what someone opens often first.
ALTER TABLE task_seen ADD COLUMN opens int NOT NULL DEFAULT 1;

-- note_seen: when each member last opened a note, and how often (as task_seen does for tasks).
CREATE TABLE note_seen (
    org_id    uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    member_id uuid NOT NULL,
    note_id   text NOT NULL,
    seen_at   timestamptz NOT NULL DEFAULT now(),
    opens     int NOT NULL DEFAULT 1,
    PRIMARY KEY (org_id, member_id, note_id),
    FOREIGN KEY (org_id, member_id) REFERENCES members(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, note_id) REFERENCES notes(org_id, id) ON DELETE CASCADE
);
ALTER TABLE note_seen ENABLE ROW LEVEL SECURITY;
ALTER TABLE note_seen FORCE ROW LEVEL SECURITY;
CREATE POLICY org_isolation ON note_seen
    USING (org_id = nullif(current_setting('app.org_id', true), '')::uuid)
    WITH CHECK (org_id = nullif(current_setting('app.org_id', true), '')::uuid);
