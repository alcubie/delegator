"""Tests for scripts/pre-commit.sh and .githooks/. Standard library only."""

import json
import os
from pathlib import Path
import shutil
import stat
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parent / "pre-commit.sh"
HOOKS_DIR = Path(__file__).resolve().parent.parent / ".githooks"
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


class GitHooksTests(unittest.TestCase):
    def run_hook(
        self,
        hook_name: str,
        extra_env: dict[str, str] | None = None,
        exit_code: int = 0,
    ) -> tuple[subprocess.CompletedProcess, dict[str, object]]:
        hook = HOOKS_DIR / hook_name
        self.assertTrue(hook.is_file(), f"missing hook: {hook}")
        mode = hook.stat().st_mode
        self.assertTrue(mode & stat.S_IXUSR, f"hook is not executable: {hook}")

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            bin_dir = root / "bin"
            bin_dir.mkdir()
            record = root / "record.json"
            make_executable(
                bin_dir / "just",
                """#!/usr/bin/env python3
import json, os, sys
with open(os.environ["TEST_HOOK_RECORD"], "w", encoding="utf-8") as f:
    json.dump({"args": sys.argv[1:], "env": dict(os.environ)}, f)
sys.exit(int(os.environ.get("TEST_HOOK_EXIT", "0")))
""",
            )
            env = dict(os.environ)
            env["PATH"] = f"{bin_dir}{os.pathsep}{env['PATH']}"
            env["TEST_HOOK_RECORD"] = str(record)
            env["TEST_HOOK_EXIT"] = str(exit_code)
            if extra_env:
                env.update(extra_env)

            result = subprocess.run(
                [str(hook)],
                cwd=HOOKS_DIR.parent,
                env=env,
                capture_output=True,
                text=True,
            )
            data = json.loads(record.read_text(encoding="utf-8"))
            return result, data

    def test_hooks_invoke_expected_recipes_and_drop_local_git_env(self):
        local_vars_out = subprocess.run(
            ["git", "rev-parse", "--local-env-vars"],
            cwd=HOOKS_DIR.parent,
            check=True,
            capture_output=True,
            text=True,
        ).stdout
        local_vars = [line.strip() for line in local_vars_out.splitlines() if line.strip()]
        self.assertIn("GIT_DIR", local_vars)

        injected = {var: f"/fake/{var}" for var in local_vars}
        injected["NON_GIT_SENTINEL"] = "keep-me"

        for hook_name, expected_recipe in (
            ("pre-commit", "pre-commit"),
            ("pre-push", "check"),
        ):
            with self.subTest(hook=hook_name):
                result, data = self.run_hook(hook_name, extra_env=injected)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(data["args"], [expected_recipe])
                seen_env = data["env"]
                leaked = sorted(var for var in local_vars if var in seen_env)
                self.assertEqual(leaked, [], f"{hook_name} leaked git env vars: {leaked}")
                self.assertEqual(seen_env.get("NON_GIT_SENTINEL"), "keep-me")

    def test_hooks_propagate_just_failure(self):
        for hook_name in ("pre-commit", "pre-push"):
            with self.subTest(hook=hook_name):
                result, _ = self.run_hook(hook_name, exit_code=7)
                self.assertEqual(result.returncode, 7)


if __name__ == "__main__":
    unittest.main()
