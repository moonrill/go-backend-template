# Authentication and authorization

Authentication is optional and uses the same flat module layout as [users](../internal/modules/users). The [auth handler](../internal/modules/auth/handler.go) checks identity before protected routes. The service derives the profile owner from the authenticated session. Only administrators reach the users management handlers.

Registration returns 201 with the new user in data. Password reset and verification requests return 202 with the same generic data.message for known and unknown addresses. Logout, password changes, completed resets and verification return 200 with data.message.

## Activation and migration

1. Set APP_ENV explicitly. Keep development and test isolated. In these environments the example users API remains open when PostgreSQL is enabled and auth is off. Staging and production omit both users and auth routes when auth is off. Health checks remain available.
2. Back up the target database and apply migrations through [000002](../migrations/000002_create_auth.up.sql) using the existing [migration workflow](database.md). Use one migration runner per database. The CLI tracks the latest version while the embedded test runner records each applied version.
3. Set DATABASE_ENABLED=true, DATABASE_URL, AUTH_ENABLED=true, and AUTH_JWT_SECRET. Generate a fresh random secret for each environment, for example with `openssl rand -hex 32`. Store it in a secret manager. Startup requires at least 32 bytes, a live database and the three auth tables. It does not run migrations.
4. Start the API over HTTPS. For the first admin, restrict access to trusted operators during bootstrap. Register an account, sign in, read its UUID via GET /api/auth/me and verify control of its email out of band. Run the parameterized statement below through an authorized database client with that UUID and normalized address. Confirm exactly one returned row. Never promote an account based only on a claimed email.

~~~sql
UPDATE users SET role = 'admin', updated_at = now()
WHERE id = $1 AND email = $2 AND is_active AND deleted_at IS NULL
  AND EXISTS (SELECT 1 FROM auth_credentials WHERE user_id = users.id)
RETURNING id, role;
~~~

Users without credentials, including those created without a password by an administrator, cannot sign in until enrolled. Connect the email adapter first, then use the password reset flow for the existing address. No default password is created. Deactivating or soft-deleting a user revokes sessions and deletes pending actions. Re-enabling the account requires a fresh login. Changing the email also clears verification.

With AUTH_ENABLED=true an administrator can create an account via POST /api/users. An optional `password` (12–72 UTF-8 bytes) is hashed with bcrypt and saved in the same transaction as the user. An active account can then sign in immediately. Omit the password for reset-based enrollment. The unauthenticated development and test routes reject passwords. Public POST /api/auth/register always creates an active user and does not accept role or is_active.

```json
{"email":"jane@example.com","full_name":"Jane Doe","role":"user","password":"ExamplePassword123!"}
```

The profile, user details and list always include email_verified and email_verified_at. Before verification these are false and null. A verified address has a timestamp in RFC 3339 format. Passwords and hashes are never returned. Use the auth endpoints for password changes.

If deployment fails, stop writes, inspect migration status and restore the previous application with protected routes blocked at the gateway. Keep the additive tables during application rollback. Restore the backup or repair the migration before retrying. Rolling back 000002 deletes all auth data, including credentials and enrolled factors. Reserve this for disposable environments.

## Access matrix with AUTH_ENABLED=true

| Operation | Anonymous | User | Admin |
| --- | --- | --- | --- |
| Register, login, request email actions | Yes | Yes | Yes |
| Refresh or consume an email action | Valid token | Valid token | Valid token |
| GET /api/auth/me | No | Own | Own |
| PATCH /api/auth/me | No | Own name | Own name |
| Change password, logout, logout all | No | Own | Own |
| List, read, create, update or delete via /api/users | No | No | Yes |
| Change role or active status via PATCH /api/users/{id} | No | No | Yes |

Anonymous protected requests return 401. A valid session with insufficient rights returns 403. Registration always creates an active user and only accepts email, full_name and password. Profile edits accept full_name alone. Unknown fields, including role and is_active, return 400. JSON payloads are limited to 64 KiB.

## Session flows

Use the [OpenAPI specification](openapi.yaml) for bodies and response envelopes. Paths below are relative to /api/auth. All operations except profile reads and edits use POST.

