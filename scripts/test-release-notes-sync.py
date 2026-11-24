"""Tests for release-notes-sync.py with a fake gh. Standard library only."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
TAG = "v0.1.1"
RELEASES = [
    {"tagName": "v0.1.1", "isDraft": False, "publishedAt": "2026-11-20T10:00:00Z"},
    {"tagName": "v0.1.0", "isDraft": False, "publishedAt": "2026-11-10T10:00:00Z"},
    {"tagName": "v0.0.9", "isDraft": False, "publishedAt": "2026-11-01T10:00:00Z"},
    {"tagName": "v0.1.0-draft", "isDraft": True, "publishedAt": "2026-11-15T10:00:00Z"},
    {"tagName": "v0.1.2", "isDraft": False, "publishedAt": "2026-11-30T10:00:00Z"},
]

FAKE_GH = r"""#!/usr/bin/env python3
import json
import os
from pathlib import Path
import sys
root = Path(os.environ["MOCK_ROOT"])
args = sys.argv[1:]
with (root / "calls").open("a") as out:
    out.write(" ".join(args) + "\n")
mode = os.environ["MODE"]
if args[:2] == ["release", "view"]:
    if mode == "missing":
        sys.exit(1)
    print(json.dumps({"isDraft": mode == "draft", "publishedAt": "2026-11-20T10:00:00Z"}))
if args[:2] == ["release", "list"]:
    print(os.environ["RELEASES"])
if args[:2] == ["release", "edit"]:
    (root / "edited.md").write_text(Path(args[args.index("--notes-file") + 1]).read_text())
"""


def run_sync(*arguments, mode="published", tag=TAG, stdin=""):
    with tempfile.TemporaryDirectory() as directory:
        root = Path(directory)
        (root / "gh").write_text(FAKE_GH)
        (root / "gh").chmod(0o755)
        env = dict(os.environ, PATH=f"{root}:{os.environ['PATH']}", MOCK_ROOT=str(root),
                   MODE=mode, RELEASES=json.dumps(RELEASES))
        result = subprocess.run([sys.executable, ROOT / "scripts/release-notes-sync.py", tag, *arguments],
                                input=stdin, env=env, capture_output=True, text=True)
        calls = (root / "calls").read_text().splitlines() if (root / "calls").exists() else []
        edited = (root / "edited.md").read_text() if (root / "edited.md").exists() else None
        return result, calls, edited


class SyncTests(unittest.TestCase):
    def test_confirmed_edit_changes_only_the_body(self):
        result, calls, edited = run_sync(stdin="y\n")
        self.assertEqual(result.returncode, 0, result.stderr)
        edits = [call for call in calls if call.startswith("release edit")]
        self.assertEqual(len(edits), 1)
        self.assertTrue(edits[0].startswith("release edit v0.1.1 --repo alcubie/delegator --notes-file "))
        for flag in ("--title", "--draft", "--prerelease", "--latest"):
            self.assertNotIn(flag, edits[0])
        self.assertIn("## What changed\n\n", edited)
        self.assertIn("### Added", edited)
        self.assertIn("Verify downloads", edited)
        self.assertIn("https://github.com/alcubie/delegator/blob/v0.1.1/LICENSE", edited)
        self.assertTrue(edited.endswith(
            "**Full Changelog**: https://github.com/alcubie/delegator/compare/v0.1.0...v0.1.1\n"))
        self.assertIn(edited, result.stdout)

    def test_yes_skips_the_question(self):
        result, calls, edited = run_sync("--yes")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIsNotNone(edited)

    def test_unconfirmed_edit_is_refused(self):
        for stdin in ("", "n\n", "\n"):
            result, calls, edited = run_sync(stdin=stdin)
            self.assertNotEqual(result.returncode, 0)
            self.assertIsNone(edited)
            self.assertIn("## What changed", result.stdout)

    def test_refusals_do_not_edit(self):
        cases = [("draft", TAG), ("missing", TAG), ("published", "v9.9.9")]
        for mode, tag in cases:
            with self.subTest(mode=mode, tag=tag):
                result, calls, edited = run_sync("--yes", mode=mode, tag=tag)
                self.assertNotEqual(result.returncode, 0)
                self.assertIsNone(edited)


if __name__ == "__main__":
    unittest.main()
