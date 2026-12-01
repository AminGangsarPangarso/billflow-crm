# Products and Services API

Send `Authorization: Bearer <access_token>` with every request. Admin and
staff can create, list, view, and update products. Only admin can delete.
Obtain an access token from `POST /v1/auth/login`.

| Method | Endpoint | Success |
| --- | --- | --- |
| POST | `/v1/products` | 201 with the created product |
| GET | `/v1/products` | 200 with a paginated list |
| GET | `/v1/products/:id` | 200 with the product |
| PATCH | `/v1/products/:id` | 200 with the updated product |
| DELETE | `/v1/products/:id` | 204 with an empty body |

Send writes with `Content-Type: application/json`. For example:

```json
{"name":"Website consultation","description":"One-hour session","price":250000,"type":"service"}
```

`name`, `price`, and `type` are required on create. Price is a whole IDR
JSON integer from 0 to 9,223,372,036,854,775,807. The API rejects quoted,
fractional, exponent-form, and out-of-range prices. JavaScript clients need
a lossless JSON representation for prices above `Number.MAX_SAFE_INTEGER`.
The accepted types are `product` and `service`. Only `description` accepts
null. Names and descriptions are trimmed, and a blank description becomes
null. PATCH preserves omitted fields. For example:

```json
{"price":300000,"description":null}
```

A record response includes database-generated identifiers and timestamps:

```json
{"id":1,"name":"Website consultation","description":null,"price":300000,"type":"service","created_at":"2026-12-01T08:00:00Z","updated_at":"2026-12-01T08:05:00Z"}
```

### List parameters

- `page` defaults to 1 and must be a positive integer.
- `limit` defaults to 10 and can range from 1 to 100.
- `search` matches a literal, case-insensitive substring of the name.
- `type` filters by `product` or `service`.

The API rejects invalid, duplicate, or unknown parameters with 400. Results
are ordered by ID. For example, request
`GET /v1/products?search=website&type=service&page=1&limit=10`:

```json
{"data":[{"id":1,"name":"Website consultation","description":null,"price":300000,"type":"service","created_at":"2026-12-01T08:00:00Z","updated_at":"2026-12-01T08:05:00Z"}],"pagination":{"page":1,"limit":10,"total":1}}
```

An out-of-range page returns an empty `data` array with the matching total.
Errors use the shared `{"error":"..."}` format. A missing or invalid token
returns 401, an insufficient role returns 403, a missing record returns
404, and a referenced product returns 409 on delete.

### Price snapshots

`products.price` is the current catalog price. An invoice line stores its
own price in `transaction_items.price` for historical billing. Changing a
product price leaves existing invoice prices and subtotals intact.
PostgreSQL restricts deleting products referenced by invoice lines.

### Try it in Postman

1. Set the base URL to `http://localhost:8080` and add your access token
   under **Authorization â†’ Bearer Token**.
2. POST the example, save its returned ID, and GET the record by ID.
3. List with the search and type parameters, then PATCH the saved record.
4. Send a decimal or quoted price and expect 400. Remove the token and
   expect 401. With a staff token, DELETE returns 403.
5. With an admin token, DELETE a disposable catalog entry and expect 204.
   A product referenced by an invoice line returns 409.
