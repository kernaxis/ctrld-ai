# Control D API notes

This directory records what ctrld-ai relies on from Control D, and the evidence
behind each claim. Control D states that its API "has no versioning, and things
can change at any time", so every contract here is dated and sourced.

- [Endpoint matrix](matrix.md): every endpoint considered, with classification,
  token, account type and pagination.
- [Management API](management.md): `api.controld.com` conventions and behavior.
- [Analytics API](analytics.md): regional Analytics hosts, discovery, query model.
- [Open questions](open-questions.md): remaining API uncertainties.

## Classification

| Class | Evidence required |
|---|---|
| `documented` | Listed in the main API reference (docs.controld.com/reference). |
| `documented-analytics` | Listed in the separate Analytics API specification. |
| `observed` | Confirmed by a live call against a real account. |
| `reported` | Used by a community implementation, not yet confirmed live. |

Absence from the main reference is not evidence that an endpoint does not
exist. Only `documented*` and `observed` endpoints back tools enabled by
default; `reported` endpoints guide live verification. When documentation and
observation disagree, the observed behavior is recorded and the client must
tolerate both.

## Sources (retrieved 2026-12-04)

| Source | Notes |
|---|---|
| Control D API reference, `https://docs.controld.com/reference/*` | 51 operations. Each page embeds an OpenAPI fragment. |
| Control D docs, `https://docs.controld.com/docs/*` | Rule semantics, matching order. |
| Analytics API specification, `https://r1wwk64kpj.apidog.io/` | 16 operations, OpenAPI fragments per page, `llms.txt` index. |
| `ccpk1/controld-manager-ha` @ `d9143e4` (2026-11-08) | Home Assistant integration, Python. GPL-3.0: studied, not reused. |
| `SwaggyMike/controld-mcp` @ `f3eea27` (2026-10-10) | MCP server, TypeScript, MIT. Documents dashboard contracts. |
| `Fundryi/MCP-ControlD` @ `371f95a` (2026-11-27) | MCP server, TypeScript, MIT. Two-token model, write safety notes. |
| Live read-only calls, 2026-12-04 | Personal account, READ token, GET only. Raw responses were not committed. |

No code was copied from these implementations. Test fixtures are synthetic,
built from the shapes recorded here, never copies of live responses.

## Key findings

1. **Two distinct APIs.** Management (`api.controld.com`) and Analytics
   (regional `*.analytics.controld.com`) differ in host, error codes,
   pagination, retention and availability (Analytics has a maintenance mode
   returning `503`/`50303`). This confirms the need for separate clients.
2. **Analytics host discovery works.** `GET /users` returns `stats_endpoint`
   (`body.stats_endpoint` for users; `body.org.stats_endpoint` documented for
   Organizations). `https://{stats_endpoint}.analytics.controld.com` answers,
   and returned the same body as the explicit regional host listed in the
   specification. The short form is the documented one and is used.
   `GET /analytics/endpoints` lists the valid values (`america`, `europe`,
   `asia`).
3. **Token scopes.** Control D tokens are `Read` or `Write`; a Write token is
   "full access". A READ token is accepted by both Management and Analytics
   reads (observed). Token type and allowed IPs are editable after creation, so
   ctrld-ai enforces read-only itself instead of trusting the token type.
4. **Pagination.** Management has none: lists are returned whole (the full
   service catalog is about 170 KB). Analytics paginates the activity log with
   `page` (from 0) and `pageSize` (default 100, **maximum 500**, rejected above
   with `400`), and returns no total.
5. **No documented rate limits** and no rate-limit headers observed on either
   API. GET-only retry on `429`/`5xx`, honoring `Retry-After` if present.
6. **Matching order**: custom rules → geo custom rules → service rules →
   filters → default rule (documented). Within custom rules, observed behavior
   contradicts the documented "plain before wildcard" rule: the closest pattern
   wins (`*.example.com` beats `example.com` for `shop.example.com`). See
   [management](management.md#observed-custom-rule-matching).
7. **Policy evidence.** Service and filter domain membership is not exposed by
   the Management API, so a configuration walk cannot prove a service or filter
   match. Two evidence sources can, both observed:
   - the activity log (`trigger`, `triggerValue`), for past queries;
   - the endpoint's DoH resolver with `controld=1`, which returns a verdict for
     a hypothetical query. It matched the logged decision in every sample
     tested. Unofficial: behind a feature flag (see
     [management](management.md#doh-verdict-observed)).
8. **Retention.** `GET /v2/data-availability` reports raw queries 33 days and
   aggregated queries 368 days. A query window outside retention returns an
   **empty success**, not an error: tools must check availability and say so.
   Query logs exist only for endpoints with the "Full Analytics" level.
9. **Organization-only Analytics.** `GET /v2/admin-action` returns `403`
   ("must be organization admin to use this call") on a personal account.
10. **Observed writes.** Sandbox calls confirmed rule creation, status-only
    update, folder deletion (including its rules), endpoint and rule deletion.
    Resolver changes took effect immediately; observed activity-log ingestion
    took about one second. See [write behavior](management.md#observed-write-behavior).
    These observations verify upstream contracts, not exhaustive end-to-end
    MCP write coverage.
