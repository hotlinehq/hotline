-- +goose Up
-- How users log in: passwords, the setup code that makes the server admin,
-- sessions, and the counts that limit logins that fail.
--
-- Secrets are here as hashes alone.
ALTER TABLE users
    ADD COLUMN password_hash text,
    ADD COLUMN server_admin boolean NOT NULL DEFAULT false;

-- There is one server admin at most.
CREATE UNIQUE INDEX users_server_admin_key ON users (server_admin) WHERE server_admin;

-- It has one row at most: a new code takes the place of the one before.
CREATE TABLE setup_code (
    one_row boolean CONSTRAINT setup_code_pkey PRIMARY KEY DEFAULT true CHECK (one_row),
    code_hash bytea NOT NULL,
    ends_at timestamptz NOT NULL
);

CREATE TABLE sessions (
    id uuid CONSTRAINT sessions_pkey PRIMARY KEY,
    user_id uuid NOT NULL CONSTRAINT sessions_user_id_fkey REFERENCES users ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    used_at timestamptz NOT NULL,
    token_hash bytea NOT NULL CONSTRAINT sessions_token_hash_key UNIQUE,
    token_at timestamptz NOT NULL,
    token_used_at timestamptz,
    previous_token_hash bytea NOT NULL,
    replaced_at timestamptz
);

CREATE INDEX sessions_user_id_idx ON sessions (user_id);
CREATE INDEX sessions_previous_token_hash_idx ON sessions (previous_token_hash);

-- What a count is of, an email or a network address, is a hash too: people
-- type passwords in the wrong field.
CREATE TABLE login_counts (
    key_hash bytea CONSTRAINT login_counts_pkey PRIMARY KEY,
    count integer NOT NULL,
    began_at timestamptz NOT NULL
);

CREATE INDEX login_counts_began_at_idx ON login_counts (began_at);
