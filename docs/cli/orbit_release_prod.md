## orbit release prod

Merge the open release pull request, or check a tag for production

### Synopsis

Without a tag, merges the open release pull request through the same gate as 'orbit pr merge'. For a Changesets library it then dispatches publish.yml; the owner still approves the npm-publish environment and the CLI never approves it. With a tag, checks that the tag exists on origin and is on release: a tag that is not on release is refused, and a tag on release exits 2 because no production deploy target is configured yet.

```
orbit release prod <repo> [tag] [flags]
```

### Options

```
      --allow-no-checks         Allow a release or Renovate pull request that reports no checks to merge
  -h, --help                    help for prod
      --json                    Print the result as a JSON envelope
      --method string           Merge method (merge, squash, rebase, rebase-merge) (default "merge")
      --override string         Merge despite failing checks and record the reason as a PR comment
      --wait-timeout duration   Maximum time to wait for release checks (default 20m0s)
```

### Options inherited from parent commands

```
      --config string     Custom path to Orbit CLI configuration file
      --manifest string   Path to workspace.yaml
```

### SEE ALSO

* [orbit release](orbit_release.md)	 - Inspect and promote release pull requests and demo branches

