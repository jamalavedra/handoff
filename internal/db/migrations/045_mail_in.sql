-- mail_addresses: the secret address a person forwards mail to. The token is found by its hash, and kept
-- sealed so the person can read their address again. trusted are other senders (or @domains) they accept.
CREATE TABLE mail_addresses (
    org_id     uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    member_id  uuid NOT NULL,
    token_hash bytea NOT NULL UNIQUE,
    token      bytea NOT NULL,
    trusted    text[] NOT NULL DEFAULT '{}',
    project_id uuid NOT NULL,
    PRIMARY KEY (org_id, member_id),
    FOREIGN KEY (org_id, member_id) REFERENCES members(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, project_id) REFERENCES projects(org_id, id) ON DELETE CASCADE
);

-- mail_received: the messages that became tasks, by a hash of their id: a provider that sends one again
-- doesn't make a second task.
CREATE TABLE mail_received (
    org_id      uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    member_id   uuid NOT NULL,
    message     bytea NOT NULL,
    task_id     text NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, member_id, message),
    FOREIGN KEY (org_id, member_id) REFERENCES members(org_id, id) ON DELETE CASCADE
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['mail_addresses', 'mail_received']
    LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY org_isolation ON %I
            USING (org_id = nullif(current_setting(''app.org_id'', true), '''')::uuid)
            WITH CHECK (org_id = nullif(current_setting(''app.org_id'', true), '''')::uuid)', t);
    END LOOP;
END $$;
