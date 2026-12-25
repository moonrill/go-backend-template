# Features and security

[README](../README.md) · [Authentication and authorization](#authentication-and-authorization) · [Optional features](#optional-features) · [Security baseline](#security-baseline)

## Authentication and authorization

Authentication is optional and uses the same flat module layout as [users](../internal/modules/users). The [auth handler](../internal/modules/auth/handler.go) checks identity before protected routes. The service derives the profile owner from the authenticated session. Only administrators reach the users management handlers.

Registration returns 201 with the new user in data. Password reset and verification requests return 202 with the same generic data.message for known and unknown addresses. Logout, password changes, completed resets and verification return 200 with data.message.

### Activation and migration

1. Set APP_ENV explicitly. Keep development and test isolated. In these environments the example users API remains open when PostgreSQL is enabled and auth is off. Staging and production omit both users and auth routes when auth is off. Health checks remain available.
2. Back up the target database and apply migrations through [000002](../migrations/000002_create_auth.up.sql) using the existing [migration workflow](development.md#database). Use one migration runner per database. The CLI tracks the latest version while the embedded test runner records each applied version.
3. Set DATABASE_ENABLED=true, DATABASE_URL, AUTH_ENABLED=true, and AUTH_JWT_SECRET. Generate a fresh random secret for each environment, for example with `openssl rand -hex 32`. Store it in a secret manager. Startup requires at least 32 bytes, a live database and the six auth tables from 000002. It does not run migrations.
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

### Access matrix with AUTH_ENABLED=true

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

### Session flows

Use the [OpenAPI specification](openapi.yaml) for bodies and response envelopes. Paths below are relative to /api/auth. All operations except profile reads and edits use POST.

- Register with /register, then sign in with /login. Passwords are 12–72 bytes. bcrypt cost 11 measured about 96 ms per hash on a local i7-10700 (three samples per cost, about 47 ms at 10 and 189 ms at 12). Recheck with `go test ./internal/modules/auth -bench BenchmarkPassword -benchmem` on deployment hardware.
- Bearer mode returns data.access_token, data.refresh_token and data.expires_in. Send the access token in the Authorization header with the Bearer scheme. Access JWTs use HS256, issuer go-backend-template, audience api and a 10-minute expiration. In the default strict PostgreSQL mode, each protected request checks the session, account status and current role in PostgreSQL. Committed revocations and role changes apply on the next check. In-flight requests may finish.
- Submit refresh_token to /refresh. The 32-byte random token is stored as a SHA-256 digest. A user row lock serializes rotation with login and session changes. Exactly one concurrent refresh wins. Reusing the old token returns 401 and leaves the winner valid. Serialize refresh in the client and replace both tokens together. By default sessions expire 30 days after login, including after rotation.
- /logout revokes one session. /logout-all revokes all current sessions. /change-password requires current_password and new_password. Password changes and resets revoke all sessions and invalidate pending email actions in the same transaction.
- Rotate the JWT secret by coordinating a replacement across all replicas. There is no overlap of signing keys. Existing access tokens fail on updated replicas, while unrevoked refresh tokens can obtain new ones. For a compromise, revoke affected sessions as well.

#### Swagger UI

In Bearer mode, open `/api/swagger/index.html`, click **Authorize** and paste `data.access_token` from login. The bundled UI adds the Bearer prefix once, including in the generated curl command. Other HTTP clients must send `Authorization: Bearer <access_token>`.

#### Browser mode

AUTH_COOKIES=true selects cookie transport for the deployment. Configure explicit CORS_ORIGINS including the browser origin. Use same-site HTTPS, credentials included, and the X-CSRF header with value 1 plus an allowed Origin on every write, including login and logout. Login and refresh return 200 with only data.expires_in in JSON and Secure, HttpOnly, SameSite=Strict cookies named __Host-access and __Host-refresh, scoped to / without Domain. Refresh needs no JSON body. Logout and password change clear both cookies. The server enforces session expiry independently of the browser. Do not put credentials in URLs.

#### Single-use email actions

Email is disabled by default. Enable the [Resend adapter](#email) for direct or queued delivery. Without an adapter both request endpoints return 503. Submit tokens in the confirmation body and keep them out of logs.

- /forgot-password accepts email. Confirm with token and new_password at /reset-password.
- /request-verification accepts email. Confirm with token at /verify-email. Verification records users.email_verified_at for an enrolled account. Login does not require verified email in this template.
- Tokens expire in 15 minutes. A newer request replaces the previous token for that account and purpose. Consumption is atomic. Request endpoints return 202 even for unknown accounts and delivery failures when the adapter is configured. Monitor delivery failures inside the adapter without exposing recipients or tokens.

### Authentication tests

Set TEST_DATABASE_URL to a disposable PostgreSQL database with schema creation privileges. Run `go test -count=1 ./...`. The [integration test](../internal/modules/auth/integration_test.go) uses an in-memory mailbox, concurrent refresh attempts, role changes, and legacy account enrollment. No external mail service is contacted.

### Session and provider options

~~~dotenv
AUTH_ACCESS_TTL=10m
AUTH_REFRESH_TTL=720h
AUTH_MAX_SESSIONS_PER_USER=5
AUTH_CLEANUP_ENABLED=true
AUTH_CLEANUP_INTERVAL=1h
AUTH_CLEANUP_BATCH_SIZE=1000
AUTH_REVOKED_SESSION_RETENTION=168h

# Optional authentication settings. See docs/features.md#authentication-and-authorization before enabling.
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

#### Upgrade and session policy

Back up the database and stop old writers before upgrading. For databases created before the two-module baseline, see [migration compatibility](development.md#existing-databases) before running any migration command. All replicas must share session settings and secrets.

- GET /api/auth/sessions lists only the caller's live sessions. The current flag identifies the caller. Client IP and User-Agent describe the login and are untrusted metadata. updated_at is the most recent refresh, not the last HTTP request. Review retention and trusted proxies before collecting these fields.
- DELETE /api/auth/sessions/{id} revokes that session for its owner. POST /api/auth/logout-others keeps only the current one. A new login evicts the oldest active sessions above the configured cap (1–100). Access lifetime is at most one hour and shorter than refresh lifetime.
- With PostgreSQL, cleanup runs at startup and every interval when authentication and cleanup are enabled. Each transaction deletes at most the batch size. An advisory lock serializes batches across replicas. Runs stop after one minute and are cancelled on shutdown. Unrevoked expired sessions, expired actions, expired OAuth flows and unconfirmed TOTP setups older than ten minutes are removed. Revoked sessions use their own retention period (0s for immediate eligibility). Metrics are auth_cleanup_deleted_total and auth_cleanup_failures_total.
- AUTH_SLIDING=true renews the session lifetime on successful refresh only. Continuous use can extend it indefinitely. AUTH_VALIDATION_MODE=hybrid skips session validation only on GET /api/auth/me. The profile still reads the active user. A revoked JWT can read this endpoint until access expiry. Writes, session management and admin routes always check live state.
- AUTH_SESSION_STORE=redis requires REDIS_ENABLED=true and a dedicated Redis database shared by replicas. Session lists and refresh digest lookups use TTL. Revocation removes entries, without SQL retention. PostgreSQL still owns account state, roles and the session generation. Changing passwords or disabling accounts invalidates older generations immediately in strict mode. Stale keys expire by TTL. A Redis outage does not fall back to PostgreSQL sessions. Storage changes do not migrate sessions. Before switching, stop writers, invalidate old sessions in both stores and rotate JWT keys to prevent old sessions from becoming usable again. Losing Redis state requires signing in again.

#### Google and GitHub sign-in

Enable either provider independently and set its client ID, secret and exact redirect URL registered with the provider. Use a trusted HTTPS front-end callback (loopback HTTP only for local testing). Replace {provider} with google or github. Endpoints use the same cookie and CSRF rules as other writes.

1. POST /api/auth/oauth/{provider}/start. Save state and verifier in private per-flow client state. Navigate to authorization_url. Never send the verifier in a URL or log the callback query.
2. On return, compare state with the saved value and clear the callback URL. POST /api/auth/oauth/{provider}/finish with JSON fields code, state, verifier and optional totp_code. Each flow expires after ten minutes and is consumed once, including failed exchanges. Start again if a code is required. Tokens follow the usual login contract.
3. A new verified provider email creates an active user. Existing email alone never links accounts. To attach another identity, authenticate first, then use /api/auth/oauth/{provider}/link/start and /link/finish with the same session and matching verified provider email. A provider subject can belong to only one account. OAuth access tokens are used only to fetch the profile. Local password hashes remain in auth_credentials, while auth_accounts holds external identities.

#### Authenticator apps

Generate an independent 32-byte key with openssl rand -hex 32 for AUTH_TOTP_KEY. Back it up securely. Enable AUTH_TOTP_ENABLED consistently. Enrolled accounts fail closed if the feature is disabled or the key is lost. There are no automatic recovery codes. Establish an identity-verified recovery process before rollout.

1. POST /api/auth/2fa/setup with the current password in the password field and a valid session. OAuth-only users must enroll a password via the reset flow first. Render data.otpauth_uri locally in the authenticator. Never log or share this secret.
2. POST /api/auth/2fa/enable with totp_code as a six-digit string within ten minutes. Enabling revokes existing sessions. Submit a fresh totp_code with subsequent password or provider logins. A time step can be used only once. Keep clocks synchronized.
3. POST /api/auth/2fa/disable with an authenticated session and a fresh totp_code. Sign in again. Password reset alone does not disable the second factor.

## Optional features

[Email](#email) · [Worker](#queue) · [Files](#files) · [Idempotency](#idempotency) · [Audit](#audit)

Leave `APP_FEATURES` empty for the default setup. Choose only what you need. For example, `APP_FEATURES=audit,idempotency` requires [auth and PostgreSQL](#authentication-and-authorization) and no other services. Restart the API after editing the environment. The base `.env.example` needs no changes.

Use [make migrate-up](development.md#database-migrations) for the current baseline before enabling files, audit, idempotency or queue. Migration 000003 creates four tables without enabling any feature. Direct email works with 000002. To disable a feature remove its name and restart. This preserves stored data. Cleanup runs only while the corresponding feature is on, so arrange a final purge or independent retention job when retiring one.

### Email

Set `APP_FEATURES=email`, `MAIL_FROM` (a verified sender) and `RESEND_API_KEY`. Use a test recipient you control. Submit an email address to `POST /api/auth/request-verification` or `POST /api/auth/forgot-password`. Send the resulting token to the matching [confirmation endpoint](#authentication-and-authorization). Registration itself sends no email.

Direct delivery uses a three-second timeout per attempt and one retry after 300 ms on network errors, 408, 409, 429 or server errors. A 202 response protects account privacy and does not guarantee delivery. Check warnings and provider status. Tokens expire 15 minutes after issue. A replacement invalidates the previous token for that purpose. Never log tokens or send them as URL parameters.

#### Queue

For asynchronous delivery set `APP_FEATURES=email,queue` and supply an independent random `MAIL_QUEUE_KEY` of at least 32 bytes. Run `make worker` separately with the same email, database and authentication settings. Keep the encryption key stable until jobs drain.

PostgreSQL commits the encrypted token and auth action together. An in-memory queue would lose jobs on restart. Redis would need its own durability configuration and coordination with the database. Workers claim due rows concurrently without strict ordering. Each attempt checks that the token is current. [Resend idempotency](https://resend.com/docs/dashboard/emails/idempotency-keys) uses the same key across retries of one message.

Each job has an eight-second processing budget, a 30-second lease and up to five attempts with delays of 2, 4, 8 and 16 seconds. Shutdown cancels work. Another worker can reclaim interrupted attempts after the lease. Permanent failures stay marked until expiry. Inspect counts using `SELECT failed, count(*) FROM email_jobs GROUP BY failed`. Fix configuration and request a fresh token if needed. The worker purges expired jobs every minute. To return to synchronous delivery, remove queue from the API first, drain pending work and stop the worker.

### Files

Set `APP_FEATURES=files` and `MINIO_ENABLED=true`. Use a private bucket with no anonymous access and a client-reachable endpoint. Use TLS in production. Provision the bucket yourself or use `MINIO_AUTO_CREATE_BUCKET=true` in development. Authenticate all three requests.

- `POST /api/files` accepts a multipart field named `file` containing a decoded JPEG or PNG up to 5 MiB and 8 million pixels. The server uses `files/<uuid>` and ignores the original filename.
- `GET /api/files/{id}` returns a signed URL valid for five minutes. Only the owner may request it. Anyone holding the URL can download the object during that period.
- `DELETE /api/files/{id}` hides the record before deleting the object. Other users receive 404.

The API reserves metadata before writing to storage. It attempts immediate cleanup on a failed upload. At startup and hourly it retries up to 100 unfinished uploads or deletions older than one hour. Reserve this prefix for the API and keep database and object backups together. The cleanup job relies on existing metadata and does not scan unrelated bucket contents.

### Idempotency

With `APP_FEATURES=idempotency` an admin can send `Idempotency-Key` on `POST /api/users`. Use a new random key of 1–128 visible ASCII characters per logical creation. Retry the same JSON fields with the same key. Concurrent requests serialize in PostgreSQL. The same admin receives the original 201 result for 24 hours. A different valid payload returns 409. Without a header the normal create flow applies. A supplied key when disabled returns 400.

Only successful transactions persist. The table stores a key digest, a keyed payload fingerprint and the original profile snapshot, including email and name. Restrict database access. Rotating the JWT secret affects fingerprint matching during this window. Expired keys can be reused immediately and are swept hourly.

### Audit

Set `APP_FEATURES=audit`. The API records user administration, file operations, session listing and revocation, and password changes after routing. Records include time, actor if authenticated, method and route pattern, target UUID when available and HTTP status. A role field on a patch marks a role update attempt. Use the status to distinguish failures. No request body, email, password, signed URL or token is copied into audit events.

Access is through PostgreSQL only. Grant read access solely to trusted operators. For example, run `SELECT occurred_at, actor_id, action, target_id, status FROM audit_events ORDER BY occurred_at DESC LIMIT 20`. The API deletes events over 90 days old at startup and hourly. Logging is best effort with a one-second timeout. A warning indicates missing evidence. Requests blocked before the audit middleware are outside its scope.

### Feature tests

Run `go test ./...` with `TEST_DATABASE_URL` pointing to a disposable PostgreSQL database. Tests use isolated schemas, a fake object store and an HTTP transport stub. No live provider credentials are required.

## Security baseline

- Never commit credentials, tokens, or production `.env` files.
- Use parameterized SQL queries.
- Apply explicit CORS allowlists when browser access is needed.
- Configure trusted proxies explicitly before trusting forwarded headers.
- Keep metrics endpoints private or restrict them at the network layer.
- Ensure bounded metric label cardinality: HTTP request counters and duration histograms strictly use Gin parameterized route patterns (or `UNMATCHED`) and bounded HTTP method normalization (`normalizeMethod`) to prevent DoS via cardinality explosion.
- Maintain immutable API documentation specifications: Swagger/OpenAPI specs are served statically without per-request mutation of global singleton state (`docs.SwaggerInfo`) and without trusting unvalidated client `Host` or `X-Forwarded-Proto` headers.
- Harden local monitoring services: Grafana in Docker Compose binds exclusively to the local loopback interface (`127.0.0.1`), disables anonymous authentication by default, and enforces an explicitly configured strong administrator password.
- Avoid logging authorization headers, secrets, request bodies, or sensitive personal data.
- Validate request payloads and set explicit request-body limits for upload endpoints.
- Use TLS for public traffic and for sensitive service-to-service traffic.
- Run containers as a non-root user with dropped Linux capabilities where possible.
- Keep Go and dependencies patched; review vulnerability reports before releases.
- Set APP_ENV explicitly before deployment. See [authentication](#authentication-and-authorization) for enrollment, the role matrix, revocation, and key rotation.

### HTTP boundaries

- JSON decoding rejects unknown fields and multiple values. Use the request context for PostgreSQL and Redis operations. REQUEST_TIMEOUT defaults to 8 seconds and cancels cooperative operations. It cannot interrupt a bcrypt operation already in progress.
- Allow exact origins through CORS_ORIGINS. Staging and production require HTTPS origins and reject catch-all proxy CIDRs. Configure APP_TRUSTED_PROXIES only for reverse proxies under your control. Leave it empty for direct connections.
- Application routes share a fixed one-minute window of 300 requests per client IP. Login, registration, password changes and email actions share an additional 10 requests per IP per minute. A 429 response carries Retry-After in seconds. Health and operations routes are outside these quotas.
- Counters are per process by default. At 100,000 distinct keys in one window, new keys are rejected with 503. Set REDIS_ENABLED and RATE_LIMIT_REDIS for a shared counter across replicas using the same Redis database. A Redis command failure rejects the request with 503. Isolate counters per deployment with a dedicated Redis database.
- In staging and production, metrics and Swagger are absent without OPS_TOKEN. Swagger additionally requires SWAGGER_DISABLED=false. Supply Authorization with the Bearer scheme and the independent operations token on every request, including UI assets. Use a private proxy for browser access. Never distribute the operations credential in client code.
- Access logs use route patterns. Panic values are redacted. HTTP tracing excludes query values and does not capture request bodies or credential headers. Keep SQL parameter recording disabled. Never send secrets in paths, query strings, request IDs or telemetry baggage.

Background reading includes the OWASP [password storage](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html) and [CSRF prevention](https://cheatsheetseries.owasp.org/cheatsheets/Cross-Site_Request_Forgery_Prevention_Cheat_Sheet.html) guidance.
