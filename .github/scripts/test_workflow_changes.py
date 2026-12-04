import unittest

from workflow_changes import classify


class WorkflowChangesTest(unittest.TestCase):
    def test_cosmetic_change_skips_expensive_checks(self):
        self.assertEqual(classify({"README.md"}), dict.fromkeys(
            ("go", "workflows", "release_contract"), False
        ))

    def test_source_and_dependency_changes(self):
        self.assertTrue(classify({"internal/config/config.go"})["go"])
        self.assertTrue(classify({"go.mod"})["go"])
        self.assertTrue(classify({"go.sum"})["go"])
        self.assertFalse(classify({"docs/configuration.md"})["go"])

    def test_workflow_and_script_changes(self):
        checks = classify({".github/workflows/ci.yml"})
        self.assertTrue(checks["workflows"])
        self.assertFalse(checks["release_contract"])
        self.assertTrue(classify({".github/scripts/workflow_changes.py"})["release_contract"])


if __name__ == "__main__":
    unittest.main()
