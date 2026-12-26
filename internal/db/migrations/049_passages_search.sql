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

-- Finding text in bodies without reading every one. Row-level security keeps the planner from using an
-- index for text matching (its operators aren't leakproof), so search_bodies, which runs as the owner of
-- the tables, looks there itself, and answers only for the workspace in app.org_id, as the policies do.
-- The index's entries are a text's trigrams hashed together with its workspace, so a search looks
-- up only its own workspace's, and how long it takes doesn't depend on what others wrote.
-- BEGIN ATOMIC binds the names when the function is made: it works whatever the search_path, as
-- index builds and restores need.
CREATE FUNCTION search_grams(org uuid, txt text) RETURNS bigint[] LANGUAGE sql IMMUTABLE PARALLEL SAFE COST 5000
BEGIN ATOMIC
    SELECT coalesce(array_agg(hashtextextended(org::text || g, 0)), '{}') FROM unnest(show_trgm(txt)) g;
END;

-- What a body that contains q has to have: the trigrams inside q's words. The ones at a word's edges
-- (with a space) don't count, since q may be in the middle of a word, nor do the ones outside ASCII, which
-- show_trgm gives as a hash that doesn't say which they are. A word of one or two letters has only edges;
-- it's looked for at the start of words. Empty means the index can't help.
CREATE FUNCTION search_wanted(org uuid, q text) RETURNS bigint[] LANGUAGE sql IMMUTABLE PARALLEL SAFE
BEGIN ATOMIC
    SELECT coalesce(array_agg(hashtextextended(org::text || g, 0)), '{}') FROM unnest(show_trgm(q)) g
        WHERE g ~ '^[a-z0-9]{3}$' OR (q ~ '^[a-z0-9]{1,2}$' AND g = lpad(q, 3));
END;

-- Whether a body has q in it, the way search_bodies means it. Lower case the plain way (C) is twice as
-- fast, and enough to find ASCII.
CREATE FUNCTION search_has(body text, q text) RETURNS bool LANGUAGE sql IMMUTABLE PARALLEL SAFE
BEGIN ATOMIC
    SELECT CASE WHEN q ~ '^[a-z0-9]{1,2}$' THEN lower(body COLLATE "C") ~ ('(^|[^[:alnum:]])' || q)
        WHEN q ~ '^[ -~]*$' THEN strpos(lower(body COLLATE "C"), q) > 0
        ELSE strpos(lower(body), q) > 0 END;
END;

CREATE INDEX tasks_body_search ON tasks USING gin (search_grams(org_id, body));
CREATE INDEX notes_body_search ON notes USING gin (search_grams(org_id, body));

-- search_bodies is the ids of the workspace's tasks or notes whose text has q (lower case) in it. Where
-- the tables' owner is itself held to row-level security (a managed Postgres without a superuser), the
-- index stays out of reach: then it reads the workspace's bodies, as slow as before and as right.
CREATE FUNCTION search_bodies(what text, q text) RETURNS SETOF text LANGUAGE plpgsql STABLE SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    org     uuid := nullif(current_setting('app.org_id', true), '')::uuid;
    wanted  bigint[];
    indexed bool;
    exact   bool := q ~ '^[a-z0-9]{3}$'; -- one trigram, so having it is having q
BEGIN
    IF org IS NULL OR q = '' THEN
        RETURN;
    END IF;
    wanted := public.search_wanted(org, q);
    SELECT (rolsuper OR rolbypassrls) AND cardinality(wanted) > 0 INTO indexed FROM pg_roles WHERE rolname = current_user;
    IF what = 'tasks' AND indexed THEN
        RETURN QUERY SELECT t.id FROM public.tasks t WHERE public.search_grams(t.org_id, t.body) @> wanted AND t.org_id = org AND (exact OR public.search_has(t.body, q));
    ELSIF what = 'tasks' THEN
        RETURN QUERY SELECT t.id FROM public.tasks t WHERE t.org_id = org AND public.search_has(t.body, q);
    ELSIF what = 'notes' AND indexed THEN
        RETURN QUERY SELECT n.id FROM public.notes n WHERE public.search_grams(n.org_id, n.body) @> wanted AND n.org_id = org AND (exact OR public.search_has(n.body, q));
    ELSIF what = 'notes' THEN
        RETURN QUERY SELECT n.id FROM public.notes n WHERE n.org_id = org AND public.search_has(n.body, q);
    END IF;
END $$;
-- The server's role gets it when the server starts (db.ensureAppRole).
REVOKE EXECUTE ON FUNCTION search_bodies(text, text) FROM PUBLIC;
