#!/usr/bin/env python3
"""Wait for the CI and security summary checks on the exact publication SHA."""

import json
import os
import re
import subprocess
import sys
import time


REQUIRED = {"ci-success", "security-success"}
revision = os.environ["SOURCE_SHA"]
if not re.fullmatch(r"[0-9a-f]{40}", revision):
    raise ValueError("SOURCE_SHA must be a full Git commit SHA")

for attempt in range(60):
    response = subprocess.check_output([
        "gh", "api", f"repos/{os.environ['GITHUB_REPOSITORY']}/commits/{revision}/check-runs",
        "-f", "per_page=100", "-f", "filter=latest", "--method", "GET",
    ])
    checks = {item["name"]: item for item in json.loads(response)["check_runs"]
              if item["name"] in REQUIRED and item.get("app", {}).get("slug") == "github-actions"}
    failed = {name: item["conclusion"] for name, item in checks.items()
              if item["status"] == "completed" and item["conclusion"] != "success"}
    if failed:
        sys.exit(f"Required checks failed for {revision}: {failed}")
    if all(checks.get(name, {}).get("conclusion") == "success" for name in REQUIRED):
        print(f"CI and security checks passed for {revision}")
        break
    print(f"Waiting for checks on {revision}: {sorted(REQUIRED - checks.keys())}", flush=True)
    if attempt == 59:
        sys.exit("Timed out waiting for CI and security checks")
    time.sleep(20)
