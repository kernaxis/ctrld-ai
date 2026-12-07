import io
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch
import urllib.error

import release_source


SCRIPT = Path(release_source.__file__).resolve()


class SourceTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.repo = Path(self.temp.name)
        self.git("init", "-q")
        self.git("config", "user.name", "Test")
        self.git("config", "user.email", "test@example.invalid")
        self.git("commit", "--allow-empty", "-qm", "Dispatched")
        self.source = self.git("rev-parse", "HEAD")
        self.git("update-ref", "refs/remotes/origin/main", self.source)

    def tearDown(self):
        self.temp.cleanup()

    def git(self, *args):
        return subprocess.check_output(["git", *args], cwd=self.repo, text=True).strip()

    def resolve(self, channel="release", tag="v1.3.0", event="workflow_dispatch",
                ref="refs/heads/main", source=None, success=True):
        output = self.repo / "env"
        output.write_text("")
        result = subprocess.run(["python3", str(SCRIPT), "resolve"], cwd=self.repo,
                                env={**os.environ, "CHANNEL": channel, "RELEASE_TAG": tag,
                                     "GITHUB_EVENT_NAME": event, "GITHUB_REF": ref,
                                     "GITHUB_SHA": source or self.source, "GITHUB_ENV": str(output)},
                                capture_output=True, text=True)
        self.assertEqual(result.returncode == 0, success, result.stderr)
        return dict(line.split("=", 1) for line in output.read_text().splitlines())

    def test_new_manual_release_pins_dispatch_commit_without_creating_tag(self):
        self.git("commit", "--allow-empty", "-qm", "Main advanced")
        self.git("update-ref", "refs/remotes/origin/main", "HEAD")
        output = self.resolve()
        self.assertEqual(output, {"SOURCE_SHA": self.source, "CREATE_RELEASE_TAG": "true"})
        self.assertEqual(self.git("tag", "--list"), "")
        self.git("checkout", "--detach", "-q", output["SOURCE_SHA"])
        # The workflow adds a local-only tag after checkout and the CI gate.
        self.git("tag", "v1.3.0", output["SOURCE_SHA"])
        envfile = self.repo / "version"
        subprocess.run(["bash", str(SCRIPT.with_name("image-version.sh"))], cwd=self.repo,
                       env={**os.environ, "CHANNEL": "release", "RELEASE_TAG": "v1.3.0",
                            "GITHUB_ENV": str(envfile)}, check=True)
        metadata = dict(line.split("=", 1) for line in envfile.read_text().splitlines())
        self.assertEqual(metadata["VERSION"], "1.3.0")
        self.assertEqual(metadata["REVISION"], self.source)

    def test_existing_annotated_tag_selects_its_commit(self):
        self.git("tag", "-am", "Release", "v1.3.0")
        self.git("commit", "--allow-empty", "-qm", "New main")
        head = self.git("rev-parse", "HEAD")
        self.git("update-ref", "refs/remotes/origin/main", head)
        self.assertEqual(self.resolve(source=head), {"SOURCE_SHA": self.source, "CREATE_RELEASE_TAG": "false"})
        self.assertEqual(self.resolve(event="push", ref="refs/tags/v1.3.0"),
                         {"SOURCE_SHA": self.source, "CREATE_RELEASE_TAG": "false"})
        self.resolve(event="push", ref="refs/tags/v1.3.0", source=head, success=False)

    def test_missing_push_tag_and_non_main_source_are_rejected(self):
        self.resolve(event="push", ref="refs/tags/v1.3.0", success=False)
        self.git("checkout", "--orphan", "unrelated", "-q")
        self.git("commit", "--allow-empty", "-qm", "Unrelated")
        self.resolve(source=self.git("rev-parse", "HEAD"), success=False)

    def test_invalid_manual_versions_and_branch_are_rejected(self):
        for tag in ("", "main", "1.3.0", "v01.3.0", "v1.3.0-rc.01", "v1.3.0-", "v1.3.0+build.1",
                    "v1.3.0-rc..1", "v1.3.0\nother", "--all"):
            with self.subTest(tag=tag):
                self.resolve(tag=tag, success=False)
        self.resolve(ref="refs/heads/feature", success=False)

    def test_prerelease_versions_are_accepted(self):
        for tag in ("v1.3.0-rc.1", "v1.3.0-beta", "v1.3.0-0.alpha.x-y"):
            with self.subTest(tag=tag):
                self.assertEqual(self.resolve(tag=tag), {"SOURCE_SHA": self.source, "CREATE_RELEASE_TAG": "true"})

    def test_edge_uses_event_sha_and_never_requests_a_tag(self):
        self.git("commit", "--allow-empty", "-qm", "New main")
        for event in ("push", "workflow_dispatch"):
            with self.subTest(event=event):
                self.assertEqual(self.resolve(channel="edge", tag="", event=event),
                                 {"SOURCE_SHA": self.source, "CREATE_RELEASE_TAG": "false"})


