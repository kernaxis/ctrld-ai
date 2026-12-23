# Tools

The tools in [Reference](#reference) only read the Control D account. The
live verdict tool also performs a real DNS lookup on an endpoint, which
Control D is asked not to log. All of them carry the MCP annotations
`readOnlyHint` and `idempotentHint`; those that call Control D also carry
`openWorldHint`. Results are returned as structured content with an output
schema, and as the same JSON in a text block.

The [write tools](#write-tools) appear only when writes are enabled, and the
[destructive tools](#destructive-tools) only when destructive operations are
enabled on top (see [configuration](configuration.md#control-d-tokens-and-write-access)).

## Conventions

- **Profile and endpoint references.** Tools that take a `profile` or an
  `endpoint` accept its ID or its exact name, ignoring case. IDs are matched
  first. A name shared by several profiles or endpoints is an error that
  lists the candidates with their IDs; it is never guessed.
- **Lists.** List results use one envelope:
  `{items, total, returned, offset, truncated, next_offset}`. `limit`
  defaults to 100 and accepts at most 500; `offset` skips matching items.
  Control D returns whole lists, so filtering and paging happen in ctrld-ai
  and `total` is exact.
- **Actions.** Rule decisions are returned as
  `{do, label, enabled, via}`: `do` is the raw Control D code and `label` one
  of `block` (0), `bypass` (1), `spoof` (2), `redirect` (3), or `unknown(n)`.
- **Errors.** Failures are tool results with `isError: true` and a message:
  invalid arguments, unknown references (with the tool to call instead), or
  the Control D error kind, HTTP status and message.
- **Caching.** The service catalog, service categories, the option catalog
  and redirect locations are cached for one hour. Account configuration
  (profiles, rules, filters, endpoints) is read live on every call.

## Reference

| Tool | Arguments | Returns |
|------|-----------|---------|
| `get_server_info` | — | Version, enabled capabilities, and the state of each Control D client (`unknown`, `ok`, or `degraded` with the last error kind) from real calls only. Makes no Control D call. |
| `get_account` | — | Account type (`personal` or `organization`), organization ID and name, analytics region. No email, billing or security data. |
| `list_profiles` | `search`, paging | Profiles with ID, name, update time, per-category counts and default rule. |
| `get_profile_settings` | `profile` | Default rule (or `null`), every catalog option with its effective value, `is_default` and a label when known, and enabled restrictions. |
| `list_profile_filters` | `profile`, `include_disabled`, `search`, paging | Native and third-party filters (`source`), enabled ones by default, with the selected level. |
| `list_profile_services` | `profile`, `search`, `category`, paging | Services the profile has a rule for, with the action. |
| `list_rule_folders` | `profile` | Custom-rule folders with ID, state and rule count. The root is folder `0`. |
| `list_custom_rules` | `profile`, `folder`, `search`, `action`, `enabled`, paging | Custom rules across folders: pattern, action, folder, order and comment. `search` matches the pattern or the comment. |
| `list_endpoints` | `search`, `profile`, paging | Endpoints with enforced profiles, analytics level, parent and client count. |
| `get_endpoint` | `endpoint` | One endpoint with resolver addresses (DoH, DoT, IPv4, IPv6) and its latest known source addresses (at most 50). |
| `search_services` | `query` and/or `category`, `profile`, paging | Service catalog matches; with `profile`, each match shows that profile's rule. |
| `list_service_categories` | — | Catalog categories with service counts. |
| `list_proxies` | `search`, paging | Redirect locations (ID, city, country). |

### Diagnostics

Always available: they only need the Management API.

| Tool | Arguments | Returns |
|------|-----------|---------|
| `explain_domain_policy` | `endpoint` or `profile`, `domain`, `type`, `evidence_window` | Why a domain is blocked, bypassed or redirected. See [reading an explanation](#reading-an-explanation). |
| `audit_profile` | `profile` | Findings with an ID, a severity (`info` or `warning`), an explanation and up to 50 affected items. |
| `compare_profiles` | `profile_a`, `profile_b` | Per section (default rule, filters, services, custom rules, options): entries only on one side, entries that differ, identical count. At most 100 entries per list. |

Audit findings: `disabled_rules`, `duplicate_rules`, `redundant_rules` (a
broader rule with the same action covers the rule's own pattern; a hint,
checked on one name per rule), `opposite_wildcard_pairs` (`X` and `*.X` with
different actions), `empty_folders`, `disabled_folders_with_rules`,
`unenforced_profile`, `no_filters_default_bypass`, `protection_options_off`.
There is no score.

### Live verdict

Registered unless `CONTROLD_DISABLE_DOH_VERDICT=true`.

| Tool | Arguments | Returns |
|------|-----------|---------|
| `check_domain_verdict` | `endpoint`, `domain`, `type` (default `A`) | Action, deciding layer (`custom_rule`, `service`, `filter`, `default`), matching rule, service or filter, and the answers. Labeled unofficial. |

### Analytics

Registered unless `CONTROLD_DISABLE_ANALYTICS=true`. While the Analytics host
cannot be discovered, they return the discovery error.

| Tool | Arguments | Returns |
|------|-----------|---------|
| `get_analytics_availability` | — | Retention per data scope, oldest queryable time, analytics level of each endpoint. |
| `search_query_log` | window, filters, `page`, `page_size` (50 by default, ≤ 200), `order`, `include_client_details` | One page of logged queries. No total: follow `next_page` while `may_have_more`. |
| `get_query_stats` | window, filters, `group_by`, `limit` (≤ 100) | A total, or the top groups of a dimension. |
| `get_query_timeseries` | window, filters, `group_by`, `points` (≤ 200) | Counts over time, optionally per group. |
| `get_query_trends` | window, filters, `group_by` (required), `limit` | Per group: current and baseline counts and the relative change. |
| `list_query_clients` | `endpoint`, `include_details`, paging | Clients seen behind endpoints, with their OS. |

- **Window**: `last` (`30m`, `24h`, `7d`) or `start` and `end` in RFC 3339;
  the last 24 hours by default. The query log reaches back 33 days,
  statistics 368 days.
- **Filters**: `endpoint`, `profile` (ID or name), `client`, `action`
  (`failed`, `block`, `bypass`, `spoof`, `redirect`), `trigger` (`default`,
  `grule`, `filter`, `service`, `custom`, `rebind`), `trigger_value`,
  `domain` with `domain_match` (`exact` by default, `includes`,
  `startsWith`, `endsWith`, `excludes`, `apex`), `protocol` (`legacy`,
  `doh`, `dot`, `doh3`, `doq`), `rr_type`.
- **`group_by`**: `action`, `trigger`, `trigger_value`, `domain`,
  `protocol`, `status_code`, `rr_type`, `endpoint`, `client`, `profile`,
  `spoof_target`, `src_asn`, `dst_asn`. Control D rejects other dimensions.
- **Personal data**: source addresses, their location and network, and
  resolved addresses appear only with `include_client_details`; client host
  names, IP and MAC addresses only with `include_details`. Client IDs are
  often device names.

## Reading an explanation

`explain_domain_policy` gathers up to three sources in parallel, within 20
seconds, and never fails because one of them does:

| Source | What it is | Limits |
|--------|------------|--------|
| `live_verdict` | The resolver's own verdict for the endpoint, now. | Unofficial. With a profile instead of an endpoint, it is taken on an endpoint that enforces only that profile, if there is one. |
| `query_log` | The latest logged queries of the domain (24 hours by default). | Needs the full analytics level; may predate a configuration change. |
| `configuration` | A walk of the enforced profiles: custom rules, then service rules and filters, then the default rule. | Custom-rule matching follows an observed model (the closest pattern wins; for a subdomain `*.X` beats `X`). Services and filters do not list their domains, so when no custom rule matches and the profile has any, the result is `determined: false` with the fallback default rule. |

`conclusion` comes from the first available of `live_verdict`, `query_log`,
`configuration_model`; `concluded_by` says which. `discrepancies` lists every
disagreement with the conclusion, and `sources` says why a source was not
used.

Not verified against Control D, and reported as such in `configuration.notes`:
the effect of a disabled folder on its rules, the precedence between two
profiles enforced by one endpoint (taken from the documentation), and which
of two equally close rules applies.

Option values are shown as Control D encodes them. Toggles are labeled `on`
or `off`; dropdowns whose choices are keyed by value get the choice name. A
dropdown whose catalog lists choices without values (for example the EDNS
client subnet option) shows no default and no label, because how its values
map to the choices was not observed.

## Write tools

Listed when `CONTROLD_API_TOKEN_WRITE` is set. Every change applies to the
Control D resolvers immediately.

| Tool | Arguments | Changes |
|------|-----------|---------|
| `create_custom_rules` | `profile`, `patterns` (≤ 100), `action`, `via`, `folder`, `enabled` | Creates rules with one action. Patterns that already have a rule are refused. |
| `update_custom_rule` | `profile`, `pattern`, `action`, `via`, `folder`, `enabled` | Changes one rule; omitted fields keep their value. |
| `create_rule_folder` | `profile`, `name`, `enabled` | Creates an empty folder; names are unique per profile. |
| `update_rule_folder` | `profile`, `folder`, `name`, `enabled` | Renames a folder or changes its state. |
| `set_profile_filter` | `profile`, `filter`, `enabled`, `level` | Turns a native or third-party filter on or off, at a level when it has levels. |
| `set_profile_service` | `profile`, `service`, `action`, `via`, `enabled` | Sets the profile's rule for a catalog service, or toggles the existing one. |
| `set_default_rule` | `profile`, `action` (`bypass`, `block`, `redirect`), `via` | Sets the fallback for queries nothing else decides. |
| `set_profile_option` | `profile`, `option`, `enabled`, `value` | Sets a toggle, a dropdown choice or a field; `enabled: false` returns it to its default. |
| `create_profile` | `name`, `clone_from` | Creates a blank profile or a copy. Names are unique in the account. |
| `update_profile` | `profile`, `name` | Renames a profile. |
| `create_endpoint` | `name`, `profile`, `second_profile`, `analytics_level` | Creates an endpoint and returns its DoH resolver. |
| `update_endpoint` | `endpoint`, `name`, `profile`, `second_profile` (`none` removes it), `analytics_level` | Changes an endpoint; omitted fields keep their value. |

- **Actions and targets.** `action` is `block`, `bypass`, `spoof` or
  `redirect`. `spoof` needs `via`, the IP address or hostname to answer with;
  `redirect` needs `via`, a proxy location ID from `list_proxies`. Services
  and the default rule do not take `spoof`.
- **Patterns** are lowercased and checked: letters, digits, `-`, `_` and the
  wildcard `*` in any label. Internationalized names must be given in their
  punycode (`xn--`) form.
- **Validation before writing.** Every reference (profile, folder, filter
  and level, service, option and value, proxy, endpoint) is checked with the
  READ token first. An invalid request sends nothing to Control D.
- **Result.** `{applied, dry_run, before, after, matches_request, notes}`.
  After a change, `after` is read back from Control D with the READ token and
  `matches_request` says whether it is the state requested: Control D
  accepts fields it ignores, so a change that did not take is reported, not
  assumed. A request that changes nothing sends nothing (`applied: false`).
- **`dry_run: true`** validates the request and returns the expected state
  in `after` without writing.
- **No retries.** A write is sent once. When it went through but the
  read-back failed, the result is not an error: its note says not to repeat
  the call. The same holds for a creation Control D accepted without saying
  what it created: the new item is looked up by name instead.
- **State-only rule changes** use the status-only call, which keeps a
  redirect rule's target; restating a redirect without its target is
  rejected by Control D.

## Destructive tools

Listed when `CONTROLD_ENABLE_DESTRUCTIVE=true` as well.

| Tool | Arguments | Deletes |
|------|-----------|---------|
| `delete_custom_rules` | `profile`, `patterns` (≤ 50) | Custom rules. A failure stops the deletion and says which rules were already deleted. |
| `delete_rule_folder` | `profile`, `folder` | A folder and every rule in it; the preview lists them (at most 50, with the total). |
| `delete_profile` | `profile` | A profile. Refused, without a token, while an endpoint enforces it. The token expires when the profile's counts or update time change. |
| `delete_endpoint` | `endpoint` | An endpoint: devices using its resolvers stop resolving through Control D, and its resolver addresses are lost. |

Each deletion is confirmed in one of two ways.

**The client asks its user.** When the client speaks protocol `2026-07-28`
and supports form elicitation, one tool call is enough: ctrld-ai answers with
an input request (multi-round-trip requests), the client shows the user what
will be deleted, and calls again with the answer. The form has no fields:
ChatGPT shows it as an allow / refuse dialog, and shows nothing for a form
with fields. Only an `accept` answer deletes; `decline`, `cancel` or a
missing answer return `deleted: false` with a note. A `confirmation_token` from the model is
ignored. The state echoed by the client is signed like a token: it is
refused if the previewed state changed while the user was asked, if it
expired (5 minutes) or if the server restarted.

**Two calls with a token**, for other clients:

1. Without `confirmation_token`, nothing is deleted. The result holds the
   `preview`, read from Control D, a `confirmation_token` and its
   `expires_at` (5 minutes).
2. With the same arguments and the token, the deletion happens. The token is
   refused if the arguments differ, if the previewed state changed in
   between (for example a rule was added to the folder), if it expired, or if
   the server restarted.

The token goes back to the model that asked for the preview, so it is not a
human approval: see [security](security.md#writes-and-confirmation).

## Not yet available

- Organization tools (organization, members, sub-organizations, internal
  domains): deferred until they can be tested on an Organization account.
- Restrictions, authorized IP addresses (`/access`), client aliases and
  analytics deletions are not exposed.
- Pausing a profile (`disable_ttl`) is not exposed.
