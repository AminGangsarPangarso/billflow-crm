# BillFlow authentication

## Configure and create the first admin

Apply database migration 1 to your development database if needed. Set the
following in the server's ignored root `.env` when using Docker Compose. For
`go run`, export them in the shell instead.

| Variable | Value |
| --- | --- |
| `AUTH_JWT_SECRET` | Required. Standard base64 for at least 32 cryptographically random bytes. Use separate keys across environments. |
| `AUTH_JWT_ISSUER` | Defaults to `billflow`. |
| `AUTH_ACCESS_TTL` | Defaults to `15m`. Accepts whole-second Go durations from `1m` to `1h`. |
| `AUTH_REFRESH_TTL` | Defaults to `168h` (seven days). Accepts whole-second Go durations from the access TTL through `720h`. |
| `DATABASE_URL`, `REDIS_URL` | The existing PostgreSQL and Redis settings. |

Generate a fresh key locally. Put the output in `.env` and keep it out of
Git, shared Postman workspaces, and any `NEXT_PUBLIC_*` variable.

With Node.js, run `node -e "console.log(require('node:crypto').randomBytes(32).toString('base64'))"`.
Copy the output to `AUTH_JWT_SECRET`, including the trailing `=`. Use the
`base64` encoding with 32 random bytes. The minimum applies to decoded bytes.
After updating `.env` on a running stack, recreate the backend so it receives
the updated value:

```powershell
docker compose config --quiet
docker compose up -d --build --force-recreate --no-deps backend
```

PowerShell can also generate the key:

```powershell
$keyBytes = [byte[]]::new(32)
$random = [System.Security.Cryptography.RandomNumberGenerator]::Create()
try {
    $random.GetBytes($keyBytes)
    [Convert]::ToBase64String($keyBytes)
} finally {
    $random.Dispose()
}
```

From the repository root, with migration 1 already applied:

```powershell
docker compose up -d postgres
docker compose build backend
docker compose run --rm --no-deps --entrypoint /billflow-create-admin backend
docker compose up -d backend
```

Enter your name and email, then enter and confirm your password at the hidden
prompts. The password must have at least 15 characters and at most 1,024 bytes.
The command uses only `DATABASE_URL`. When an admin already exists, it reports
that result and exits successfully. If a staff account already owns the email,
choose another email. Run the CLI locally with `go run ./cmd/create-admin`
from `backend/` using the intended database URL.

## Try the API with Postman

Use a local workspace or private environment for credentials and tokens. Set
`base_url` to `http://localhost:8080` or your configured API address. Use
`Content-Type: application/json` with raw JSON for POST requests.

| Step | Request | Body or header | Expected result |
| --- | --- | --- | --- |
| 1 | `POST {{base_url}}/v1/auth/login` | `{"email":"{{admin_email}}","password":"{{admin_password}}"}` | 200 with a `user` object, `access_token`, `refresh_token`, `token_type`, `access_expires_at` (RFC 3339 UTC), and `refresh_expires_in` (seconds). |
| 2 | `GET {{base_url}}/v1/auth/me` | `Authorization: Bearer {{access_token}}` | 200 with the current public profile. |
| 3 | `POST {{base_url}}/v1/auth/refresh` | `{"refresh_token":"{{refresh_token}}"}` | 200 with a replacement pair and expiration fields. Replace both local tokens. |
| 4 | `POST {{base_url}}/v1/auth/refresh` | Replay the pre-rotation token. | 401 with `{"error":"invalid or expired credentials"}`. |
| 5 | `POST {{base_url}}/v1/auth/logout` | `{"refresh_token":"{{refresh_token}}"}` with the latest token. | 200 with `{"status":"ok"}`. Refresh with that token now returns 401. |

Profile example:

```json
{"id":1,"name":"Admin","email":"admin@example.com","role":"admin"}
```

To verify error handling, send a malformed login body for 400, change the
password for 401, or omit the Bearer header from `/me` for 401. Login permits
ten well-formed requests per IP within a 60-second window and then returns
429. Unexpected dependency errors return a generic 500. A role-protected
route returns 403 when the authenticated user's role is outside its allowlist.

## How the Go layers fit together

`cmd/api` is the composition root. It builds the concrete pgxpool, Redis,
Argon2id, and JWT adapters and passes them to the use case. This resembles
passing implementations that satisfy TypeScript interfaces into a factory.
Go interfaces are satisfied implicitly. Tests pass in-memory repositories
and a fake limiter through the same constructors.

For login, Fiber parses the HTTP request and checks the rate limit. The use
case validates the credentials, asks PostgreSQL for the user, verifies the
password, and creates a session in Redis. The handler maps the domain user to
a public JSON response with only ID, name, email, and role. This keeps HTTP
status codes in the delivery layer, credential and session rules in the use
case, and SQL and Redis commands in adapters.

