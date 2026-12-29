"""Tests for scripts/pre-commit.sh. Standard library only."""

import os
from pathlib import Path
import shutil
import stat
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parent / "pre-commit.sh"
FAST_CHECKS = {
    "archivecheck",
    "fmtcheck",
    "vet",
    "lint",
    "linelength",
    "analytics-contract-check",
    "changelog-test",
}


def make_executable(path: Path, content: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(content)
    path.chmod(path.stat().st_mode | stat.S_IXUSR | stat.S_IXGRP | stat.S_IXOTH)


def git(repo: Path, *args: str) -> None:
    subprocess.run(
        ["git", *args],
        cwd=repo,
        check=True,
        capture_output=True,
        text=True,
    )


class PreCommitTests(unittest.TestCase):
    def make_repo(self, directory: str) -> tuple[Path, Path, Path]:
        root = Path(directory)
        repo = root / "repo"
        repo.mkdir()
        bin_dir = root / "bin"
        bin_dir.mkdir()
        log = root / "calls.log"
        log.write_text("")

        git(repo, "init")
        git(repo, "config", "user.email", "test@example.com")
        git(repo, "config", "user.name", "Test")

        for rel in ("README.md", "install.sh", "install.ps1", "docs/guide.md"):
            path = repo / rel
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("initial\n")

        scripts = repo / "scripts"
        scripts.mkdir()
        shutil.copy2(SCRIPT, scripts / "pre-commit.sh")
        (scripts / "pre-commit.sh").chmod(0o755)

        make_executable(
            bin_dir / "just",
            """#!/bin/sh
set -eu
printf 'just %s\\n' "$*" >> "$TEST_CALL_LOG"
case "${TEST_FAIL_CHECKS:-}" in
	*" $1 "*)
		printf 'boom from %s\\n' "$1" >&2
		exit 1
		;;
esac
""",
        )
        make_executable(
            scripts / "test-go.sh",
            """#!/bin/sh
set -eu
printf 'test-go.sh %s\\n' "$*" >> "$TEST_CALL_LOG"
case "${TEST_FAIL_CHECKS:-}" in
	*" test-go "*)
		printf 'boom from test-go\\n' >&2
		exit 2
		;;
esac
""",
        )
        git(repo, "add", ".")
        git(repo, "commit", "-m", "initial")
        return repo, bin_dir, log

    def run_pre_commit(
        self,
        repo: Path,
        bin_dir: Path,
        log: Path,
        fail_checks: tuple[str, ...] = (),
    ) -> tuple[subprocess.CompletedProcess, list[str]]:
        log.write_text("")
        env = dict(os.environ)
        env["PATH"] = f"{bin_dir}{os.pathsep}{env['PATH']}"
        env["TEST_CALL_LOG"] = str(log)
        if fail_checks:
            env["TEST_FAIL_CHECKS"] = " " + " ".join(fail_checks) + " "
        else:
            env.pop("TEST_FAIL_CHECKS", None)
        result = subprocess.run(
            [str(repo / "scripts/pre-commit.sh")],
            cwd=repo,
            env=env,
            capture_output=True,
            text=True,
        )
        calls = [line.strip() for line in log.read_text().splitlines() if line.strip()]
        return result, calls

    def test_path_scoping_staged(self):
        cases = [
            ("docs-only", ["docs/guide.md"], {"docs-check"}, False),
            ("unrelated-markdown", ["README.md"], set(), False),
            ("go-internal", ["internal/ticket/ticket.go"], set(), True),
            ("go-mod", ["go.mod"], set(), True),
            ("go-sum", ["go.sum"], set(), True),
            ("test-go-script", ["scripts/test-go.sh"], set(), True),
            ("cli-go", ["internal/cli/root.go"], {"docs-check"}, True),
            ("dg-docs-go", ["cmd/dg-docs/main.go"], {"docs-check"}, True),
            ("mkdocs", ["mkdocs.yml"], {"docs-check"}, False),
            ("install-sh", ["install.sh"], {"install-test"}, False),
            ("install-ps1", ["install.ps1"], {"install-test"}, False),
            ("install-test-script", ["scripts/test-install-extra.sh"], {"install-test"}, False),
            ("goreleaser", [".goreleaser.yaml"], {"release-test"}, False),
            ("release-workflow", [".github/workflows/release.yml"], {"release-test"}, False),
            ("dg-release-check", ["cmd/dg-release-check/main.go"], {"release-test"}, True),
            ("release-script", ["scripts/release-notes.py"], {"release-test"}, False),
            (
                "combined",
                ["install.sh", "docs/guide.md", "scripts/test-release.py", "internal/app/app.go"],
                {"install-test", "docs-check", "release-test"},
                True,
            ),
        ]
        for label, files, expected_scoped, expected_go in cases:
            with self.subTest(label=label), tempfile.TemporaryDirectory() as tmp:
                repo, bin_dir, log = self.make_repo(tmp)
                for rel in files:
                    path = repo / rel
                    path.parent.mkdir(parents=True, exist_ok=True)
                    if rel == "scripts/test-go.sh":
                        path.write_text(path.read_text() + "# changed\n")
                    else:
                        path.write_text("changed\n")
                git(repo, "add", "--", *files)

                result, calls = self.run_pre_commit(repo, bin_dir, log)
                self.assertEqual(result.returncode, 0, result.stderr)

                just_checks = {c.split()[1] for c in calls if c.startswith("just ")}
                self.assertEqual(just_checks, FAST_CHECKS | expected_scoped)

                go_calls = [c for c in calls if c.startswith("test-go.sh")]
                if expected_go:
                    self.assertEqual(go_calls, ["test-go.sh"])
                else:
                    self.assertEqual(go_calls, [])

    def test_clean_tree_runs_only_fast_checks(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo, bin_dir, log = self.make_repo(tmp)
            result, calls = self.run_pre_commit(repo, bin_dir, log)
            self.assertEqual(result.returncode, 0, result.stderr)
            just_checks = {c.split()[1] for c in calls if c.startswith("just ")}
            self.assertEqual(just_checks, FAST_CHECKS)
            self.assertFalse(any(c.startswith("test-go.sh") for c in calls))

    def test_staged_changes_take_precedence_over_working_tree(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo, bin_dir, log = self.make_repo(tmp)
            (repo / "docs/guide.md").write_text("staged\n")
            git(repo, "add", "docs/guide.md")
            (repo / "install.sh").write_text("unstaged\n")

            result, calls = self.run_pre_commit(repo, bin_dir, log)
            self.assertEqual(result.returncode, 0, result.stderr)
            just_checks = {c.split()[1] for c in calls if c.startswith("just ")}
            self.assertEqual(just_checks, FAST_CHECKS | {"docs-check"})

    def test_working_tree_fallback_tracked_and_untracked(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo, bin_dir, log = self.make_repo(tmp)
            (repo / "install.sh").write_text("modified\n")
            untracked = repo / "internal/newpkg/new.go"
            untracked.parent.mkdir(parents=True, exist_ok=True)
            untracked.write_text("package newpkg\n")

            result, calls = self.run_pre_commit(repo, bin_dir, log)
            self.assertEqual(result.returncode, 0, result.stderr)
            just_checks = {c.split()[1] for c in calls if c.startswith("just ")}
            self.assertEqual(just_checks, FAST_CHECKS | {"install-test"})
            self.assertIn("test-go.sh", calls)

    def test_failure_propagation_and_output_capture(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo, bin_dir, log = self.make_repo(tmp)
            go_file = repo / "internal/foo/foo.go"
            go_file.parent.mkdir(parents=True, exist_ok=True)
            go_file.write_text("package foo\n")
            git(repo, "add", "internal/foo/foo.go")

            result, calls = self.run_pre_commit(
                repo, bin_dir, log, fail_checks=("lint", "test-go")
            )
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("FAIL lint (exit 1)", result.stderr)
            self.assertIn("boom from lint", result.stderr)
            self.assertIn("FAIL test-go (exit 2)", result.stderr)
            self.assertIn("boom from test-go", result.stderr)
            just_checks = {c.split()[1] for c in calls if c.startswith("just ")}
            self.assertEqual(just_checks, FAST_CHECKS)
            self.assertIn("test-go.sh", calls)

    def test_scoped_check_failure_fails_run(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo, bin_dir, log = self.make_repo(tmp)
            (repo / "docs/guide.md").write_text("updated\n")
            git(repo, "add", "docs/guide.md")

            result, _ = self.run_pre_commit(repo, bin_dir, log, fail_checks=("docs-check",))
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("FAIL docs-check (exit 1)", result.stderr)
            self.assertIn("boom from docs-check", result.stderr)


if __name__ == "__main__":
    unittest.main()
