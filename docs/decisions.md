# Decisions

Structural choices with security or integrity impact. Each section reflects
the current decision.

## Writes are enabled by the WRITE token, not by a flag

**Decision.** Write tools are enabled when `CONTROLD_API_TOKEN_WRITE` is set.
`CONTROLD_DISABLE_WRITE=true` ignores the token. There is no `ENABLE_WRITE`
flag. Destructive operations need `CONTROLD_ENABLE_DESTRUCTIVE=true` on top.

**Context.** The initial specification asked for an explicit write switch in
addition to the WRITE token.

**Rationale.** A WRITE token deployed without the switch has no purpose, and a
switch without the token cannot work: the pair only adds a misconfiguration
state. The opposite need, keeping the token in place while staying read-only,
is covered by `CONTROLD_DISABLE_WRITE`. Destructive operations keep a separate
opt-in because their blast radius differs from ordinary writes.

**Consequences.** Adding the WRITE token to a deployment is the decision to
allow writes. Startup rejects destructive mode without active writes, and
reports a stray `CONTROLD_ENABLE_WRITE` instead of honoring it.

## Confirmation tokens use a per-process key

**Decision.** Destructive tools sign their confirmation tokens with a random
key generated at startup. There is no setting to provide the key.

**Rationale.** A configured key is one more secret to generate, store and
rotate, for a need (several replicas sharing confirmations) that a
single-replica deployment does not have. A token bound to the previewed state
and valid for 5 minutes needs no persistence.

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

**Rationale.** Every request is self-contained, so the server can restart or
scale without breaking clients, and reverse proxies need no SSE settings. No
planned feature requires a server-to-client request.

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
Leaving them out shrinks the attack surface and keeps vulnerability scans
quiet. Without a shell or `curl`, a probe has to live in the binary.

**Consequences.** `docker exec … sh` is not available for debugging; use the
logs, `get_server_info` and the health endpoints, or a debug sidecar.

## Releases can start from the web interface

**Decision.** A release starts either from a pushed tag or from a manual run
of the `Release` workflow, which creates the tag itself once the image is
verified.

**Rationale.** Releasing should not require a local clone. Creating the tag
only after verification keeps a failed release from leaving a tag behind.

**Consequences.** The release job can write refs (`contents: write`). Tags
created this way are not signed, and since they are pushed with the workflow
token they do not start other workflows; the commit has already passed `CI`
and `Security checks`, which is the release's entry condition. Both paths run
the same steps, so the guarantees in [releasing](releasing.md) hold for both.
