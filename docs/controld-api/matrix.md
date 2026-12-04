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

Status as of 2026-12-04: documentary pass complete; live confirmation pending
except where marked `observed`.

## Management — read

| Method | Path | Class | Token | Account | Paging | Phase |
|---|---|---|---|---|---|---|
| GET | `/users` | documented, observed | READ (observed) | all | none | P3 |
| GET | `/profiles` | documented | READ | all | none | P4 |
| GET | `/profiles/{id}` | reported | READ | all | none | P4 |
| GET | `/profiles/{id}/filters` | documented | READ | all | none | P4 |
| GET | `/profiles/{id}/filters/external` | documented | READ | all | none | P4 |
| GET | `/profiles/{id}/services` | documented | READ | all | none | P4 |
| GET | `/profiles/{id}/groups` | documented | READ | all | none | P4 |
| GET | `/profiles/{id}/rules/{folder}` | documented | READ | all | none | P4 |
| GET | `/profiles/{id}/rules/all` | reported (2 clients) | READ | all | none | P4 |
| GET | `/profiles/{id}/default` | documented | READ | all | none | P4 |
| GET | `/profiles/{id}/restrictions` | documented | READ | all | none | P4 |
| GET | `/profiles/options` | documented | READ | all | none | P4 |
| GET | `/profiles/restrictions` | documented | READ | all | none | P4 |
| GET | `/devices` | documented | READ | all | none | P4 |
| GET | `/devices/types` | documented | READ | all | none | P4 |
| GET | `/devices/users`, `/devices/routers` | reported | READ | ? | none | — |
| GET | `/access?device_id=` | documented | READ | all | latest 50 | P4 |
| GET | `/services/categories` | documented | READ | all | none | P4 |
| GET | `/services/categories/{category}` | documented | READ | all | none | P4 |
| GET | `/services/categories/all` | reported (2 clients) | READ | all | none | P4 |
| GET | `/proxies` | documented | READ | all | none | P4 |
| GET | `/analytics/levels` | documented | READ | all | none | P5 |
| GET | `/analytics/endpoints` | documented | READ | all | none | P5 |
| GET | `/organizations/organization` | documented | READ | org | none | P4 |
| GET | `/organizations/members` | documented | READ | org | none | P4 |
| GET | `/organizations/sub_organizations` | documented | READ | org | none | P4 |
| GET | `/network-settings/internal-domains` | documented | READ | org | none | P4 |
| GET | `/ip` | documented | READ | all | none | P3 (diagnostic) |
| GET | `/network` | documented | READ | all | none | — |
| GET | `/billing/payments`, `/billing/products`, `/billing/subscriptions` | documented | READ | all | none | — |

## Management — write

| Method | Path | Class | Destructive | Phase |
|---|---|---|---|---|
| POST | `/profiles` | documented | no | P7 |
| PUT | `/profiles/{id}` | documented | no | P7 |
| DELETE | `/profiles/{id}` | documented | **yes** | P7 |
| PUT | `/profiles/{id}/filters` | documented | no | P7 |
| PUT | `/profiles/{id}/filters/filter/{filter}` | documented | no | P7 |
| PUT | `/profiles/{id}/services/{service}` | documented | no | P7 |
| PUT | `/profiles/{id}/default` | documented | no (but Block/Redirect is high impact) | P7 |
| PUT | `/profiles/{id}/options/{name}` | documented | no | P7 |
| PUT | `/profiles/{id}/restrictions/{name}` | documented | no | P7 |
| DELETE | `/profiles/{id}/restrictions[/{name}]` | documented | no (disables) | P7 |
| POST | `/profiles/{id}/rules` | documented | no | P7 |
| PUT | `/profiles/{id}/rules` | documented | no | P7 |
| PUT | `/profiles/{id}/rules/{hostname}` | reported | no | P7 |
| DELETE | `/profiles/{id}/rules/{hostname}` | documented | **yes** | P7 |
| POST | `/profiles/{id}/groups` | documented | no | P7 |
| PUT | `/profiles/{id}/groups/{folder}` | documented | no | P7 |
| DELETE | `/profiles/{id}/groups/{folder}` | documented | **yes** (rules inside) | P7 |
| POST | `/devices` | documented | no | P7 |
| PUT | `/devices/{id}` | documented | no | P7 |
| DELETE | `/devices/{id}` | documented | **yes** | P7 |
| POST / DELETE | `/access` | documented | DELETE: yes | P7 |
| POST / PUT / DELETE | `/network-settings/internal-domains[/{id}]` | documented (org) | DELETE: yes | — |
| POST | `/organizations/suborg` | documented (org) | no | — |
| PUT | `/organizations` | documented (org) | no | — |

## Analytics

| Method | Path | Class | Token | Paging | Phase |
|---|---|---|---|---|---|
| GET | `/v2/data-availability` | documented-analytics | ? (READ expected) | none | P5 |
| GET | `/v2/activity-log` | documented-analytics | ? | `page`/`pageSize`, no total | P5 |
| GET | `/v2/activity-log/csv` | documented-analytics | ? | `pageSize` (default 1M) | — |
| GET | `/v2/auth/token` + `/v2/activity-log/realtime` | documented-analytics | ? | SSE | — |
| GET | `/v2/statistic/count[/{group}]` | documented-analytics | ? | `limit` | P5 |
| GET | `/v2/statistic/timeseries[/{group}]` | documented-analytics | ? | `limit` | P5 |
| GET | `/v2/statistic/trend/{group}` | documented-analytics | ? | `limit` | P5 |
| GET | `/v2/client` | documented-analytics | ? | none | P5 |
| GET | `/v2/admin-action` | documented-analytics | ? | `page`/`pageSize` | P5 |
| PUT / DELETE | `/v2/client/alias/{endpointId}/{clientId}` | documented-analytics | WRITE expected | — | P7 |
| DELETE | `/v2/client` | documented-analytics | WRITE expected | — | — |
| DELETE | `/v2/activity-log` | documented-analytics | WRITE expected | — | — (irreversible) |

## Outside both APIs

| Method | URL | Class | Auth | Phase |
|---|---|---|---|---|
| GET | `https://dns.controld.com/{endpointId}?name=&type=&controld=1&no_log=1` | reported | none | P5 (flagged) |
