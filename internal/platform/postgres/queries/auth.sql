-- name: LoginAccount :one
SELECT u.id, c.password_hash
FROM users u JOIN auth_credentials c ON u.id = c.user_id
WHERE u.email = $1 AND u.is_active AND u.deleted_at IS NULL;

-- name: CurrentHash :one
SELECT password_hash FROM auth_credentials WHERE user_id = $1;

-- name: LockActiveUser :one
SELECT id FROM users WHERE id = $1 AND is_active AND deleted_at IS NULL FOR UPDATE;

-- name: SessionRole :one
SELECT u.role FROM auth_sessions s JOIN users u ON s.user_id = u.id
WHERE s.id = sqlc.arg(session_id) AND u.id = sqlc.arg(user_id)
  AND s.revoked_at IS NULL AND s.expires_at > now()
  AND u.is_active AND u.deleted_at IS NULL;

-- name: ClearActions :exec
DELETE FROM auth_actions WHERE user_id = $1;

-- name: RevokeAll :exec
WITH changed AS (UPDATE users SET auth_version=auth_version+1 WHERE users.id=$1 RETURNING users.id)
UPDATE auth_sessions SET revoked_at=now(), updated_at=now() WHERE user_id IN (SELECT id FROM changed) AND revoked_at IS NULL;

-- name: ChangeHash :execrows
UPDATE auth_credentials SET password_hash = sqlc.arg(next_hash)
WHERE user_id = sqlc.arg(user_id) AND password_hash = sqlc.arg(old_hash);

-- name: IssueAction :execrows
INSERT INTO auth_actions (user_id, purpose, token_hash, expires_at)
SELECT u.id, sqlc.arg(purpose)::text, sqlc.arg(token_hash)::bytea, now() + interval '15 minutes'
FROM users u WHERE u.email = sqlc.arg(email) AND u.is_active AND u.deleted_at IS NULL FOR UPDATE
ON CONFLICT (user_id, purpose)
DO UPDATE SET created_at=now(), token_hash = excluded.token_hash, expires_at = excluded.expires_at;

-- name: LockActionOwner :one
SELECT u.id FROM users u JOIN auth_actions a ON u.id = a.user_id
WHERE a.token_hash = $1 AND a.purpose = $2 AND u.is_active AND u.deleted_at IS NULL
FOR UPDATE OF u;

-- name: ConsumeAction :execrows
DELETE FROM auth_actions WHERE token_hash = $1 AND purpose = $2 AND expires_at > now();

-- name: MarkVerified :execrows
UPDATE users SET email_verified_at=now() WHERE id=$1;

-- name: ResetHash :exec
INSERT INTO auth_credentials (user_id, password_hash) VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE SET password_hash = excluded.password_hash;

-- name: ClearPendingFactor :exec
DELETE FROM auth_factors WHERE user_id=$1 AND NOT enabled;
