-- wait_for_work: an agent without a webhook waits on the server for its next notification.
-- Ids are handed out before commit, so its cursor follows transactions, as the change feed's does (004).
-- Rows from before stay NULL: only ones written from now on are ever waited for.
ALTER TABLE notifications ADD COLUMN xid xid8;
ALTER TABLE notifications ALTER COLUMN xid SET DEFAULT pg_current_xact_id();
CREATE INDEX notifications_xid ON notifications (org_id, member_id, xid, id);

-- Wakes the agent's open call. It names the agent and nothing else; the call reads what it may see.
CREATE FUNCTION notify_work() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM members WHERE org_id = NEW.org_id AND id = NEW.member_id AND kind = 'agent') THEN
        PERFORM pg_notify('handoff_live', json_build_object('org', NEW.org_id, 'kind', 'work', 'member', NEW.member_id)::text);
    END IF;
    RETURN NULL;
END $$;
CREATE TRIGGER notifications_work AFTER INSERT ON notifications FOR EACH ROW EXECUTE FUNCTION notify_work();
