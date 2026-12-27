"""Tests for release-notes.py. Standard library only."""

import contextlib
import importlib.util
import io
import os
import os
import subprocess
import sys
import tempfile
from pathlib import Path
import unittest
import unittest.mock

SCRIPTS = Path(__file__).resolve().parent
SPEC = importlib.util.spec_from_file_location("release_notes", SCRIPTS / "release-notes.py")
MODULE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MODULE)

CLEAN_ENV = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
STUB = f"{sys.executable} -c \"import sys; sys.stdin.read(); print('### Added\\n\\n- Stub entry.')\""


def run(cwd, *args):
    subprocess.run(["git", "-C", str(cwd), "-c", "user.name=t", "-c", "user.email=t@t",
                    *args], check=True, capture_output=True,
                   env={k: v for k, v in os.environ.items() if not k.startswith("GIT_")})


def commit(cwd, subject, body=""):
    run(cwd, "commit", "--allow-empty", "-m", f"{subject}\n\n{body}")


class RepoCase(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.addCleanup(self.dir.cleanup)
        self.root = Path(self.dir.name)
        run(self.root, "init", "-q")
        commit(self.root, "first")
        run(self.root, "tag", "v0.1.0")
        run(self.root, "tag", "v0.2.0-rc.1")
        commit(self.root, "Add the thing", "It lets people do the thing.")
        self.patch = unittest.mock.patch.object(MODULE, "ROOT", self.root)
        self.patch.start()
        self.addCleanup(self.patch.stop)


class GitTests(RepoCase):
    def test_previous_tag_skips_prereleases(self):
        self.assertEqual(MODULE.previous_tag(), "v0.1.0")

    def test_previous_tag_ignores_tags_off_the_branch(self):
        run(self.root, "checkout", "-q", "-b", "side", "v0.1.0")
        commit(self.root, "side")
        run(self.root, "tag", "v0.1.1")
        run(self.root, "checkout", "-q", "-")
        self.assertEqual(MODULE.previous_tag(), "v0.1.0")

    def test_previous_tag_needs_a_stable_tag(self):
        run(self.root, "tag", "-d", "v0.1.0")
        with self.assertRaises(LookupError):
            MODULE.previous_tag()

    def test_material_has_subject_and_body(self):
        text = MODULE.material("v0.1.0")
        self.assertIn("Add the thing", text)
        self.assertIn("It lets people do the thing.", text)
        self.assertNotIn("first", text)

    def test_material_without_commits(self):
        with self.assertRaises(LookupError):
            MODULE.material("HEAD")


class InsertTests(unittest.TestCase):
    def test_insert_above_the_newest_section(self):
        text = "# Changelog\n\n## v0.1.0 - 2026-01-01\n\n### Added\n\n- Old.\n"
        got = MODULE.insert(text, "v0.2.0", "2026-02-02", "### Fixed\n\n- New.\n")
        self.assertEqual(got, "# Changelog\n\n## v0.2.0 - 2026-02-02\n\n### Fixed\n\n- New.\n\n"
                              "## v0.1.0 - 2026-01-01\n\n### Added\n\n- Old.\n")

    def test_insert_into_a_changelog_without_sections(self):
        got = MODULE.insert("# Changelog\n", "v0.2.0", "2026-02-02", "### Added\n\n- New.")
        self.assertEqual(got, "# Changelog\n\n## v0.2.0 - 2026-02-02\n\n### Added\n\n- New.\n")

    def test_has_section(self):
        text = "## v0.1.10 - 2026-01-01\n"
        self.assertTrue(MODULE.has_section(text, "v0.1.10"))
        self.assertFalse(MODULE.has_section(text, "v0.1.1"))


class CommandTests(RepoCase):
    def test_draft_uses_the_agent_output(self):
        self.assertIn("Stub entry", MODULE.draft(STUB, "v0.1.0"))

    def test_draft_fails_when_the_agent_fails(self):
        with self.assertRaises(RuntimeError):
            MODULE.draft(f"{sys.executable} -c \"import sys; sys.exit(3)\"", "v0.1.0")

    def test_refuses_an_existing_section(self):
        changelog = Path(self.dir.name) / "CHANGELOG.md"
        changelog.write_text("# Changelog\n\n## v0.2.0 - 2026-01-01\n\nEdited.\n")
        with unittest.mock.patch.object(MODULE, "CHANGELOG", changelog), \
                unittest.mock.patch.object(sys, "exit", side_effect=SystemExit) as exit_:
            with self.assertRaises(SystemExit):
                MODULE.main(["x", "v0.2.0", "--agent", STUB])
        self.assertIn("already has a section", exit_.call_args[0][0])
        self.assertIn("Edited.", changelog.read_text())

    def test_main_writes_the_section(self):
        changelog = Path(self.dir.name) / "CHANGELOG.md"
        changelog.write_text("# Changelog\n")
        with unittest.mock.patch.object(MODULE, "CHANGELOG", changelog), \
                contextlib.redirect_stdout(io.StringIO()) as out:
            MODULE.main(["x", "v0.2.0", "--agent", STUB])
        self.assertIn("first pass", out.getvalue())
        self.assertRegex(changelog.read_text(),
                         r"# Changelog\n\n## v0\.2\.0 - \d{4}-\d\d-\d\d\n\n### Added\n\n- Stub entry\.\n")

    def test_resolve_agent_prompts_when_empty(self):
        with unittest.mock.patch.object(sys.stdin, "isatty", return_value=True), \
                unittest.mock.patch("builtins.input", return_value="custom-agent -p"):
            self.assertEqual(MODULE.resolve_agent(""), "custom-agent -p")

    def test_resolve_agent_uses_default_on_blank_input(self):
        with unittest.mock.patch.object(sys.stdin, "isatty", return_value=True), \
                unittest.mock.patch("builtins.input", return_value=""):
            self.assertEqual(MODULE.resolve_agent(""), MODULE.DEFAULT_AGENT)

    def test_resolve_agent_fails_when_non_interactive_and_empty(self):
        with unittest.mock.patch.object(sys.stdin, "isatty", return_value=False):
            with self.assertRaises(RuntimeError):
                MODULE.resolve_agent("")


if __name__ == "__main__":
    unittest.main()
