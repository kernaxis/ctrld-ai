# Security

This page describes what ctrld-ai trusts, what it protects and where the
limits are. Settings are in [configuration](configuration.md).

## Trust boundaries

| Boundary | Protection |
|----------|------------|
| MCP clients → ctrld-ai | Static bearer token (`MCP_AUTH_MODE=token`), or an external gateway (`none`). |
| Browsers → ctrld-ai | Cross-origin request rejection. |
| ctrld-ai → Control D | Separate READ and WRITE API tokens, each bound to an HTTP client that only allows its own methods; writes only when the WRITE token is configured, deletions only with a separate opt-in and confirmation (user elicitation on supported clients, otherwise a two-step token). |
| Operators → logs | Secrets are redacted on every output path; tool arguments are not logged. |

## Inbound authentication

In `token` mode every request to the MCP endpoint must carry
`Authorization: Bearer <MCP_AUTH_TOKEN>`.

- The received and expected tokens are hashed with SHA-256 and compared in
  constant time, so timing reveals neither content nor length.
- A request without credentials, with another scheme, with several
  `Authorization` headers or with a wrong token gets `401` and a
  `WWW-Authenticate: Bearer realm="ctrld-ai"` challenge (with
  `error="invalid_token"` for a wrong token, per RFC 6750).
- Every rejection is logged at `warn` with its reason, the request ID and the
  resolved client address, which is suitable for fail2ban-style tooling. The
  token is never logged or echoed.
- `/healthz` and `/readyz` are never authenticated.

Verification is pluggable: other mechanisms (OAuth, JWT) are planned as
additional verifiers behind the same middleware.

`MCP_AUTH_MODE=none` mounts no authentication at all. Use it only behind a
gateway that authenticates clients, and do not expose the listener directly.

## Browser-originated requests

Cross-origin requests from browsers (detected with `Sec-Fetch-Site` and
`Origin`) are rejected with `403`, so a web page cannot drive the server
through a visitor's browser. Non-browser MCP clients send neither header and
are unaffected.

The MCP SDK's DNS-rebinding guard is turned off. That guard rejects requests
that reach a loopback listener with a non-loopback `Host` header, which is
exactly what a reverse proxy on the same host sends. In `token` mode the guard
adds nothing: a rebinding page cannot know the token.

**Residual risk:** in `none` mode, on a machine where a browser runs and the
server listens without a gateway in front, a malicious page can reach the
server through DNS rebinding. The cross-origin check does not stop it, since
the request looks same-origin to the browser. Do not run `none` mode that way.

## Request limits

- MCP request bodies are limited to 4 MiB (`413` beyond).
- Request headers must arrive within 10 seconds; idle keep-alive connections
  are closed after 120 seconds.

## Client addresses in logs

