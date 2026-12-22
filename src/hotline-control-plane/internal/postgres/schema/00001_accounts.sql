-- +goose Up
-- Who may use the control plane: organizations, users, and which user is
-- a member of which organization.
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
    created_at timestamptz NOT NULL
);

CREATE TABLE members (
    organization_id uuid NOT NULL CONSTRAINT members_organization_id_fkey REFERENCES organizations,
    user_id uuid NOT NULL CONSTRAINT members_user_id_fkey REFERENCES users,
    role text NOT NULL,
    CONSTRAINT members_pkey PRIMARY KEY (organization_id, user_id)
);

CREATE INDEX members_user_id_idx ON members (user_id);
