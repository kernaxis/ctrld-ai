# Tools

Every tool below only reads the Control D account. All of them carry the MCP
annotations `readOnlyHint` and `idempotentHint`; those that call Control D
also carry `openWorldHint`. Results are returned as structured content with
an output schema, and as the same JSON in a text block.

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
| `list_custom_rules` | `profile`, `folder`, `search`, `action`, `enabled`, paging | Custom rules across folders: pattern, action, folder, order. |
| `list_endpoints` | `search`, `profile`, paging | Endpoints with enforced profiles, analytics level, parent and client count. |
| `get_endpoint` | `endpoint` | One endpoint with resolver addresses (DoH, DoT, IPv4, IPv6) and its latest known source addresses (at most 50). |
| `search_services` | `query` and/or `category`, `profile`, paging | Service catalog matches; with `profile`, each match shows that profile's rule. |
| `list_service_categories` | — | Catalog categories with service counts. |
| `list_proxies` | `search`, paging | Redirect locations (ID, city, country). |

Option values are shown as Control D encodes them. Toggles are labeled `on`
or `off`; dropdowns whose choices are keyed by value get the choice name. A
dropdown whose catalog lists choices without values (for example the EDNS
client subnet option) shows no default and no label, because how its values
map to the choices was not observed.

## Not yet available

- Organization tools (organization, members, sub-organizations, internal
  domains): deferred until they can be tested on an Organization account.
- DNS analytics and diagnostics: phase 5.
- Writes: phase 7.
