"""Tests for release-body.py. Standard library only."""

import importlib.util
from pathlib import Path
import unittest

SPEC = importlib.util.spec_from_file_location(
    "release_body", Path(__file__).resolve().parent / "release-body.py")
MODULE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MODULE)


class BodyTests(unittest.TestCase):
    def test_body_holds_section_then_fixed_text(self):
        text = MODULE.body("v1.2.3", "example/dg", "### Added\n\n- One.")
        self.assertTrue(text.startswith("Delegator v1.2.3\n\n## What changed\n\n### Added\n\n- One.\n\n"))
        self.assertIn("Verify downloads", text)
        self.assertIn("(https://github.com/example/dg/blob/v1.2.3/TRADEMARKS.md)", text)
        self.assertNotIn("Full Changelog", text)

    def test_previous_release_adds_compare_link(self):
        text = MODULE.body("v1.2.3", "example/dg", "x", "v1.2.2")
        self.assertTrue(text.endswith("**Full Changelog**: https://github.com/example/dg/compare/v1.2.2...v1.2.3\n"))


if __name__ == "__main__":
    unittest.main()
