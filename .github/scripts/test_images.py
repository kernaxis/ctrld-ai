import importlib.util
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("prune", ROOT / "prune-edge-images.py")
prune = importlib.util.module_from_spec(spec)
spec.loader.exec_module(prune)


def version_record(i, tags=None):
    return {"id": i, "name": f"sha256:{i}", "created_at": f"2026-01-{i:02d}",
            "metadata": {"container": {"tags": [f"sha-{i:040x}"] if tags is None else tags}}}


class RetentionTests(unittest.TestCase):
    def test_prunes_only_old_sha_builds_and_exclusive_children(self):
        versions = [version_record(i) for i in range(1, 23)]
        versions += [version_record(30, ["edge"]), version_record(31, ["1.2.0", "latest"])]
        versions += [version_record(i, []) for i in range(40, 44)]
        refs = {"sha256:1": {"sha256:40", "sha256:41"}, "sha256:2": {"sha256:42"},
                "sha256:31": {"sha256:41"}}
        deleted = prune.gh_deletion_plan(versions, lambda d: refs.get(d, set()))
        self.assertEqual({v["id"] for v in deleted}, {1, 2, 40, 42})

    def test_old_build_with_stable_or_edge_alias_is_protected(self):
        versions = [version_record(i) for i in range(1, 23)]
        prune.gh_tags(versions[0]).append("1.0.0")
        prune.gh_tags(versions[1]).append("edge")
        self.assertEqual(prune.gh_deletion_plan(versions, lambda _: set()), [])

    def test_unknown_tag_and_untagged_orphans_are_preserved(self):
        versions = [version_record(1, ["sha-not-a-commit"]), version_record(2, [])]
        self.assertEqual(prune.gh_deletion_plan(versions, lambda _: set()), [])

    def test_dockerhub_sorts_by_push_time_not_api_order(self):
        records = [{"name": f"sha-{i:040x}", "tag_last_pushed": f"2026-01-{i:02d}"} for i in range(1, 23)]
        records += [{"name": "edge", "tag_last_pushed": "2026-01-23"},
                    {"name": "1.2.0", "tag_last_pushed": "2026-01-24"}]
        old = prune.old_sha_records(list(reversed(records)), lambda r: [r["name"]], lambda r: r["tag_last_pushed"])
        self.assertEqual({r["name"] for r in old}, {f"sha-{i:040x}" for i in (1, 2)})


class VersionTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.repo = Path(self.temp.name)
        self.git("init", "-q")
        self.git("config", "user.name", "Test")
        self.git("config", "user.email", "test@example.invalid")
        self.git("commit", "--allow-empty", "-qm", "Initial")

    def tearDown(self):
        self.temp.cleanup()

    def git(self, *args):
        return subprocess.check_output(["git", *args], cwd=self.repo, text=True).strip()

    def version(self, channel="edge", tag="", success=True):
        envfile = self.repo / "output"
        envfile.write_text("")
        env = dict(os.environ, CHANNEL=channel, RELEASE_TAG=tag, GITHUB_ENV=str(envfile))
        result = subprocess.run(["bash", str(ROOT / "image-version.sh")], cwd=self.repo, env=env, capture_output=True, text=True)
        self.assertEqual(result.returncode == 0, success, result.stderr)
        return dict(line.split("=", 1) for line in envfile.read_text().splitlines())

    def test_ahead_and_exact_tag_versions(self):
        self.git("tag", "v1.2.0")
        self.assertEqual(self.version()["VERSION"], "1.2.0-0-g" + self.git("rev-parse", "--short=7", "HEAD"))
        self.assertEqual(self.version("release", "v1.2.0")["VERSION"], "1.2.0")
        self.git("commit", "--allow-empty", "-qm", "Ahead")
        output = self.version()
        self.assertEqual(output["VERSION"], "1.2.0-1-g" + self.git("rev-parse", "--short=7", "HEAD"))
        self.assertEqual(output["SHA_TAG"], "sha-" + self.git("rev-parse", "HEAD"))
        self.version("release", "v1.2.0", success=False)

    def test_prerelease_version_and_flag(self):
        self.git("tag", "v1.3.0-rc.1")
        output = self.version("release", "v1.3.0-rc.1")
        self.assertEqual((output["VERSION"], output["PRERELEASE"]), ("1.3.0-rc.1", "true"))
        self.git("tag", "v1.3.0")
        self.assertEqual(self.version("release", "v1.3.0")["PRERELEASE"], "false")
        self.assertEqual(self.version()["PRERELEASE"], "false")

    def test_build_date_is_the_commit_date(self):
        self.assertRegex(self.version()["BUILD_DATE"], r"^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$")
        self.assertEqual(self.version()["BUILD_DATE"], self.version()["BUILD_DATE"])

    def test_missing_tag_and_invalid_stable_input(self):
        self.assertTrue(self.version()["VERSION"].startswith("0.0.0-1-g"))
        self.version("release", success=False)
        self.version("release", "main", success=False)

    def test_unrelated_and_prerelease_tags_are_ignored(self):
        self.git("tag", "v1.2.0")
        self.git("commit", "--allow-empty", "-qm", "Ahead")
        self.git("tag", "v2.0.0-rc1")
        self.git("tag", "backup")
        self.assertTrue(self.version()["VERSION"].startswith("1.2.0-1-g"))


