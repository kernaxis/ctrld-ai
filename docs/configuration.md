# Configuration

ctrld-ai is configured only through environment variables. The configuration
is validated as a whole at startup: every problem is reported at once on
stderr, and the process exits with status `2` without serving anything.
Non-fatal inconsistencies are logged as warnings once logging is set up.

Secret values never appear in errors, warnings or logs.

## Conventions

- Booleans accept `true`/`false`, `True`/`False`, `TRUE`/`FALSE`, `t`/`f`
  and `1`/`0`. An empty or unset boolean is `false`.
- Every boolean defaults to `false`: `CONTROLD_ENABLE_*` turns on an opt-in
  feature, `CONTROLD_DISABLE_*` turns off a feature that is on by default.
- Unknown `CONTROLD_*` variables are ignored with a warning, which catches
  typos such as `CONTROLD_API_TOKEN_WRTIE`.

## Secrets from files

Each secret can instead be read from a file, for Docker or Compose secrets
and Kubernetes secret volumes: `MCP_AUTH_TOKEN_FILE`,
`CONTROLD_API_TOKEN_READ_FILE` and `CONTROLD_API_TOKEN_WRITE_FILE` name the
file. A secret in a file stays out of the process environment and out of
`docker inspect`.

- Setting both `NAME` and `NAME_FILE` is an error.
- One trailing line ending (`\n` or `\r\n`) is removed; any other whitespace
  is rejected, as for the variable.
- The file must be readable by the server's user (uid `65532` in the image),
  non-empty and at most 4 KiB. Errors name the variable and the path, never
  the content.
- The file is read once at startup: restart the server after rotating it.

## HTTP server

