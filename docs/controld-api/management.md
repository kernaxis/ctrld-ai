# Management API

[Back to the study](README.md) · [Endpoint matrix](matrix.md)

## Transport

- Base URL: `https://api.controld.com`.
- Authentication: `Authorization: Bearer <token>`.
- Request bodies: mostly `application/x-www-form-urlencoded`, with array fields
  as `name[]` (for example `hostnames[]`). Some operations take JSON
  (`PUT /profiles/{id}/filters`, Internal Domains). The client must support both
  and follow the documented encoding per operation.
- Organization accounts can act on a Sub-Organization with the
  `X-Force-Org-Id: <org_id>` header (Profiles scope and Internal Domains per the
  reference).
- Observed response headers include `X-Controld-Pop` and `X-Controld-Srv`
  (serving POP and host). No rate-limit headers observed.

## Envelope

Documented in "Response Conventions":

```json
{ "body": { "<controller>": [ ... ] }, "success": true, "message": "optional" }
```

```json
{ "body": [], "success": false, "error": { "message": "...", "code": 40003 } }
```

- Collections are under `body.<controller>` (for example `body.profiles`).
- Objects carry a primary key `PK`.
- The first three digits of `error.code` match the HTTP status
  (`40003` → `400`). The remaining digits refine the cause.

## Pagination and size limits

No Management operation takes pagination parameters: lists are returned whole.
Documented bounds include up to 10,000 custom rules per account and the latest
50 known IPs per endpoint. ctrld-ai must therefore bound responses itself
(truncate with explicit `truncated` metadata) rather than rely on upstream paging.

## Write semantics worth knowing

- `DELETE /profiles/{id}` only succeeds for a profile no endpoint enforces.
- `DELETE /devices/{id}` breaks DNS for every device using that endpoint's
  resolvers.
- `DELETE /profiles/{id}/groups/{folder}` deletes the folder **and all rules in
  it**.
- Restriction enable/disable is documented as repeatable without duplicates.
- `reported` (controld-mcp): a status-only update
  `PUT /profiles/{id}/rules/{hostname}` with `{"status": 0|1}` keeps the rule's
  action; restating `do` on a redirect rule is rejected with `400 40003`.
- Community clients refuse HTTP redirects: following one could replay a write
  body or `X-Force-Org-Id` to another host. ctrld-ai should do the same.

## Matching order

From "Advanced rules creation guide" (documented):

1. Custom Rules. Plain domain rules win over wildcard rules; among wildcard-only
   matches, the more specific pattern wins. Only enabled, unexpired rules match.
   `domain.com` matches the domain **and its subdomains**; `*.domain.com` matches
   subdomains only; infix wildcards such as `server-*.domain.com` are valid.
2. Geo Custom Rules (after domain Custom Rules, before Services).
3. Service Rules.
4. Filters (block only).
5. Default Rule (bypass, block or redirect).

An explicit Bypass (custom or service rule) stops lower categories; a Default
Rule set to Bypass does not. A disabled Service rule is not a Bypass.
Profile Options (for example DNS attack protection, DNSSEC) can act outside this
category order.

Multiple enforced profiles (`profile_id2` on an endpoint) follow the same
category order across profiles, not profile by profile. When two profiles
configure the same Custom Rule or Service, the earlier profile supplies the
action. The first Default Rule set to Block or Redirect supplies the fallback.

The global Control D rule (`grule`) and rebind protection (`rebind`) appear as
Analytics triggers but are not described in this order.

## DoH verdict (reported)

Documented by `SwaggyMike/controld-mcp` as a first-party dashboard contract,
not in the API reference:

```
GET https://dns.controld.com/{endpointId}?name=<domain>&type=A&controld=1&no_log=1
Accept: application/dns+json
```

This queries the endpoint's own DoH resolver without an API token. With
`controld=1`, the JSON answer reportedly carries `controld.verdict` with
`verdictAction` (`0` block, `1` bypass, `2` spoof, `3` redirect),
`verdictSource` (`bl` filter, `svc` service, `rules` custom rule, `default`),
`verdictMatch` and `profileID`. `no_log=1` keeps the test out of the activity
log. A blocked answer may still return `RCODE 0` (for example `0.0.0.0`), so
the verdict, not the RCODE, is authoritative.

If confirmed, this resolves the policy actually applied by an endpoint for a
domain, including service and filter matches that a configuration walk cannot
prove. It is unofficial: it must sit behind its own feature flag, degrade
cleanly, and never be the only evidence a tool presents.
