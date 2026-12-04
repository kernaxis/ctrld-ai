# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Environment-based configuration, validated at startup with all errors
  reported at once, and a redacting secret type.
- Structured logging with `log/slog` (JSON or text) and per-request
  correlation IDs.
- `/healthz` and `/readyz` endpoints and graceful shutdown on `SIGINT`/`SIGTERM`.
- CI (formatting, vet, golangci-lint, race tests, build) and security checks
  (workflow audit, govulncheck), with Dependabot.
