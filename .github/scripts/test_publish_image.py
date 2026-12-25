import importlib.util
import hashlib
import json
from pathlib import Path
from unittest import TestCase
from unittest.mock import patch


ROOT = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("publish", ROOT / "publish_image.py")
publish = importlib.util.module_from_spec(spec)
spec.loader.exec_module(publish)


def record(digest, platforms=None):
    platforms = platforms or (("linux", "amd64"), ("linux", "arm64"))
    return digest, {"manifests": [{"platform": {"os": os, "architecture": arch},
                                   "digest": "sha256:" + hashlib.sha256(f"{digest}:{arch}".encode()).hexdigest()}
                                  for os, arch in platforms]}


class Registry:
    def __init__(self, tags):
        self.tags = dict(tags)
        self.writes = []
        self.fail_at = None

    def manifest(self, ref, missing_ok=False):
        result = self.tags.get(ref)
        if result is None and not missing_ok:
            raise RuntimeError(f"Missing {ref}")
        return record(result) if result else None

    def copy(self, image, digest, tag, source_image=None):
        ref = f"{image}:{tag}"
        if self.tags.get(ref) == digest:
            return
        if self.fail_at == ref:
            self.fail_at = None
            raise RuntimeError("Interrupted promotion")
        self.tags[ref] = digest
        self.writes.append((ref, digest))


