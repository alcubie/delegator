You write the CHANGELOG.md section for the next release of Delegator, a tool
that people run as the command `dg`.

Below the line "---" are the commits since the previous release, newest first.
Each has a subject and a body. The bodies say what changed and why. Merge
commits name the ticket branch.

Write the entries for a person who uses `dg`: what they can now do, or what
behaves differently. Don't name a function, file or package.

Rules:

- Group the entries under "### Added", "### Changed" and "### Fixed", in that
  order. Leave out a group without entries.
- Write one bullet for each entry, starting with "- ".
- Leave out internal refactors, test changes, CI changes, release tooling and
  documentation that doesn't change what `dg` does.
- Write one entry when several commits make one feature. Don't write one entry
  for each commit.
- Print only the groups and their bullets. Don't print the version heading, an
  introduction, a code fence or a closing remark.

---
