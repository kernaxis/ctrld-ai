# Analytics API

[Back to the API notes](README.md) · [Endpoint matrix](matrix.md)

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

Observed for a personal account: `stats_endpoint` is a short region name, one
of the `PK` values of `GET /analytics/endpoints` (`america`, `europe`,
`asia`). `https://{stats_endpoint}.analytics.controld.com` answered, and
`GET /v2/data-availability` returned an identical body on the short host and
on the matching explicit regional host. ctrld-ai uses the documented short
form; the explicit hosts are only relevant as a manual override.

Implications for ctrld-ai:

- Analytics depends on Management for discovery, at startup and on failure.
  Discovery result must be validated (`^[a-z0-9-]+$` before concatenation) so
  the account API cannot steer the token to an arbitrary host.
- An explicit host override is needed for pinned deployments and tests.
- `GET /analytics/endpoints` (Management) lists the storage regions an account
  can choose.

## Authentication

Same `Authorization: Bearer <token>` as Management. Observed: a Management
READ token is accepted for every Analytics read tested.

`GET /v2/auth/token` returns a short-lived, single-use token for the realtime
SSE stream (`/v2/activity-log/realtime?authToken=...`). An Organization admin
can scope it to a Sub-Organization with `X-Force-Org-Id`.

## Envelope and errors

Same `{ success, body }` / `{ success: false, error: { message, code } }` shape
as Management, but observed error codes are the plain HTTP status (`400`,
`403`) without a refining suffix or `date` field. Maintenance mode is
documented as `503` with code `50303`.

Observed errors:

- `400` "max pageSize is 500" for `pageSize` above 500.
- `403` "must be organization admin to use this call" for
  `GET /v2/admin-action` on a personal account.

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

Observed activity-log records, compared with the specification:

- Extra fields: `categories[]` (`categoryId`, `categoryName`, `confidence`)
  and `services[]`.
- `endpointName` is present in history, although documented as realtime-only.
- Optional in practice: `clientId`, `profileId` and `trigger` (absent on some
  failed queries, `action: -1`), `triggerValue` (absent when `trigger` is
  `default`), `answers` (absent on blocked queries), `services`.
- `sourceGeoip` carried `countryCode`, `isp`, `asn` (no `city` observed).

Observed statistics shapes: `count` → `body.count`; `count/{group}` →
`body.counts[] { value, count }`; `timeseries` → `body.queries[] { time,
count }`, with fewer points than `limit` possible; `timeseries/{group}` →
`count` becomes a map keyed by group value; `trend/{group}` →
`body.groups[] { group, baseline, current }`.

Grouping dimensions accepted by `count/{group}`, `timeseries/{group}` and
`trend/{group}` (checked on 2026-12-07): `action`, `trigger`, `triggerValue`,
`question`, `protocol`, `statusCode`, `rrType`, `endpointId`, `clientId`,
`profileId`, `spoofTarget`, `srcAsn`, `dstAsn`. Others (`country`,
`category`, `service`, `apex`, …) return `400` "invalid group provided".

A logged record with client details is about 430 bytes of tool output, so a
full 500-record page is over 200 KB; ctrld-ai caps pages at 200.

`GET /v2/client` → `body.items`, a map keyed by endpoint ID of
`{ lastActivityTime, clients }`, where `clients` is a map keyed by client ID.
Client IDs can be human-readable device names. Metadata fields vary per client
(`host`, `mac`, `ip`, `os`, `vendor`).

## Pagination, limits and retention

| Operation | Paging |
|---|---|
| `GET /v2/activity-log` | `page` (from 0), `pageSize` (default 100, observed maximum 500, documented as subject to change), `sortOrder`. Response `meta` echoes `page` and `pageSize` only: **no total**, so "more results" means a full page. |
| `GET /v2/activity-log/csv` | Default `pageSize` 1,000,000. Export, not for interactive use. |
| `GET /v2/admin-action` | `page`, `pageSize` (same rules). |
| Statistics | `limit` (maximum points or groups; default varies). Timeseries pick the time step from interval and limit. Grouped counts sort desc and keep the top groups. |

Retention:

- `GET /v2/data-availability` observed shape differs from the specification:
  `body.queryCutoffDate` plus `body.retentions[]` of
  `{ dataScope, retentionDays }`, with `raw_queries` 33 days and
  `agg_queries` 368 days (the specified per-field `fields` map was absent).
- Raw queries (activity log): 33 days. A window entirely outside retention
  returns `200` with an empty `queries` list, not an error.
- Statistics: pre-aggregated. A count 250–300 days back succeeded, with the
  returned window snapped to day boundaries. The specification says filtering
  or grouping by `protocol`, `statusCode`, `rrType`, `srcAsn`, `dstAsn` is
  impossible beyond 33 days; a `count/protocol` call 40–60 days back still
  returned groups, so what such results cover is unsettled.
- `startTime` is documented as required on the activity log, but a request
  without it succeeded and returned recent records. ctrld-ai always sends it.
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

The two delete operations are not exposed by ctrld-ai. Client alias management
is not currently exposed either; see [tools](../tools.md) for available writes.