class PublicationTests(TestCase):
    GHCR = "ghcr.io/owner/app"
    HUB = "owner/app"

    def promote(self, registry, versions, commits=(), images=None):
        images = images or [self.GHCR]
        with patch.object(publish, "images", return_value=images), \
                patch.object(publish, "stable_versions", return_value=versions), \
                patch.object(publish, "manifest", side_effect=registry.manifest), \
                patch.object(publish, "copy_digest", side_effect=registry.copy), \
                patch.object(publish, "run", return_value=type("Result", (), {
                    "stdout": "\n".join(commits).encode()
                })()):
            publish.promote()

    def test_stable_reverse_completion_and_older_retry(self):
        registry = Registry({f"{self.GHCR}:1.3.0": "new"})
        self.promote(registry, [((1, 3, 0), "1.3.0"), ((1, 2, 0), "1.2.0")])
        # The older immutable image becomes available only after newer promotion.
        registry.tags[f"{self.GHCR}:1.2.0"] = "old"
        self.promote(registry, [((1, 3, 0), "1.3.0"), ((1, 2, 0), "1.2.0")])
        before = list(registry.writes)
        # An older workflow completes last; reconciliation still chooses the newer version.
        self.promote(registry, [((1, 3, 0), "1.3.0"), ((1, 2, 0), "1.2.0")])
        self.assertEqual(registry.writes, before)
        self.assertEqual(registry.tags[f"{self.GHCR}:latest"], "new")
        self.assertEqual(registry.tags[f"{self.GHCR}:1"], "new")
        self.assertEqual(registry.tags[f"{self.GHCR}:1.3"], "new")
        self.assertEqual(registry.tags[f"{self.GHCR}:1.2"], "old")

    def test_newer_existing_alias_survives_older_retry(self):
        registry = Registry({f"{self.GHCR}:1.2.0": "old", f"{self.GHCR}:1.3.0": "new",
                             f"{self.GHCR}:latest": "new", f"{self.GHCR}:1": "new"})
        self.promote(registry, [((1, 3, 0), "1.3.0"), ((1, 2, 0), "1.2.0")])
        self.assertEqual(registry.tags[f"{self.GHCR}:latest"], "new")
        self.assertEqual(registry.tags[f"{self.GHCR}:1"], "new")

    def test_stable_and_edge_keep_separate_aliases(self):
        newer, older = "b" * 40, "a" * 40
        registry = Registry({f"{self.GHCR}:2.0.0": "stable",
                             f"{self.GHCR}:sha-{newer}": "edge-new",
                             f"{self.GHCR}:sha-{older}": "edge-old"})
        self.promote(registry, [((2, 0, 0), "2.0.0")], [newer, older])
        self.assertEqual(registry.tags[f"{self.GHCR}:latest"], "stable")
        self.assertEqual(registry.tags[f"{self.GHCR}:edge"], "edge-new")
        self.assertEqual(registry.tags[f"{self.GHCR}:sha-{older}"], "edge-old")

    def test_partial_edge_promotion_repairs_on_retry(self):
        images = [self.GHCR, self.HUB]
        commit = "c" * 40
        registry = Registry({f"{image}:sha-{commit}": "digest" for image in images})
        registry.fail_at = f"{self.HUB}:edge"
        with self.assertRaisesRegex(RuntimeError, "Interrupted"):
            self.promote(registry, [], [commit], images=images)
        self.promote(registry, [], [commit], images=images)
        self.assertEqual([registry.tags[f"{image}:edge"] for image in images], ["digest", "digest"])

    def test_older_edge_finishing_late_keeps_newer_edge(self):
        newer, older = "b" * 40, "a" * 40
        registry = Registry({f"{self.GHCR}:sha-{newer}": "new"})
        self.promote(registry, [], [newer, older])
        registry.tags[f"{self.GHCR}:sha-{older}"] = "old"
        self.promote(registry, [], [newer, older])
        self.assertEqual(registry.tags[f"{self.GHCR}:edge"], "new")

    def test_partial_stable_promotion_repairs_on_retry(self):
        images = [self.GHCR, self.HUB]
        registry = Registry({f"{image}:1.4.0": "digest" for image in images})
        registry.fail_at = f"{self.HUB}:latest"
        with self.assertRaisesRegex(RuntimeError, "Interrupted"):
            self.promote(registry, [((1, 4, 0), "1.4.0")], images=images)
        self.assertEqual(registry.tags[f"{self.GHCR}:latest"], "digest")
        self.assertNotIn(f"{self.HUB}:latest", registry.tags)
        self.promote(registry, [((1, 4, 0), "1.4.0")], images=images)
        for image in images:
            for tag in ("latest", "1", "1.4"):
                self.assertEqual(registry.tags[f"{image}:{tag}"], "digest")

    def test_ghcr_only_and_duplicate_rerun(self):
        registry = Registry({f"{self.GHCR}:1.0.0": "digest"})
        self.promote(registry, [((1, 0, 0), "1.0.0")])
        first_writes = list(registry.writes)
        self.promote(registry, [((1, 0, 0), "1.0.0")])
        self.assertEqual(registry.writes, first_writes)
        self.assertEqual(len(first_writes), 3)

    def test_cross_registry_digest_and_platform_validation(self):
        registry = Registry({f"{self.GHCR}:1.0.0": "one", f"{self.HUB}:1.0.0": "two"})
        with patch.object(publish, "manifest", side_effect=registry.manifest):
            with self.assertRaisesRegex(RuntimeError, "Registry platform manifests differ"):
                publish.same_manifest([f"{self.GHCR}:1.0.0", f"{self.HUB}:1.0.0"])
            registry.tags[f"{self.HUB}:1.0.0"] = "one"
            self.assertEqual(publish.same_manifest([f"{self.GHCR}:1.0.0", f"{self.HUB}:1.0.0"]), "one")
        with self.assertRaisesRegex(RuntimeError, "Unexpected image platforms"):
            publish.require_platforms(record("one", (("linux", "amd64"),)))

    def test_registry_can_rewrite_index_digest_without_changing_platform_images(self):
        source = record("source")
        rewritten = ("different-index", source[1])
        with patch.object(publish, "manifest", side_effect=[source, rewritten]):
            self.assertEqual(publish.same_manifest([f"{self.GHCR}:edge", f"{self.HUB}:edge"]), "source")
        refs = {f"{self.HUB}@sha256:source": source,
                f"{self.HUB}:edge": rewritten}
        with patch.object(publish, "manifest", side_effect=lambda ref, missing_ok=False: refs.get(ref)), \
                patch.object(publish, "run") as docker:
            publish.copy_digest(self.HUB, "source", "edge")
        docker.assert_not_called()

    def test_existing_digest_identity_checks_both_architectures(self):
        calls = []

        def docker(*args, **kwargs):
            calls.append(args)
            if args[1] == "image":
                labels = {"org.opencontainers.image.version": "1.0.0",
                          "org.opencontainers.image.revision": "a" * 40}
                return type("Result", (), {"stdout": json.dumps(labels).encode()})()
            return type("Result", (), {"stdout": b""})()

        with patch.dict(publish.os.environ, {"VERSION": "1.0.0", "REVISION": "a" * 40}, clear=True), \
                patch.object(publish, "run", side_effect=docker), \
                patch.object(publish, "manifest", return_value=record("digest")):
            publish.verify_identity(self.GHCR, "digest")
        self.assertEqual(len(calls), 4)
        self.assertEqual([args[3] for args in calls if args[1] == "pull"],
                         ["linux/amd64", "linux/arm64"])

        with patch.dict(publish.os.environ, {"VERSION": "2.0.0", "REVISION": "a" * 40}, clear=True), \
                patch.object(publish, "run", side_effect=docker), \
                patch.object(publish, "manifest", return_value=record("digest")):
            with self.assertRaisesRegex(RuntimeError, "identity mismatch"):
                publish.verify_identity(self.GHCR, "digest")

    def test_candidate_runtime_uses_distinct_platform_digests(self):
        index_digest = "c" * 64
        with patch.dict(publish.os.environ, {"GHCR_IMAGE": self.GHCR,
                                             "CANDIDATE_DIGEST": f"sha256:{index_digest}"}, clear=True), \
                patch.object(publish, "manifest", return_value=record(index_digest)), \
                patch("builtins.print") as output:
            publish.candidate_platforms()
        self.assertEqual([call.args[0] for call in output.call_args_list],
                         ["linux/amd64 sha256:" + hashlib.sha256(f"{index_digest}:amd64".encode()).hexdigest(),
                          "linux/arm64 sha256:" + hashlib.sha256(f"{index_digest}:arm64".encode()).hexdigest()])

    def test_published_platforms_skip_missing_latest_and_pin_edge(self):
        registry = Registry({f"{self.GHCR}:edge": "edge"})
        with patch.dict(publish.os.environ, {"GHCR_IMAGE": self.GHCR}, clear=True), \
                patch.object(publish, "manifest", side_effect=registry.manifest), \
                patch("builtins.print") as output:
            publish.published_platforms()
        rows = [call.args[0] for call in output.call_args_list if not call.kwargs]
        self.assertEqual(rows, [
            f"edge linux/{arch} {self.GHCR}@sha256:" + hashlib.sha256(f"edge:{arch}".encode()).hexdigest()
            for arch in ("amd64", "arm64")
        ])

    def test_published_platforms_fail_on_registry_error(self):
        with patch.dict(publish.os.environ, {"GHCR_IMAGE": self.GHCR}, clear=True), \
                patch.object(publish, "manifest", side_effect=RuntimeError("registry unavailable")):
            with self.assertRaisesRegex(RuntimeError, "registry unavailable"):
                publish.published_platforms()

    def test_immutable_ghcr_only_and_duplicate_event(self):
        digest = "a" * 64
        registry = Registry({f"{self.GHCR}@sha256:{digest}": digest})
        env = {"GHCR_IMAGE": self.GHCR, "CHANNEL": "release", "VERSION": "1.0.0",
               "CANDIDATE_DIGEST": f"sha256:{digest}"}
        with patch.dict(publish.os.environ, env, clear=True), \
                patch.object(publish, "manifest", side_effect=registry.manifest), \
                patch.object(publish, "copy_digest", side_effect=registry.copy), \
                patch.object(publish, "verify_identity"):
            publish.immutable()
            publish.immutable()
        self.assertEqual(registry.tags[f"{self.GHCR}:1.0.0"], digest)
        self.assertEqual(registry.writes, [(f"{self.GHCR}:1.0.0", digest)])

    def test_immutable_publication_matches_both_registries(self):
        images = [self.GHCR, self.HUB]
        digest = "a" * 64
        registry = Registry({f"{self.GHCR}@sha256:{digest}": digest})
        env = {"GHCR_IMAGE": self.GHCR, "DOCKERHUB_IMAGE": self.HUB,
               "CHANNEL": "release", "VERSION": "1.0.0", "CANDIDATE_DIGEST": f"sha256:{digest}"}
        with patch.dict(publish.os.environ, env, clear=True), \
                patch.object(publish, "manifest", side_effect=registry.manifest), \
                patch.object(publish, "copy_digest", side_effect=registry.copy), \
                patch.object(publish, "verify_identity"):
            publish.immutable()
        self.assertEqual([registry.tags[f"{image}:1.0.0"] for image in images], [digest, digest])

    def test_existing_immutable_digest_is_authoritative_on_rerun(self):
        candidate, original = "b" * 64, "a" * 64
        registry = Registry({f"{self.GHCR}@sha256:{candidate}": candidate,
                             f"{self.GHCR}:1.0.0": original})
        env = {"GHCR_IMAGE": self.GHCR, "CHANNEL": "release", "VERSION": "1.0.0",
               "CANDIDATE_DIGEST": f"sha256:{candidate}"}
        with patch.dict(publish.os.environ, env, clear=True), \
                patch.object(publish, "manifest", side_effect=registry.manifest), \
                patch.object(publish, "copy_digest", side_effect=registry.copy), \
                patch.object(publish, "verify_identity"):
            publish.immutable()
        self.assertEqual(registry.tags[f"{self.GHCR}:1.0.0"], original)

    def test_partial_immutable_publication_retries_from_existing_digest(self):
        images = [self.GHCR, self.HUB]
        candidate, original = "b" * 64, "a" * 64
        tags = {f"{self.GHCR}@sha256:{candidate}": candidate}
        tags[f"{self.GHCR}:1.0.0"] = original
        registry = Registry(tags)
        env = {"GHCR_IMAGE": self.GHCR, "DOCKERHUB_IMAGE": self.HUB,
               "CHANNEL": "release", "VERSION": "1.0.0", "CANDIDATE_DIGEST": f"sha256:{candidate}"}
        with patch.dict(publish.os.environ, env, clear=True), \
                patch.object(publish, "manifest", side_effect=registry.manifest), \
                patch.object(publish, "copy_digest", side_effect=registry.copy), \
                patch.object(publish, "verify_identity"):
            publish.immutable()
        self.assertEqual([registry.tags[f"{image}:1.0.0"] for image in images],
                         [original, original])

    def test_incomplete_immutable_publication_blocks_promotion(self):
        registry = Registry({f"{self.GHCR}:1.0.0": "digest"})
        with self.assertRaisesRegex(RuntimeError, "Incomplete immutable publication"):
            self.promote(registry, [((1, 0, 0), "1.0.0")], images=[self.GHCR, self.HUB])
        self.assertFalse(registry.writes)

    def test_prerelease_publishes_only_its_own_tag(self):
        digest = "c" * 64
        registry = Registry({f"{self.GHCR}@sha256:{digest}": digest,
                             f"{self.GHCR}:1.0.0": "stable", f"{self.GHCR}:latest": "stable"})
        env = {"GHCR_IMAGE": self.GHCR, "CHANNEL": "release", "VERSION": "1.1.0-rc.1",
               "CANDIDATE_DIGEST": f"sha256:{digest}"}
        with patch.dict(publish.os.environ, env, clear=True), \
                patch.object(publish, "manifest", side_effect=registry.manifest), \
                patch.object(publish, "copy_digest", side_effect=registry.copy), \
                patch.object(publish, "verify_identity"):
            publish.immutable()
        self.assertEqual(registry.writes, [(f"{self.GHCR}:1.1.0-rc.1", digest)])

    def test_prerelease_tags_never_become_alias_candidates(self):
        tags = "v1.0.0\nv1.1.0-rc.1\nv2.0.0-beta\nbackup\nv1.0.1\n"
        result = type("Result", (), {"stdout": tags.encode()})()
        with patch.object(publish, "run", return_value=result):
            versions = publish.stable_versions()
        self.assertEqual(versions, [((1, 0, 1), "1.0.1"), ((1, 0, 0), "1.0.0")])
        self.assertEqual(publish.desired_aliases(versions), {"latest": "1.0.1", "1": "1.0.1", "1.0": "1.0.1"})
