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
