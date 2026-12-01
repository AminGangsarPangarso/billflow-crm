# Companies and Customers API

All routes require `Authorization: Bearer <access_token>`. Admin and staff
can create, list, view, and update records. Admin can also delete. Both roles
work with the shared CRM records.

| Method | Companies | Customers | Success |
| --- | --- | --- | --- |
| POST | `/v1/companies` | `/v1/customers` | 201 with the new record |
| GET | `/v1/companies` | `/v1/customers` | 200 with data and pagination |
| GET | `/v1/companies/:id` | `/v1/customers/:id` | 200 with the record |
| PATCH | `/v1/companies/:id` | `/v1/customers/:id` | 200 with the updated record |
| DELETE | `/v1/companies/:id` | `/v1/customers/:id` | 204 with an empty body |

Send POST and PATCH bodies as `application/json`. For example, create a company
and use its returned ID to create a customer.

```json
{"name":"North Studio","email":"hello@example.com","phone":"+62 21 555 0123","address":"Jakarta","logo_url":"https://example.com/logo.png"}
```

```json
{"company_id":1,"name":"Dewi Putri","email":"dewi@example.com","phone":"+62 812 555 0123","address":"Bandung"}
```

`name` is required on create. Customers also require a positive integer
`company_id` referencing an existing company. Email, phone, and address
are optional. Companies also accept an optional HTTP(S) `logo_url`.
The API trims strings, checks email format, and preserves phone formatting
within the string. Optional fields become null when passed as null or
blank strings. Record responses include numeric `id`, `created_at`,
and `updated_at`.

PATCH accepts one or more fields. Omitted fields keep their current values.
For example, this changes the name and clears the phone.

```json
{"name":"North Studio Jakarta","phone":null}
```

### Listing and errors

Both lists accept `page` (default 1) and `limit` (default 10, range 1–100).
Malformed, nonpositive, and out-of-range values return 400. Results are
ordered by ascending ID. `total` counts all matches before pagination.
A page beyond the end returns an empty array and the same matching count
for that request's database snapshot.

Customers also accept `company_id` and `search`. Search matches a literal,
case-insensitive substring of the name or email. URL-encode query values.
For example:

```http
GET /v1/customers?company_id=1&search=dewi&page=1&limit=10
```

```json
{"data":[],"pagination":{"page":1,"limit":10,"total":0}}
```

Errors use the same JSON shape as authentication, for example
`{"error":"record not found"}`.

| Status | Meaning |
| --- | --- |
| 400 | Invalid body, ID, or query parameter, or an unknown company during customer create/update |
| 401 | Missing or invalid access token |
| 403 | Insufficient role |
| 404 | Target company or customer is missing |
| 409 | Company has customers, customer has transactions, or customer reassignment would break a transaction relationship |
| 500 | Unexpected server error with a generic public message |

### Postman

1. Set `base_url` to `http://localhost:8080` and obtain an access token
   through [login](AUTHENTICATION.md). Use Postman's Bearer Token setting for
   the CRM requests.
2. Create a company, save its ID, and create a customer referencing it.
   Use the company filter and search query above to find the customer.
3. PATCH one optional field to null and GET the record to confirm the
   other fields kept their values.
4. With an admin token, attempt to delete the company while it has a
   customer and expect 409. With a staff token, expect 403 for either DELETE.
5. With an admin token, delete the customer if it has no transactions.
   Then delete the company if it has no other customers. Verify 204 for each.
   Remove the token and verify that a list returns 401.

### Implementation and tests

The Fiber router applies the existing JWT and role middleware. Handlers
parse transport inputs and map errors to HTTP status codes. The use case
validates and normalizes fields, then calls the PostgreSQL repository.
Parameterized SQL applies each PATCH in one statement. PostgreSQL foreign
keys enforce relationships even when records change concurrently. The
repository uses a read-only repeatable-read transaction so list results
and counts agree within one request. Offset pagination can shift between
requests after inserts or deletes. Substring search scans matching
candidates and may need a dedicated index at larger volumes.

Run `go test ./...` from `backend/` for handler and use-case tests. The
opt-in PostgreSQL test requires a fresh disposable database named
`billflow_crm_test` with migration 000001 applied. Set
`BILLFLOW_CRM_TEST_DATABASE_URL` to that database URL and run
`go test -count=1 -run TestCRMWithPostgres -v ./internal/integration`.
Use a fresh disposable database for each run because the test creates records.
