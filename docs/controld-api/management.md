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
  (`40003` → `400`). The remaining digits refine the cause, but one code can
  cover different causes (observed `40401` for both "Select valid profile
  scope" and "No such group exists."): map on HTTP status, keep the message.
- Observed error objects also carry a `date` field (HTTP date string), not in
  the reference.

## Observed resource details

- Custom rules: root-folder rules are listed by
  `GET /profiles/{id}/rules` (no folder). `GET /profiles/{id}/rules/0` returns
  `404` "No such group exists." even though root rules carry `group: 0`; the
  reference's "0 or omit" is wrong on the `0` part.
- `GET /profiles/{id}/rules/all` returns root and folder rules in one call; its
  count equalled root rules plus the sum of folder `count` values. Rule objects:
  `PK` (the hostname or pattern), `order`, `group`, `action.do`,
  `action.status`.
- Folders (`/groups`): `PK` is an integer, with `group` (name), `action.status`
  and `count`.
- `GET /profiles/{id}` does not exist as a read: `404` "Select valid profile
  scope". Profile summaries come from `GET /profiles`, whose items include
  per-category counts under `profile` (`flt`, `cflt`, `ipflt`, `rule`, `svc`,
  `grp`, `opt`) and the default rule under `profile.da`.
- `GET /services/categories/all` returns the full service catalog (about 1,000
  services, about 170 KB): cache it, never return it whole to a model.
- Endpoints (`/devices`): `PK` equals `resolvers.uid`; `stats` is the analytics
  level (`0` none, `1` some, `2` full, per `GET /analytics/levels`); some carry
  `parent_device`.
- Empty states are objects with empty arrays (`{"default": []}`,
  `{"restrictions": []}`, `{"ips": []}`).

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

## DoH verdict (observed)

Documented by `SwaggyMike/controld-mcp` as a first-party dashboard contract,
not in the API reference, and confirmed live on 2026-12-04:

```
GET https://dns.controld.com/{endpointId}?name=<domain>&type=<rrtype>&controld=1&no_log=1
Accept: application/dns+json
```

- `{endpointId}` is the endpoint `PK` (equal to `resolvers.uid`). No API token
  is sent: this is the endpoint's public DoH resolver.
- The response is a JSON DNS message with uppercase wire-format fields
  (`RCODE`, `QNAME`, `QTYPE`, `ANCOUNT`, `answerRRs`, …), not the
  `Status`/`Answer` JSON format of other public resolvers.
- With `controld=1`, `controld.verdict` holds `verdictAction` (`0` block,
  `1` bypass, `2` spoof, `3` redirect), `verdictSource` (`bl` filter,
  `svc` service, `rules` custom rule, `default`), `verdictMatch` and
  `profileID`. When no rule matched (default bypass), `verdict` is an empty
  object.
- Observed: for blocked queries taken from the activity log, `verdictAction`
  was `0`, `verdictSource` `bl`, and `verdictMatch` equalled the log's
  `triggerValue` in every sample. Queries logged with trigger `default`
  returned an empty verdict.
- Observed: no activity-log entry from the probe's source address appeared for
  the `no_log=1` queries within 15 minutes, while other traffic was ingested.
  The probe's egress address was taken from `GET /ip`, which may differ from
  the address the resolver saw: treat `no_log` as likely honored, not proven.
- A blocked answer may still return `RCODE 0` (for example `0.0.0.0`): the
  verdict, not the RCODE, is authoritative.

The verdict reflects the live configuration at query time, as resolved by the
endpoint (all enforced profiles), including service and filter matches that a
configuration walk cannot prove. It is unofficial: ctrld-ai keeps it behind its
own feature flag, degrades cleanly when it is missing, and labels it as such in
tool output. It performs real DNS resolution on the user's endpoint.
