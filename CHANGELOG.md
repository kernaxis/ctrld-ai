# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.0]

### Added

- Third-party license and notice files for the Go runtime and linked modules in both container architectures.
- Private vulnerability reporting guidance and public installation examples.
- Shared Grype image gate, replacing Trivy; Critical findings without a fix also block publication.
- Write tools, when `CONTROLD_API_TOKEN_WRITE` is set: `create_custom_rules`,
  `update_custom_rule`, `create_rule_folder`, `update_rule_folder`,
  `set_profile_filter`, `set_profile_service`, `set_default_rule`,
  `set_profile_option`, `create_profile`, `update_profile`,
  `create_endpoint` and `update_endpoint`. Each validates its references
  first, accepts `dry_run`, and reads the result back.
- Destructive tools, when `CONTROLD_ENABLE_DESTRUCTIVE=true` as well:
  `delete_custom_rules`, `delete_rule_folder`, `delete_profile` and
  `delete_endpoint`, each confirmed with a preview and a short-lived
  confirmation token, or, when the client supports elicitation over
  multi-round-trip requests (protocol `2026-07-28`), by asking the user.

- Multi-architecture container image (`linux/amd64`, `linux/arm64`) on
  distroless, non-root, read-only-compatible, with SBOM and provenance,
  published on GHCR (and Docker Hub when configured).
- `ctrld-ai -healthcheck`, used as the image `HEALTHCHECK`.
- `MCP_AUTH_TOKEN_FILE`, `CONTROLD_API_TOKEN_READ_FILE` and
  `CONTROLD_API_TOKEN_WRITE_FILE` read secrets from files.
- Docker Compose example in `deploy/compose.yaml`.
- Diagnostics: `explain_domain_policy` (combines the live verdict, the query
  log and a configuration walk, and reports disagreements), `audit_profile`
  and `compare_profiles`.
- `check_domain_verdict`, when DoH verdicts are enabled.
- Analytics tools, when analytics is enabled: `get_analytics_availability`,
  `search_query_log`, `get_query_stats`, `get_query_timeseries`,
  `get_query_trends` and `list_query_clients`. Personal fields are returned
  only on request.
- Read-only tools: `get_account`, `list_profiles`, `get_profile_settings`,
  `list_profile_filters`, `list_profile_services`, `list_rule_folders`,
  `list_custom_rules`, `list_endpoints`, `get_endpoint`, `search_services`,
  `list_service_categories` and `list_proxies`, with a common paginated
  envelope, profile and endpoint references by ID or name, and a one-hour
  cache for catalog data only.
- `get_server_info` reports the state of each Control D client.
- Streamable HTTP MCP endpoint (stateless, JSON responses) built on the
  official MCP Go SDK, with a `get_server_info` tool.
- Static bearer authentication compared in constant time, with RFC 6750
  challenges and logged rejections; `MCP_AUTH_MODE=none` for gateways.
- Cross-origin request protection for browser-originated requests.
- `MCP_TRUSTED_PROXIES`: client addresses in logs honor `X-Forwarded-For` only
  from trusted proxies.
- One log line per MCP request, without tool arguments.
- Environment-based configuration, validated at startup with all errors
  reported at once, and a redacting secret type.
- Structured logging with `log/slog` (JSON or text) and per-request
  correlation IDs.
- `/healthz` and `/readyz` endpoints and graceful shutdown on `SIGINT`/`SIGTERM`.
- Control D clients for the Management API, the Analytics API (with host
  discovery from `stats_endpoint`) and the unofficial DoH verdict source, with
  rate limiting, bounded retries for reads, response size limits and
  per-client health state.
- READ and WRITE tokens bound to HTTP clients that refuse the other side's
  methods before any network I/O.
- Startup check of the Control D tokens: a token refused with `401`/`403`
  exits with code 1; network failures only warn.
- CI (formatting, vet, golangci-lint, race tests, build) and security checks
  (workflow audit, govulncheck), with Dependabot.

### Fixed

- Build with Go 1.26.12, which fixes GO-2026-7051 and GO-2026-7052 in
  `net/http`.
- ChatGPT showed no confirmation for deletions and the call ended as
  declined: the form asked for a required boolean, which ChatGPT does not
  display. The form now has no fields and the `accept` action alone
  confirms. Tool calls that ask for input are logged with outcome
  `input_required` (they were logged as `ok`), and each destructive call
  logs a `destructive confirmation` line describing the exchange.
- A redirect default rule was reported as unset by `get_profile_settings`,
  the diagnostics and `set_default_rule`'s read-back: Control D's default-rule
  endpoint omits it, so the profile summary is used instead.
- Custom rule comments were dropped: `list_custom_rules` and the rule write
  and deletion results now return them, and `search` matches them.
  `update_custom_rule` reports a comment that a change cleared.
