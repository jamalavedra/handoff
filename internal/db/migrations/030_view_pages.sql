-- A page is a view a member keeps in their sidebar. Without a project it shows their own tasks, from
-- every project they see. Pages are always someone's own.
ALTER TABLE views ADD COLUMN page boolean NOT NULL DEFAULT false;
ALTER TABLE views ALTER COLUMN project_id DROP NOT NULL;
ALTER TABLE views ADD CHECK (NOT page OR owner_id IS NOT NULL);
ALTER TABLE views ADD CHECK (page OR project_id IS NOT NULL);
CREATE INDEX views_owner ON views (org_id, owner_id) WHERE page;
