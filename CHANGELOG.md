# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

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
- CI (formatting, vet, golangci-lint, race tests, build) and security checks
  (workflow audit, govulncheck), with Dependabot.
