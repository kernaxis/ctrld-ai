# Control D API study (P0)

This directory records what ctrld-ai relies on from Control D, and the evidence
behind each claim. Control D states that its API "has no versioning, and things
can change at any time", so every contract here is dated and sourced.

- [Endpoint matrix](matrix.md): every endpoint considered, with classification,
  token, account type and pagination.
- [Management API](management.md): `api.controld.com` conventions and behavior.
- [Analytics API](analytics.md): regional Analytics hosts, discovery, query model.
- [Open questions](open-questions.md): what is not settled yet and what it blocks.

## Classification

| Class | Evidence required |
|---|---|
| `documented` | Listed in the main API reference (docs.controld.com/reference). |
| `documented-analytics` | Listed in the separate Analytics API specification. |
| `observed` | Confirmed by a live call against a real account. |
| `reported` | Used by a community implementation, not yet confirmed live. |

Absence from the main reference is not evidence that an endpoint does not
exist. Only `documented*` and `observed` endpoints back tools enabled by
default; `reported` endpoints guide live verification.

## Sources (retrieved 2026-12-04)

| Source | Notes |
|---|---|
| Control D API reference, `https://docs.controld.com/reference/*` | 51 operations. Each page embeds an OpenAPI fragment. |
| Control D docs, `https://docs.controld.com/docs/*` | Rule semantics, matching order. |
| Analytics API specification, `https://r1wwk64kpj.apidog.io/` | 16 operations, OpenAPI fragments per page, `llms.txt` index. |
| `ccpk1/controld-manager-ha` @ `d9143e4` (2026-11-08) | Home Assistant integration, Python. GPL-3.0: studied, not reused. |
| `SwaggyMike/controld-mcp` @ `f3eea27` (2026-10-10) | MCP server, TypeScript, MIT. Documents dashboard contracts. |
| `Fundryi/MCP-ControlD` @ `371f95a` (2026-11-27) | MCP server, TypeScript, MIT. Two-token model, write safety notes. |
| Live calls | Personal account, READ token. See [matrix](matrix.md) for what was confirmed. |

No code was copied from these implementations.

## Key findings

1. **Two distinct APIs.** Management (`api.controld.com`) and Analytics
   (regional `*.analytics.controld.com`) differ in host, envelope details,
   pagination and availability (Analytics has a maintenance mode returning
   `503`/`50303`). This confirms the need for separate clients.
2. **Analytics host is discoverable.** `GET /users` returns `stats_endpoint`
   (`body.stats_endpoint` for users, `body.org.stats_endpoint` for
   Organizations). The documented rule is
   `https://{stats_endpoint}.analytics.controld.com`. The spec also lists
   explicit regional hosts (`europe-west4-usr01…`) whose relation to the short
   value (`europe`) is unconfirmed.
3. **Token scopes.** Control D tokens are `Read` or `Write`, and a Write token is
   "full access" (reads and writes). Token type and allowed IPs are editable
   after creation, so the server cannot assume a token configured as READ is
   still read-only upstream: ctrld-ai enforces read-only itself.
4. **No Management pagination.** No Management operation takes paging
   parameters. Size limits are documented per resource (10,000 custom rules,
   50 known IPs). Analytics paginates (`page` from 0, `pageSize` default 100,
   server-capped) and returns no total.
5. **No documented rate limits.** Neither API documents limits or rate-limit
   headers; none were observed on Management responses. Community clients treat
   `429` as retryable for GET only.
6. **Matching order is documented**: custom rules (plain before wildcard, then
   wildcard specificity) → geo custom rules → service rules → filters →
   default rule, with documented rules for multiple enforced profiles.
7. **Service and filter domain membership is not exposed.** A configuration walk
   can decide custom-rule matches but cannot prove a service or filter match.
   Two evidence sources can: the Analytics activity log (`trigger`,
   `triggerValue`) and a `reported` verdict extension of the endpoint's DoH
   resolver (see [management](management.md#doh-verdict-reported)).
8. **Analytics retention.** Raw queries: 33 days. Statistics: longer, but some
   dimensions (`protocol`, `statusCode`, `rrType`, ASNs) cannot be filtered or
   grouped beyond 33 days. `GET /v2/data-availability` reports cutoffs.
   Activity data also depends on each endpoint's analytics level (`Full`
   required for query logs).
