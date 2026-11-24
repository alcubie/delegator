"""Print the body of a release: the changelog section of a tag, then the fixed text."""

import argparse
import importlib.util
import os
from pathlib import Path

SPEC = importlib.util.spec_from_file_location("changelog_section", Path(__file__).with_name("changelog-section.py"))
CHANGELOG = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(CHANGELOG)

TEMPLATE = """Delegator {tag}

## What changed

{section}

Verify downloads using the attached SHA-256 checksum file.

Telemetry is optional and remains disabled until an explicit choice is
submitted. See the privacy notice for fields, controls, and retention.

[FSL-1.1-ALv2 license](https://github.com/{repo}/blob/{tag}/LICENSE)
· [Privacy notice](https://github.com/{repo}/blob/{tag}/PRIVACY.md)
· [Security policy](https://github.com/{repo}/blob/{tag}/SECURITY.md)
· [Trademark policy](https://github.com/{repo}/blob/{tag}/TRADEMARKS.md)
"""


def body(tag, repo, section, previous=None):
    text = TEMPLATE.format(tag=tag, repo=repo, section=section)
    if previous:
        text += f"\n**Full Changelog**: https://github.com/{repo}/compare/{previous}...{tag}\n"
    return text


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tag")
    parser.add_argument("--repo", default=os.environ.get("GH_REPO", "alcubie/delegator"))
    args = parser.parse_args()
    try:
        section = CHANGELOG.section(CHANGELOG.CHANGELOG.read_text(encoding="utf-8"), args.tag)
    except (LookupError, OSError) as error:
        raise SystemExit(str(error))
    print(body(args.tag, args.repo, section), end="")


if __name__ == "__main__":
    main()
