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
  `action.status`, and `comment` (a string) only on rules that have one.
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
- `GET /profiles/{id}/filters` and `/filters/external` list the whole filter
  catalog; a filter's `status` is `1` exactly for the filters the profile
  enables (it matched the profile's `flt` count on every profile observed),
  and `action.lvl` holds the selected level.
- Profile option values are not a separate read: `GET /profiles` carries them
  under `profile.opt.data` as `{PK, value}` with a numeric value; options
  absent from `data` are at their catalog default. Dropdown choices in
  `GET /profiles/options` are either keyed by value (`{"0.7": "Standard"}`)
  or a plain list, whose value mapping was not observed.
- A few service catalog entries have a numeric `PK` and `name` (a service
  named after a number): decoders must accept numbers for those fields.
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
- `reported` (controld-manager-ha): `PUT /devices/{id}` takes `profile_id` and
  `profile_id2`, not the `profile` and `profile2` keys of reads, and answers
  `200` for keys it does not act on. `profile_id2=-1` removes the second
  profile; the primary one cannot be removed. ctrld-ai reads every write back
  for this reason.
- `reported` (controld-manager-ha): filter updates send `status`, `do` and
  `lvl`; option updates send `status` and `value`, where `status: 0` returns
  the option to its default.

## Matching order

From "Advanced rules creation guide" (documented):

1. Custom Rules. Only enabled, unexpired rules match. `domain.com` matches the
   domain **and its subdomains**; `*.domain.com` matches subdomains only; infix
   wildcards such as `server-*.domain.com` are valid. The documentation states
   that plain rules win over wildcard rules (its example: `example.com` Block
   beats `*.example.com` Bypass for `shop.example.com`). **Observed behavior
   contradicts it**, see [observed custom-rule matching](#observed-custom-rule-matching).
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

## Observed custom-rule matching

Tested on 2026-12-04 on a dedicated sandbox profile and endpoint, using the DoH
verdict as ground truth (results were identical across creation orders):

| Rules | Query | Winning rule |
|---|---|---|
| `example.com` Block, `*.example.com` Bypass | `shop.example.com` | `*.example.com` (Bypass) |
| same | `example.com` | `example.com` (Block) |
| `*.example.org` Block, `*.a.example.org` Bypass | `x.a.example.org`, `deep.x.a.example.org` | `*.a.example.org` |
| same | `a.example.org`, `x.example.org` | `*.example.org` |
| `*.c.example.org` Bypass (created first), `c.example.org` Block | `y.c.example.org` | `*.c.example.org` |
| `server-*.example.net` Block | `server-01.example.net` | `server-*.example.net` |
| same | `www.example.net`, `example.net` | none |
| `*.example.com` disabled (`status: 0`) | `shop.example.com` | `example.com` (Block) |

Working model consistent with every observation: the rule whose pattern is
closest to the queried name wins. For a subdomain, `*.X` is closer than `X`
(which only covers subdomains implicitly); for the apex, only `X` applies.
Disabled rules are ignored. Rule changes took effect in the resolver
immediately. ctrld-ai's configuration walk must implement the observed model,
label the result as a model, and prefer the DoH verdict when available.

## Observed write behavior

- `POST /profiles` returns `body.profiles[]` with the new profile. A new
  profile's `GET /profiles/{id}/default` returns `{"do":1,"status":1}`, while an
  existing profile returned `{"default": []}`: decoders must accept both.
- `GET /profiles/{id}/default` returns `{"default": []}` for a profile whose
  default rule is a redirect, which `profile.da` of `GET /profiles` does
  carry (`do` 3 with its `via`); block and bypass defaults agree in both.
  ctrld-ai falls back to `profile.da` when the endpoint reports none.
- `POST /devices` returns the device object directly in `body` (no `devices`
  wrapper), unlike the documented convention.
- `POST /profiles/{id}/rules` with `hostnames[]` creates several rules in one
  call and returns `body.rules`.
- `PUT /profiles/{id}/rules/{hostname}` with a JSON body `{"status": 0}`
  changes only the status and keeps `do` (reported by controld-mcp, observed).
  `{hostname}` is URL-encoded, wildcards included (`%2A.example.com`).
- `POST /profiles/{id}/groups` returns folder IDs as integers; `group` on a
  rule assigns it to a folder.
- `DELETE /profiles/{id}/groups/{folder}` succeeds **without** the form body the
  reference marks as required, returns `body: []`, and deletes the rules in the
  folder.
- `DELETE /profiles/{id}/rules/{hostname}` and `DELETE /devices/{id}` succeed
  without a body.
- A WRITE token can read (`GET /users`, `GET /profiles`).
- A write with a READ token is rejected before any effect: `403`, code
  `40301`, "This read-only token does not have access to this endpoint"
  (observed on `POST /profiles/{id}/rules`; nothing was created).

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
- Observed on a dedicated endpoint with no other traffic: about fifteen
  `no_log=1` queries never reached the activity log, while two queries sent
  without `no_log` were visible about one second later. `no_log` is honored.
- `verdictAction` is a string (`"0"`, `"1"`), not a number.
- A blocked answer may still return `RCODE 0` (for example `0.0.0.0`): the
  verdict, not the RCODE, is authoritative.

The verdict reflects the live configuration at query time, as resolved by the
endpoint (all enforced profiles), including service and filter matches that a
configuration walk cannot prove. It is unofficial: ctrld-ai keeps it behind its
own feature flag, degrades cleanly when it is missing, and labels it as such in
tool output. It performs real DNS resolution on the user's endpoint.