- Register with /register, then sign in with /login. Passwords are 12–72 bytes. bcrypt cost 11 measured about 96 ms per hash on a local i7-10700 (three samples per cost, about 47 ms at 10 and 189 ms at 12). Recheck with `go test ./internal/modules/auth -bench BenchmarkPassword -benchmem` on deployment hardware.
- Bearer mode returns data.access_token, data.refresh_token and data.expires_in. Send the access token in the Authorization header with the Bearer scheme. Access JWTs use HS256, issuer go-backend-template, audience api and a 10-minute expiration. In the default strict PostgreSQL mode, each protected request checks the session, account status and current role in PostgreSQL. Committed revocations and role changes apply on the next check. In-flight requests may finish.
- Submit refresh_token to /refresh. The 32-byte random token is stored as a SHA-256 digest. A user row lock serializes rotation with login and session changes. Exactly one concurrent refresh wins. Reusing the old token returns 401 and leaves the winner valid. Serialize refresh in the client and replace both tokens together. By default sessions expire 30 days after login, including after rotation.
- /logout revokes one session. /logout-all revokes all current sessions. /change-password requires current_password and new_password. Password changes and resets revoke all sessions and invalidate pending email actions in the same transaction.
- Rotate the JWT secret by coordinating a replacement across all replicas. There is no overlap of signing keys. Existing access tokens fail on updated replicas, while unrevoked refresh tokens can obtain new ones. For a compromise, revoke affected sessions as well.

### Swagger UI

In Bearer mode, open `/api/swagger/index.html`, click **Authorize** and paste `data.access_token` from login. The bundled UI adds the Bearer prefix once, including in the generated curl command. Other HTTP clients must send `Authorization: Bearer <access_token>`.

### Browser mode

AUTH_COOKIES=true selects cookie transport for the deployment. Configure explicit CORS_ORIGINS including the browser origin. Use same-site HTTPS, credentials included, and the X-CSRF header with value 1 plus an allowed Origin on every write, including login and logout. Login and refresh return 200 with only data.expires_in in JSON and Secure, HttpOnly, SameSite=Strict cookies named __Host-access and __Host-refresh, scoped to / without Domain. Refresh needs no JSON body. Logout and password change clear both cookies. The server enforces session expiry independently of the browser. Do not put credentials in URLs.

### Single-use email actions

The default executable has no outbound mail provider. To enable delivery, wire an implementation of auth.Mailer into server.Dependencies.Mailer in internal/app before constructing the server. It receives a normalized address, purpose and raw token. Use a trusted frontend URL and submit the token in the confirmation body. Never include tokens in application logs. Without an adapter the two request endpoints return 503 and no email is sent.

- /forgot-password accepts email. Confirm with token and new_password at /reset-password.
- /request-verification accepts email. Confirm with token at /verify-email. Verification records users.email_verified_at for an enrolled account. Login does not require verified email in this template.
- Tokens expire in 15 minutes. A newer request replaces the previous token for that account and purpose. Consumption is atomic. Request endpoints return 202 even for unknown accounts and delivery failures when the adapter is configured. Monitor delivery failures inside the adapter without exposing recipients or tokens.

## Verification

Set TEST_DATABASE_URL to a disposable PostgreSQL database with schema creation privileges. Run `go test -count=1 ./...`. The [integration test](../internal/modules/auth/integration_test.go) uses an in-memory mailbox, concurrent refresh attempts, role changes, and legacy account enrollment. No external mail service is contacted.

## Phase 2 session and provider options

~~~dotenv
AUTH_ACCESS_TTL=10m
AUTH_REFRESH_TTL=720h
AUTH_MAX_SESSIONS_PER_USER=5
AUTH_CLEANUP_ENABLED=true
AUTH_CLEANUP_INTERVAL=1h
AUTH_CLEANUP_BATCH_SIZE=1000
AUTH_REVOKED_SESSION_RETENTION=168h

# Optional Phase 2 features. See docs/authentication.md before enabling.
AUTH_SESSION_STORE=postgres
AUTH_VALIDATION_MODE=strict
AUTH_SLIDING=false
AUTH_TOTP_ENABLED=false
AUTH_TOTP_KEY=
AUTH_GOOGLE_ENABLED=false
AUTH_GOOGLE_CLIENT_ID=
AUTH_GOOGLE_CLIENT_SECRET=
AUTH_GOOGLE_REDIRECT_URL=
AUTH_GITHUB_ENABLED=false
AUTH_GITHUB_CLIENT_ID=
AUTH_GITHUB_CLIENT_SECRET=
AUTH_GITHUB_REDIRECT_URL=
~~~

