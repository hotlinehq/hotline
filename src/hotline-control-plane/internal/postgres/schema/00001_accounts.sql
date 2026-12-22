-- +goose Up
-- Who may use the control plane: organizations, users, which user is a member
-- of which organization, how users log in, how proxies do, and which there are. Secrets are
-- here as hashes alone, but for session_keys.
--
-- Names and emails sort letter by letter (COLLATE "C"), so their order is the
-- same on every server, whatever language it was set up for. The names of the
-- constraints are read by the Go code.
CREATE TABLE organizations (
    id uuid CONSTRAINT organizations_pkey PRIMARY KEY,
    name text COLLATE "C" NOT NULL CONSTRAINT organizations_name_key UNIQUE,
    created_at timestamptz NOT NULL
);

CREATE TABLE users (
    id uuid CONSTRAINT users_pkey PRIMARY KEY,
    email text COLLATE "C" NOT NULL CONSTRAINT users_email_key UNIQUE,
    created_at timestamptz NOT NULL,
    password_hash text,
    server_admin boolean NOT NULL DEFAULT false
);

-- There is one server admin at most.
CREATE UNIQUE INDEX users_server_admin_key ON users (server_admin) WHERE server_admin;

CREATE TABLE members (
    organization_id uuid NOT NULL CONSTRAINT members_organization_id_fkey REFERENCES organizations,
    user_id uuid NOT NULL CONSTRAINT members_user_id_fkey REFERENCES users,
    role text NOT NULL,
    CONSTRAINT members_pkey PRIMARY KEY (organization_id, user_id)
);

CREATE INDEX members_user_id_idx ON members (user_id);

CREATE TABLE sessions (
    id uuid CONSTRAINT sessions_pkey PRIMARY KEY,
    user_id uuid NOT NULL CONSTRAINT sessions_user_id_fkey REFERENCES users ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    used_at timestamptz NOT NULL,
    token_hash bytea NOT NULL,
    previous_token_hash bytea NOT NULL,
    replaced_at timestamptz
);

CREATE INDEX sessions_user_id_idx ON sessions (user_id);

-- What signs the tokens of sessions, one key for each half day. Unlike every
-- other secret here it is kept as it is: who reads it can make a token.
CREATE TABLE session_keys (
    signs_from timestamptz CONSTRAINT session_keys_pkey PRIMARY KEY,
    key bytea NOT NULL
);

-- What a count is of, an email or a network address, is a hash too: people
-- type passwords in the wrong field.
CREATE TABLE login_counts (
    key_hash bytea CONSTRAINT login_counts_pkey PRIMARY KEY,
    count integer NOT NULL,
    began_at timestamptz NOT NULL
);

CREATE INDEX login_counts_began_at_idx ON login_counts (began_at);

-- An email has one invitation to an organization at most: a new one takes the
-- place of the one before.
CREATE TABLE invitations (
    id uuid CONSTRAINT invitations_pkey PRIMARY KEY,
    organization_id uuid NOT NULL CONSTRAINT invitations_organization_id_fkey REFERENCES organizations ON DELETE CASCADE,
    email text COLLATE "C" NOT NULL,
    role text NOT NULL,
    made_by uuid NOT NULL,
    token_hash bytea NOT NULL CONSTRAINT invitations_token_hash_key UNIQUE,
    ends_at timestamptz NOT NULL,
    CONSTRAINT invitations_organization_id_email_key UNIQUE (organization_id, email)
);

CREATE TABLE password_links (
    user_id uuid CONSTRAINT password_links_pkey PRIMARY KEY CONSTRAINT password_links_user_id_fkey REFERENCES users ON DELETE CASCADE,
    -- The admin who made it, none when it was made on the command line.
    made_by uuid,
    token_hash bytea NOT NULL CONSTRAINT password_links_token_hash_key UNIQUE,
    ends_at timestamptz NOT NULL
);

-- What the proxies of an organization connect with.
CREATE TABLE proxy_tokens (
    id uuid CONSTRAINT proxy_tokens_pkey PRIMARY KEY,
    organization_id uuid NOT NULL CONSTRAINT proxy_tokens_organization_id_fkey REFERENCES organizations ON DELETE CASCADE,
    name text COLLATE "C" NOT NULL,
    -- The tags a proxy has to have, as an object of texts.
    tags jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    secret_hash bytea NOT NULL CONSTRAINT proxy_tokens_secret_hash_key UNIQUE,
    CONSTRAINT proxy_tokens_organization_id_name_key UNIQUE (organization_id, name)
);

-- What the proxies said last. Each start of a proxy is a row, deleted when it
-- was not seen for 7 days.
CREATE TABLE proxies (
    organization_id uuid NOT NULL CONSTRAINT proxies_organization_id_fkey REFERENCES organizations ON DELETE CASCADE,
    -- A proxy picks it itself, so two organizations may have the same.
    id uuid NOT NULL,
    -- It may be deleted, and the proxy still runs.
    proxy_token_id uuid NOT NULL,
    tags jsonb NOT NULL,
    version text NOT NULL,
    -- All zeros for none.
    connection_id uuid NOT NULL,
    last_seen_at timestamptz NOT NULL,
    state text NOT NULL,
    problem text NOT NULL,
    config_hash bytea NOT NULL,
    CONSTRAINT proxies_pkey PRIMARY KEY (organization_id, id)
);

CREATE INDEX proxies_last_seen_at_idx ON proxies (last_seen_at);
CREATE INDEX proxies_organization_id_last_seen_at_idx ON proxies (organization_id, last_seen_at);

-- Every version of every API spec. A row never changes.
CREATE TABLE spec_versions (
    organization_id uuid NOT NULL CONSTRAINT spec_versions_organization_id_fkey REFERENCES organizations ON DELETE CASCADE,
    name text COLLATE "C" NOT NULL,
    number integer NOT NULL,
    -- How many bytes the document has, so that a list need not read it.
    size integer NOT NULL,
    created_at timestamptz NOT NULL,
    -- The file as it came.
    document bytea NOT NULL,
    CONSTRAINT spec_versions_pkey PRIMARY KEY (organization_id, name, number)
);
