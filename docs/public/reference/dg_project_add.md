# Alcubi Delegator CLI Reference: dg project add

## dg project add

Register a repository as a project.

### Synopsis

Register the Git repository at dir, or the current working directory, as a Delegator project, without adding a ticket to its queue. A repository that is already registered, including from a subdirectory or a linked worktree, returns the project already on record. With --init, a folder outside Git version control becomes a repository, and a repository without a commit gets one that holds every file of the folder that .gitignore does not exclude, with the message "Initial commit". A repository with a commit is added as it is. --init refuses when Git cannot name the author of a commit, and then it changes nothing. With --git-name and --git-email, given together and only with --init, it first saves them with git config --global as the identity of Git, for every project. A name or an email that Git already has stays as it is. With --dry-run, and only with --init, it changes nothing and lists the Git commands that --init would run, one per line. It needs Git 2.38 or later and refuses an older one.

```
dg project add [dir] [flags]
```

### Examples

```
  dg project add
  dg project add ~/projects/widget
  dg project add --init ~/projects/notes
  dg project add --init --git-name "Ada Lovelace" --git-email ada@example.com ~/projects/notes
  dg project add --init --dry-run ~/projects/notes
```

### Options

```
      --dry-run            list the Git commands that --init would run and change nothing, with --init
      --git-email string   save this as the Git user.email when Git has none, with --init
      --git-name string    save this as the Git user.name when Git has none, with --init
  -h, --help               help for add
      --init               make the folder a repository with a first commit when it is not one
```

### Options inherited from parent commands

```
      --color mode        when to colour status values: always, never, or auto (terminals only) (default auto)
      --data-dir string   store all Delegator data in this absolute directory (default: the platform data directory)
```

### SEE ALSO

* [dg project](dg_project.md)	 - Work with the registered projects.
