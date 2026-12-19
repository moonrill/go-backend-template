CREATE TABLE auth_credentials (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    password_hash text NOT NULL
);

CREATE TABLE auth_sessions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    refresh_hash bytea UNIQUE NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    ip_address text NOT NULL DEFAULT '',
    user_agent text NOT NULL DEFAULT ''
);

CREATE INDEX auth_sessions_user ON auth_sessions (user_id) WHERE revoked_at IS NULL;
CREATE INDEX auth_sessions_expiry ON auth_sessions (expires_at);
CREATE INDEX auth_sessions_revoked ON auth_sessions (revoked_at) WHERE revoked_at IS NOT NULL;

CREATE TABLE auth_actions (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    purpose text NOT NULL CHECK (purpose IN ('verify', 'reset')),
    token_hash bytea NOT NULL UNIQUE,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, purpose)
);

CREATE INDEX auth_actions_expiry ON auth_actions (expires_at);

CREATE TABLE auth_accounts (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider text NOT NULL CHECK (provider IN ('google', 'github')),
    subject text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, subject),
    UNIQUE (user_id, provider)
);

CREATE TABLE auth_factors (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    secret bytea NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    last_step bigint NOT NULL DEFAULT -1,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE auth_flows (
    state_hash bytea PRIMARY KEY,
    expires_at timestamptz NOT NULL
);

CREATE INDEX auth_flows_expiry ON auth_flows (expires_at);

-- Invalidate sessions even when users are edited outside the auth adapter.
CREATE FUNCTION invalidate_user_auth() RETURNS trigger LANGUAGE plpgsql
SET search_path FROM CURRENT AS $$
BEGIN
    UPDATE auth_sessions SET revoked_at=now(), updated_at=now() WHERE user_id=NEW.id AND revoked_at IS NULL;
    DELETE FROM auth_actions WHERE user_id=NEW.id;
    DELETE FROM auth_factors WHERE user_id=NEW.id AND NOT enabled;
    IF NEW.email IS DISTINCT FROM OLD.email THEN
        NEW.email_verified_at := NULL;
    END IF;
    NEW.auth_version := OLD.auth_version + 1;
    RETURN NEW;
END;
$$;
CREATE TRIGGER users_invalidate_auth BEFORE UPDATE OF email, is_active, deleted_at ON users
FOR EACH ROW WHEN (NEW.email IS DISTINCT FROM OLD.email OR NOT NEW.is_active OR NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION invalidate_user_auth();
