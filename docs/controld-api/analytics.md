# Analytics API

[Back to the study](README.md) · [Endpoint matrix](matrix.md)

Source: the Control D Analytics API specification (apidog), retrieved
2026-12-04, plus community usage.

## Hosts and discovery

The specification lists regional hosts by account type:

| Region | User | Organization |
|---|---|---|
| America | `us-east1-usr01.analytics.controld.com` | `us-east1-org01.analytics.controld.com` |
| Asia | `asia-southeast1-usr01.analytics.controld.com` | `asia-southeast1-org01.analytics.controld.com` |
| Europe | `europe-west4-usr01.analytics.controld.com` | `europe-west4-org01.analytics.controld.com` |

It also documents runtime discovery, recommended for applications:

1. Read `stats_endpoint` from `GET https://api.controld.com/users`:
   `body.stats_endpoint` for users, `body.org.stats_endpoint` for Organizations.
2. Analytics host = `{stats_endpoint}.analytics.controld.com`.

Live value for a personal account: a short region name (`europe`), giving
`europe.analytics.controld.com`. Community clients build the host this way
(`america.analytics.controld.com` appears in one test suite). Whether the short
host is an alias of the explicit regional host is unconfirmed.

Implications for ctrld-ai:

- Analytics depends on Management for discovery, at startup and on failure.
  Discovery result must be validated (`^[a-z0-9-]+$` before concatenation) so
  the account API cannot steer the token to an arbitrary host.
- An explicit host override is needed for pinned deployments and tests.
- `GET /analytics/endpoints` (Management) lists the storage regions an account
  can choose.

## Authentication

Same `Authorization: Bearer <token>` as Management, per the specification.
Compatibility with READ tokens is not stated and must be confirmed live.

`GET /v2/auth/token` returns a short-lived, single-use token for the realtime
SSE stream (`/v2/activity-log/realtime?authToken=...`). An Organization admin
can scope it to a Sub-Organization with `X-Force-Org-Id`.

## Envelope and errors

Same `{ success, body }` / `{ success: false, error: { message, code } }` shape
as Management. Maintenance mode: every call returns `503` with code `50303`.
`GET /v2/admin-action` is documented without the `success/body` wrapper; to be
checked live.

## Query model

Shared filters across the activity log and statistics (arrays as `name[]`):
`endpointId`, `clientId`, `profileId`, `action`, `trigger`, `triggerValue`,
`spoofTarget`, `question`, `protocol`, `statusCode`, `rrType`, plus partial
matching with `searchQuestion` and `searchQuestionMode`
(`includes`, `startsWith`, `endsWith`, `excludes`, `apex`). Times are RFC 3339;
`startTime` is required except on trends.

Enums:

- `action`: `-1` failed, `0` blocked, `1` bypassed, `2` redirected by IP,
  `3` redirected by location.
- `trigger`: `default`, `grule` (global Control D rule), `filter`, `service`,
  `custom`, `rebind`.
- `protocol`: `legacy`, `doh`, `dot`, `doh3`, `doq`.

`trigger` and `triggerValue` give the evidence of which policy layer decided a
query, which the Management API cannot provide.

## Pagination, limits and retention

| Operation | Paging |
|---|---|
| `GET /v2/activity-log` | `page` (from 0), `pageSize` (default 100, maximum set by the server and subject to change), `sortOrder`. Response `meta` echoes `page` and `pageSize` only: **no total**, so "more results" means a full page. |
| `GET /v2/activity-log/csv` | Default `pageSize` 1,000,000. Export, not for interactive use. |
| `GET /v2/admin-action` | `page`, `pageSize` (same rules). |
| Statistics | `limit` (maximum points or groups; default varies). Timeseries pick the time step from interval and limit. Grouped counts sort desc and keep the top groups. |

Retention:

- Raw queries (activity log): 33 days.
- Statistics: pre-aggregated, longer retention. Filtering or grouping by
  `protocol`, `statusCode`, `rrType`, `srcAsn`, `dstAsn` is impossible beyond
  33 days.
- `GET /v2/data-availability` returns `queryCutoffDate` and per-field cutoffs.
- Data only exists for endpoints whose analytics level records it; query logs
  need the "Full" level (`GET /analytics/levels` lists levels).

No rate limits are documented.

## Sensitive and destructive operations

- Activity records contain source IPs, GeoIP data, client hostnames, MAC
  addresses and OS details: personal data. Never logged by ctrld-ai.
- `DELETE /v2/activity-log` queues an asynchronous deletion (up to 48 h) of
  query history; with no filter it deletes **all** query data for the account in
  the region. Irreversible.
- `DELETE /v2/client` removes client metadata.
- `PUT`/`DELETE /v2/client/alias/{endpointId}/{clientId}` manage client aliases
  (64 UTF-8 characters max).

The two delete operations are out of scope for ctrld-ai unless explicitly
requested later; aliases fall under write tools (P7).
