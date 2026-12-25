# Releasing

Images are published only by the `Release` workflow
(`.github/workflows/release.yml`). It never publishes code that has not
passed `CI` and `Security checks` on the exact commit, and it never writes a
tag before the image behind it has been verified.

## Versions

Versions follow [Semantic Versioning](https://semver.org/) with a `v` prefix:
`v1.2.0` for a release, `v1.3.0-rc.1` for a release candidate. Build
metadata (`+…`) is not allowed: Docker tags cannot carry it. A release must
be a commit of `main`.

Before releasing, move the `[Unreleased]` section of `CHANGELOG.md` under the
new version and merge that to `main`.

## Release from the GitHub web interface

1. **Actions → Release → Run workflow**, branch `main`.
2. Channel `release`, version `v1.2.0` (or `v1.3.0-rc.1`).
3. Run.

The workflow pins the current head of `main`, waits for its checks, builds
and verifies the image, and only then creates the tag on that commit. If any
step fails, no tag exists and nothing is published: fix and run again. If the
tag already exists, the run rebuilds that tag's commit instead.

Do not use **Releases → Draft a new release** to create a tag. It would
publish a GitHub Release before any image exists, which is the reverse of
this process. The GitHub Release is created by the workflow, last.

## Release from the command line

```bash
git tag -s v1.2.0 -m "ctrld-ai v1.2.0"
```

```bash
git push origin v1.2.0
```

Pushing the tag starts the same pipeline. A signed tag is recommended; tags
created from the web interface are created by the workflow and are not
signed.

## What a release does

| Step | Job |
|------|-----|
| Resolve the source commit; refuse a tag that is not on `main` or that moved. | build |
| Wait for `ci-success` and `security-success` on that commit. | build |
| Build `linux/amd64` and `linux/arm64` once, with SBOM and provenance, and push the candidate by digest (no tag). | build |
| Smoke-test each platform (version, notices, offline read-only start) and scan it with the shared Grype action. Critical or fixable High findings block according to the shared policy. | build |
| Create or verify the tag (manual runs), publish `X.Y.Z` from the candidate digest, then create the GitHub Release (marked pre-release for `-rc` versions). | release |
| Point `X.Y`, `X` and `latest` at the newest stable versions. | promote |

Every push to `main` runs the same build, smoke test and scan, then publishes
`sha-<commit>` and moves `edge`, and prunes `sha-*` builds beyond the last 20.

## Guarantees

- One version, one content: a published `X.Y.Z` is never overwritten. A
  re-run, or a second run for the same version, keeps the image already
  published under it and only completes what is missing (another registry,
  the aliases, the GitHub Release).
- Aliases follow version order, not completion order: releasing `v1.1.4`
  after `v1.2.0` does not move `latest` back.
- A release candidate gets only its own tag.
- Pull requests never publish and never see a registry credential.
- The publication scripts always come from `main`, also when rebuilding an
  old tag; the image is built from the tagged commit.

## Re-running and repairing

- A failed run can be re-run as is.
- Aliases are reconciled every night, and on demand with channel
  `reconcile`, which builds nothing.
- To withdraw a broken release, publish a fixed patch version. Moving `latest`
  back by hand is overwritten by the next reconciliation, by design.

## Docker Hub (optional)

GHCR is always published. To mirror to Docker Hub, add repository secrets
`DOCKERHUB_USERNAME`, `DOCKERHUB_TOKEN` (an access token with read, write and
delete) and optionally `DOCKERHUB_REPOSITORY_NAME` (default
`<username>/ctrld-ai`). Every tag is then copied by digest to both registries,
and a run fails if they differ. Without the secrets, Docker Hub is skipped.

Docker Hub image visibility is independent of repository visibility. The
public mirror is the default in the installation examples. Maintain its
overview using the README and publish the versioned tag before switching
the repository to public.

## Repository settings

These cannot be checked from the workflows and must be set once:

- Branch protection on `main` requiring `ci-success` and `security-success`.
- **Settings → Actions → General → Workflow permissions**: the workflow
  declares its own permissions; read-only default is fine.
- Link the GHCR package to this repository and make it public separately
  when public registry access is intended.
- When opening the repository, enable private vulnerability reporting
  (see [security policy](../SECURITY.md)) and protect `main` using the required
  checks above.

## Visibility and image signing

Repository and registry visibility are independent. Changing repository
visibility can expose historical commits, workflow logs and artifacts;
review those for credentials and account data before any public transition.

Images currently include SBOM and provenance, but not Sigstore signatures.
Keyless signing would expose the repository identity in a public transparency
log; see the [roadmap](roadmap.md).
