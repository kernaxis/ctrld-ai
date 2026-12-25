import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent
# Release validation executes a trusted copy of the test suite, not the
# checkout of an older release tag. Keep the collector beside those tests.
SCRIPT = ROOT / "collect-licenses.sh"
if not SCRIPT.is_file():
    SCRIPT = ROOT.parents[1] / "scripts" / "collect-licenses.sh"


class CollectLicensesTest(unittest.TestCase):
    def setUp(self):
        self.assertTrue(SCRIPT.is_file(), f"Missing license collector: {SCRIPT}")
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.module = self.root / "module"
        self.goroot = self.root / "goroot"
        self.module.mkdir()
        self.goroot.mkdir()
        (self.module / "LICENSE").write_text("module license\n")
        (self.module / "NOTICE").write_text("module notice\n")
        (self.module / "nested").mkdir()
        (self.module / "nested" / "LICENSE").write_text("nested license\n")
        (self.goroot / "LICENSE").write_text("Go license\n")
        (self.goroot / "src/vendor").mkdir(parents=True)
        (self.goroot / "src/vendor/LICENSE").write_text("stdlib vendor license\n")
        stub = self.root / "go"
        stub.write_text("""#!/bin/sh
set -eu
case "$1 $2" in
  'version -m') printf '%s\\n' '/app: go1.26.12' 'dep example.org/mod v1.2.3 h1:fixture'; printf '%s' "${EXTRA:-}" ;;
  'env GOVERSION') echo go1.26.12 ;;
  'env GOROOT') echo "$FIXTURE_GOROOT" ;;
  'list -m') case "$4" in
      '{{.Dir}}') echo "$FIXTURE_MODULE" ;;
      '{{.Version}}') echo "${FIXTURE_VERSION:-v1.2.3}" ;;
      *) exit 2 ;;
    esac ;;
  *) exit 2 ;;
esac
""")
        stub.chmod(0o755)
        self.env = dict(os.environ, PATH=f"{self.root}:{os.environ['PATH']}",
                        FIXTURE_GOROOT=str(self.goroot), FIXTURE_MODULE=str(self.module))
        self.output = self.root / "out"

    def collect(self, **env):
        return subprocess.run(["sh", str(SCRIPT), "/app", str(self.output)],
                              env=dict(self.env, **env), capture_output=True, text=True)

    def test_exact_module_and_nested_notices(self):
        result = self.collect()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((self.output / "manifest.txt").read_text(),
                         "go go1.26.12\nexample.org/mod v1.2.3\n")
        self.assertTrue((self.output / "go/LICENSE").is_file())
        self.assertTrue((self.output / "go/src/vendor/LICENSE").is_file())
        self.assertTrue((self.output / "example.org/mod/NOTICE").is_file())
        self.assertTrue((self.output / "example.org/mod/nested/LICENSE").is_file())
        self.assertFalse((self.output / "modules.txt").exists())

    def test_missing_license_fails_closed(self):
        (self.module / "LICENSE").unlink()
        self.assertNotEqual(self.collect().returncode, 0)

    def test_replaced_or_mismatched_module_fails_closed(self):
        self.assertNotEqual(self.collect(FIXTURE_VERSION="v1.2.4").returncode, 0)
        self.output = self.root / "replaced"
        self.assertNotEqual(self.collect(EXTRA="=> example.org/other v1.0.0\n").returncode, 0)


if __name__ == "__main__":
    unittest.main()
