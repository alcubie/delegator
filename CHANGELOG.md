<!--
One section for each released version, newest first, under the heading
"## vX.Y.Z - YYYY-MM-DD". Group the entries of a section under "### Added",
"### Changed" and "### Fixed", and leave out a group without entries.
Write each entry for a person who uses dg: what they can now do, or what
behaves differently. Don't name the function that changed.
-->

# Changelog

## v0.4.0 - 2026-12-27

### Added
- Built-in support for the Antigravity CLI (`agy acp`) as the `antigravity` agent, including terminal resume via `agy --resume {session}`. An existing custom `antigravity` agent configuration is replaced by the built-in definition.

## v0.3.0 - 2026-12-21

### Added

- `dg ticket history <id>` shows what happened to a ticket as one timeline, oldest first: each change of status, the start and end of each run, and events such as a merge, a forced accept or a title change. Each line has the time and a sentence.
- `dg agents install <agent>` installs the connector of a known agent (`claude` or `codex`) into the connectors directory of `dg`. Add `--dry-run` to see the npm command without running it.

### Changed

- `dg ticket merge` now merges when your checkout has uncommitted changes in files that the ticket's branch doesn't touch, the same as `git merge` does. Your changes stay in place. It still refuses when a file you changed is also changed by the branch, and it names those files.
- When `dg ticket merge` refuses because of uncommitted changes, the message now says that the changes are in the checkout of your project, not in "the worktree". Tools that read the error code get `checkout_dirty` for this refusal; `worktree_dirty` now means only the worktree of the ticket.

### Fixed

- `dg` now refuses a Git older than 2.38 with a message that names the version it found and the version it needs. It checks when you add a project, before a run starts, and before `dg ticket finish` and `dg ticket merge`. Before, an old Git let the agent do the work and then failed at the end with `fatal: unknown rev --write-tree`.

## v0.2.2 - 2026-12-03

### Fixed

- An agent can now call `dg` even when `dg` isn't on your PATH. Before, if you started `dg` by its full path from a shell without `dg` on the PATH, the agent of a run or of `dg ticket chat` couldn't run `dg ticket show` or `dg ticket finish`.

## v0.2.1 - 2026-12-02

### Added

- `dg` now keeps a history of events for each ticket. It records a merge with `dg ticket merge` (with the target branch and its new commit), an accept with `dg ticket accept --force`, a title change with `dg ticket edit --title`, and each dependency that `dg ticket depend` adds or removes.
- `dg` has its own connectors directory for each user, shared by all data directories. It is at `~/.local/share/delegator/connectors` on Linux and macOS (or under `XDG_DATA_HOME` if you set it), and at `%LOCALAPPDATA%\delegator\connectors` on Windows. `dg` looks for a connector there before it looks on the PATH.

### Changed

- `dg init` now installs a connector into the connectors directory, not into the global npm directory, so it doesn't need admin rights. It doesn't install a second copy of a connector that it already finds in the connectors directory or on the PATH. If npm is missing, the error names the package to install.
- The JSON output of the agents list is now an object with `connectors_dir` and `agents`, not an array. Each agent also shows the path where `dg` found it. Tools that read the old array shape must be updated.

### Fixed

- `dg init` can now install a connector when the global npm directory belongs to root, as it does with Node from nodejs.org on macOS or from a Linux system package. Before, the install failed with an `EACCES` error.

## v0.2.0 - 2026-11-30

### Added

- `dg ticket merge <id>` merges the tip of the local ticket branch into the default branch, so you can merge without leaving `dg`. It leaves the ticket ready, and it doesn't accept the ticket or push. It refuses with its own error and a next step when the ticket isn't ready, the work has already landed, the local branch is gone, the checkout isn't on the default branch, tracked files have uncommitted changes, or the branch conflicts. It stops Git after 60 seconds, and when a merge fails it undoes it. Over `dg rpc` it is the `ticket.merge` method.
- The actions in `ticket.show` now include `merge`. It says whether a merge applies and whether it is available, and when it isn't available it gives the reason `dg ticket merge` would give.
- `dg ticket show` and the inbox now say when the work of a ready ticket has landed in the default branch. `dg ticket show` writes a `landed` row and the text inbox marks the row "merged". Over `dg rpc`, `ticket.show` and the inbox rows have a `landed` field. It is true or false for a ready ticket with a commit and null otherwise.
- `dg ticket finish` records the commit the ticket branched from. `dg ticket show` writes it as a `base` row, and `ticket.show` returns it as `base`.
- `dg ticket diff` and the diff action of `ticket.show` now work for a done ticket. They show the recorded change from its base commit to its commit, even after the worktree and branch are gone.
- `dg ticket finish` keeps the finished commit under a private ref. After a squash merge and deletion of the ticket branch, Git doesn't prune it, so you can still review the ticket. Several Delegator instances can share one repository without overwriting each other's refs.
- `dg project add --init` makes a folder into a repository and registers it. It runs `git init` when needed and makes a first commit that holds every file, with `.gitignore` honoured. Over `dg rpc` it is the `init` parameter of `project.add`.
- `--git-name` and `--git-email` on `dg project add --init` save a Git identity for a person who doesn't have one yet. They never overwrite a name or email that Git already has.
- `--dry-run` on `dg project add --init` lists the Git commands that `--init` would run, written with long options, and changes nothing.