Logged client addresses honor `X-Forwarded-For` only from peers listed in
`MCP_TRUSTED_PROXIES`, so a client cannot choose the address that appears in
logs, and a trusted proxy is never reported as the client. These addresses
are used for observability only; no access decision depends on them. Details
in [configuration](configuration.md#client-addresses).

## Control D tokens

- The READ token is sent only with `GET` and `HEAD`; the client refuses any
  other method before sending anything. The WRITE token is sent only with
  mutating methods, plus one `GET /users` at startup to check it. Neither
  falls back to the other.
- A token refused at startup stops the server (exit code 1). Upstream error
  messages are truncated and stripped of control characters before they reach
  logs or tool output; tokens never do.
- Upstream redirects are not followed, so a token is never replayed to
  another host. The Analytics host is validated against a strict pattern;
  a host missing from the account's analytics regions is logged as a warning.

## Writes and confirmation

Write tools exist only when the WRITE token is set, and destructive tools
only with `CONTROLD_ENABLE_DESTRUCTIVE=true` on top. What protects the
account then:

- **Validation first.** Every reference in a write request is checked with
  the READ token before the WRITE token is used; an invalid request sends
  nothing. Writes are never retried, and every one that reaches Control D is
  logged at `info` with the tool, the profile or endpoint ID and the outcome
  (patterns and names only at `debug`, like other tool arguments).
- **Read-back.** After a write, the state is read again and compared with the
  request, so a change Control D silently ignored is reported.
- **Two-step deletions.** A destructive tool first returns a preview and a
  confirmation token: an HMAC-SHA256 over the tool, its resolved arguments, a
  fingerprint of the previewed state and an expiry of 5 minutes, keyed by a
  random secret generated at startup. The deletion needs that token, and is
  refused if the arguments or the previewed state changed. A restart, or
  another replica, does not accept the token.
- **User confirmation.** When the client supports elicitation over
  multi-round-trip requests (protocol `2026-07-28`), the client asks its
  user instead, and the same signed value travels as the request state that
  the client echoes back with the answer. Neither reaches the model, and a
  `confirmation_token` from the model is ignored: only the user's `accept`
  answer deletes. The audit line records `confirmed_by` (`user` or `token`),
  and each exchange is logged as `destructive confirmation` (see
  [configuration](configuration.md#logging)), without the content the
  client returned.

**What the confirmation does not do.** Without elicitation, the token is
returned to the same model that asked for the preview, and that model can
confirm on its own. It stops a deletion made in a single call and gives the
MCP client a preview to show, but it is not a human approval. With
elicitation, the approval is as good as the client that asks: ctrld-ai cannot
tell a person's answer from a client that answers by itself. A model can be
steered by text it reads: account data such as rule patterns and comments,
endpoint names or queried domains in the query log can carry instructions.
Writes that do not delete have no confirmation of their own: keep the MCP
client's approval of tool calls on for write and destructive tools, and keep
`CONTROLD_ENABLE_DESTRUCTIVE` off unless deletions are needed. A WRITE token
used by ctrld-ai should belong to an account, or an organization scope, where
such changes are acceptable.

## Tool output

Tools return account configuration to the MCP client and, through it, to the
model: profile and endpoint names, custom-rule patterns, resolver addresses
and the source IP addresses Control D has seen for an endpoint. Analytics
tools add browsing history: queried domains, with the endpoint and client
(often a device name) that asked. Treat MCP transcripts as account data.

Personal fields are opt-in per call: `search_query_log` returns source
addresses, their location and resolved addresses only with
`include_client_details`, and `list_query_clients` returns host names, IP and
MAC addresses only with `include_details`. `get_account` returns no email,
billing or security settings. None of this is logged by ctrld-ai.

## Container image

- The runtime image is `distroless/static` (pinned by digest): CA
  certificates, time zones and a nonroot user, no shell or package manager.
  The process runs as uid `65532`, needs no capability and writes nothing, so
  it runs with a read-only root filesystem.
- Before any tag is written, the release pipeline smoke-tests the exact
  candidate on both architectures with the shared [Grype policy](https://github.com/kernaxis/ci-actions/blob/v0.2.0/docs/grype.md).
  Critical findings block even without a fix; High findings with a fix
  block; High without a fix and other severities are reported. Published
  `latest` and `edge` are rescanned daily by immutable platform digest.
  Raw JSON reports are retained for seven days. No exception is configured
  for this release.
- The image contains the project license and license/notice files for the
  actual linked Go modules and Go runtime under
  `/usr/share/licenses/ctrld-ai/`. See [third-party notices](../THIRD_PARTY_NOTICES.md).
- Every published image carries an SPDX SBOM and SLSA provenance
  (`mode=max`) generated by BuildKit, stored in the image index:

  ```bash
  docker buildx imagetools inspect kernaxis/ctrld-ai:0.1.0 --format '{{ json .Provenance }}'
  docker buildx imagetools inspect kernaxis/ctrld-ai:0.1.0 --format '{{ json .SBOM }}'
  ```

  **They are not signed.** They record which commit, workflow and build
  arguments produced the image, but anyone who can push to the registry
  could push different ones; they document an origin, they do not prove it.
  Keyless image signing is not yet implemented; see [visibility and image
  signing](releasing.md#visibility-and-image-signing) for the disclosure implications.
- Build arguments are recorded in the provenance: only `VERSION` and
  `BUILD_DATE` are passed, never a secret. A builder behind a
  TLS-intercepting proxy passes its CA as a build secret, which is not
  recorded and never reaches the image.

## Unofficial DNS verdicts

The DoH verdict source sends no credential, needs egress to
`dns.controld.com`, and relies on a no-log option that was observed to work
but is not contractually guaranteed. See
[decisions](decisions.md#dns-verdicts-are-enabled-by-default).
