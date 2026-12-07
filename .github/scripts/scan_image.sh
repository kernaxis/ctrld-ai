#!/usr/bin/env bash
# Scan an image already present in the local Docker engine with a pinned
# Trivy image. Fails on HIGH or CRITICAL vulnerabilities that have a fix;
# unfixed ones are reported by the scheduled scan instead of blocking.
set -euo pipefail

image=${1:?image reference in the local engine}
trivy=aquasec/trivy:0.77.0@sha256:6c905f47039ccead7e05e9c452b9a880e02d5a410d7eb6b70fa71fd9f7f54a36

docker run --rm \
  -v /var/run/docker.sock:/var/run/docker.sock:ro \
  -v "${TRIVY_CACHE_DIR:-$HOME/.cache/trivy}:/root/.cache/trivy" \
  "$trivy" image --image-src docker --scanners vuln \
  --severity HIGH,CRITICAL --ignore-unfixed --exit-code 1 --no-progress "$image"
