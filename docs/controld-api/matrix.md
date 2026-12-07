# Endpoint matrix

[Back to the study](README.md)

Columns:

- **Class**: see [classification](README.md#classification).
- **Token**: minimum Control D token type. Read operations are expected to work
  with a READ token, writes need WRITE. "Expected" values are inferred from the
  documented token semantics until marked `observed`.
- **Account**: `all`, or `org` for Organization-only.
- **Paging**: `none` (whole list), or the paging mechanism.
- **Phase**: earliest ctrld-ai phase that uses it (`—` = not planned).

Status as of 2026-12-04: documentary pass and read-only live pass complete
(personal account, READ token) and sandbox write pass (WRITE token, dedicated
profile and endpoint). Organization-only operations are not confirmed.

## Management — read

| Method | Path | Class | Token | Account | Paging | Phase |
|---|---|---|---|---|---|---|
| GET | `/users` | documented, observed | READ (observed) | all | none | P3 |
| GET | `/profiles` | documented, observed | READ (observed) | all | none | P4 |
| GET | `/profiles/{id}` | reported; **observed absent** (`404`) | — | — | — | — |
| GET | `/profiles/{id}/filters` | documented, observed | READ (observed) | all | none | P4 |
| GET | `/profiles/{id}/filters/external` | documented, observed | READ (observed) | all | none | P4 |
| GET | `/profiles/{id}/services` | documented, observed | READ (observed) | all | none | P4 |
| GET | `/profiles/{id}/groups` | documented, observed | READ (observed) | all | none | P4 |
| GET | `/profiles/{id}/rules[/{folder}]` | documented, observed (root: omit folder; `0` is `404`) | READ (observed) | all | none | P4 |
| GET | `/profiles/{id}/rules/all` | reported, observed | READ (observed) | all | none | P4 |
| GET | `/profiles/{id}/default` | documented, observed | READ (observed) | all | none | P4 |
| GET | `/profiles/{id}/restrictions` | documented, observed | READ (observed) | all | none | P4 |
| GET | `/profiles/options` | documented, observed | READ (observed) | all | none | P4 |
| GET | `/profiles/restrictions` | documented, observed | READ (observed) | all | none | P4 |
| GET | `/devices` | documented, observed | READ (observed) | all | none | P4 |
| GET | `/devices/types` | documented, observed | READ (observed) | all | none | P7 |
| GET | `/devices/users`, `/devices/routers` | reported | READ | ? | none | — |
| GET | `/access?device_id=` | documented, observed | READ (observed) | all | latest 50 | P4 |
| GET | `/services/categories` | documented, observed | READ (observed) | all | none | P4 |
| GET | `/services/categories/{category}` | documented | READ | all | none | P4 |
| GET | `/services/categories/all` | reported, observed (~170 KB) | READ (observed) | all | none | P4 |
| GET | `/proxies` | documented, observed | READ (observed) | all | none | P4 |
| GET | `/analytics/levels` | documented, observed | READ (observed) | all | none | P5 |
| GET | `/analytics/endpoints` | documented, observed | READ (observed) | all | none | P3 (discovery validation) |
| GET | `/organizations/organization` | documented | READ | org | none | deferred (needs an Organization account to test) |
| GET | `/organizations/members` | documented | READ | org | none | deferred (needs an Organization account to test) |
| GET | `/organizations/sub_organizations` | documented | READ | org | none | deferred (needs an Organization account to test) |
| GET | `/network-settings/internal-domains` | documented | READ | org | none | deferred (needs an Organization account to test) |
| GET | `/ip` | documented, observed | READ (observed) | all | none | P3 (diagnostic) |
| GET | `/network` | documented | READ | all | none | — |
| GET | `/billing/payments`, `/billing/products`, `/billing/subscriptions` | documented | READ | all | none | — |

## Management — write

| Method | Path | Class | Destructive | Phase |
|---|---|---|---|---|
| POST | `/profiles` | documented, observed | no | P7 |
| PUT | `/profiles/{id}` | documented | no | P7 |
| DELETE | `/profiles/{id}` | documented | **yes** | P7 |
| PUT | `/profiles/{id}/filters` | documented | no | P7 |
| PUT | `/profiles/{id}/filters/filter/{filter}` | documented | no | P7 |
| PUT | `/profiles/{id}/services/{service}` | documented | no | P7 |
| PUT | `/profiles/{id}/default` | documented | no (but Block/Redirect is high impact) | P7 |
| PUT | `/profiles/{id}/options/{name}` | documented | no | P7 |
| PUT | `/profiles/{id}/restrictions/{name}` | documented | no | P7 |
| DELETE | `/profiles/{id}/restrictions[/{name}]` | documented | no (disables) | P7 |
| POST | `/profiles/{id}/rules` | documented, observed | no | P7 |
| PUT | `/profiles/{id}/rules` | documented | no | P7 |
| PUT | `/profiles/{id}/rules/{hostname}` | reported, observed (JSON status-only) | no | P7 |
| DELETE | `/profiles/{id}/rules/{hostname}` | documented, observed | **yes** | P7 |
| POST | `/profiles/{id}/groups` | documented, observed | no | P7 |
| PUT | `/profiles/{id}/groups/{folder}` | documented | no | P7 |
| DELETE | `/profiles/{id}/groups/{folder}` | documented, observed | **yes** (rules inside) | P7 |
| POST | `/devices` | documented, observed | no | P7 |
| PUT | `/devices/{id}` | documented | no | P7 |
| DELETE | `/devices/{id}` | documented, observed | **yes** | P7 |
| POST / DELETE | `/access` | documented | DELETE: yes | P7 |
| POST / PUT / DELETE | `/network-settings/internal-domains[/{id}]` | documented (org) | DELETE: yes | — |
| POST | `/organizations/suborg` | documented (org) | no | — |
| PUT | `/organizations` | documented (org) | no | — |

## Analytics

| Method | Path | Class | Token | Paging | Phase |
|---|---|---|---|---|---|
| GET | `/v2/data-availability` | documented-analytics, observed (shape differs) | READ (observed) | none | P3 |
| GET | `/v2/activity-log` | documented-analytics, observed | READ (observed) | `page`/`pageSize` ≤ 500, no total | P5 |
| GET | `/v2/activity-log/csv` | documented-analytics | READ expected | `pageSize` (default 1M) | — |
| GET | `/v2/auth/token` + `/v2/activity-log/realtime` | documented-analytics | READ expected | SSE | — |
| GET | `/v2/statistic/count[/{group}]` | documented-analytics, observed | READ (observed) | `limit` | P5 |
| GET | `/v2/statistic/timeseries[/{group}]` | documented-analytics, observed | READ (observed) | `limit` | P5 |
| GET | `/v2/statistic/trend/{group}` | documented-analytics, observed | READ (observed) | `limit` | P5 |
| GET | `/v2/client` | documented-analytics, observed | READ (observed) | none | P5 |
| GET | `/v2/admin-action` | documented-analytics; `403` on personal accounts (observed) | READ, org admin | `page`/`pageSize` | — (org) |
| PUT / DELETE | `/v2/client/alias/{endpointId}/{clientId}` | documented-analytics | WRITE expected | — | P7 |
| DELETE | `/v2/client` | documented-analytics | WRITE expected | — | — |
| DELETE | `/v2/activity-log` | documented-analytics | WRITE expected | — | — (irreversible) |

## Outside both APIs

| Method | URL | Class | Auth | Phase |
|---|---|---|---|---|
| GET | `https://dns.controld.com/{endpointId}?name=&type=&controld=1&no_log=1` | reported, observed | none | P5 (flagged) |