### Changed

- `dg ticket accept` now accepts a ticket when its work has landed in the default branch, which includes after a rebase or a squash merge. It also works when the local branch was deleted. A ticket without a reported commit now needs `--force`. When Git can't make the check, for example because the project folder moved, accept says it couldn't check and shows the Git error. It no longer reports that the branch isn't merged.
- `dg ticket accept` now records the tip of the ticket branch as the ticket's commit, so the review of a done ticket includes commits added after finish.
- A ready ticket whose work has landed no longer gets a conflict check, and Delegator doesn't start a conflict run for it. Its `merges_cleanly` answer is null.

### Fixed

- `dg ticket finish` refuses a commit that the default branch already holds, and refuses the commit of the previous finish while a rerun is in progress. Before, a failed `git commit`, such as one stopped by a pre-commit hook, could make a ticket ready without new work to review.

## v0.1.1 - 2026-11-20

This section also holds the changes of v0.1.0, which was tagged but not published.

### Added

- `dg ticket diff [id]` opens the change of a ticket in the diff tool that Git is set up to use. Without an ID it opens the first ready ticket. `dg ticket show` reports whether a ticket can be reviewed this way.
- A ready ticket whose work the default branch has overtaken is marked in the inbox and in `dg ticket show`, so you learn about the conflict before you accept.
- When the default branch breaks a ready ticket, Delegator starts a run that merges the default branch into the ticket branch and fixes the conflicts. The new setting `resolve_conflicts` controls it. It is on by default, and each such run spends tokens, so set it to `false` to do the merge yourself.
- Agents can report findings that are outside their ticket, such as a bug in code they did not touch. A run now asks for them as `Finding:` trailers in its commit message.
- `dg agents` reports the ACP command that an agent is missing and the npm package that provides it.

### Changed

- `dg ticket finish` refuses a commit that conflicts with the default branch of the project. The agent is told to merge the default branch before it finishes.
- A restart after the session cache has expired (55 minutes after the last run, which fits Claude) starts a new agent session and no longer loads the old one.
- The Running group of the inbox is ordered by the start time of each run and no longer by ticket ID.
- The project is built and released with `just` instead of `make`. The `dg` commands are the same.

### Fixed

- A ticket whose branch name is already taken in the repository now gets a suffixed branch name. Before, the run failed with the raw Git error "a branch named ... already exists".
- A supervisor that died before it claimed a ticket left no trace. Its launch is now logged in `queue.log`.

## v0.0.15 - 2026-11-19

### Added

- `dg project rename` gives a project a name, so two repositories with the same directory name can be told apart. The ticket rows of `dg ticket list`, `dg ticket search` and the inbox show that name.
- `dg project archive` takes a project out of the lists without deleting it, and `dg project restore` brings it back. An archived project refuses new work: `dg ticket create` and `dg project add` fail for its repository.
- `dg ticket move` takes more than one ticket ID, and the tickets land together as one block.
- The runs of a ticket record the error that ended a run, so `dg ticket runs` can tell why a run failed.

### Changed

- Accept checks the ticket branch against the default branch of the project. Before, it checked against the branch that the main checkout had open.
- `dg rpc` results report which actions apply to a ticket (edit) and to each node of the dependency map (depend), so a client can enable the right buttons.

## v0.0.14 - 2026-11-19

### Added

- `dg rpc` results carry more for the desktop app: the runs of an inbox ticket, the dependency graph from `ticket.map`, the registered agents with their models, the minimum of each integer setting, and the data directory in the version result.
- `dg ticket show` reports whether each of accept, cancel, restart and chat can run on a ticket, and the reason when it cannot. The reason for a refused chat says what to do about it.

### Changed

- A Failed ticket now counts against the `runs` limit and the per-project run limit, because it keeps its branch, worktree and session until you restart or cancel it.

## v0.0.13 - 2026-11-19

### Added

- `dg project add` registers a repository as a project before any ticket exists for it, and `dg project list` lists the projects in path order.
- `dg ticket rerun`, which the agent inside `dg ticket chat` runs to mark its ticket as Running again while it works on a change.
- `dg ticket chat` warns against sending the Claude Code session to the background with `/background`, and `dg ticket finish` records the forked session if that happens.

### Changed

