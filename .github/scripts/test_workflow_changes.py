import unittest

from workflow_changes import classify


class WorkflowChangesTest(unittest.TestCase):
    def test_cosmetic_change_skips_expensive_checks(self):
        self.assertEqual(classify({"README.md", "docs/tools.md"}), dict.fromkeys(
            ("image", "go", "workflows", "release_contract"), False
        ))

    def test_source_and_image_changes(self):
        checks = classify({"internal/tools/tools.go"})
        self.assertTrue(checks["go"])
        self.assertTrue(checks["image"])
        self.assertFalse(classify({"internal/tools/tools_test.go"})["image"])
        for path in ("Dockerfile", ".dockerignore", "go.mod", "deploy/compose.yaml",
                     "scripts/collect-licenses.sh", ".github/scripts/smoke_image.sh",
                     ".github/workflows/ci.yml", ".github/workflows/release.yml"):
            with self.subTest(path=path):
                self.assertTrue(classify({path})["image"])

    def test_workflow_and_publication_changes(self):
        checks = classify({".github/workflows/release.yml"})
        self.assertTrue(checks["image"])
        self.assertTrue(checks["workflows"])
        self.assertTrue(checks["release_contract"])
        self.assertTrue(classify({".github/scripts/publish_image.py"})["release_contract"])
        self.assertTrue(classify({"scripts/collect-licenses.sh"})["release_contract"])


if __name__ == "__main__":
    unittest.main()
