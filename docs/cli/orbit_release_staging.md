## orbit release staging

Open the pull request that stages main into release

### Synopsis

Opens a pull request from main into the long-lived release branch when none is open, and prints its URL. It never merges: merge it with 'orbit pr merge <n> --method merge'. The release branch must already exist on origin; the command refuses otherwise.

```
orbit release staging <repo> [flags]
```

### Options

```
  -h, --help   help for staging
      --json   Print the result as a JSON envelope
```

### Options inherited from parent commands

```
      --config string     Custom path to Orbit CLI configuration file
      --manifest string   Path to workspace.yaml
```

### SEE ALSO

* [orbit release](orbit_release.md)	 - Inspect and promote release pull requests and demo branches