| Variable | Default | Description |
|----------|---------|-------------|
| `MCP_HOST` | `0.0.0.0` | Listen address: an IP address (IPv4 or IPv6) or a hostname. |
| `MCP_PORT` | `8080` | Listen port, `1`–`65535`. |
| `MCP_PATH` | `/mcp` | Path of the MCP endpoint. Must start with `/`, be a clean path (no trailing slash, `..`, query or fragment) and not be `/`, `/healthz` or `/readyz`. |
| `MCP_TRUSTED_PROXIES` | — | Comma-separated IP addresses or CIDR prefixes of reverse proxies whose `X-Forwarded-For` header is believed. Empty trusts nobody. See [Client addresses](#client-addresses). |

The MCP endpoint speaks Streamable HTTP in stateless mode: clients send
JSON-RPC requests with `POST` and receive JSON responses. There is no
`Mcp-Session-Id` and `GET` returns `405`. Request bodies are limited to 4 MiB.

`/healthz` and `/readyz` are served on the same port, answer `GET` and `HEAD`
only, and never require authentication. See [Health endpoints](#health-endpoints).

## Inbound authentication

| Variable | Default | Description |
|----------|---------|-------------|
| `MCP_AUTH_MODE` | `token` | `token` requires a static bearer token from MCP clients. `none` disables inbound authentication. |
| `MCP_AUTH_TOKEN` | — | Required with `token` mode. At least 32 characters, no whitespace, and different from both Control D tokens. Or `MCP_AUTH_TOKEN_FILE`. |

Clients send `Authorization: Bearer <token>`. Rejections answer `401` with a
`WWW-Authenticate: Bearer realm="ctrld-ai"` challenge. See
[security](security.md#inbound-authentication).

Use `none` only behind a gateway that authenticates clients itself. It is
logged as a warning at every start, and a configured `MCP_AUTH_TOKEN` is then
ignored with a warning.

Generate a token with, for example:

```bash
openssl rand -hex 32
```

## Control D tokens and write access

| Variable | Default | Description |
|----------|---------|-------------|
| `CONTROLD_API_TOKEN_READ` | — | **Required.** Control D API token with read-only access, used for every read. Or `CONTROLD_API_TOKEN_READ_FILE`. |
| `CONTROLD_API_TOKEN_WRITE` | — | Control D API token with write access. Setting it enables the [write tools](tools.md#write-tools). Or `CONTROLD_API_TOKEN_WRITE_FILE`. |
| `CONTROLD_DISABLE_WRITE` | `false` | Ignore `CONTROLD_API_TOKEN_WRITE` and stay read-only, without removing the token from the deployment. |
| `CONTROLD_ENABLE_DESTRUCTIVE` | `false` | Additionally enable the [destructive tools](tools.md#destructive-tools): deletion of rules, folders, profiles and endpoints, each confirmed in two steps. Requires writes to be enabled. |

Rules enforced at startup:

- The READ and WRITE tokens must be different. Reads never fall back to the
  WRITE token, and writes never use the READ token.
- `CONTROLD_ENABLE_DESTRUCTIVE=true` without an active WRITE token is an error,
  not a silent no-op.
- `CONTROLD_ENABLE_WRITE` is not a setting: writes follow from the WRITE
  token's presence. If set, it is reported as a warning and has no effect.

At startup, each configured token is checked with one `GET /users`:

- A token Control D refuses (`401` or `403`) stops the server with exit code
  1, so a revoked or mistyped token fails the deployment instead of every
  later tool call.
- Any other failure (network error, timeout, Control D outage) is logged as a
  warning and the server starts anyway. Readiness does not depend on
  Control D.

That check is the only read made with the WRITE token: its HTTP client
otherwise refuses `GET` and `HEAD`, and the READ client refuses every other
method.

`get_server_info` reports both settings. Destructive confirmations (the
confirmation token, or the state of a user confirmation) are signed with a
key generated at startup and valid for 5 minutes: a restart invalidates
pending confirmations, and behind a load balancer the confirmation must
reach the replica that issued the preview (or run a single replica). See [security](security.md#writes-and-confirmation).

## Analytics and DNS verdicts

| Variable | Default | Description |
|----------|---------|-------------|
| `CONTROLD_DISABLE_ANALYTICS` | `false` | Turn off the Analytics API client and its tools. |
| `CONTROLD_ANALYTICS_HOST` | auto | Override the Analytics host, as `<region>.analytics.controld.com`. By default it is discovered from the account's `stats_endpoint`. Ignored, with a warning, when analytics is disabled. |
| `CONTROLD_DISABLE_DOH_VERDICT` | `false` | Turn off live DNS verdicts. |

The DNS verdict source queries the Control D DNS-over-HTTPS resolver
(`dns.controld.com`) with an extension that is **not part of the official
API**. It needs outbound HTTPS to `dns.controld.com`, sends no API token, and
asks the resolver not to log the test queries. That opt-out was observed to
work but is not contractually guaranteed. Disable the source if that is not
acceptable. See [decisions](decisions.md#dns-verdicts-are-enabled-by-default).

Analytics host discovery runs once at startup and is retried on use, at most
every 30 seconds. A discovery failure is logged as a warning and never stops
the server; Analytics tools then report the error. Only personal accounts were
tested: Organization accounts are expected to work (the host comes from
`org.stats_endpoint`) but are unverified.

## Control D client limits

These limits are built in and not configurable.

| Client | Host | Rate (burst) | Timeout | Max response |
|--------|------|--------------|---------|--------------|
| Management | `api.controld.com` | 5/s (10) | 15 s | 8 MiB |
| Analytics | `<region>.analytics.controld.com` | 2/s (5) | 30 s | 8 MiB |
| DNS verdicts | `dns.controld.com` | 5/s (10) | 5 s | 64 KiB |

Only `GET` and `HEAD` requests are retried, at most twice, on network errors, `429`,
`502`, `503` and `504`, with jittered backoff; a `Retry-After` up to 10
seconds is honored when it fits the request deadline. Redirects are never
followed.

## Logging

| Variable | Default | Description |
|----------|---------|-------------|
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` (or `warning`), `error`. |
| `LOG_FORMAT` | `json` | `json` or `text`. Logs go to stderr. |

Every HTTP request and every MCP call gets a correlation ID. A caller-supplied `X-Request-ID` of
1–128 characters from `A-Z a-z 0-9 . _ : -` is reused; anything else is
replaced by a random ID. The ID is returned in the `X-Request-ID` response
header and logged as `request_id`.

Access log lines contain the method, path (never the query string), status,
response size, `duration_ms`, `client_ip` and `peer_addr`. Health probes are
logged at `debug` only.

Each MCP request is logged once more as `mcp request`, with the JSON-RPC
method, the tool name for tool calls, the `protocol` version of the call,
`outcome` (`ok`, `input_required`, `tool_error` or `protocol_error`),
`request_id` and `client_ip`. Tool calls are logged at `info`, other methods
at `debug`. Tool arguments are never logged.

Each call to a destructive tool is also logged at `info` as `destructive
confirmation`, to debug a client that does not show the confirmation:

| Field | Values |
|-------|--------|
| `tool`, `request_id` | the tool, and the correlation ID of the call |
| `protocol`, `client` | protocol version and client name/version, as the call declares them |
| `elicitation` | what the client declares: `form`, `url`, `form,url`, `form (implicit)` or `none` |
| `round` | `ask` (first call, the user is asked), `answer` (the client calls again with the answer) or `token` (client without elicitation) |
| `answer` | on `answer`: `accept`, `decline`, `cancel`, `missing` (no response under the expected ID), `unexpected_type` or `other:<action>` |
| `input_responses`, `input_response_ids`, `content_fields` | on `answer`: how many responses came back, under which IDs, and the names of the confirmation's content fields; never their values |
| `result` | `input_required`, `deleted`, `not_deleted`, `token_issued` or `error` (with `error`) |

A declined confirmation is also logged as `control d deletion declined`
with the same `answer`; a deletion as `control d write` with `confirmed_by`.

Rejected authentication is logged at `warn` as `authentication rejected`,
with the reason, `request_id` and `client_ip`, never the token.

### Client addresses

`client_ip` is the address to use for log analysis and ban tooling;
`peer_addr` is the raw TCP peer, which is the reverse proxy when there is one.

- If the peer is not in `MCP_TRUSTED_PROXIES`, `X-Forwarded-For` is ignored and
  `client_ip` is the peer. A client cannot choose its logged address.
- If the peer is trusted, `X-Forwarded-For` (all header lines, in order) is
  read from right to left, skipping trusted addresses. The first untrusted
  address is the client. A malformed entry stops the walk at the last valid
  hop.
- IPv4-mapped IPv6 addresses are logged in IPv4 form and match IPv4 prefixes.

`0.0.0.0/0` or `::/0` is accepted with a warning: it makes every client's
logged address spoofable. The `Forwarded` header (RFC 7239) is not read.

`client_ip` is for observability only. No access decision depends on it.

## Health endpoints

| Path | Response |
|------|----------|
| `/healthz` | `200 {"status":"ok"}` while the process is serving. |
| `/readyz` | `200 {"status":"ready"}` while serving, `503 {"status":"shutting_down"}` once shutdown has started. |

`ctrld-ai -healthcheck` requests `/readyz` on the local listener and exits `0`
when it answers `200`, `1` otherwise. It reads only `MCP_HOST` and
`MCP_PORT` (a wildcard host means loopback), needs no token, and ignores
proxy variables. The container image uses it as its `HEALTHCHECK`, since the
image has no shell or HTTP client.

On `SIGINT` or `SIGTERM`, the server stops accepting connections and gives
in-flight requests up to 15 seconds before closing them.

Readiness is not a load-balancer drain signal: the listener closes as soon as
shutdown starts, so most probes see a refused connection rather than the
`503`. Deployments that need connection draining should add a pre-stop delay
in the orchestrator.

## Minimal example

```bash
export MCP_AUTH_TOKEN="$(openssl rand -hex 32)"
export CONTROLD_API_TOKEN_READ="<read-only Control D API token>"
./ctrld-ai
```
