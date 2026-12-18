CREATE TABLE auth_credentials (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    password_hash text NOT NULL,
    verified_at timestamptz
);
CREATE TABLE auth_sessions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    refresh_hash bytea UNIQUE NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz
);
CREATE INDEX auth_sessions_user ON auth_sessions(user_id) WHERE revoked_at IS NULL;
CREATE INDEX auth_sessions_expiry ON auth_sessions(expires_at);
CREATE TABLE auth_actions (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    purpose text NOT NULL CHECK (purpose IN ('verify','reset')),
    token_hash bytea NOT NULL UNIQUE,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY(user_id,purpose)
);
CREATE INDEX auth_actions_expiry ON auth_actions(expires_at);

-- Also invalidate sessions when an administrator edits users outside the auth adapter.
CREATE FUNCTION invalidate_user_auth() RETURNS trigger LANGUAGE plpgsql
SET search_path FROM CURRENT AS $$
BEGIN
    UPDATE auth_sessions SET revoked_at=now() WHERE user_id=NEW.id AND revoked_at IS NULL;
    DELETE FROM auth_actions WHERE user_id=NEW.id;
    IF NEW.email IS DISTINCT FROM OLD.email THEN
        UPDATE auth_credentials SET verified_at=NULL WHERE user_id=NEW.id;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER users_invalidate_auth AFTER UPDATE OF email, is_active, deleted_at ON users
FOR EACH ROW WHEN (NEW.email IS DISTINCT FROM OLD.email OR NOT NEW.is_active OR NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION invalidate_user_auth();
