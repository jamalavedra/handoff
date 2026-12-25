-- timezone is a person's IANA zone, from their browser; empty is UTC. Automations run in their creator's.
ALTER TABLE members ADD COLUMN timezone text NOT NULL DEFAULT '';

-- run_at is the time of day (HH:MM) an automation starts on its due date; empty is the start of the day.
-- paused automations keep their place and history but don't start on their own.
ALTER TABLE tasks ADD COLUMN run_at text NOT NULL DEFAULT '' CHECK (run_at ~ '^(([01][0-9]|2[0-3]):[0-5][0-9])?$');
ALTER TABLE tasks ADD COLUMN paused boolean NOT NULL DEFAULT false;
