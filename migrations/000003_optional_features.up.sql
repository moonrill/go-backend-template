CREATE TABLE email_jobs (
    token_hash bytea PRIMARY KEY,
    ciphertext bytea NOT NULL,
    attempts smallint NOT NULL DEFAULT 0,
    next_run timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    failed boolean NOT NULL DEFAULT false
);
CREATE INDEX email_jobs_due ON email_jobs(next_run) WHERE NOT failed;

CREATE TABLE files (
    id uuid PRIMARY KEY,
    owner_id uuid NOT NULL REFERENCES users(id),
    media_type text NOT NULL,
    size_bytes bigint NOT NULL,
    ready boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX files_pending ON files(created_at) WHERE NOT ready;
CREATE INDEX files_owner ON files(owner_id);

CREATE TABLE request_keys (
    actor_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    operation text NOT NULL,
    key_hash bytea NOT NULL,
    fingerprint bytea NOT NULL,
    result jsonb,
    expires_at timestamptz NOT NULL DEFAULT now() + interval '24 hours',
    PRIMARY KEY(actor_id, operation, key_hash)
);
CREATE INDEX request_keys_expiry ON request_keys(expires_at);

CREATE TABLE audit_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    occurred_at timestamptz NOT NULL DEFAULT now(),
    actor_id uuid,
    action text NOT NULL,
    target_id uuid,
    status smallint NOT NULL
);
CREATE INDEX audit_events_time ON audit_events(occurred_at);
CREATE INDEX audit_events_actor ON audit_events(actor_id,occurred_at);
REVOKE ALL ON audit_events, request_keys, email_jobs, files FROM PUBLIC;