- `dg run` moved to `dg ticket run`.
- `dg config set default_model` checks the model against the models of the default agent and refuses one it doesn't offer, or an agent that offers no model choice. Changing `default_agent` clears a `default_model` that the new agent doesn't offer.
- `dg ticket create` refuses a repository without a commit.
- `dg init` asks to install a missing ACP adapter with yes as the default.
- The inbox reports the full dependency relationships of each ticket.

### Fixed

- A run that failed while it set up the agent session now writes the reason to the run log, and `dg ticket chat` points to that log and no longer says the ticket has not run yet.

## v0.0.12 - 2026-10-09

### Added

- `dg ticket runs <id>` lists every run of a ticket, newest first.
- `dg queue pause` and `dg queue start` control the queue.
- `dg ticket chat`, `dg ticket finish`, `dg ticket accept`, `dg ticket cancel`, `dg ticket restart`, `dg ticket move`, `dg ticket depend`, `dg ticket edit`, `dg ticket list`, `dg ticket search`, `dg ticket show` and `dg ticket map` are the new places of the commands that were at the root of `dg`. The old root commands still work but are deprecated.
- `dg rpc` publishes a result schema for every method, and the inbox, `show` and `list` results report dependencies and the length of the Done window.

### Changed

- `dg ticket` shows help only. Create a ticket with `dg ticket create`.

### Fixed

- Removing a dependency now starts the queued tickets it was holding back.
- `dg ticket chat` resumes a Codex session with the sandbox permissions that it needs.

## v0.0.9 - 2026-10-06

This section also holds the changes of v0.0.7 and v0.0.8, which were tagged but not published.

### Added

- Optional usage reports (telemetry). `dg init` asks at its end whether to share usage data, and `dg config set telemetry true|false` changes the answer. Nothing is sent until you consent, and the reports carry counts per whole day. The privacy notice describes what a report holds.
- The setting `default_model` selects the model of new runs. `dg ticket restart --model` chooses a model for one run, and a restart otherwise keeps the model that the session recorded.
- The installer adds `dg` to the PATH of your shell.

### Changed

- `dg config` shows the settings as a bordered table.
- `dg init` puts the usage question last and spaces the sections out.
- Accept checks that the branch is merged and that the worktree is clean before it marks the ticket Done. A worktree that is already gone counts as removed.

### Fixed

- `dg config set runs` and `dg config set max_runs_per_project` start queued tickets at once when the new value makes room.
- `dg chat` works again in the cache directory of a project.

## v0.0.6 - 2026-09-30

### Fixed

- `dg init` finds ACP adapters that are outside the PATH.

## v0.0.5 - 2026-09-30

### Added

- The Windows installer takes the options `-Version`, `-InstallDir`, `-NonInteractive` and `-Help`, replaces an installed `dg.exe` safely, and restores the old one if the upgrade fails.
- After an interactive install on Windows, the installer starts `dg init`. `DG_NON_INTERACTIVE` skips it.

### Fixed

- `dg map` places each ticket under its deepest dependency, so a branch stays together and no ticket becomes a root by mistake.
- `dg` works on Windows when the data directory is on a drive path such as `C:\`.

## v0.0.4 - 2026-09-29

### Added

- A native PowerShell installer for Windows. It installs the latest release for amd64 or arm64 into your user directory, verifies the checksum, and adds `dg` to your PATH. The release publishes `install.ps1` next to `install.sh`.

## v0.0.3 - 2026-09-29

This release only repaired the release process: simpler asset names and checksums, and newer GitHub Actions in the build and publish workflows.

## v0.0.2 - 2026-09-28

This section also holds the changes of v0.0.1, which was tagged but not published. It is the first published release.

### Added

- `dg ticket` adds a ticket to the queue of a project, with a title and prose from arguments, `--body-file` or `$EDITOR`. Each ticket gets its own Git branch and worktree.
- `dg` shows the inbox in three groups: running, ready for review and done.
- `dg list`, `dg search`, `dg show` and `dg map` read tickets and their dependencies. `dg edit`, `dg move` and `dg depend` change a queued ticket.
- `dg start` and `dg pause` control the queue. A ticket starts by itself when capacity allows, and a ticket waits for the tickets that it depends on.
- Agents run through the Agent Client Protocol, including Claude Code and Codex. `dg agents` lists them and `dg init` sets one up.
- `dg finish` records the commit of a run, `dg accept` merges the work and removes the worktree, `dg cancel` stops a ticket, `dg restart` runs a failed ticket again, and `dg chat` continues a session in the terminal.
- `dg config` shows and changes the settings, such as the number of runs at once and the default agent.
- `dg rpc` runs a command from a JSON-RPC request, with discovery through OpenRPC.
- `dg version`, and release builds for Linux, macOS and Windows with an `install.sh` installer.
