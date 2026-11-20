"""Print the body of the CHANGELOG.md section for a tag, without its heading."""

import re
import sys
from pathlib import Path

CHANGELOG = Path(__file__).resolve().parents[1] / "CHANGELOG.md"
HEADING = re.compile(r"## (\S+)(?: - .*)?")


def section(text, tag):
    body = None
    for line in text.splitlines():
        match = HEADING.fullmatch(line.rstrip())
        if body is None:
            if match and match.group(1) == tag:
                body = []
        elif line.startswith("## "):
            break
        else:
            body.append(line)
    if body is None:
        raise LookupError(f"CHANGELOG.md has no section for {tag}")
    result = "\n".join(body).strip("\n")
    if not result.strip():
        raise LookupError(f"The section for {tag} in CHANGELOG.md is empty")
    return result


def main(argv):
    if len(argv) != 2:
        sys.exit("usage: changelog-section.py <tag>")
    try:
        print(section(CHANGELOG.read_text(encoding="utf-8"), argv[1]))
    except (LookupError, OSError) as error:
        sys.exit(str(error))


if __name__ == "__main__":
    main(sys.argv)
