-- A message can be about a passage of its task's text: the words as they read, and a few before them,
-- which tell it from the same words elsewhere. Whether the text still says it is worked out when read.
ALTER TABLE comments ADD COLUMN passage text CHECK (char_length(passage) BETWEEN 1 AND 500);
ALTER TABLE comments ADD COLUMN passage_before text NOT NULL DEFAULT '' CHECK (char_length(passage_before) <= 100);

-- note_comments: what people say about a note, each about the whole of it or about a passage.
CREATE TABLE note_comments (
    org_id         uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    id             uuid NOT NULL DEFAULT gen_random_uuid(),
    note_id        text NOT NULL,
    author_id      uuid NOT NULL,
    body           text NOT NULL,
    passage        text CHECK (char_length(passage) BETWEEN 1 AND 500),
    passage_before text NOT NULL DEFAULT '' CHECK (char_length(passage_before) <= 100),
    created_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, id),
    FOREIGN KEY (org_id, note_id) REFERENCES notes(org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, author_id) REFERENCES members(org_id, id)
);
CREATE INDEX note_comments_note ON note_comments (org_id, note_id, created_at);
ALTER TABLE note_comments ENABLE ROW LEVEL SECURITY;
ALTER TABLE note_comments FORCE ROW LEVEL SECURITY;
CREATE POLICY org_isolation ON note_comments
    USING (org_id = nullif(current_setting('app.org_id', true), '')::uuid)
    WITH CHECK (org_id = nullif(current_setting('app.org_id', true), '')::uuid);
