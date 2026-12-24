-- +goose Up
-- Who may use the control plane: organizations, users, which user is a member
-- of which organization, how users log in, how proxies do, and which there are. Secrets are
-- here as hashes alone, but for session_keys and secrets.
--
-- Names and emails sort letter by letter (COLLATE "C"), so their order is the
-- same on every server, whatever language it was set up for. The names of the
-- constraints are read by the Go code.
CREATE TABLE organizations (
    id uuid CONSTRAINT organizations_pkey PRIMARY KEY,
    name text COLLATE "C" NOT NULL CONSTRAINT organizations_name_key UNIQUE,
    created_at timestamptz NOT NULL,
    -- Another one after each change of its proxy configs, apis and integrations.
    revision bigint NOT NULL DEFAULT 0
);

CREATE TABLE users (
    id uuid CONSTRAINT users_pkey PRIMARY KEY,
    email text COLLATE "C" NOT NULL CONSTRAINT users_email_key UNIQUE,
    created_at timestamptz NOT NULL,
    password_hash text,
    -- The ID of the user's Google account, once they logged in with it.
    google_id text CONSTRAINT users_google_id_key UNIQUE,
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

-- What an organization trusts us with, such as the secret of its login service.
-- We need these as they are, so they are encrypted, with a key that is not here.
CREATE TABLE secrets (
    organization_id uuid NOT NULL CONSTRAINT secrets_organization_id_fkey REFERENCES organizations ON DELETE CASCADE,
    name text COLLATE "C" NOT NULL,
    encrypted bytea NOT NULL,
    saved_by uuid NOT NULL,
    saved_at timestamptz NOT NULL,
    CONSTRAINT secrets_pkey PRIMARY KEY (organization_id, name)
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

-- What may be done with the API keys that point to it. For now each key has one
-- of its own.
CREATE TABLE access_policies (
    id uuid CONSTRAINT access_policies_pkey PRIMARY KEY,
    organization_id uuid NOT NULL CONSTRAINT access_policies_organization_id_fkey REFERENCES organizations ON DELETE CASCADE,
    capabilities text[] NOT NULL
);

CREATE INDEX access_policies_organization_id_idx ON access_policies (organization_id);

-- What programs call the admin API with.
CREATE TABLE api_keys (
    id uuid CONSTRAINT api_keys_pkey PRIMARY KEY,
    organization_id uuid NOT NULL CONSTRAINT api_keys_organization_id_fkey REFERENCES organizations ON DELETE CASCADE,
    name text COLLATE "C" NOT NULL,
    access_policy_id uuid NOT NULL CONSTRAINT api_keys_access_policy_id_fkey REFERENCES access_policies,
    -- Null for a key that works until it is deleted.
    ends_at timestamptz,
    created_at timestamptz NOT NULL,
    -- Within a minute. Null before the first call.
    last_used_at timestamptz,
    secret_hash bytea NOT NULL CONSTRAINT api_keys_secret_hash_key UNIQUE,
    CONSTRAINT api_keys_organization_id_name_key UNIQUE (organization_id, name)
);

CREATE INDEX api_keys_access_policy_id_idx ON api_keys (access_policy_id);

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
    -- The last config it took, all zeros for none.
    took_hash bytea NOT NULL,
    -- What its config is made of, all zeros and 0 for none. It may be deleted.
    proxy_config_id uuid NOT NULL,
    proxy_config_version integer NOT NULL,
    CONSTRAINT proxies_pkey PRIMARY KEY (organization_id, id)
);

CREATE INDEX proxies_last_seen_at_idx ON proxies (last_seen_at);
CREATE INDEX proxies_organization_id_last_seen_at_idx ON proxies (organization_id, last_seen_at);

-- The API specs of an organization. What is in them is in their versions.
CREATE TABLE specs (
    id uuid CONSTRAINT specs_pkey PRIMARY KEY,
    organization_id uuid NOT NULL CONSTRAINT specs_organization_id_fkey REFERENCES organizations ON DELETE CASCADE,
    name text COLLATE "C" NOT NULL,
    CONSTRAINT specs_organization_id_name_key UNIQUE (organization_id, name)
);

-- Every version of every spec. One that is ready never changes.
CREATE TABLE spec_versions (
    id uuid CONSTRAINT spec_versions_pkey PRIMARY KEY,
    spec_id uuid NOT NULL CONSTRAINT spec_versions_spec_id_fkey REFERENCES specs ON DELETE CASCADE,
    number integer NOT NULL,
    state text NOT NULL,
    -- The web address its file comes from, empty for an upload.
    imported_from text NOT NULL,
    -- What has to change in the file of a version that failed, a list of texts.
    problems jsonb NOT NULL,
    -- What was changed to make its file OpenAPI 3.2, a list of texts.
    changes jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    -- The file as it came, and how many bytes it has, so that a list need not
    -- read it.
    file bytea,
    size integer NOT NULL,
    -- The file as OpenAPI 3.2, when it came as something older.
    converted_file bytea,
    -- The link to upload the file with, while there is one.
    upload_hash bytea CONSTRAINT spec_versions_upload_hash_key UNIQUE,
    upload_ends_at timestamptz,
    -- Set while its state is fetching or checking. That has not begun while the second
    -- is null.
    work_asked_at timestamptz,
    work_began_at timestamptz,
    CONSTRAINT spec_versions_spec_id_number_key UNIQUE (spec_id, number)
);

CREATE INDEX spec_versions_state_work_asked_at_idx ON spec_versions (state, work_asked_at) WHERE work_asked_at IS NOT NULL;

-- The APIs of vendors, each shared by the integrations that use it.
CREATE TABLE apis (
    id uuid CONSTRAINT apis_pkey PRIMARY KEY,
    organization_id uuid NOT NULL CONSTRAINT apis_organization_id_fkey REFERENCES organizations ON DELETE CASCADE,
    name text COLLATE "C" NOT NULL,
    hosts text[] NOT NULL,
    spec_version_id uuid NOT NULL CONSTRAINT apis_spec_version_id_fkey REFERENCES spec_versions,
    created_at timestamptz NOT NULL,
    CONSTRAINT apis_organization_id_name_key UNIQUE (organization_id, name)
);

CREATE INDEX apis_spec_version_id_idx ON apis (spec_version_id);

-- The customers of an organization, each with the apis it uses. There may be
-- hundreds of thousands.
CREATE TABLE integrations (
    id uuid CONSTRAINT integrations_pkey PRIMARY KEY,
    organization_id uuid NOT NULL CONSTRAINT integrations_organization_id_fkey REFERENCES organizations ON DELETE CASCADE,
    name text COLLATE "C" NOT NULL,
    -- The name in small letters, to search in. The program makes it, as which
    -- small letters the database knows depends on how it was set up.
    small_name text COLLATE "C" NOT NULL,
    -- The tags a proxy has to have to know it, as an object of texts.
    tags jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    CONSTRAINT integrations_organization_id_name_key UNIQUE (organization_id, name)
);

CREATE TABLE integration_apis (
    integration_id uuid NOT NULL CONSTRAINT integration_apis_integration_id_fkey REFERENCES integrations ON DELETE CASCADE,
    api_id uuid NOT NULL CONSTRAINT integration_apis_api_id_fkey REFERENCES apis,
    CONSTRAINT integration_apis_pkey PRIMARY KEY (integration_id, api_id)
);

CREATE INDEX integration_apis_api_id_integration_id_idx ON integration_apis (api_id, integration_id);

-- What changed about integrations in the last hour, so that the proxies that
-- know them are told.
CREATE TABLE integration_changes (
    organization_id uuid NOT NULL CONSTRAINT integration_changes_organization_id_fkey REFERENCES organizations ON DELETE CASCADE,
    -- The one the organization got with the change.
    revision bigint NOT NULL,
    -- It may be deleted by now. NULL says that any of them may have changed, as
    -- an api got another name.
    integration_id uuid,
    changed_at timestamptz NOT NULL,
    CONSTRAINT integration_changes_pkey PRIMARY KEY (organization_id, revision)
);

CREATE INDEX integration_changes_organization_id_changed_at_idx ON integration_changes (organization_id, changed_at);

-- Every version of every proxy config. None ever changes.
CREATE TABLE proxy_configs (
    -- That of the proxy config, the same for all its versions.
    id uuid NOT NULL,
    organization_id uuid NOT NULL CONSTRAINT proxy_configs_organization_id_fkey REFERENCES organizations ON DELETE CASCADE,
    version integer NOT NULL,
    name text COLLATE "C" NOT NULL,
    -- The tags a proxy has to have to get it, as an object of texts.
    tags jsonb NOT NULL,
    -- JSON, as a text: jsonb takes not all texts that JSON can have.
    settings text NOT NULL,
    saved_at timestamptz NOT NULL,
    CONSTRAINT proxy_configs_pkey PRIMARY KEY (id, version)
);

CREATE INDEX proxy_configs_organization_id_id_version_idx ON proxy_configs (organization_id, id, version DESC);
