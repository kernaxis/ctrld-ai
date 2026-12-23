# Roadmap

ctrld-ai is delivered in incremental phases. Each phase starts with a detailed
plan that is agreed before implementation, and ends with a functional, tested
increment. Later phases may be re-planned when an earlier phase invalidates
an assumption.

Status legend: `planned` · `in progress` · `done`.

| Phase | Scope | Status |
|-------|-------|--------|
| P0 | Control D API discovery (Management and Analytics) | done |
| P1 | Foundation: module layout, configuration, logging, health, CI | done |
| P2 | Streamable HTTP transport and inbound bearer authentication | done |
| P3 | Management, Analytics and DoH verdict clients, read/write separation | done |
| P4 | Read-only MCP tools | done |
| P5 | DNS analytics and diagnostic tools | done |
| P6 | Packaging, release automation, documentation | done |
| P7 | Write and administration tools | in progress |
| P8 | Additional transports and authentication mechanisms | planned |

## Architectural guardrails

These apply to every phase.

- Business logic is independent of transport, inbound authentication and
  deployment.
- **Two separate upstream clients.** The Management API client and the
  Analytics API client are distinct packages with their own configuration,
  error handling, rate limiting and health state. An Analytics failure or
  incompatibility must never degrade Management features. Analytics tools are
  registered when Analytics is enabled in the configuration; while the
  Analytics host cannot be discovered they return an explicit error instead
  of disappearing.
- **DoH verdict as a third, unofficial source.** The endpoint resolver's
  verdict extension is isolated in its own package, enabled by default with its
  own opt-out flag, sends no API token, and is always labeled as unofficial in tool
  output. Diagnostics must remain useful without it.
- **Evidence over documentation.** Where observed behavior contradicts the
  Control D documentation (for example custom-rule precedence), the observed
  behavior is implemented and the discrepancy is recorded in
  `docs/controld-api/`. Decoders tolerate missing, extra and polymorphic fields.
- Read/write separation is enforced at three levels: tool registration, client
  types (a writer is only constructed when writes are enabled), and HTTP
  transports bound to each token: the READ transport rejects non-safe methods
  and the WRITE transport rejects safe ones, both before any network I/O.
- No automatic fallback from the READ token to the WRITE token.
- Every logged client address goes through the trusted-proxy resolver
  (`httpserver.ClientIPFromContext` and `httpserver.ClientIPAttr`), never
  `http.Request.RemoteAddr` directly, so that a reverse proxy is never
  reported, and banned, as the client.
- The transport is stateless: no tool may depend on server-to-client
  requests. Destructive operations ask the user through multi-round-trip
  elicitation when the client supports it, and otherwise use a two-step
  preview and signed confirmation token (see `docs/decisions.md`).
- Destructive operations require a dedicated opt-in on top of write enablement.
- Secrets never appear in logs, MCP responses, metrics or health endpoints.
  DNS query data and tool arguments are not logged by default.
- Prefer the Go standard library; every new dependency needs a stated reason.
- Absence of an endpoint from the main REST reference is not evidence that the
  endpoint does not exist. Endpoint support is classified from evidence (see P0).

## P0 — Control D API discovery

Deliverable: documentation and sanitized fixtures; no production code.

Must qualify:

- Officially supported endpoints versus endpoints used by the dashboard.
- Required authentication mechanisms (Management and Analytics).
- Compatibility of READ and WRITE API tokens with each endpoint family.
- Differences between personal accounts and Organization accounts.
- Dynamic discovery of the Analytics server (e.g. a `stats_endpoint` field
  returned by the Management API).
- Pagination, data retention and rate limiting constraints.
- DNS policy precedence (custom rules, services, filters, default rule), which
  the diagnostic tools depend on.

Sources: the main Control D API reference, the separate Analytics API
documentation, existing community implementations, and live calls with a
READ token where available.

Outcome: see [the API study](controld-api/README.md). Organization-account
behavior remains untested.

## P1 — Foundation

