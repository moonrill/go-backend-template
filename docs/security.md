# Security baseline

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
- Set APP_ENV explicitly before deployment. See [authentication](authentication.md) for enrollment, the role matrix, revocation, and key rotation.

## HTTP boundaries

- JSON decoding rejects unknown fields and multiple values. Use the request context for PostgreSQL and Redis operations. REQUEST_TIMEOUT defaults to 8 seconds and cancels cooperative operations. It cannot interrupt a bcrypt operation already in progress.
- Allow exact origins through CORS_ORIGINS. Staging and production require HTTPS origins and reject catch-all proxy CIDRs. Configure APP_TRUSTED_PROXIES only for reverse proxies under your control. Leave it empty for direct connections.
- Application routes share a fixed one-minute window of 300 requests per client IP. Login, registration, password changes and email actions share an additional 10 requests per IP per minute. A 429 response carries Retry-After in seconds. Health and operations routes are outside these quotas.
- Counters are per process by default. At 100,000 distinct keys in one window, new keys are rejected with 503. Set REDIS_ENABLED and RATE_LIMIT_REDIS for a shared counter across replicas using the same Redis database. A Redis command failure rejects the request with 503. Isolate counters per deployment with a dedicated Redis database.
- In staging and production, metrics and Swagger are absent without OPS_TOKEN. Swagger additionally requires SWAGGER_DISABLED=false. Supply Authorization with the Bearer scheme and the independent operations token on every request, including UI assets. Use a private proxy for browser access. Never distribute the operations credential in client code.
- Access logs use route patterns. Panic values are redacted. HTTP tracing excludes query values and does not capture request bodies or credential headers. Keep SQL parameter recording disabled. Never send secrets in paths, query strings, request IDs or telemetry baggage.

Background reading includes the OWASP [password storage](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html) and [CSRF prevention](https://cheatsheetseries.owasp.org/cheatsheets/Cross-Site_Request_Forgery_Prevention_Cheat_Sheet.html) guidance.
