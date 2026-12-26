-- org_domains: email domains a workspace owns, proven with a DNS TXT record. joining is what someone
-- with an address there can do: join (open), ask an admin (ask), or wait for an invite (closed). Only a
-- verified domain lets anyone in.
CREATE TABLE org_domains (
    org_id      uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    domain      text NOT NULL CHECK (domain = lower(domain)),
    token       text NOT NULL,
    verified_at timestamptz,
    joining     text NOT NULL DEFAULT 'open' CHECK (joining IN ('open', 'ask', 'closed')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, domain)
);

-- company_sign_in: the company's own OpenID Connect provider. secret is sealed. worked_at is when
-- someone last signed in through it as it is now, which has to happen before it can be required.
CREATE TABLE company_sign_in (
    org_id     uuid PRIMARY KEY REFERENCES orgs(id) ON DELETE CASCADE,
    issuer     text NOT NULL,
    client_id  text NOT NULL,
    secret     bytea NOT NULL,
    required   boolean NOT NULL DEFAULT false,
    worked_at  timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (NOT required OR worked_at IS NOT NULL)
);

-- join_requests: people who proved an address on an "ask" domain and wait for an admin.
CREATE TABLE join_requests (
    org_id     uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    id         uuid NOT NULL DEFAULT gen_random_uuid(),
    email      text NOT NULL,
    name       text NOT NULL DEFAULT '',
    status     text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'declined')),
    created_at timestamptz NOT NULL DEFAULT now(),
    decided_at timestamptz,
    decided_by uuid,
    PRIMARY KEY (org_id, id),
    FOREIGN KEY (org_id, decided_by) REFERENCES members(org_id, id)
);
CREATE UNIQUE INDEX join_requests_email ON join_requests (org_id, lower(email));

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['org_domains', 'company_sign_in', 'join_requests']
    LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY org_isolation ON %I
            USING (org_id = nullif(current_setting(''app.org_id'', true), '''')::uuid)
            WITH CHECK (org_id = nullif(current_setting(''app.org_id'', true), '''')::uuid)', t);
    END LOOP;
END $$;

-- company: this session came from the company's provider. Requiring company sign-in ends the others.
ALTER TABLE sessions ADD COLUMN company boolean NOT NULL DEFAULT false;
-- A pairing code makes a session like the one it was made in.
ALTER TABLE app_codes ADD COLUMN company boolean NOT NULL DEFAULT false;

-- The one domain a workspace could set before keeps working, without the record. One workspace at a
-- time with app.org_id set, so row-level security lets it through whatever role runs it (see 019).
DO $$
DECLARE o record;
BEGIN
    FOR o IN SELECT id, lower(btrim(allowed_email_domain)) AS domain FROM orgs WHERE btrim(allowed_email_domain) <> '' LOOP
        PERFORM set_config('app.org_id', o.id::text, true);
        INSERT INTO org_domains (org_id, domain, token, verified_at) VALUES (o.id, o.domain, gen_random_uuid()::text, now());
    END LOOP;
    PERFORM set_config('app.org_id', '', true);
END $$;
ALTER TABLE orgs DROP COLUMN allowed_email_domain;
