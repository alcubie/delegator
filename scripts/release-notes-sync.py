"""Rewrite the body of a published GitHub release from CHANGELOG.md."""

import argparse
import importlib.util
import json
from pathlib import Path
import subprocess
import sys
import tempfile

HERE = Path(__file__).parent
SPEC = importlib.util.spec_from_file_location("release_body", HERE / "release-body.py")
BODY = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(BODY)


def gh(*args):
    return subprocess.check_output(["gh", *args], text=True)


def previous_tag(repo, tag, published_at):
    releases = json.loads(gh("release", "list", "--repo", repo, "--limit", "200",
                             "--json", "tagName,isDraft,publishedAt"))
    earlier = [r for r in releases
               if not r["isDraft"] and r["tagName"] != tag and r["publishedAt"] < published_at]
    return max(earlier, key=lambda r: r["publishedAt"])["tagName"] if earlier else None


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tag")
    parser.add_argument("--repo", default="alcubie/delegator")
    parser.add_argument("--yes", action="store_true", help="edit without asking")
    args = parser.parse_args()
    subprocess.run([sys.executable, HERE / "check-release-tag.py", args.tag], check=True)
    try:
        section = BODY.CHANGELOG.section(BODY.CHANGELOG.CHANGELOG.read_text(encoding="utf-8"), args.tag)
        release = json.loads(gh("release", "view", args.tag, "--repo", args.repo,
                                "--json", "isDraft,publishedAt"))
    except (LookupError, OSError, subprocess.CalledProcessError) as error:
        sys.exit(f"Cannot read the release or its changelog section: {error}")
    if release["isDraft"]:
        sys.exit(f"{args.tag} is a draft. Only a published release can be rewritten.")
    previous = previous_tag(args.repo, args.tag, release["publishedAt"])
    text = BODY.body(args.tag, args.repo, section, previous)
    print(text)
    if not args.yes:
        try:
            answer = input(f"Replace the body of {args.tag} now? The edit is public at once. [y/N] ")
        except EOFError:
            answer = ""
        if answer.strip().lower() not in ("y", "yes"):
            sys.exit("Not confirmed. The release is unchanged.")
    with tempfile.TemporaryDirectory(prefix="delegator-notes-") as directory:
        notes = Path(directory) / "notes.md"
        notes.write_text(text, encoding="utf-8")
        gh("release", "edit", args.tag, "--repo", args.repo, "--notes-file", str(notes))
    print(f"Updated the body of {args.tag}.")


if __name__ == "__main__":
    main()
