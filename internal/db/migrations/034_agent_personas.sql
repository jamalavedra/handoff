-- agent_personas: agents Handoff runs itself, each with its own instructions, beside the workspace's
-- agent. They use its endpoint and key (triage_settings); model NULL uses its model too.
CREATE TABLE agent_personas (
    org_id       uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    agent_id     uuid NOT NULL,
    instructions text NOT NULL,
    model        text,
    updated_by   uuid,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, agent_id),
    FOREIGN KEY (org_id, agent_id) REFERENCES members(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, updated_by) REFERENCES members(org_id, id)
);
ALTER TABLE agent_personas ENABLE ROW LEVEL SECURITY;
ALTER TABLE agent_personas FORCE ROW LEVEL SECURITY;
CREATE POLICY org_isolation ON agent_personas
    USING (org_id = nullif(current_setting('app.org_id', true), '')::uuid)
    WITH CHECK (org_id = nullif(current_setting('app.org_id', true), '')::uuid);

-- An agent's avatar: an emoji, or the usual icon when empty.
ALTER TABLE members ADD COLUMN emoji text NOT NULL DEFAULT '';

-- Which agent a request is for. One message can ask several, and a task handed on while another agent's
-- take-on waits is still taken on by the new one. NULL (from before) is the workspace's agent.
ALTER TABLE chat_replies ADD COLUMN agent_id uuid;
ALTER TABLE chat_replies ADD FOREIGN KEY (org_id, agent_id) REFERENCES members(org_id, id) ON DELETE CASCADE;
DROP INDEX chat_replies_comment;
CREATE UNIQUE INDEX chat_replies_comment ON chat_replies (org_id, comment_id, agent_id) WHERE comment_id IS NOT NULL;
DROP INDEX chat_replies_take_on;
CREATE UNIQUE INDEX chat_replies_take_on ON chat_replies (org_id, task_id, agent_id) WHERE kind = 'take_on' AND state = 'pending';
