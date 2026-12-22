-- +goose Up
-- Who may use the control plane: organizations, people, and which person is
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

CREATE TABLE people (
    id uuid CONSTRAINT people_pkey PRIMARY KEY,
    email text COLLATE "C" NOT NULL CONSTRAINT people_email_key UNIQUE,
    created_at timestamptz NOT NULL
);

CREATE TABLE members (
    organization_id uuid NOT NULL CONSTRAINT members_organization_id_fkey REFERENCES organizations,
    person_id uuid NOT NULL CONSTRAINT members_person_id_fkey REFERENCES people,
    role text NOT NULL,
    CONSTRAINT members_pkey PRIMARY KEY (organization_id, person_id)
);

CREATE INDEX members_person_id_idx ON members (person_id);
