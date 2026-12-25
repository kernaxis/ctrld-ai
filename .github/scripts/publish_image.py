#!/usr/bin/env python3
"""Publish verified image manifests and reconcile moving Docker tags."""

import json
import os
import re
import subprocess
import sys


# Only stable versions get moving aliases; a prerelease keeps its own tag.
VERSION = re.compile(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\Z")
PLATFORMS = {("linux", "amd64"), ("linux", "arm64")}


def run(*args, check=True):
    return subprocess.run(args, capture_output=True, check=check)


def images():
    return [os.environ["GHCR_IMAGE"]] + ([os.environ["DOCKERHUB_IMAGE"]] if os.environ.get("DOCKERHUB_IMAGE") else [])


def manifest(ref, missing_ok=False):
    result = run("docker", "buildx", "imagetools", "inspect", ref, check=False)
    if result.returncode:
        error = result.stderr.decode(errors="replace").lower()
        if missing_ok and any(message in error for message in ("not found", "manifest unknown", "404")):
            return None
        raise RuntimeError(f"Cannot inspect {ref}: {error}")
    match = re.search(rb"^Digest:\s+sha256:([0-9a-f]{64})\s*$", result.stdout, re.MULTILINE)
    if not match:
        raise RuntimeError(f"Cannot parse registry digest for {ref}")
    raw = run("docker", "buildx", "imagetools", "inspect", ref, "--raw").stdout
    return match.group(1).decode(), json.loads(raw)


def require_platforms(record):
    entries = record[1].get("manifests", [])
    platforms = {(m.get("platform", {}).get("os"), m.get("platform", {}).get("architecture"))
                 for m in entries if m.get("platform", {}).get("os") != "unknown"}
    if platforms != PLATFORMS:
        raise RuntimeError(f"Unexpected image platforms: {platforms}")


def platform_digests(record):
    require_platforms(record)
    entries = record[1]["manifests"]
    result = {}
    for entry in entries:
        platform = entry.get("platform", {})
        key = (platform.get("os"), platform.get("architecture"))
        if key in PLATFORMS:
            digest = entry.get("digest", "")
            if key in result or not re.fullmatch(r"sha256:[0-9a-f]{64}", digest):
                raise RuntimeError(f"Invalid or duplicate platform manifest: {key}")
            result[key] = digest
    return result


def content_key(record):
    return tuple(sorted(platform_digests(record).items()))


def candidate_platforms():
    image = os.environ["GHCR_IMAGE"]
    digest = os.environ["CANDIDATE_DIGEST"]
    record = manifest(f"{image}@{digest}")
    if f"sha256:{record[0]}" != digest:
        raise RuntimeError("Build output digest differs from registry manifest")
    for platform, child_digest in sorted(platform_digests(record).items()):
        print(f"{platform[0]}/{platform[1]} {child_digest}")


def published_platforms():
    """Resolve each existing moving tag to its immutable platform manifests."""
    image = os.environ["GHCR_IMAGE"]
    for tag in ("latest", "edge"):
        record = manifest(f"{image}:{tag}", missing_ok=True)
        if record is None:
            print(f"{image}:{tag} is not published yet; skipping.", file=sys.stderr)
            continue
        for (os_name, architecture), digest in sorted(platform_digests(record).items()):
            print(f"{tag} {os_name}/{architecture} {image}@{digest}")


def verify_identity(image, digest):
    expected = {"org.opencontainers.image.version": os.environ["VERSION"],
                "org.opencontainers.image.revision": os.environ["REVISION"]}
    record = manifest(f"{image}@sha256:{digest}")
    for (os_name, architecture), child_digest in sorted(platform_digests(record).items()):
        platform = f"{os_name}/{architecture}"
        ref = f"{image}@{child_digest}"
        run("docker", "pull", "--platform", platform, ref)
        labels = json.loads(run("docker", "image", "inspect", ref,
                                 "--format", "{{json .Config.Labels}}").stdout)
        if any(labels.get(key) != value for key, value in expected.items()):
            raise RuntimeError(f"Immutable image identity mismatch: {ref} ({platform})")


def same_manifest(refs, missing_ok=False):
    records = [manifest(ref, missing_ok=missing_ok) for ref in refs]
    if any(record is None for record in records):
        return None
    if len({content_key(record) for record in records}) != 1:
        raise RuntimeError(f"Registry platform manifests differ: {refs}")
    return records[0][0]


def copy_digest(image, digest, tag, source_image=None):
    destination = f"{image}:{tag}"
    source = f"{source_image or image}@sha256:{digest}"
    expected = content_key(manifest(source))
    current = manifest(destination, missing_ok=True)
    if current and content_key(current) == expected:
        return
    run("docker", "buildx", "imagetools", "create", "--tag", destination, source)
    result = manifest(destination)
    if content_key(result) != expected:
        raise RuntimeError(f"Promotion changed platform manifests: {destination}")


def immutable():
    image_names = images()
    candidate = os.environ["CANDIDATE_DIGEST"]
    tag = os.environ["VERSION"] if os.environ["CHANNEL"] == "release" else os.environ["SHA_TAG"]
    existing = [(image, manifest(f"{image}:{tag}", missing_ok=True)) for image in image_names]
    present = [(image, record) for image, record in existing if record]
    if present:
        digest = present[0][1][0]
        require_platforms(present[0][1])
        if len({content_key(record) for _, record in present}) != 1:
            raise RuntimeError(f"Immutable tag differs between registries: {tag}")
        source = present[0][0]
        verify_identity(source, digest)
    else:
        # Buildx publishes the candidate only to GHCR. After validation, copy
        # that exact manifest into each enabled registry under its immutable tag.
        digest = same_manifest([f"{image_names[0]}@{candidate}"])
        if f"sha256:{digest}" != candidate:
            raise RuntimeError("Build output digest differs from registry manifest")
        source = image_names[0]
    for image in image_names:
        copy_digest(image, digest, tag, source)
    same_manifest([f"{image}:{tag}" for image in image_names])


def stable_versions():
    tags = run("git", "tag", "--list").stdout.decode().splitlines()
    return sorted(((tuple(map(int, match.groups())), tag[1:]) for tag in tags
                   if (match := VERSION.fullmatch(tag))), reverse=True)


def desired_aliases(available):
    aliases = {}
    for version, tag in available:
        aliases.setdefault("latest", tag)
        aliases.setdefault(str(version[0]), tag)
        aliases.setdefault(f"{version[0]}.{version[1]}", tag)
    return aliases


def reconcile_stable(image_names):
    available = []
    for version, tag in stable_versions():
        refs = [f"{image}:{tag}" for image in image_names]
        records = [manifest(ref, missing_ok=True) for ref in refs]
        if any(records) and not all(records):
            raise RuntimeError(f"Incomplete immutable publication: {tag}")
        if all(records):
            same_manifest(refs)
            available.append((version, tag, records))
    winners = desired_aliases((version, tag) for version, tag, _ in available)
    by_tag = {tag: (version, records) for version, tag, records in available}
    by_content = {content_key(records[0]): version for version, _, records in available}
    for alias, tag in winners.items():
        version, records = by_tag[tag]
        expected = content_key(records[0])
        current = [manifest(f"{image}:{alias}", missing_ok=True) for image in image_names]
        # A partial previous promotion is repaired. Never replace a known newer alias.
        if any(record and content_key(record) not in by_content and content_key(record) != expected for record in current):
            raise RuntimeError(f"Cannot identify existing alias content: {alias}")
        if any(record and by_content.get(content_key(record), (-1,)) > version for record in current):
            continue
        for image, record in zip(image_names, records):
            copy_digest(image, record[0], alias)
        same_manifest([f"{image}:{alias}" for image in image_names])


def reconcile_edge(image_names):
    # History order, rather than workflow completion order, determines edge.
    commits = run("git", "rev-list", "origin/main").stdout.decode().splitlines()
    for commit in commits:
        tag = f"sha-{commit}"
        refs = [f"{image}:{tag}" for image in image_names]
        records = [manifest(ref, missing_ok=True) for ref in refs]
        if any(records) and not all(records):
            raise RuntimeError(f"Incomplete edge publication: {tag}")
        if all(records):
            same_manifest(refs)
            for image, record in zip(image_names, records):
                copy_digest(image, record[0], "edge")
            same_manifest([f"{image}:edge" for image in image_names])
            return


def promote():
    image_names = images()
    reconcile_stable(image_names)
    reconcile_edge(image_names)


if __name__ == "__main__":
    {"immutable": immutable, "promote": promote, "candidate-platforms": candidate_platforms, "published-platforms": published_platforms}[sys.argv[1]]()
