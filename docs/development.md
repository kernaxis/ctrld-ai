# Development

## Requirements

- Go 1.26 (the exact toolchain is pinned in `go.mod`; with `GOTOOLCHAIN=auto`
  an older local Go downloads it).
- [golangci-lint](https://golangci-lint.run/) v2.15.0 or later, for `make lint`.
- [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck), for `make vuln`.
- A C toolchain for `make test`: the race detector needs cgo.

## Common tasks

| Command | Purpose |
|---------|---------|
| `make build` | Build `./ctrld-ai` with the version stamped from git. |
| `make test` | Run all tests with the race detector. |
| `make lint` | Run golangci-lint with `.golangci.yml`. |
| `make vuln` | Scan reachable dependencies for known vulnerabilities. |
| `make check` | Formatting, vet, lint, tests and build, as in CI. |
| `make image` | Build the container image for the local platform as `ctrld-ai:dev`. |

Live tests call the real Control D APIs with `GET` requests only and print
no account data:

```bash
CONTROLD_API_TOKEN_READ=<read-only token> go test -tags live ./internal/controld/live/
```

Live write tests change the real account. They need both tokens and an
explicit opt-in, create their own profile, folder, rules and endpoint named
`ctrld-ai-live-<random>`, never touch anything else, and delete what they
created, even after a failure. Each step checks that the state read back
matches the request:

```bash
CTRLD_AI_LIVE_WRITE=1 CONTROLD_API_TOKEN_READ=<read token> CONTROLD_API_TOKEN_WRITE=<write token> \
  go test -tags live_write -count=1 -v ./internal/controld/live/
```

## Layout

| Path | Contents |
|------|----------|
| `cmd/ctrld-ai` | Entry point: flags, configuration, signals. |
| `internal/config` | Environment parsing and validation; the redacting `Secret` type. |
| `internal/logging` | slog logger construction. |
| `internal/httpserver` | HTTP server, health probes, correlation IDs, client address resolution, access log, graceful shutdown. |
| `internal/auth` | Inbound authentication middleware and token verifiers. |
| `internal/mcpserver` | MCP server, tool registration, Streamable HTTP endpoint; end-to-end tests. |
| `internal/tools` | Tool logic, independent of MCP: projections, reference resolution, filtering, paging, catalog cache, source orchestration. |
| `internal/diagnostics` | Pure policy logic: observed custom-rule model, configuration walk, audit checks, profile comparison. |
| `internal/controld/upstream` | Shared upstream HTTP client: token-bound transports, rate limiting, retries, size limits, error kinds, health state. |
| `internal/controld/management` | Management API: `Reader` (READ token) and `Writer` (WRITE token). |
| `internal/controld/analytics` | Analytics API client and host discovery. |
| `internal/controld/dohverdict` | Unofficial DoH verdict client. |
| `internal/controld/live` | Tests against the real APIs: read-only (`-tags live`) and writes on resources they create (`-tags live_write`). |
| `docs/controld-api` | Observed behavior of the Control D APIs. |

## Continuous integration

- `CI` (`.github/workflows/ci.yml`): gofmt, `go vet`, golangci-lint,
  `go test -race`, build. The `ci-success` job aggregates results for branch
  protection.
- `Security checks` (`.github/workflows/security.yml`): workflow lint and
  audit, govulncheck, and the workflow script tests, selected by
  `.github/scripts/workflow_changes.py` and run in full nightly.
- On pull requests that change the image inputs, `CI` also builds the image
  for both architectures, smoke-tests it (`.github/scripts/smoke_image.sh`:
  version line, then an offline, read-only start until healthy) and scans the local image with the shared Grype action. The smoke test
  checks the bundled license files as well. No registry credential is involved.
- `Release` (`.github/workflows/release.yml`) publishes images; see
  [releasing](releasing.md). Its scripts in `.github/scripts/` have unit tests
  (`python3 -m unittest discover -s .github/scripts -p 'test_*.py'`), run by
  `Security checks` when they change and by every release before publishing.
- Dependabot updates Go modules, GitHub Actions and the Dockerfile base
  images on the 1st and 15th of each month, after a 7-day cooldown.

Every third-party action is pinned to a full commit SHA.
