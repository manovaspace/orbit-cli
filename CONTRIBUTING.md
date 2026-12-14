# Contributing

Thanks for contributing to **orbit-cli**.

## Workflow (ADR-065)

1. Never commit or push directly to `main`. Every change lands on a topic branch (`feat/<name>`, `fix/<name>`, `refactor/<name>`, `docs/<name>`, `chore/<name>`) and reaches `main` through a GitHub pull request.
2. Keep pull requests focused on one change.
3. Use [Conventional Commits](https://www.conventionalcommits.org/) for commit messages and PR titles (`feat:`, `fix:`, `docs:`, `refactor:`, `chore:`, `test:`, with `!` for breaking changes). Squash PR titles drive automated releases via `release-please` (see [RELEASING.md](./RELEASING.md)).
4. No client-specific product names, secrets, or private host paths in code or docs.

## Local checks

Run the test, vet, and lint suite with `GOWORK=off` before pushing:

```bash
GOWORK=off go test ./...
GOWORK=off go vet ./...
golangci-lint run
```

See [TESTING.md](./TESTING.md) for the Tiered Criticality Matrix and subsystem verification recipes.

## Help, render, and doc parity rules

- **Help goldens (`cmd/orbit/testdata/help/`):** After intentionally changing flags or help text, regenerate with:
  ```bash
  GOWORK=off go test ./cmd/orbit -run TestHelpGolden -update
  ```
- **Render goldens (`pkg/render`, `cmd/orbit`):** After intentionally changing `pkg/render` text or JSON output, regenerate with:
  ```bash
  GOWORK=off go test ./pkg/render ./cmd/orbit -update-render
  ```
- **CLI docs parity (`cmd/orbit/doc_test.go`):** Keep `docs/cli/*.md` and `docs/cli/man/*.1` in sync with the Cobra command tree:
  ```bash
  GOWORK=off go run ./cmd/orbit doc -f markdown -o docs/cli
  GOWORK=off go run ./cmd/orbit doc -f man -o docs/cli/man
  ```
  Verify `GOWORK=off go test ./cmd/orbit -run TestDoc` passes (including man-page publication date parity).

## Security

Do not open public issues for security vulnerabilities — see [SECURITY.md](./SECURITY.md).

## License

By contributing, you agree that your contributions are licensed under the [MIT License](./LICENSE).
