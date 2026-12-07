#!/usr/bin/env bash
# Smoke-test one platform of an image: the version line, then a start with no
# network, a read-only root filesystem and no capabilities, until the image's
# own HEALTHCHECK reports healthy. The dummy Control D token cannot leave the
# container: without a network the startup check fails and the server starts
# anyway, which is the documented behavior for an unreachable Control D.
set -euo pipefail

image=${1:?image reference}
platform=${2:?platform}
expected=${3:?expected version line}

actual=$(docker run --rm --platform "$platform" "$image" -version)
if [[ "$actual" != "$expected" ]]; then
  echo "Unexpected $platform version: $actual (want $expected)" >&2
  exit 1
fi

name="smoke-${platform//\//-}-$$"
docker run -d --name "$name" --platform "$platform" --network none --read-only \
  --cap-drop ALL --security-opt no-new-privileges \
  --health-interval 2s --health-start-period 60s \
  -e MCP_AUTH_TOKEN=smoke-test-inbound-token-0123456789 \
  -e CONTROLD_API_TOKEN_READ=smoke-test-dummy-read-token \
  "$image" >/dev/null
trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT

for _ in $(seq 1 90); do
  status=$(docker inspect -f '{{.State.Health.Status}}' "$name")
  case "$status" in
    healthy) echo "$platform: $actual, healthy"; exit 0 ;;
    unhealthy) break ;;
  esac
  sleep 1
done
echo "$platform: container did not become healthy (status: $status)" >&2
docker logs "$name" >&2 || true
exit 1
