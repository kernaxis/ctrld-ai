# Endpoint matrix

[Back to the API notes](README.md)

Columns:

- **Class**: see [classification](README.md#classification).
- **Token**: minimum Control D token type. Read operations are expected to work
  with a READ token, writes need WRITE. "Expected" values are inferred from the
  documented token semantics until marked `observed`.
- **Account**: `all`, or `org` for Organization-only.
- **Paging**: `none` (whole list), or the paging mechanism.

Evidence as of 2026-12-04: documentation, live reads (personal account, READ
token) and selected sandbox writes (WRITE token). Organization-only operations
are not confirmed. This is an upstream API reference, not a list of supported
MCP tools; see [tools](../tools.md) for the actual exposed capabilities.

## Management — read

| Method | Path | Class | Token | Account | Paging |
|---|---|---|---|---|--- |
| GET | `/users` | documented, observed | READ (observed) | all | none |
| GET | `/profiles` | documented, observed | READ (observed) | all | none |
| GET | `/profiles/{id}` | reported; **observed absent** (`404`) | — | — | — |
| GET | `/profiles/{id}/filters` | documented, observed | READ (observed) | all | none |
| GET | `/profiles/{id}/filters/external` | documented, observed | READ (observed) | all | none |
| GET | `/profiles/{id}/services` | documented, observed | READ (observed) | all | none |
| GET | `/profiles/{id}/groups` | documented, observed | READ (observed) | all | none |
| GET | `/profiles/{id}/rules[/{folder}]` | documented, observed (root: omit folder; `0` is `404`) | READ (observed) | all | none |
| GET | `/profiles/{id}/rules/all` | reported, observed | READ (observed) | all | none |
| GET | `/profiles/{id}/default` | documented, observed | READ (observed) | all | none |
| GET | `/profiles/{id}/restrictions` | documented, observed | READ (observed) | all | none |
| GET | `/profiles/options` | documented, observed | READ (observed) | all | none |
| GET | `/profiles/restrictions` | documented, observed | READ (observed) | all | none |
| GET | `/devices` | documented, observed | READ (observed) | all | none |
| GET | `/devices/types` | documented, observed | READ (observed) | all | none |
| GET | `/devices/users`, `/devices/routers` | reported | READ | ? | none |
| GET | `/access?device_id=` | documented, observed | READ (observed) | all | latest 50 |
| GET | `/services/categories` | documented, observed | READ (observed) | all | none |
| GET | `/services/categories/{category}` | documented | READ | all | none |
| GET | `/services/categories/all` | reported, observed (~170 KB) | READ (observed) | all | none |
| GET | `/proxies` | documented, observed | READ (observed) | all | none |
| GET | `/analytics/levels` | documented, observed | READ (observed) | all | none |
| GET | `/analytics/endpoints` | documented, observed | READ (observed) | all | none |
| GET | `/organizations/organization` | documented | READ | org | none |
| GET | `/organizations/members` | documented | READ | org | none |
| GET | `/organizations/sub_organizations` | documented | READ | org | none |
| GET | `/network-settings/internal-domains` | documented | READ | org | none |
| GET | `/ip` | documented, observed | READ (observed) | all | none |
| GET | `/network` | documented | READ | all | none |
| GET | `/billing/payments`, `/billing/products`, `/billing/subscriptions` | documented | READ | all | none |

## Management — write

| Method | Path | Class | Destructive |
|---|---|---|--- |
| POST | `/profiles` | documented, observed | no |
| PUT | `/profiles/{id}` | documented | no |
| DELETE | `/profiles/{id}` | documented | **yes** |
| PUT | `/profiles/{id}/filters` | documented | no |
| PUT | `/profiles/{id}/filters/filter/{filter}` | documented | no |
| PUT | `/profiles/{id}/services/{service}` | documented | no |
| PUT | `/profiles/{id}/default` | documented | no (but Block/Redirect is high impact) |
| PUT | `/profiles/{id}/options/{name}` | documented | no |
| PUT | `/profiles/{id}/restrictions/{name}` | documented | no |
| DELETE | `/profiles/{id}/restrictions[/{name}]` | documented | no (disables) |
| POST | `/profiles/{id}/rules` | documented, observed | no |
| PUT | `/profiles/{id}/rules` | documented | no |
| PUT | `/profiles/{id}/rules/{hostname}` | reported, observed (JSON status-only) | no |
| DELETE | `/profiles/{id}/rules/{hostname}` | documented, observed | **yes** |
| POST | `/profiles/{id}/groups` | documented, observed | no |
| PUT | `/profiles/{id}/groups/{folder}` | documented | no |
| DELETE | `/profiles/{id}/groups/{folder}` | documented, observed | **yes** (rules inside) |
| POST | `/devices` | documented, observed | no |
| PUT | `/devices/{id}` | documented | no |
| DELETE | `/devices/{id}` | documented, observed | **yes** |
| POST / DELETE | `/access` | documented | DELETE: yes |
| POST / PUT / DELETE | `/network-settings/internal-domains[/{id}]` | documented (org) | DELETE: yes |
| POST | `/organizations/suborg` | documented (org) | no |
| PUT | `/organizations` | documented (org) | no |

## Analytics

| Method | Path | Class | Token | Paging |
|---|---|---|---|--- |
| GET | `/v2/data-availability` | documented-analytics, observed (shape differs) | READ (observed) | none |
| GET | `/v2/activity-log` | documented-analytics, observed | READ (observed) | `page`/`pageSize` ≤ 500, no total |
| GET | `/v2/activity-log/csv` | documented-analytics | READ expected | `pageSize` (default 1M) |
| GET | `/v2/auth/token` + `/v2/activity-log/realtime` | documented-analytics | READ expected | SSE |
| GET | `/v2/statistic/count[/{group}]` | documented-analytics, observed | READ (observed) | `limit` |
| GET | `/v2/statistic/timeseries[/{group}]` | documented-analytics, observed | READ (observed) | `limit` |
| GET | `/v2/statistic/trend/{group}` | documented-analytics, observed | READ (observed) | `limit` |
| GET | `/v2/client` | documented-analytics, observed | READ (observed) | none |
| GET | `/v2/admin-action` | documented-analytics; `403` on personal accounts (observed) | READ, org admin | `page`/`pageSize` |
| PUT / DELETE | `/v2/client/alias/{endpointId}/{clientId}` | documented-analytics | WRITE expected | — |
| DELETE | `/v2/client` | documented-analytics | WRITE expected | — |
| DELETE | `/v2/activity-log` | documented-analytics | WRITE expected | — |

## Outside both APIs

| Method | URL | Class | Auth |
|---|---|---|--- |
| GET | `https://dns.controld.com/{endpointId}?name=&type=&controld=1&no_log=1` | reported, observed | none |
