-- A project's own properties (Stage, Owner, Next call…) and its saved views.
--
-- Values live on the task in props, keyed by property id: a select's option, a multi_select's options,
-- a person's member id, a date (YYYY-MM-DD), a text or a number. A task moved to another project keeps
-- the values of the project it left, unseen, so moving it back brings them back.
CREATE TABLE property_defs (
    org_id     uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    project_id uuid NOT NULL,
    id         uuid NOT NULL DEFAULT gen_random_uuid(),
    name       text NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    type       text NOT NULL CHECK (type IN ('select', 'multi_select', 'person', 'date', 'text', 'number')),
    options    jsonb NOT NULL DEFAULT '[]',
    position   int NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, id),
    FOREIGN KEY (org_id, project_id) REFERENCES projects(org_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX property_defs_name ON property_defs (org_id, project_id, lower(name));

-- No index on props: a property filter always names its project, which tasks_project serves.
ALTER TABLE tasks ADD COLUMN props jsonb NOT NULL DEFAULT '{}';

-- How a project's tasks are shown. owner_id NULL is a view everyone in the project has; otherwise it's
-- that member's own. visible NULL shows the layout's default properties.
CREATE TABLE views (
    org_id     uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    project_id uuid NOT NULL,
    id         uuid NOT NULL DEFAULT gen_random_uuid(),
    owner_id   uuid,
    name       text NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    layout     text NOT NULL DEFAULT 'list' CHECK (layout IN ('list', 'board', 'table')),
    group_by   text NOT NULL DEFAULT '',
    sort       text NOT NULL DEFAULT 'manual',
    filter     jsonb NOT NULL DEFAULT '{}',
    visible    jsonb,
    columns    jsonb NOT NULL DEFAULT '[]',  -- the board's columns, in the order people put them
    show_done  boolean NOT NULL DEFAULT false,
    position   int NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, id),
    FOREIGN KEY (org_id, project_id) REFERENCES projects(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, owner_id) REFERENCES members(org_id, id) ON DELETE CASCADE
);
CREATE INDEX views_project ON views (org_id, project_id);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['property_defs', 'views']
    LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY org_isolation ON %I
            USING (org_id = nullif(current_setting(''app.org_id'', true), '''')::uuid)
            WITH CHECK (org_id = nullif(current_setting(''app.org_id'', true), '''')::uuid)', t);
    END LOOP;
END $$;
