#!/usr/bin/env bash
set -euo pipefail

channel=${CHANNEL:-edge}
revision=$(git rev-parse HEAD)
if [[ "$channel" == edge ]]; then
  matches=()
  while IFS= read -r tag; do
    if [[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
      matches+=(--match "$tag")
    fi
  done < <(git tag --merged HEAD)
  if (( ${#matches[@]} > 0 )) && \
    description=$(git describe --tags --long --abbrev=7 "${matches[@]}" HEAD); then
    version=${description#v}
  else
    version="0.0.0-$(git rev-list --count HEAD)-g${revision:0:7}"
  fi
elif [[ "$channel" == release ]]; then
  # release_source.py validates SemVer strictly; this guards the shape.
  release_tag=${RELEASE_TAG:-}
  if [[ ! "$release_tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
    echo 'Release builds require a release tag such as v1.2.0 or v1.3.0-rc.1.' >&2
    exit 1
  fi
  if [[ "$(git rev-parse "refs/tags/$release_tag^{commit}")" != "$revision" ]]; then
    echo 'The release tag must identify the checked-out commit.' >&2
    exit 1
  fi
  version=${release_tag#v}
else
  echo "Unsupported channel: $channel" >&2
  exit 1
fi

prerelease=false
[[ "$version" == *-* && "$channel" == release ]] && prerelease=true

# The commit date, not the wall clock, keeps rebuilds of one revision identical.
printf 'VERSION=%s\nREVISION=%s\nSHA_TAG=sha-%s\nPRERELEASE=%s\nBUILD_DATE=%s\n' \
  "$version" "$revision" "$revision" "$prerelease" \
  "$(TZ=UTC git show -s --format=%cd --date=format-local:'%Y-%m-%dT%H:%M:%SZ' HEAD)" >> "${GITHUB_ENV:?}"