| Function | Inputs, result, and failure cases |
| --- | --- |
| `auth.New` | Accepts the user repository, password verifier, JWT signer, session store, and refresh TTL. Returns the service or a startup error if it cannot prepare the dummy hash. |
| `Service.Login` | Takes a context, email, and password. Returns the user and token pair or an error for invalid input, rejected credentials, exhausted hash capacity, or a dependency failure. Unknown accounts still perform a dummy password verification. |
| `Service.Refresh` | Takes a context and the current refresh token. Returns a new token pair after Redis atomically consumes the current token. Expired, revoked, and consumed tokens produce the same unauthorized error. |
| `Service.Logout` | Takes a context and the latest refresh token. Deletes its digest key. Repeating logout with a well-formed token succeeds. |
| `Service.Authenticate` | Takes a context and access token. Verifies the JWT and returns the current user from PostgreSQL. An invalid token or missing user is unauthorized. |
| `BootstrapAdmin` | Takes repository and hashing interfaces plus the name, email, and password. Validates and hashes the password, then delegates creation to PostgreSQL. |
| `Users.FindByEmail`, `Users.FindByID` | Accept a context and a lookup value. Each uses a parameterized query, returning a domain user or distinguishing a missing row from SQL and cancellation errors. |
| `Users.CreateInitialAdmin` | Accepts a context, name, email, and password hash. Creates the admin inside a transaction guarded by a PostgreSQL advisory lock. The unique email index and the admin check report different errors. |
| `Argon2id.Hash`, `Argon2id.Verify` | Hash creates a new salt and returns an encoded hash. Verify accepts a password and stored encoding and returns a constant-time match result or an error for unsupported or damaged hashes. |
| `JWT.Issue`, `JWT.Verify` | Issue signs a user ID and returns a token and expiry. Verify checks the expected HS256 algorithm, signature, issuer, audience, required expiry, and positive numeric subject, returning the user ID. |
| `AuthStore.Create`, `Rotate`, `Revoke` | Accept contexts and refresh digests. They create an expiring session, atomically replace it and return its user ID, or revoke it. `AllowLogin` increments a separate expiring counter for the caller's IP. |
| `RequireAuthentication`, `AuthenticatedUser`, `RequireRole` | Fiber middleware authenticates the Bearer token and stores the public identity in request-local state. Handlers read that identity with an existence flag. The role guard compares the stored role against its allowed roles. |

### Passwords, access tokens, and refresh tokens

Passwords need a deliberately expensive one-way hash because people can
choose guessable values. Argon2id uses 19 MiB, two passes, and one lane.
The PHC encoding stores its version, cost parameters, 16-byte random salt,
and 32-byte digest. A salt makes precomputed guesses ineffective across
accounts. Four concurrent verifications per API process bound hashing
memory under load. The verifier accepts the current parameter set.
If the cost changes later, add support for existing encodings before
rehashing accounts. [OWASP Password Storage Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html)

Access tokens are signed with HS256, a keyed integrity check over the JWT
header and claims. Anyone holding the JWT can read those claims. The server
verifies the signature and expiry before looking up the subject. Short
expiration limits how long a copied access token can work. PostgreSQL remains
the durable source of user identity and roles, so a role change takes effect
on the next authenticated request.

Refresh tokens contain 32 bytes from the cryptographic random generator.
Redis stores only a SHA-256 digest as the lookup key, the user ID as the
value, and a TTL. SHA-256 is appropriate here because the input has high
entropy. Redis expires these short-lived keys automatically, supports
immediate revocation, and can execute the lookup, replacement, and deletion
as one Lua script. Two concurrent requests using the same token have one
winner. Keep only the newest token and serialize refresh calls.

## Automated checks

From `backend/` using Go 1.26:

```sh
go fmt ./...
go vet ./...
go test ./...
go build ./cmd/api
```

The unit suite exercises the Fiber routes with repository doubles and real
Argon2id and JWT implementations. The opt-in adapter integration test
requires a dedicated, empty PostgreSQL database named `billflow_auth_test`
with migration 1 applied and a disposable Redis instance. It writes test
users and session state. Use fresh instances for each run.

```sh
BILLFLOW_TEST_DATABASE_URL='<disposable PostgreSQL URL>' \
BILLFLOW_TEST_REDIS_URL='<disposable Redis URL>' \
go test -count=1 -v ./internal/integration
```

## Security considerations for deployment

- Terminate HTTPS and configure trusted proxy handling before using
  forwarded addresses for rate limiting. The current limiter keys on the
  direct peer address. Keep request bodies, authorization headers, and
  token responses out of logs and tracing.
- Logout revokes the supplied refresh token. Issued access tokens remain
  usable until expiry. Rotation renews the refresh TTL. The store rejects
  replay of consumed tokens. Token-family tracking, an absolute session
  lifetime, and account-wide revocation are separate deployment decisions.
- If a refresh response is lost after Redis commits the rotation, sign in
  again. Redis is configured as a standalone instance. Decide how Redis
  restarts and failover should affect sessions before production.
- For Next.js, avoid browser localStorage for tokens. Evaluate server-side
  token handling or Secure, HttpOnly, SameSite cookies alongside CSRF
  protection.
