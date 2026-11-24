"""Tests for changelog-section.py. Standard library only."""

import importlib.util
from pathlib import Path
import unittest

SPEC = importlib.util.spec_from_file_location(
    "changelog_section", Path(__file__).resolve().parent / "changelog-section.py")
MODULE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MODULE)

CHANGELOG = """# Changelog

## v0.1.10 - 2026-12-01

### Fixed

- Ten.

## v0.1.1 - 2026-11-25

### Added

- One.

### Changed

- Two.

## v0.1.0 - 2026-11-20

### Added

- Zero.

## v0.0.9 - 2026-11-01
"""


class SectionTests(unittest.TestCase):
    def test_present_section(self):
        self.assertEqual(MODULE.section(CHANGELOG, "v0.1.1"),
                         "### Added\n\n- One.\n\n### Changed\n\n- Two.")

    def test_missing_section(self):
        with self.assertRaisesRegex(LookupError, "no section for v9.9.9"):
            MODULE.section(CHANGELOG, "v9.9.9")

    def test_empty_section(self):
        with self.assertRaisesRegex(LookupError, "v0.0.9 .* is empty"):
            MODULE.section(CHANGELOG, "v0.0.9")

    def test_empty_section_before_another(self):
        with self.assertRaisesRegex(LookupError, "is empty"):
            MODULE.section("## v1.0.0 - 2026-01-01\n\n## v0.9.0 - 2025-01-01\n\n- x\n", "v1.0.0")

    def test_last_section_in_file(self):
        self.assertEqual(MODULE.section(CHANGELOG.replace("## v0.0.9 - 2026-11-01\n", ""), "v0.1.0"),
                         "### Added\n\n- Zero.")

    def test_prefix_tags(self):
        self.assertEqual(MODULE.section(CHANGELOG, "v0.1.10"), "### Fixed\n\n- Ten.")
        self.assertNotIn("Ten", MODULE.section(CHANGELOG, "v0.1.1"))


if __name__ == "__main__":
    unittest.main()
