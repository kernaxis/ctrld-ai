# Deployment

ctrld-ai keeps nothing on disk and needs no database. The MCP transport is
stateless, but replicas have independent catalog caches and confirmation
keys. For destructive tools, route both confirmation rounds to the same
replica, or use one replica; a restart requires a new preview.

## Image

[Docker Hub](https://hub.docker.com/r/kernaxis/ctrld-ai) (`kernaxis/ctrld-ai`) and
GHCR (`ghcr.io/kernaxis/ctrld-ai`), for `linux/amd64` and `linux/arm64`.

| Tag | Moves? | Content |
|-----|--------|---------|
| `X.Y.Z` | never | A release. |
| `X.Y`, `X` | on each release | The newest `X.Y.*`, the newest `X.*.*`. |
| `latest` | on each release | The newest stable release. Never a release candidate or `edge`. |
| `X.Y.Z-rc.N` | never | A release candidate. Gets no other tag. |
| `edge` | on each commit to main | The newest main build. For testing. |
| `sha-<commit>` | never | The main build of one commit; the last 20 are kept. |

Pin `X.Y.Z` (or a digest) in production and upgrade deliberately. The image
runs as uid `65532`, exposes port `8080`, and its `HEALTHCHECK` runs
`ctrld-ai -healthcheck`.

The example uses Docker Hub, which permits public pulls. GHCR package
visibility is independent of the GitHub repository. If the GHCR package
is private, log in with a GitHub token that has the `read:packages` scope.

```bash
echo "$GHCR_TOKEN" | docker login ghcr.io -u <github-user> --password-stdin
```

When the Docker Hub mirror is configured, the same tags carry the same
digests there.

## Hardening

The process needs no capability, no writable filesystem and no privilege
escalation:

```bash
docker run --read-only --cap-drop ALL --security-opt no-new-privileges ...
```

The Compose example sets these, plus memory and PID limits. Egress is HTTPS
to `api.controld.com`, the account's analytics host
(`<region>.analytics.controld.com`) and, unless DNS verdicts are disabled,
`dns.controld.com`.

## Secrets

Prefer files to environment variables: `MCP_AUTH_TOKEN_FILE`,
`CONTROLD_API_TOKEN_READ_FILE`, `CONTROLD_API_TOKEN_WRITE_FILE` (see
[configuration](configuration.md#secrets-from-files)). A secret passed as a
variable is visible to anyone who can run `docker inspect`.

Keep secret files outside Git (the example `secrets/` directory is ignored).
With Compose outside Swarm, secret files are bind-mounted with their host
owner and mode, which `uid`, `gid` and `mode` in the Compose file do not
change. Make them readable by uid `65532`:

```bash
sudo chown 65532:65532 secrets/* && sudo chmod 0400 secrets/*
```

On Kubernetes, mount a Secret as a volume and set `fsGroup: 65532` (or
`defaultMode` readable by the pod user).

## Compose

[deploy/compose.yaml](../deploy/compose.yaml) pins the intended first release
(`kernaxis/ctrld-ai:0.1.0`) on `127.0.0.1:8080` with file-based secrets. Use
`CTRLD_AI_IMAGE=kernaxis/ctrld-ai:edge` for evaluation before that tag is
published, or set `CTRLD_AI_IMAGE` to another versioned registry reference:

```bash
cd deploy
mkdir -p secrets
openssl rand -hex 32 > secrets/mcp_auth_token
printf '%s\n' '<read-only Control D API token>' > secrets/controld_read_token
sudo chown 65532:65532 secrets/* && sudo chmod 0400 secrets/*
docker compose up -d
```

## Reverse proxy and TLS

ctrld-ai serves plain HTTP. Anything beyond localhost needs TLS, so put a
reverse proxy in front (Caddy, Traefik, nginx) and keep the listener on
loopback or a private network.

- Forward the MCP path (`/mcp` by default) as is. Responses are plain JSON;
  no WebSocket or SSE configuration is needed.
- Pass the `Authorization` header through, or set `MCP_AUTH_MODE=none` only
  if the proxy authenticates clients itself.
- List the proxy in `MCP_TRUSTED_PROXIES` so logs show the real client
  address. It does not affect access control.
- Do not expose `/healthz` and `/readyz` publicly if you do not need to; they
  reveal nothing but are unauthenticated.

Minimal Caddyfile:

```
mcp.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

## Health and shutdown

`/healthz` and `/readyz` answer on the same port. On `SIGTERM` the server
stops accepting connections and drains in-flight requests for up to 15
seconds; give the container at least that as a stop timeout (the Docker
default of 10 seconds cuts it short: `stop_grace_period: 20s` in Compose).
See [configuration](configuration.md#health-endpoints).

## Upgrades

Read the [changelog](../CHANGELOG.md), change the pinned tag, pull and
recreate:

```bash
docker compose pull && docker compose up -d
```

Configuration problems stop the new container at start with exit status `2`
and the full list of problems on stderr, so a bad upgrade fails fast. To roll
back, pin the previous `X.Y.Z` again.

## Checking an image

The release pipeline attaches an SBOM and provenance to each image; see
[security](security.md#container-image) for how to read them and what they
do and do not prove.
