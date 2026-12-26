-- Each member's own sidebar: named sections in order, what is in them, and what is pinned on top.
-- The section 'projects' is the built-in one; projects placed nowhere show there. Items name what they
-- point at by kind, so a ref has no foreign key: reading skips the ones that are gone or hidden.
CREATE TABLE sidebar_sections (
    org_id    uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    member_id uuid NOT NULL,
    id        text NOT NULL,
    name      text NOT NULL,
    position  int  NOT NULL,
    collapsed bool NOT NULL DEFAULT false,
    PRIMARY KEY (org_id, member_id, id),
    FOREIGN KEY (org_id, member_id) REFERENCES members(org_id, id) ON DELETE CASCADE
);

CREATE TABLE sidebar_items (
    org_id       uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    member_id    uuid NOT NULL,
    kind         text NOT NULL CHECK (kind IN ('project')),
    ref_id       text NOT NULL,
    section_id   text,
    position     int  NOT NULL DEFAULT 0,
    pin_position int, -- its place among the pins; NULL when not pinned
    PRIMARY KEY (org_id, member_id, kind, ref_id),
    FOREIGN KEY (org_id, member_id) REFERENCES members(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, member_id, section_id) REFERENCES sidebar_sections(org_id, member_id, id) ON DELETE SET NULL (section_id)
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['sidebar_sections', 'sidebar_items']
    LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY org_isolation ON %I
            USING (org_id = nullif(current_setting(''app.org_id'', true), '''')::uuid)
            WITH CHECK (org_id = nullif(current_setting(''app.org_id'', true), '''')::uuid)', t);
    END LOOP;
END $$;