class RegistryTests(unittest.TestCase):
    def test_ghcr_checks_all_references_before_deleting(self):
        from unittest.mock import patch
        versions = [version_record(i) for i in range(1, 23)]
        versions += [version_record(30, ["edge"]), version_record(31, ["1.2.0"]), version_record(40, [])]
        deleted = []
        inspected = []

        def api(url, token="", method="GET", data=None):
            if url.endswith("/users/owner"):
                return {"type": "Organization"}
            self.assertIn("/orgs/owner/packages/container/image/versions", url)
            if "?" in url:
                return versions
            record = next(v for v in versions if v["id"] == int(url.rsplit("/", 1)[1]))
            if method == "DELETE":
                self.assertEqual(len(inspected), 24)
                deleted.append(record["id"])
            return record

        def children(image, digest, cache):
            inspected.append(digest)
            return {"sha256:40"} if digest == "sha256:1" else set()

        with patch.dict(os.environ, REPO_OWNER="owner", REPO_NAME="image", GH_TOKEN="test"), \
                patch.object(prune, "request", side_effect=api), patch.object(prune, "descendants", side_effect=children):
            prune.prune_ghcr()
        self.assertEqual(set(deleted), {1, 2, 40})

    def test_manifest_read_failure_prevents_any_deletion(self):
        from unittest.mock import patch
        versions = [version_record(i) for i in range(1, 22)]
        with patch.dict(os.environ, REPO_OWNER="owner", REPO_NAME="image", GH_TOKEN="test"), \
                patch.object(prune, "request", side_effect=[{"type": "User"}, versions]) as api, \
                patch.object(prune, "descendants", side_effect=RuntimeError("Registry unavailable")):
            with self.assertRaises(RuntimeError):
                prune.prune_ghcr()
        self.assertFalse(any(c.kwargs.get("method") == "DELETE" for c in api.call_args_list))

    def test_hub_pagination_and_sha_only_deletion(self):
        from unittest.mock import patch
        base = "https://hub.docker.com/v2/namespaces/owner/repositories/image/tags"
        records = [{"name": f"sha-{i:040x}", "tag_last_pushed": f"2026-01-{i:02d}"} for i in range(1, 22)]
        deleted = []

        def api(url, token="", method="GET", data=None):
            if url.endswith("/auth/token"):
                self.assertEqual(data, {"identifier": "owner", "secret": "test"})
                return {"access_token": "session"}
            self.assertEqual(token, "session")
            if url == base + "?page_size=100":
                return {"results": records[:10], "next": base + "/?page=2"}
            if url == base + "/?page=2":
                return {"results": records[10:] + [{"name": "edge"}, {"name": "latest"}], "next": None}
            self.assertEqual(method, "DELETE")
            deleted.append(url)

        with patch.dict(os.environ, DOCKERHUB_IMAGE="owner/image", DOCKERHUB_USERNAME="owner", DOCKERHUB_TOKEN="test"), \
                patch.object(prune, "request", side_effect=api):
            prune.prune_dockerhub()
        self.assertEqual(deleted, [f"https://hub.docker.com/v2/repositories/owner/image/tags/sha-{1:040x}/"])
