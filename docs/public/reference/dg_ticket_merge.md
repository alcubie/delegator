# Alcubi Delegator CLI Reference: dg ticket merge

## dg ticket merge

Merge a ready ticket into the default branch.

### Synopsis

Merge the branch of a ready ticket into the default branch of its project, which must be checked out in the project directory. The merge uses the Git configuration of the person and doesn't push. The ticket stays ready; accept it afterwards.

```
dg ticket merge <id> [flags]
```

### Examples

```
  dg ticket merge 42
```

### Options

```
  -h, --help   help for merge
```

### Options inherited from parent commands

```
      --color mode        when to colour status values: always, never, or auto (terminals only) (default auto)
      --data-dir string   store all Delegator data in this absolute directory (default: the platform data directory)
```

### SEE ALSO

* [dg ticket](dg_ticket.md)	 - Work with tickets.
