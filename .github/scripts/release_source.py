#!/usr/bin/env python3
"""Pin publication sources and create validated release tags after the build."""

import json
import os
from pathlib import Path
import re
import subprocess
import sys
import urllib.error
import urllib.request


# vMAJOR.MINOR.PATCH with an optional SemVer prerelease; no build metadata,
# which Docker tags cannot carry.
IDENTIFIER = r"(?:0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)"
RELEASE_TAG = re.compile(
    rf"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-{IDENTIFIER}(?:\.{IDENTIFIER})*)?\Z")


def git(*args):
    return subprocess.check_output(["git", *args], text=True).strip()


def resolve_source():
    event, ref = os.environ["GITHUB_EVENT_NAME"], os.environ["GITHUB_REF"]
    if event == "workflow_dispatch" and ref != "refs/heads/main":
        raise ValueError("Run publication workflows from main")
    source = os.environ["GITHUB_SHA"]
    if not re.fullmatch(r"[0-9a-f]{40}", source):
        raise ValueError("Expected a full source commit SHA")
    source = git("rev-parse", "--verify", f"{source}^{{commit}}")
    create_tag = False
    if os.environ["CHANNEL"] == "release":
        tag = os.environ["RELEASE_TAG"]
        if not RELEASE_TAG.fullmatch(tag):
            raise ValueError("Expected a release version such as v1.3.0 or v1.4.0-rc.1")
        exists = subprocess.run(["git", "show-ref", "--verify", "--quiet", f"refs/tags/{tag}"], check=False)
        if exists.returncode == 0:
            tagged = git("rev-parse", "--verify", f"refs/tags/{tag}^{{commit}}")
            if event == "push" and tagged != source:
                raise ValueError("Release tag moved since the triggering event")
            source = tagged
        elif exists.returncode == 1 and event == "workflow_dispatch":
            create_tag = True
        else:
            raise ValueError("The release tag cannot be resolved")
        subprocess.run(["git", "merge-base", "--is-ancestor", source, "refs/remotes/origin/main"], check=True)
    return source, create_tag


def api(method, path, data=None, missing_ok=False):
    base = os.environ.get("GITHUB_API_URL", "https://api.github.com")
    url = f"{base}/repos/{os.environ['GITHUB_REPOSITORY']}/{path}"
    headers = {"Authorization": f"Bearer {os.environ['GH_TOKEN']}", "Accept": "application/vnd.github+json"}
    body = None if data is None else json.dumps(data).encode()
    if body is not None:
        headers["Content-Type"] = "application/json"
    request = urllib.request.Request(url, data=body, headers=headers, method=method)
    try:
        with urllib.request.urlopen(request, timeout=30) as response:
            return json.load(response)
    except urllib.error.HTTPError as error:
        if missing_ok and error.code == 404:
            return None
        raise


def ensure_remote_tag():
    tag, source = os.environ["RELEASE_TAG"], os.environ["SOURCE_SHA"]
    if not RELEASE_TAG.fullmatch(tag) or not re.fullmatch(r"[0-9a-f]{40}", source):
        raise ValueError("Invalid release identity")
    path = f"git/ref/tags/{tag}"
    reference = api("GET", path, missing_ok=True)
    if reference is None:
        if not (os.environ["CREATE_RELEASE_TAG"] == "true"
                and os.environ["GITHUB_EVENT_NAME"] == "workflow_dispatch"
                and os.environ["GITHUB_REF"] == "refs/heads/main"):
            raise ValueError("An existing release tag was deleted; refusing to recreate it")
        try:
            api("POST", "git/refs", {"ref": f"refs/tags/{tag}", "sha": source})
        except urllib.error.HTTPError as error:
            if error.code != 422:
                raise
            # A concurrent run may have created the same tag. Verify its target.
        reference = api("GET", path)
    target = reference["object"]
    while target["type"] == "tag":
        target = api("GET", f"git/tags/{target['sha']}")["object"]
    if target["type"] != "commit" or target["sha"] != source:
        raise ValueError("The release tag no longer points to the validated commit")


if __name__ == "__main__":
    if sys.argv[1] == "resolve":
        source, create = resolve_source()
        with Path(os.environ["GITHUB_ENV"]).open("a", encoding="utf-8") as output:
            output.write(f"SOURCE_SHA={source}\nCREATE_RELEASE_TAG={str(create).lower()}\n")
    elif sys.argv[1] == "ensure-tag":
        ensure_remote_tag()
    else:
        raise ValueError("Expected resolve or ensure-tag")
