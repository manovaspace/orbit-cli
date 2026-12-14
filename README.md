# orbit-cli

[![CI](https://github.com/manovaspace/orbit-cli/actions/workflows/ci.yml/badge.svg)](https://github.com/manovaspace/orbit-cli/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](https://opensource.org/licenses/MIT)

Orbit developer platform, workspace orchestrator, and infrastructure daemon (`orbit` and `orbit-server`).

## Binaries

- **`orbit` (`o`)** — Workstation CLI for multi-repo workspace orchestration (`setup`, `add`, `remove`, `sync`, `status`, `repair`), diagnostics (`doctor`), `.env` validation (`env`), 50-port block allocation (`port`), gitignored R2 assets (`assets`), local dev services (`up`, `down`, `dev`), PR/release delivery (`pr`, `release`), and HMAC `staff` / `invite` / `admin` commands.
- **`orbit-server`** — Standalone edge HTTP daemon for Stalwart SMTP gateways, out-of-band OTP challenges, administrator ownership verification, and developer claim provisioning.

## Supported hosts

- **Primary:** Ubuntu 24.04 / 26.04 LTS `amd64` (native or WSL2) with `zsh` or `bash`.
- **Workstation CLI on macOS:** `darwin` (`arm64` / `amd64`) is supported for workstation commands (`orbit setup`, `orbit up`, local development) and cross-compiled in releases. Server-only commands refuse on macOS.

## Quick start

### Install prebuilt binary

```bash
curl -fsSL https://orbit.manova.space/install.sh | bash
```

Installs into `~/.local/bin` by default (`ORBIT_INSTALL_DIR` overrides the target). Do not run `install.sh` as root (set `ORBIT_ALLOW_ROOT=1` only for binary-only root installs).

### Build from source

Requires Go `1.27.5` (see `go.mod`). Use `GOWORK=off` when building inside a multi-repo workspace whose root `go.work` pins an older Go version:

```bash
GOWORK=off go build -trimpath -ldflags="-s -w -X main.version=dev -X main.commit=$(git rev-parse --short HEAD) -X main.date=$(date -u +%Y-%m-%dT%H:%M:%SZ)" -o bin/orbit ./cmd/orbit
GOWORK=off go build -trimpath -ldflags="-s -w -X main.version=dev -X main.commit=$(git rev-parse --short HEAD) -X main.date=$(date -u +%Y-%m-%dT%H:%M:%SZ)" -o bin/orbit-server ./cmd/orbit-server
```

Run `orbit-server` locally in dev mode:

```bash
GOWORK=off go run ./cmd/orbit-server --dev --addr :8080 --smtp-host mail.manova.space --smtp-port 587
```

## Test and lint

```bash
GOWORK=off go test ./...
GOWORK=off go vet ./...
golangci-lint run
```

## Documentation

- Agent guide and non-negotiables: [AGENTS.md](./AGENTS.md)
- Contributing & golden tests: [CONTRIBUTING.md](./CONTRIBUTING.md)
- Testing strategy & Tier-1 invariants: [TESTING.md](./TESTING.md)
- Releasing & Conventional Commits: [RELEASING.md](./RELEASING.md)
- Security policy: [SECURITY.md](./SECURITY.md)
- Machine-readable `--json` contract: [docs/agent-json-contract.md](./docs/agent-json-contract.md)
- Generated CLI reference: [docs/cli/](./docs/cli/) (man pages in [docs/cli/man/](./docs/cli/man/))
- Governing Orbit ADRs: [docs/decisions/README.md](./docs/decisions/README.md)

## License

MIT — see [LICENSE](./LICENSE).