### Upgrade and session policy

Back up the database and stop old writers before upgrading. For databases created before the two-module baseline, see [migration compatibility](database.md#existing-databases) before running any migration command. All replicas must share session settings and secrets.

- GET /api/auth/sessions lists only the caller's live sessions. The current flag identifies the caller. Client IP and User-Agent describe the login and are untrusted metadata. updated_at is the most recent refresh, not the last HTTP request. Review retention and trusted proxies before collecting these fields.
- DELETE /api/auth/sessions/{id} revokes that session for its owner. POST /api/auth/logout-others keeps only the current one. A new login evicts the oldest active sessions above the configured cap (1–100). Access lifetime is at most one hour and shorter than refresh lifetime.
- With PostgreSQL, cleanup runs at startup and every interval when authentication and cleanup are enabled. Each transaction deletes at most the batch size. An advisory lock serializes batches across replicas. Runs stop after one minute and are cancelled on shutdown. Unrevoked expired sessions, expired actions, expired OAuth flows and unconfirmed TOTP setups older than ten minutes are removed. Revoked sessions use their own retention period (0s for immediate eligibility). Metrics are auth_cleanup_deleted_total and auth_cleanup_failures_total.
- AUTH_SLIDING=true renews the session lifetime on successful refresh only. Continuous use can extend it indefinitely. AUTH_VALIDATION_MODE=hybrid skips session validation only on GET /api/auth/me. The profile still reads the active user. A revoked JWT can read this endpoint until access expiry. Writes, session management and admin routes always check live state.
- AUTH_SESSION_STORE=redis requires REDIS_ENABLED=true and a dedicated Redis database shared by replicas. Session lists and refresh digest lookups use TTL. Revocation removes entries, without SQL retention. PostgreSQL still owns account state, roles and the session generation. Changing passwords or disabling accounts invalidates older generations immediately in strict mode. Stale keys expire by TTL. A Redis outage does not fall back to PostgreSQL sessions. Storage changes do not migrate sessions. Before switching, stop writers, invalidate old sessions in both stores and rotate JWT keys to prevent old sessions from becoming usable again. Losing Redis state requires signing in again.

### Google and GitHub sign-in

Enable either provider independently and set its client ID, secret and exact redirect URL registered with the provider. Use a trusted HTTPS front-end callback (loopback HTTP only for local testing). Replace {provider} with google or github. Endpoints use the same cookie and CSRF rules as other writes.

1. POST /api/auth/oauth/{provider}/start. Save state and verifier in private per-flow client state. Navigate to authorization_url. Never send the verifier in a URL or log the callback query.
2. On return, compare state with the saved value and clear the callback URL. POST /api/auth/oauth/{provider}/finish with JSON fields code, state, verifier and optional totp_code. Each flow expires after ten minutes and is consumed once, including failed exchanges. Start again if a code is required. Tokens follow the usual login contract.
3. A new verified provider email creates an active user. Existing email alone never links accounts. To attach another identity, authenticate first, then use /api/auth/oauth/{provider}/link/start and /link/finish with the same session and matching verified provider email. A provider subject can belong to only one account. OAuth access tokens are used only to fetch the profile. Local password hashes remain in auth_credentials, while auth_accounts holds external identities.

### Authenticator apps

Generate an independent 32-byte key with openssl rand -hex 32 for AUTH_TOTP_KEY. Back it up securely. Enable AUTH_TOTP_ENABLED consistently. Enrolled accounts fail closed if the feature is disabled or the key is lost. There are no automatic recovery codes. Establish an identity-verified recovery process before rollout.

1. POST /api/auth/2fa/setup with the current password in the password field and a valid session. OAuth-only users must enroll a password via the reset flow first. Render data.otpauth_uri locally in the authenticator. Never log or share this secret.
2. POST /api/auth/2fa/enable with totp_code as a six-digit string within ten minutes. Enabling revokes existing sessions. Submit a fresh totp_code with subsequent password or provider logins. A time step can be used only once. Keep clocks synchronized.
3. POST /api/auth/2fa/disable with an authenticated session and a fresh totp_code. Sign in again. Password reset alone does not disable the second factor.
