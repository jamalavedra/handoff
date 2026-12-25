-- A message can be edited, and deleted by its author or an admin. A deleted one keeps its row, so
-- replies to it still know they answered something; nothing shows its text again.
ALTER TABLE comments ADD COLUMN edited_at timestamptz;
ALTER TABLE comments ADD COLUMN deleted_at timestamptz;

-- The message a notification previews: an edit updates the preview and a deletion takes it back.
ALTER TABLE notifications ADD COLUMN comment_id uuid;
ALTER TABLE notifications ADD CONSTRAINT notifications_comment_fkey FOREIGN KEY (org_id, comment_id)
    REFERENCES comments(org_id, id) ON DELETE CASCADE;
CREATE INDEX notifications_comment ON notifications (org_id, comment_id) WHERE comment_id IS NOT NULL;

-- Existing notifications were stamped in the same transaction as their message. One workspace at a
-- time with app.org_id set, so row-level security lets it through whatever role runs it (see 019).
DO $$
DECLARE o record;
BEGIN
    FOR o IN SELECT id FROM orgs LOOP
        PERFORM set_config('app.org_id', o.id::text, true);
        UPDATE notifications n SET comment_id = c.id FROM comments c
        WHERE n.org_id = o.id AND c.org_id = o.id AND n.kind IN ('mention', 'agent_done')
            AND c.task_id = n.task_id AND c.author_id = n.actor_id AND c.created_at = n.created_at;
    END LOOP;
    PERFORM set_config('app.org_id', '', true);
END $$;
