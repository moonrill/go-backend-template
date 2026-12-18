# Authentication and authorization

Authentication is optional and uses the same flat module layout as [users](../internal/modules/users). The [auth handler](../internal/modules/auth/handler.go) checks identity before protected routes. The service derives the profile owner from the authenticated session. Only administrators reach the users management handlers.

## Activation and migration

1. Set APP_ENV explicitly. Keep development and test isolated. In these environments the example users API remains open when PostgreSQL is enabled and auth is off. Staging and production omit both users and auth routes when auth is off. Health checks remain available.
2. Back up the target database and apply [migration 000002](../migrations/000002_auth.up.sql) after 000001 using the existing [migration workflow](database.md). Use one migration runner per database. The CLI tracks the latest version while the embedded test runner records each applied version.
3. Set DATABASE_ENABLED=true, DATABASE_URL, AUTH_ENABLED=true, and AUTH_JWT_SECRET. Generate a fresh random secret for each environment, for example with `openssl rand -hex 32`. Store it in a secret manager. Startup requires at least 32 bytes, a live database and the three auth tables. It does not run migrations.
4. Start the API over HTTPS. For the first admin, restrict access to trusted operators during bootstrap. Register an account, sign in, read its UUID via GET /api/auth/me and verify control of its email out of band. Run the parameterized statement below through an authorized database client with that UUID and normalized address. Confirm exactly one returned row. Never promote an account based only on a claimed email.

~~~sql
UPDATE users SET role = 'admin', updated_at = now()
WHERE id = $1 AND email = $2 AND is_active AND deleted_at IS NULL
  AND EXISTS (SELECT 1 FROM auth_credentials WHERE user_id = users.id)
RETURNING id, role;
~~~

Existing users and accounts created by the admin API have no password until enrolled. Connect the email adapter first, then use the password reset flow for the existing address. No default password is created. Deactivating or soft-deleting a user revokes sessions and deletes pending actions. Re-enabling the account requires a fresh login. Changing the email also clears verification.

If deployment fails, stop writes, inspect migration status and restore the previous application with protected routes blocked at the gateway. Keep the additive tables during application rollback. Restore the backup or repair the migration before retrying. The down migration deletes all auth credentials, sessions, and actions. Reserve it for disposable environments or an explicitly planned destructive rollback.

## Access matrix with AUTH_ENABLED=true

| Operation | Anonymous | Viewer | Member | Admin |
| --- | --- | --- | --- | --- |
| Register, login, request email actions | Yes | Yes | Yes | Yes |
| Refresh or consume an email action | Valid token | Valid token | Valid token | Valid token |
| GET /api/auth/me | No | Own | Own | Own |
| PATCH /api/auth/me | No | No | Own name | Own name |
| Change password, logout, logout all | No | Own | Own | Own |
| List, read, create, update or delete via /api/users | No | No | No | Yes |
| Change role or active status via PATCH /api/users/{id} | No | No | No | Yes |

Anonymous protected requests return 401. A valid session with insufficient rights returns 403. Registration always creates an active member and only accepts email, full_name and password. Profile edits accept full_name alone. Unknown fields, including role and is_active, return 400. JSON payloads are limited to 64 KiB.

## Session flows

Use the [OpenAPI specification](openapi.yaml) for bodies and response envelopes. Paths below are relative to /api/auth. All operations except profile reads and edits use POST.

- Register with /register, then sign in with /login. Passwords are 12–72 bytes. bcrypt cost 11 measured about 96 ms per hash on a local i7-10700 (three samples per cost, about 47 ms at 10 and 189 ms at 12). Recheck with `go test ./internal/modules/auth -bench BenchmarkPassword -benchmem` on deployment hardware.
- Bearer mode returns data.access_token, data.refresh_token and data.expires_in. Send the access token in the Authorization header with the Bearer scheme. Access JWTs use HS256, issuer go-backend-template, audience api and a 10-minute expiration. Each protected request checks the session, account status and current role in PostgreSQL. Committed revocations and role changes apply on the next check. In-flight requests may finish.
- Submit refresh_token to /refresh. The 32-byte random token is stored as a SHA-256 digest. A single conditional UPDATE replaces the digest. Exactly one concurrent refresh wins. Reusing the old token returns 401 and leaves the winner valid. Serialize refresh in the client and replace both tokens together. Sessions expire 30 days after login, including after rotation.
- /logout revokes one session. /logout-all revokes all current sessions. /change-password requires current_password and new_password. Password changes and resets revoke all sessions and invalidate pending email actions in the same transaction.
- Rotate the JWT secret by coordinating a replacement across all replicas. There is no overlap of signing keys. Existing access tokens fail on updated replicas, while unrevoked refresh tokens can obtain new ones. For a compromise, revoke affected sessions as well.

### Browser mode

AUTH_COOKIES=true selects cookie transport for the deployment. Configure explicit CORS_ORIGINS including the browser origin. Use same-site HTTPS, credentials included, and the X-CSRF header with value 1 plus an allowed Origin on every write, including login and logout. Login and refresh return 204 with Secure, HttpOnly, SameSite=Strict cookies named __Host-access and __Host-refresh, scoped to / without Domain. Refresh needs no JSON body. Logout and password change clear both cookies. The server enforces session expiry independently of the browser. Do not put credentials in URLs.

### Single-use email actions

The default executable has no outbound mail provider. To enable delivery, wire an implementation of auth.Mailer into server.Dependencies.Mailer in internal/app before constructing the server. It receives a normalized address, purpose and raw token. Use a trusted frontend URL and submit the token in the confirmation body. Never include tokens in application logs. Without an adapter the two request endpoints return 503 and no email is sent.

- /forgot-password accepts email. Confirm with token and new_password at /reset-password.
- /request-verification accepts email. Confirm with token at /verify-email. Verification records verified_at for an enrolled account. Login does not require verified email in this template.
- Tokens expire in 15 minutes. A newer request replaces the previous token for that account and purpose. Consumption is atomic. Request endpoints return 202 even for unknown accounts and delivery failures when the adapter is configured. Monitor delivery failures inside the adapter without exposing recipients or tokens.

## Verification

Set TEST_DATABASE_URL to a disposable PostgreSQL database with schema creation privileges. Run `go test -count=1 ./...`. The [integration test](../internal/modules/auth/integration_test.go) uses an in-memory mailbox, concurrent refresh attempts, role changes, and legacy account enrollment. No external mail service is contacted.
