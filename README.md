# ctrld-ai

An independent, open-source [Model Context Protocol](https://modelcontextprotocol.io/)
server for [Control D](https://controld.com/). It lets MCP clients inspect and
manage a Control D account: profiles, filters, custom rules, endpoints and DNS
analytics.

ctrld-ai is not affiliated with Control D.

> **Status: early development.** Read-only tools cover the account, profiles,
> filters, services, custom rules, endpoints, the service catalog, DNS
> analytics, and policy diagnostics ("why is this domain blocked?"). Write
> tools (rules, folders, filters, services, default rule, options, profiles,
> endpoints) and confirmed deletions are implemented. Selected upstream write
> contracts have been observed in a sandbox; full end-to-end live validation
> remains incomplete. See the [roadmap](docs/roadmap.md).

## Design goals

- Read-only by default. Writes need a separate Control D WRITE token, and
  destructive operations a second explicit opt-in.
- Separate clients for the Management API and the Analytics API, so an
  Analytics problem never degrades Management features.
- Stateless Streamable HTTP transport with a static bearer token for inbound
  clients.
- Secrets never reach logs or error messages.
- Single static binary and a multi-arch container image.

## Run with Docker

Images for `linux/amd64` and `linux/arm64` are published on GHCR:
`ghcr.io/kernaxis/ctrld-ai`. Tags: `latest` and `X.Y.Z`, `X.Y`, `X` for
releases, `X.Y.Z-rc.N` for release candidates, `edge` for the main branch.
For a private GHCR package, authenticate with `docker login ghcr.io` using
a token with `read:packages`.

```bash
docker run -d --name ctrld-ai -p 127.0.0.1:8080:8080 \
  --read-only --cap-drop ALL --security-opt no-new-privileges \
  -e MCP_AUTH_TOKEN="$(openssl rand -hex 32)" \
  -e CONTROLD_API_TOKEN_READ="<read-only Control D API token>" \
  ghcr.io/kernaxis/ctrld-ai:latest
```

### Docker Compose

Minimal `compose.yaml`, with the tokens in a `.env` file next to it
(`MCP_AUTH_TOKEN=...` and `CONTROLD_API_TOKEN_READ=...`, one per line):

```yaml
services:
  ctrld-ai:
    image: ghcr.io/kernaxis/ctrld-ai:latest
    restart: unless-stopped
    ports:
      - "127.0.0.1:8080:8080"
    environment:
      MCP_AUTH_TOKEN: ${MCP_AUTH_TOKEN:?set MCP_AUTH_TOKEN in .env}
      CONTROLD_API_TOKEN_READ: ${CONTROLD_API_TOKEN_READ:?set CONTROLD_API_TOKEN_READ in .env}
      # Enables the write tools:
      # CONTROLD_API_TOKEN_WRITE: ${CONTROLD_API_TOKEN_WRITE}
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
```

```bash
docker compose up -d
```

Tokens passed as environment variables are visible to anyone who can run
`docker inspect`. [deploy/compose.yaml](deploy/compose.yaml) reads them from
secret files instead and adds resource limits; reverse proxy, TLS and
upgrades are covered in [deployment](docs/deployment.md).

## Build from source

Requires Go 1.26.

```bash
make build
```

```bash
export MCP_AUTH_TOKEN="$(openssl rand -hex 32)"
export CONTROLD_API_TOKEN_READ="<read-only Control D API token>"
./ctrld-ai
```

The server listens on `0.0.0.0:8080` and serves MCP at `/mcp`. Check it with:

```bash
curl -s localhost:8080/readyz
```

Point your MCP client at `http://<host>:8080/mcp` with the header
`Authorization: Bearer <MCP_AUTH_TOKEN>`, then call `get_server_info` or
`list_profiles`. The tools are described in [docs/tools.md](docs/tools.md).

## Essential settings

| Variable | Default | Purpose |
|----------|---------|---------|
| `CONTROLD_API_TOKEN_READ` | — | Required. Read-only Control D API token (or `CONTROLD_API_TOKEN_READ_FILE`). |
| `MCP_AUTH_TOKEN` | — | Required. Bearer token MCP clients must send, 32+ characters (or `MCP_AUTH_TOKEN_FILE`). |
| `CONTROLD_API_TOKEN_WRITE` | — | Enables write tools when set (or `CONTROLD_API_TOKEN_WRITE_FILE`). |
| `CONTROLD_ENABLE_DESTRUCTIVE` | `false` | Also enables deletions, with user confirmation on supported clients or a two-step token fallback. |
| `MCP_HOST` / `MCP_PORT` | `0.0.0.0` / `8080` | Listen address. |
| `MCP_TRUSTED_PROXIES` | — | Reverse proxies whose `X-Forwarded-For` is believed in logs. |
| `LOG_LEVEL` / `LOG_FORMAT` | `info` / `json` | Logging. |

The complete reference, with validation rules, is in
[docs/configuration.md](docs/configuration.md).

## Documentation

- [Tools](docs/tools.md)
- [Configuration](docs/configuration.md)
- [Deployment](docs/deployment.md)
- [Security](docs/security.md)
- [Decisions](docs/decisions.md)
- [Development](docs/development.md)
- [Releasing](docs/releasing.md)
- [Roadmap](docs/roadmap.md)
- [Control D API notes](docs/controld-api/README.md): documented and observed behavior of the Control D APIs.

## License

[Apache License 2.0](LICENSE)
