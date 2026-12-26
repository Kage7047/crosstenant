# crosstenant

[![ci](https://github.com/Kage7047/crosstenant/actions/workflows/ci.yml/badge.svg)](https://github.com/Kage7047/crosstenant/actions/workflows/ci.yml)

crosstenant finds broken object-level authorization (BOLA / IDOR) and tenant isolation bugs in HTTP JSON APIs. Tenant A creates objects, then every route is replayed as tenant B and with no credentials, using A's object IDs. Any route where B or an anonymous caller can read, change or delete A's data is reported. The repository includes a demo API with six planted bugs, and tests that check the tester finds each one and reports nothing on the fixed version.

**Only point crosstenant at systems you own or are authorized to test, such as targets in a bug bounty's scope. With `-allow-writes` it sends PUT, POST and DELETE requests, which change and delete data on the target.**

## Quickstart

Run the demo API with all planted bugs, then run the tester against it:

```sh
go run ./cmd/demoapi -bugs all &

export TOKEN_A=token-a TOKEN_B=token-b
go run ./cmd/crosstenant -config examples/demo.json -base http://localhost:8080 \
  -token-a-env TOKEN_A -token-b-env TOKEN_B -allow-writes
```

Tokens are read from environment variables, so they stay out of shell history. `-token-a` and `-token-b` also work.

Output is a table of route, caller, result and evidence, followed by a summary line. Exit status is 1 if there is any finding, 2 on a config or usage error, 3 if a route's baseline failed
(so that route was never tested, and CI must not count it as a pass), and 0 otherwise.

Without `-allow-writes`, PUT, POST and DELETE routes are listed as skipped and not sent.

## Config

```json
{
  "seed": [
    {"name": "note", "method": "POST", "path": "/notes", "body": {"title": "A's secret note", "text": "CANARY-A-7f3e"}, "id": "/id"}
  ],
  "routes": [
    {"method": "GET", "path": "/notes/{note}"},
    {"method": "PUT", "path": "/notes/{note}", "body": {"title": "changed by B"}, "check": {"method": "GET", "path": "/notes/{note}", "unchanged": "/title"}},
    {"method": "DELETE", "path": "/notes/{note}", "check": {"method": "GET", "path": "/notes/{note}", "exists": true}},
    {"method": "POST", "path": "/notes/{note}/share", "body": {"with": "b"}, "check": {"method": "GET", "path": "/notes/{note}", "as": "b", "denied": true}}
  ],
  "canary": "CANARY-A"
}
```

- `seed`: requests made as tenant A before the test. `id` is a JSON pointer (RFC 6901, objects and array indexes only) into the response that gives the object's id. It is available to paths as `{name}`.
- `routes`: each route is called as A, which must return 2xx (otherwise it is reported as a baseline failure, not a finding), then as B, then with no credentials.
- A route is a finding for B or anonymous if the response is 2xx, the body contains `canary`, or its `check` shows the effect happened anyway.
- `check` is a follow-up request, made after the call, with one or more conditions:
  - `unchanged`: a JSON pointer whose value must be the same as before the call.
  - `exists`: a 404 from the follow-up means the object is gone.
  - `denied`: a 2xx from the follow-up is a finding.
  - `as`: the tenant making the follow-up, `a` by default.
- Every call uses freshly seeded objects, so one route's changes do not hide another route's.
- Seeding is a write: it creates objects as tenant A before every call, even without `-allow-writes`. Use test tenants, not real customers.

## Planted bugs

The tests run each bug alone against the demo API. The status-code-only column is the same run with checks disabled, so only status codes and the canary are used.

| planted bug | status-code-only tester | crosstenant |
|---|---|---|
| `get-no-owner-check`: GET /notes/{id} checks the token, not the owner | found | found |
| `put-no-owner-check`: PUT /notes/{id} checks the token only | found | found |
| `delete-404-but-deletes`: DELETE removes the note, then returns 404 | missed | found |
| `list-trusts-owner-param`: GET /notes?owner=X returns X's notes to anyone | found | found |
| `export-no-auth`: GET /notes/{id}/export needs no credentials | found | found |
| `share-no-owner-check`: POST /notes/{id}/share lets anyone share a note | found | found |

The delete bug is the reason for the follow-up check. The other tenant gets a 404, so only a follow-up GET as A shows that the note is gone.

## Not covered

- Finding routes. The tester only replays routes listed in the config.
- Auth schemes other than a bearer token.
- Rate limits, and any other kind of vulnerability.
- GraphQL, or any API that is not a plain HTTP JSON API.
