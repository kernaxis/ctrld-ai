#!/usr/bin/env python3
"""Retain 20 SHA builds; never delete versions carrying other tags."""

import json
import os
import re
import subprocess
import urllib.parse
import urllib.request

SHA_TAG = re.compile(r"sha-[0-9a-f]{40}\Z")
KEEP = 20


def request(url, token="", method="GET", data=None):
    headers = {"Accept": "application/vnd.github+json" if "api.github.com/" in url else "application/json"}
    if token:
        headers["Authorization"] = f"Bearer {token}"
    if data is not None:
        headers["Content-Type"] = "application/json"
        data = json.dumps(data).encode()
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    with urllib.request.urlopen(req, timeout=60) as response:
        body = response.read()
        return json.loads(body) if body else None


def old_sha_records(records, tags, date):
    builds = [r for r in records if any(SHA_TAG.fullmatch(t) for t in tags(r))]
    builds.sort(key=lambda r: (date(r), str(r.get("id", r.get("name", "")))), reverse=True)
    # Protect edge and stable aliases even when they share a digest with an old SHA.
    return [r for r in builds[KEEP:] if all(SHA_TAG.fullmatch(t) for t in tags(r))]


def gh_tags(version):
    return version["metadata"]["container"]["tags"]


def descendants(image, digest, cache):
    if digest not in cache:
        raw = subprocess.check_output(
            ["docker", "buildx", "imagetools", "inspect", f"{image}@{digest}", "--raw"],
            text=True, timeout=60,
        )
        cache[digest] = json.loads(raw)
    result = set()
    for child in cache[digest].get("manifests", []):
        child_digest = child["digest"]
        result.add(child_digest)
        result.update(descendants(image, child_digest, cache))
    return result


def gh_deletion_plan(versions, children):
    old = old_sha_records(versions, gh_tags, lambda v: v["created_at"])
    if not old:
        return []
    old_ids = {v["id"] for v in old}
    obsolete_children, protected = set(), set()
    for version in versions:
        if not gh_tags(version):
            continue
        digest = version["name"]
        refs = {digest} | children(digest)
        (obsolete_children if version["id"] in old_ids else protected).update(refs)
    # Only remove untagged children demonstrably exclusive to obsolete builds.
    children_to_delete = [v for v in versions if not gh_tags(v) and v["name"] in obsolete_children - protected]
    return old + children_to_delete


def prune_ghcr():
    owner, package = os.environ["REPO_OWNER"], os.environ["REPO_NAME"]
    token = os.environ["GH_TOKEN"]
    owner_kind = request(f"https://api.github.com/users/{owner}", token)["type"]
    owner_path = "orgs" if owner_kind == "Organization" else "users"
    base = f"https://api.github.com/{owner_path}/{owner}/packages/container/{urllib.parse.quote(package, safe='')}/versions"
    versions = []
    for page in range(1, 101):
        batch = request(f"{base}?per_page=100&page={page}", token)
        versions.extend(batch)
        if len(batch) < 100:
            break
    else:
        raise RuntimeError("Package listing incomplete; refusing cleanup")
    image = f"ghcr.io/{owner}/{package}"
    cache = {}
    # Finish all reads and reference checks before deleting anything.
    plan = gh_deletion_plan(versions, lambda digest: descendants(image, digest, cache))
    for version in plan:
        current = request(f"{base}/{version['id']}", token)
        if set(gh_tags(current)) != set(gh_tags(version)):
            raise RuntimeError("Package tags changed during cleanup; refusing deletion")
        print(f"GHCR: deleting obsolete build manifest {version['id']}")
        request(f"{base}/{version['id']}", token, method="DELETE")


def prune_dockerhub():
    image = os.environ.get("DOCKERHUB_IMAGE", "")
    if not image:
        return
    namespace, repository = image.split("/", 1)
    token = request("https://hub.docker.com/v2/auth/token", method="POST", data={
        "identifier": os.environ["DOCKERHUB_USERNAME"], "secret": os.environ["DOCKERHUB_TOKEN"],
    })["access_token"]
    base = f"https://hub.docker.com/v2/namespaces/{namespace}/repositories/{repository}/tags"
    records = []
    url = f"{base}?page_size=100"
    while url:
        parsed = urllib.parse.urlparse(url)
        expected = urllib.parse.urlparse(base)
        if (parsed.scheme, parsed.netloc, parsed.path.rstrip("/")) != (expected.scheme, expected.netloc, expected.path):
            raise RuntimeError("Unexpected Docker Hub pagination URL")
        page = request(url, token)
        records.extend(page["results"])
        url = page.get("next")
    old = old_sha_records(records, lambda r: [r["name"]], lambda r: r["tag_last_pushed"])
    for tag in old:
        print(f"Docker Hub: deleting obsolete tag {tag['name']}")
        # Docker Hub's tag-delete route uses the legacy repository path.
        request(f"https://hub.docker.com/v2/repositories/{namespace}/{repository}/tags/{tag['name']}/", token, method="DELETE")


if __name__ == "__main__":
    prune_ghcr()
    prune_dockerhub()
