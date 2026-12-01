-- +goose Up
CREATE TYPE event_kind AS ENUM ('meeting', 'conference', 'sport');

CREATE TABLE accounts (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL,
    email text NOT NULL,
    password_hash text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX accounts_email_key ON accounts (lower(email));

CREATE TABLE templates (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id bigint NOT NULL REFERENCES accounts (id),
    name text NOT NULL,
    docuseal_id bigint NOT NULL UNIQUE,
    slug text NOT NULL UNIQUE,
    external_id text NOT NULL UNIQUE,
    reusable boolean NOT NULL DEFAULT true,
    roles text[] NOT NULL DEFAULT '{}',
    archived_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX templates_account_id_idx ON templates (account_id);

CREATE TABLE events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id bigint NOT NULL REFERENCES accounts (id),
    template_id bigint REFERENCES templates (id),
    slug text NOT NULL UNIQUE,
    name text NOT NULL,
    kind event_kind NOT NULL,
    starts_on date NOT NULL,
    description text,
    archived_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX events_account_id_idx ON events (account_id);
CREATE INDEX events_template_id_idx ON events (template_id);

CREATE TABLE submissions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id bigint NOT NULL REFERENCES accounts (id),
    template_id bigint NOT NULL REFERENCES templates (id),
    docuseal_id bigint NOT NULL UNIQUE,
    completed_at timestamptz,
    expired_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX submissions_account_id_idx ON submissions (account_id);
CREATE INDEX submissions_template_id_idx ON submissions (template_id);

CREATE TABLE submitters (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    submission_id bigint NOT NULL REFERENCES submissions (id) ON DELETE CASCADE,
    docuseal_id bigint NOT NULL UNIQUE,
    slug text NOT NULL UNIQUE,
    external_id text NOT NULL UNIQUE,
    name text NOT NULL,
    email text,
    role text,
    opened_at timestamptz,
    started_at timestamptz,
    declined_at timestamptz,
    completed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX submitters_submission_id_idx ON submitters (submission_id);

CREATE TABLE attendees (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id bigint NOT NULL REFERENCES accounts (id),
    event_id bigint NOT NULL REFERENCES events (id),
    submitter_id bigint NOT NULL UNIQUE REFERENCES submitters (id),
    name text NOT NULL,
    email text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (event_id, email)
);

CREATE INDEX attendees_account_id_idx ON attendees (account_id);

CREATE TABLE documents (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id bigint NOT NULL REFERENCES accounts (id),
    template_id bigint NOT NULL REFERENCES templates (id),
    submission_id bigint UNIQUE REFERENCES submissions (id),
    attendee_id bigint UNIQUE REFERENCES attendees (id),
    archived_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX documents_account_id_idx ON documents (account_id);
CREATE INDEX documents_template_id_idx ON documents (template_id);

-- Session store of github.com/alexedwards/scs/pgxstore.
CREATE TABLE sessions (
    token text PRIMARY KEY,
    data bytea NOT NULL,
    expiry timestamptz NOT NULL
);

CREATE INDEX sessions_expiry_idx ON sessions (expiry);
