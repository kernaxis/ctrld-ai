# ctrld-ai

An independent, open-source [Model Context Protocol](https://modelcontextprotocol.io/)
server for [Control D](https://controld.com/). It lets MCP clients inspect and
manage a Control D account: profiles, filters, custom rules, endpoints and DNS
analytics.

ctrld-ai is not affiliated with Control D.

> **Status: early development.** Read-only tools cover the account, profiles,
> filters, services, custom rules, endpoints, the service catalog, DNS
> analytics, and policy diagnostics ("why is this domain blocked?"). Write
> tools come next. See the [roadmap](docs/roadmap.md).

## Design goals

- Read-only by default. Writes need a separate Control D WRITE token, and
  destructive operations a second explicit opt-in.
- Separate clients for the Management API and the Analytics API, so an
  Analytics problem never degrades Management features.
- Stateless Streamable HTTP transport with a static bearer token for inbound
  clients.
- Secrets never reach logs or error messages.
- Single static binary and a multi-arch container image.

## Build and run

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
| `CONTROLD_API_TOKEN_READ` | — | Required. Read-only Control D API token. |
| `MCP_AUTH_TOKEN` | — | Required. Bearer token MCP clients must send (32+ characters). |
| `CONTROLD_API_TOKEN_WRITE` | — | Enables write tools when set. |
| `MCP_HOST` / `MCP_PORT` | `0.0.0.0` / `8080` | Listen address. |
| `MCP_TRUSTED_PROXIES` | — | Reverse proxies whose `X-Forwarded-For` is believed in logs. |
| `LOG_LEVEL` / `LOG_FORMAT` | `info` / `json` | Logging. |

The complete reference, with validation rules, is in
[docs/configuration.md](docs/configuration.md).

## Documentation

- [Tools](docs/tools.md)
- [Configuration](docs/configuration.md)
- [Security](docs/security.md)
- [Decisions](docs/decisions.md)
- [Development](docs/development.md)
- [Roadmap](docs/roadmap.md)
- [Control D API notes](docs/controld-api/README.md): documented and observed behavior of the Control D APIs.

## License

[Apache License 2.0](LICENSE)
