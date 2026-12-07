import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


SCRIPT = Path(__file__).with_name("wait_for_checks.py")


class WaitForChecksTest(unittest.TestCase):
    def run_gate(self, conclusions):
        with tempfile.TemporaryDirectory() as directory:
            fake_gh = Path(directory) / "gh"
            fake_gh.write_text("#!/bin/sh\ncat \"$CHECK_FIXTURE\"\n", encoding="utf-8")
            fake_gh.chmod(0o755)
            fixture = Path(directory) / "checks.json"
            fixture.write_text(json.dumps({"check_runs": [
                {"name": name, "status": "completed", "conclusion": conclusion,
                 "app": {"slug": "github-actions"}}
                for name, conclusion in conclusions.items()
            ]}), encoding="utf-8")
            return subprocess.run(["python3", str(SCRIPT)], capture_output=True, text=True,
                                  env={**os.environ, "PATH": f"{directory}:{os.environ['PATH']}",
                                       "CHECK_FIXTURE": str(fixture),
                                       "SOURCE_SHA": "a" * 40,
                                       "GITHUB_REPOSITORY": "owner/repo"})

    def test_both_checks_pass(self):
        result = self.run_gate({"ci-success": "success", "security-success": "success"})
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_failed_security_blocks_publication(self):
        result = self.run_gate({"ci-success": "success", "security-success": "failure"})
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("security-success", result.stderr)


if __name__ == "__main__":
    unittest.main()
