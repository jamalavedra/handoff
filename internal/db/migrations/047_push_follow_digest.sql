-- devices: the phones a member gets push notifications on. A token belongs to whoever registered it
-- last: signing in as someone else on the same phone moves it. It goes with the sign-in it came from.
CREATE TABLE devices (
    org_id        uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    token         text NOT NULL,
    member_id     uuid NOT NULL,
    session_hash  bytea NOT NULL REFERENCES sessions(token_hash) ON DELETE CASCADE,
    platform      text NOT NULL CHECK (platform IN ('ios', 'android')),
    environment   text NOT NULL DEFAULT 'production' CHECK (environment IN ('production', 'sandbox')),
    registered_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, token),
    FOREIGN KEY (org_id, member_id) REFERENCES members(org_id, id) ON DELETE CASCADE
);
CREATE INDEX devices_member ON devices (org_id, member_id);

-- notification_settings: what reaches a person outside the app. No row is the defaults: every kind of
-- push, no quiet hours, no daily email. Times are in the person's timezone (members.timezone).
CREATE TABLE notification_settings (
    org_id     uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    member_id  uuid NOT NULL,
    push_off   text[] NOT NULL DEFAULT '{}', -- the kinds of push they don't want
    quiet_from text NOT NULL DEFAULT '' CHECK (quiet_from ~ '^(([01][0-9]|2[0-3]):[0-5][0-9])?$'),
    quiet_to   text NOT NULL DEFAULT '' CHECK (quiet_to ~ '^(([01][0-9]|2[0-3]):[0-5][0-9])?$'),
    digest     boolean NOT NULL DEFAULT false,
    digest_at  timestamptz, -- when the last daily email went out, or was turned on
    PRIMARY KEY (org_id, member_id),
    CHECK ((quiet_from = '') = (quiet_to = '')),
    FOREIGN KEY (org_id, member_id) REFERENCES members(org_id, id) ON DELETE CASCADE
);

-- follows: a member follows a task or project (hears every change) or mutes it (only what is meant for
-- them). A task's own setting wins over its project's. ref_id has no foreign key, as in sidebar_items.
CREATE TABLE follows (
    org_id    uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    member_id uuid NOT NULL,
    kind      text NOT NULL CHECK (kind IN ('task', 'project')),
    ref_id    text NOT NULL,
    mode      text NOT NULL CHECK (mode IN ('follow', 'mute')),
    PRIMARY KEY (org_id, member_id, kind, ref_id),
    FOREIGN KEY (org_id, member_id) REFERENCES members(org_id, id) ON DELETE CASCADE
);
CREATE INDEX follows_ref ON follows (org_id, kind, ref_id);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['devices', 'notification_settings', 'follows']
    LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY org_isolation ON %I
            USING (org_id = nullif(current_setting(''app.org_id'', true), '''')::uuid)
            WITH CHECK (org_id = nullif(current_setting(''app.org_id'', true), '''')::uuid)', t);
    END LOOP;
END $$;

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN ('mention', 'assigned', 'approval', 'due', 'agent_done', 'followed'));

-- A notification can be about a note instead of a task.
ALTER TABLE notifications ALTER COLUMN task_id DROP NOT NULL;
ALTER TABLE notifications ADD COLUMN note_id text;
ALTER TABLE notifications ADD CONSTRAINT notifications_about CHECK (num_nonnulls(task_id, note_id) = 1);

-- push_after: a push is still to be sent, not before this. A worker moves it on while it sends, so a
-- crash only delays it, and clears it when done.
ALTER TABLE notifications ADD COLUMN push_after timestamptz;
CREATE INDEX notifications_push ON notifications (org_id, push_after) WHERE push_after IS NOT NULL;