Go module and layout, environment-based configuration validated at startup,
redacted secret type, `log/slog` (JSON/text, level), liveness and readiness
endpoints, graceful shutdown, Makefile, baseline CI (formatting, vet, static
analysis, race tests, vulnerability scan).

## P2 — Transport and inbound authentication

Streamable HTTP via the official MCP Go SDK, configurable host/port/path,
constant-time static bearer token, explicit `none` mode for gateway-delegated
authentication, request correlation IDs, trusted-proxy client address
resolution for logs, per-call MCP logging, `get_server_info` tool, in-process
MCP integration tests.

## P3 — Upstream clients

Management and Analytics clients as separate packages, plus the DoH verdict
client behind its feature flag. Analytics host discovery from `stats_endpoint`
with strict validation and an explicit override. Typed requests and
responses, centralized HTTP configuration, timeouts, context propagation,
pagination, client-side rate limiting and `Retry-After` handling, structured
errors, bounded retries for idempotent requests only, response size limits,
latency and error measurements. Tests against simulated HTTP servers using P0
fixtures, including proof that writes are impossible in read-only mode.

Outcome: `internal/controld/{upstream,management,analytics,dohverdict}`.
Startup verifies the API tokens (`GET /users`). Measurements are structured
logs and per-client health state; Prometheus metrics are deferred to P6 if
wanted. The Management API has no pagination; Analytics activity pages are
capped at 500 and report no total. Read-only live tests: `go test -tags live
./internal/controld/live/`.

## P4 — Read-only tools

Account and organization, profiles, endpoints, filters, services, custom rules
and options. Common response envelope exposing totals, truncation and
continuation. Accurate MCP annotations.

Outcome: twelve tools, listed in [tools](tools.md), backed by
`internal/tools`. Organization tools are deferred until an Organization
account is available to test them: they ship once they have run at least
once against the real API.

## P5 — Analytics and diagnostics

Configuration-based diagnostics that need no analytics (domain policy
explanation using the observed custom-rule model, profile comparison, profile
audit), live verdicts from the DoH client when enabled, then analytics-backed tools
(query history search, aggregated statistics, time series, clients) and
investigations combining both. Analytics tools are conditionally registered.

Outcome: `internal/diagnostics` (pure policy model, audit, comparison) and
ten tools listed in [tools](tools.md). Investigations combine through
`explain_domain_policy` and `get_query_stats`; no dedicated investigation
tool. Not verified on a live account: disabled-folder semantics and
two-profile precedence, which need write access to a sandbox.

## P6 — Packaging and release

Multi-stage, multi-architecture (amd64, arm64) image on a minimal non-root
runtime compatible with a read-only filesystem, Docker Compose example, GHCR
publishing on semver tags, README with independence notice, security and
configuration documentation.

Outcome: distroless image for amd64 and arm64 with a built-in
`-healthcheck`, secrets from files (`*_FILE`), Compose example, and a release
pipeline that builds a candidate once, smoke-tests and scans it, then
publishes it by digest: `edge` from main, versions and their aliases from
tags or a manual run, GitHub Releases, SBOM and unsigned provenance, optional
Docker Hub mirror. See [deployment](deployment.md) and
[releasing](releasing.md). Not done: signatures (after the repository goes
public), standalone binaries (with stdio in P8), Prometheus metrics (on
demand).

## P7 — Write and administration tools

Custom rules and folders, filters and services toggles, profile options, then
profile and endpoint administration. Destructive tools behind the dedicated
opt-in. Dry-run and confirmation mechanisms decided when the phase opens.

Outcome so far: twelve write tools and four destructive tools, listed in
[tools](tools.md#write-tools). Every write is validated with the READ token,
sent once, then read back and compared with the request; every write accepts
`dry_run`. Deletions take two calls, a preview and a confirmation token bound
to the arguments and the previewed state (see [decisions](decisions.md)).
Remaining: the live write tests (`go test -tags live_write`), which prove the
field names against the real API and settle the disabled-folder question.

## P8 — Extensions

stdio transport; OAuth 2.0 / OIDC, JWT validation, multiple identities,
per-identity permissions and RBAC.
