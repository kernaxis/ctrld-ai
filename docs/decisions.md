# Decisions

Structural choices with security or integrity impact. Each section reflects
the current decision.

## Writes are enabled by the WRITE token, not by a flag

**Decision.** Write tools are enabled when `CONTROLD_API_TOKEN_WRITE` is set.
`CONTROLD_DISABLE_WRITE=true` ignores the token. There is no `ENABLE_WRITE`
flag. Destructive operations need `CONTROLD_ENABLE_DESTRUCTIVE=true` on top.

**Context.** Deployments need an unambiguous write policy and a way to
retain the WRITE token while disabling writes.

**Rationale.** One enabling condition avoids inconsistent token/flag states.
`CONTROLD_DISABLE_WRITE` provides a read-only override. Destructive operations
keep a separate opt-in because their blast radius differs from ordinary writes.

**Consequences.** Adding the WRITE token to a deployment is the decision to
allow writes. Startup rejects destructive mode without active writes, and
reports a stray `CONTROLD_ENABLE_WRITE` instead of honoring it.

## Confirmation tokens use a per-process key

**Decision.** Destructive tools sign their confirmation tokens with a random
key generated at startup. There is no setting to provide the key.

**Rationale.** A configured key is one more secret to generate, store and
rotate, while a five-minute token bound to the previewed state needs no
persistence.

**Consequences.** A restart between preview and confirmation means asking
for a new preview. Several replicas need session affinity for the two calls,
or a single replica. A shared key can be added if that becomes a real need.

## Writes are checked by reading them back

**Decision.** Every write is validated with the READ token before it is
sent, sent once, then read back with the READ token and compared with the
request.

**Rationale.** Control D answers `200` to fields it ignores (for example the
`profile` key of a read instead of the `profile_id` key of a write), so a
successful response does not prove a change. Retrying a write after an
ambiguous failure could apply it twice.

**Consequences.** A write costs extra reads. A result can be applied yet not
match the request, which is reported to the model as such. A read-back
failure after an accepted write is not an error, so that the model does not
repeat the change.

## DNS verdicts are enabled by default

**Decision.** The DoH verdict source is on unless
`CONTROLD_DISABLE_DOH_VERDICT=true`.

**Context.** The verdict comes from an undocumented extension of the public
DoH resolver. It returns the rule, filter or service that decided a query,
which no official API exposes.

**Rationale.** It is the only live source for "why is this domain blocked"
diagnostics, it sends no API token, and the no-log request option was verified
to keep test queries out of the account's activity log.

**Consequences.** Deployments need egress to `dns.controld.com`. Tool output
always labels these verdicts as unofficial, and diagnostics must still work,
with less precision, when the source is disabled or stops working.

## The MCP transport is stateless

**Decision.** The Streamable HTTP endpoint runs in stateless mode with JSON
responses: no `Mcp-Session-Id`, no server-to-client requests.

**Context.** Stateful sessions allow server-to-client elicitation and
sampling, but tie a client to one server process. Protocol `2026-07-28` adds
multi-round-trip requests (SEP-2322): a tool answers with an input request and
an opaque state, and the client calls again with the answer, each call a
separate stateless request. ChatGPT supports them (observed with protocol
`2026-07-28`).

**Rationale.** Each MCP request is self-contained, so read-only clients can reconnect or
scale without session state; reverse proxies need no SSE settings.
The confirmation key is nevertheless per process, as described above.
The supported confirmation mechanism does not require server-to-client requests.

**Consequences.** Tools use elicitation only through multi-round-trip
requests, and only when the client declares it: destructive tools then ask
the user. For other clients, confirmation uses a two-step pattern: a first
call returns a preview and a short-lived confirmation token bound to the
arguments, and a second call with that token performs the change. Server-to-
client elicitation for older protocol versions would need stateful mode, a
transport option plus session affinity behind load balancers.

## The image is distroless and checks its own health

**Decision.** The runtime image is `distroless/static:nonroot`, and the binary
has a `-healthcheck` flag that the image uses as its `HEALTHCHECK`.

**Rationale.** The server is one static binary that writes nothing: it needs
CA certificates and a non-root user, not a shell or a package manager.
Leaving them out shrinks the attack surface. Without a shell or `curl`, a probe has to live in the binary.

**Consequences.** `docker exec … sh` is not available for debugging; use the
logs, `get_server_info` and the health endpoints, or a debug sidecar.
