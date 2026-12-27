"""Draft the CHANGELOG.md section of a version that is not tagged yet."""

import argparse
import datetime
import os
import os
import re
import shlex
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
CHANGELOG = ROOT / "CHANGELOG.md"
PROMPT = Path(__file__).resolve().parent / "release-notes-prompt.md"
DEFAULT_AGENT = "claude -p"
STABLE_TAG = re.compile(r"v(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)")
HEADING = re.compile(r"## (\S+)(?: - .*)?")
RECORD = "\x1e"


def git(*args):
    env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
    return subprocess.run(["git", "-C", str(ROOT), *args], check=True, env=env,
                          capture_output=True, text=True).stdout


def previous_tag():
    for tag in git("tag", "--merged", "HEAD", "--sort=-v:refname").split():
        if STABLE_TAG.fullmatch(tag):
            return tag
    raise LookupError("No stable release tag is an ancestor of HEAD")


def material(previous):
    log = git("log", f"--format=%h %s%n%n%b{RECORD}", f"{previous}..HEAD")
    commits = [entry.strip() for entry in log.split(RECORD) if entry.strip()]
    if not commits:
        raise LookupError(f"There are no commits between {previous} and HEAD")
    return "\n\n".join(commits)


def has_section(text, tag):
    return any((m := HEADING.fullmatch(line.rstrip())) and m.group(1) == tag
               for line in text.splitlines())


def insert(text, tag, date, draft):
    section = f"## {tag} - {date}\n\n{draft.strip()}\n\n"
    lines = text.splitlines(keepends=True)
    for index, line in enumerate(lines):
        if line.startswith("## "):
            return "".join(lines[:index]) + section + "".join(lines[index:])
    return text.rstrip("\n") + "\n\n" + section.rstrip("\n") + "\n"


def draft(agent, previous):
    prompt = PROMPT.read_text(encoding="utf-8") + "\n" + material(previous) + "\n"
    result = subprocess.run(shlex.split(agent), input=prompt, capture_output=True,
                            text=True, cwd=ROOT)
    if result.returncode != 0:
        raise RuntimeError(f"The agent command failed:\n{result.stderr.strip()}")
    if not result.stdout.strip():
        raise RuntimeError("The agent command printed nothing")
    return result.stdout


def resolve_agent(agent):
    if agent and agent.strip():
        return agent.strip()
    if not sys.stdin.isatty():
        raise RuntimeError("No agent command provided. Set RELEASE_NOTES_AGENT or pass --agent.")
    try:
        answer = input(f"Agent command (reads prompt on stdin) [{DEFAULT_AGENT}]: ").strip()
    except EOFError:
        raise RuntimeError("No agent command provided.") from None
    return answer or DEFAULT_AGENT


def main(argv):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tag")
    parser.add_argument("--agent", default="",
                        help="command that reads the prompt on stdin and prints the section")
    args = parser.parse_args(argv[1:])
    try:
        text = CHANGELOG.read_text(encoding="utf-8")
        if has_section(text, args.tag):
            sys.exit(f"CHANGELOG.md already has a section for {args.tag}. "
                     "Edit it by hand, or delete it to draft it again.")
        agent = resolve_agent(args.agent)
        body = draft(agent, previous_tag())
        today = datetime.date.today().isoformat()
        CHANGELOG.write_text(insert(text, args.tag, today, body), encoding="utf-8")
    except (LookupError, RuntimeError, OSError, subprocess.CalledProcessError) as error:
        sys.exit(str(error))
    print(f"Drafted the section for {args.tag} in CHANGELOG.md. "
          "It is a first pass: edit it, then commit it.")


if __name__ == "__main__":
    main(sys.argv)