def reference(sha, kind="commit"):
    return {"object": {"type": kind, "sha": sha}}


class RemoteTagTests(unittest.TestCase):
    SOURCE = "a" * 40

    def setUp(self):
        self.environment = patch.dict(os.environ, RELEASE_TAG="v1.3.0", SOURCE_SHA=self.SOURCE,
                                      CREATE_RELEASE_TAG="true", GITHUB_EVENT_NAME="workflow_dispatch",
                                      GITHUB_REF="refs/heads/main")
        self.environment.start()
        self.addCleanup(self.environment.stop)

    def test_creates_only_requested_tag_at_validated_sha(self):
        with patch.object(release_source, "api", side_effect=[None, {}, reference(self.SOURCE)]) as api:
            release_source.ensure_remote_tag()
        self.assertEqual(api.call_args_list[1].args,
                         ("POST", "git/refs", {"ref": "refs/tags/v1.3.0", "sha": self.SOURCE}))

    def test_existing_annotated_tag_and_retry_do_not_write(self):
        with patch.object(release_source, "api", side_effect=[reference("b" * 40, "tag"), reference(self.SOURCE)]) as api:
            release_source.ensure_remote_tag()
        self.assertTrue(all(call.args[0] == "GET" for call in api.call_args_list))

    def test_moved_existing_tag_is_rejected_without_writes(self):
        with patch.object(release_source, "api", return_value=reference("b" * 40)) as api:
            with self.assertRaisesRegex(ValueError, "validated commit"):
                release_source.ensure_remote_tag()
        self.assertEqual(api.call_count, 1)

    def test_deleted_existing_tag_is_never_recreated(self):
        with patch.dict(os.environ, CREATE_RELEASE_TAG="false"), \
                patch.object(release_source, "api", return_value=None) as api:
            with self.assertRaisesRegex(ValueError, "refusing to recreate"):
                release_source.ensure_remote_tag()
        self.assertEqual(api.call_count, 1)

    def test_push_cannot_create_a_missing_tag(self):
        with patch.dict(os.environ, GITHUB_EVENT_NAME="push"), \
                patch.object(release_source, "api", return_value=None) as api:
            with self.assertRaises(ValueError):
                release_source.ensure_remote_tag()
        self.assertEqual(api.call_count, 1)

    def test_concurrent_tag_creation_must_target_same_commit(self):
        conflict = urllib.error.HTTPError("https://example.invalid", 422, "Exists", {}, None)
        for target, success in ((self.SOURCE, True), ("b" * 40, False)):
            with self.subTest(target=target), \
                    patch.object(release_source, "api", side_effect=[None, conflict, reference(target)]):
                if success:
                    release_source.ensure_remote_tag()
                else:
                    with self.assertRaises(ValueError):
                        release_source.ensure_remote_tag()

    def test_api_failure_does_not_count_as_success(self):
        failure = urllib.error.HTTPError("https://example.invalid", 403, "Forbidden", {}, None)
        with patch.object(release_source, "api", side_effect=failure) as api:
            with self.assertRaises(urllib.error.HTTPError):
                release_source.ensure_remote_tag()
        self.assertEqual(api.call_count, 1)


class ApiTests(unittest.TestCase):
    def test_only_404_can_mean_missing(self):
        with patch.dict(os.environ, GH_TOKEN="fixture-token", GITHUB_REPOSITORY="owner/repo"):
            for status in (404, 403, 500):
                with self.subTest(status=status), \
                        patch.object(release_source.urllib.request, "urlopen",
                                     side_effect=urllib.error.HTTPError("https://example.invalid", status, "Failure", {}, None)):
                    if status == 404:
                        self.assertIsNone(release_source.api("GET", "git/ref/tags/v1.3.0", missing_ok=True))
                    else:
                        with self.assertRaises(urllib.error.HTTPError):
                            release_source.api("GET", "git/ref/tags/v1.3.0", missing_ok=True)

    def test_tag_creation_sends_validated_identity_as_json(self):
        payload = {"ref": "refs/tags/v1.3.0", "sha": "a" * 40}
        with patch.dict(os.environ, GH_TOKEN="fixture-token", GITHUB_REPOSITORY="owner/repo",
                        GITHUB_API_URL="https://api.github.com"), \
                patch.object(release_source.urllib.request, "urlopen", return_value=io.BytesIO(b'{}')) as request:
            release_source.api("POST", "git/refs", payload)
        sent = request.call_args.args[0]
        self.assertEqual(sent.full_url, "https://api.github.com/repos/owner/repo/git/refs")
        self.assertEqual(sent.method, "POST")
        self.assertEqual(json.loads(sent.data), payload)
