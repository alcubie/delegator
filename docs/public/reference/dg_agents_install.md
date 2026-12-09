# Alcubi Delegator CLI Reference: dg agents install

## dg agents install

Install the connector of an agent

### Synopsis

Install the Agent Client Protocol (ACP) connector of a known agent into the shared connectors directory with npm, and record it. The output of npm passes through as npm writes it. With --dry-run, print the npm command and don't run it.

```
dg agents install <agent> [flags]
```

### Examples

```
  dg agents install claude
  dg agents install codex --dry-run
```

### Options

```
      --dry-run   print the npm command without running it
  -h, --help      help for install
```

### Options inherited from parent commands

```
      --color mode        when to colour status values: always, never, or auto (terminals only) (default auto)
      --data-dir string   store all Delegator data in this absolute directory (default: the platform data directory)
```

### SEE ALSO

* [dg agents](dg_agents.md)	 - List available Agent Client Protocol (ACP) commands
