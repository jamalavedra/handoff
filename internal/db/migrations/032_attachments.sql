-- Files attached to a task or a note. They're seen, and go to the trash, with what they're attached to.
-- shortcut: the bytes live in Postgres, so self-hosting needs no storage to set up; move them to
-- object storage when files need to be bigger than the caps in core/attachments.go or backups get slow.
CREATE TABLE attachments (
    org_id       uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    id           uuid NOT NULL DEFAULT gen_random_uuid(),
    task_id      text,
    note_id      text,
    name         text NOT NULL,
    content_type text NOT NULL,
    size         bigint NOT NULL,
    data         bytea NOT NULL,
    created_by   uuid NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    -- Deleting a file empties data, which frees its space; the row stays for the history.
    deleted_at   timestamptz,
    PRIMARY KEY (org_id, id),
    CHECK (num_nonnulls(task_id, note_id) = 1),
    FOREIGN KEY (org_id, task_id) REFERENCES tasks(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, note_id) REFERENCES notes(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, created_by) REFERENCES members(org_id, id)
);
-- Images, PDFs and office files are compressed already.
ALTER TABLE attachments ALTER COLUMN data SET STORAGE EXTERNAL;
CREATE INDEX attachments_task ON attachments (org_id, task_id) WHERE deleted_at IS NULL;
CREATE INDEX attachments_note ON attachments (org_id, note_id) WHERE deleted_at IS NULL;

ALTER TABLE attachments ENABLE ROW LEVEL SECURITY;
ALTER TABLE attachments FORCE ROW LEVEL SECURITY;
CREATE POLICY org_isolation ON attachments
    USING (org_id = nullif(current_setting('app.org_id', true), '')::uuid)
    WITH CHECK (org_id = nullif(current_setting('app.org_id', true), '')::uuid);
