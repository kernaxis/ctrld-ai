#!/usr/bin/env python3
"""Report which expensive workflow checks a push or pull request needs."""

import json
import os
import subprocess


def changed_paths():
    with open(os.environ["GITHUB_EVENT_PATH"], encoding="utf-8") as event_file:
        event = json.load(event_file)
    if os.environ["GITHUB_EVENT_NAME"] == "pull_request":
        base = event["pull_request"]["base"]["sha"]
    else:
        base = event["before"]
    if set(base) == {"0"}:
        return subprocess.check_output(["git", "ls-files", "-z"]).decode().split("\0")
    return subprocess.check_output(["git", "diff", "--name-only", "-z", base, "HEAD"]).decode().split("\0")


def classify(paths):
    return {
        # Everything the Dockerfile copies, the Compose example, and the image itself.
        "image": any(
            (path.endswith(".go") and not path.endswith("_test.go"))
            or path in {"Dockerfile", ".dockerignore", "go.mod", "go.sum", "LICENSE"}
            or path.startswith("deploy/")
            or path in {"scripts/collect-licenses.sh", ".github/scripts/smoke_image.sh",
                        ".github/workflows/ci.yml", ".github/workflows/release.yml"}
            for path in paths
        ),
        "go": any(path.endswith(".go") or path in {"go.mod", "go.sum"} for path in paths),
        "workflows": any(path.startswith(".github/workflows/") for path in paths),
        "release_contract": any(
            path.startswith(".github/scripts/") or path in {"scripts/collect-licenses.sh", ".github/workflows/release.yml"}
            for path in paths
        ),
    }

if __name__ == "__main__":
    with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
        for name, enabled in classify(set(changed_paths()) - {""}).items():
            output.write(f"{name}={str(enabled).lower()}\n")
