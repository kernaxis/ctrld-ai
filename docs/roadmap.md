# Roadmap

The roadmap tracks future work and remaining validation, not completed
implementation. See [tools](tools.md) for available capabilities and
[development](development.md) for testing.

## Planned extensions

- Add stdio transport and standalone binary distribution.
- Support OAuth 2.0 / OIDC and JWT validation for inbound clients.
- Add multiple identities and per-identity permissions (RBAC).
- Evaluate image signing for public releases.
- Add Prometheus metrics if there is an operational need.

## Validation and known limits

- Run the remaining [live write tests](development.md) on dedicated sandbox
  resources. Write tools and multi-round-trip deletion confirmation are
  implemented; selected upstream writes have been observed, but complete
  end-to-end live coverage is not established.
- Validate Organization-only tools against a real Organization account before
  enabling them.
- Extend policy matching tests for disabled folders, infix wildcards, geo rules
  and multiple enforced profiles.
- Clarify Analytics grouping beyond raw-query retention and rate-limit
  behavior (see [open API questions](controld-api/open-questions.md)).

These items describe intended work, not a release commitment.
