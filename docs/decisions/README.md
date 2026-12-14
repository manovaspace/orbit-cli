# Orbit ADRs governing `orbit-cli`

Architecture Decision Records for the Orbit platform live in the Manova handbook (`handbook/docs/orbit/decisions/`). The decisions below govern `orbit` and `orbit-server`:

| ADR | Title | Status | Scope |
| --- | --- | --- | --- |
| [ADR-022](../../../../handbook/docs/orbit/decisions/022-gitignored-assets-on-r2.md) | Gitignored assets on Cloudflare R2 | Accepted | `orbit assets` R2 sync; keep `bin/` and `dist/` off git and R2 |
| [ADR-024](../../../../handbook/docs/orbit/decisions/024-staff-control-plane.md) | Staff control plane | Superseded by ADR-069 | Original thin HMAC `orbit staff` client boundary |
| [ADR-069](../../../../handbook/docs/orbit/decisions/069-identity.md) | Identity for product users and staff | Accepted | Staff via Keycloak/LLDAP + `orbit-staff`; `orbit-auth` for product users |
| [ADR-025](../../../../handbook/docs/orbit/decisions/025-orbit-cli-host-constraints.md) | Orbit CLI host constraints | Superseded by ADR-063 | Original Ubuntu LTS `amd64` + `zsh` fail-closed gate |
| [ADR-063](../../../../handbook/docs/orbit/decisions/063-macos-developer-hosts.md) | macOS developer hosts | Accepted | Ubuntu 24.04/26.04 LTS `amd64` + macOS (`arm64`/`amd64`) workstation support |
| [ADR-047](../../../../handbook/docs/orbit/decisions/047-cli-output-contract.md) | CLI output contract | Accepted | Typed `pkg/render` output, `--json` envelope, exit codes, and error hints |
| [ADR-058](../../../../handbook/docs/orbit/decisions/058-dev-port-allocation.md) | Dev port allocation | Accepted | 50-port contiguous block model (`orbit port`) |
| [ADR-065](../../../../handbook/docs/orbit/decisions/065-delivery.md) | Delivery and merge rules | Accepted | Topic-branch PRs, no direct `main` push, local hooks, GitHub-only CI |
| [ADR-075](../../../../handbook/docs/orbit/decisions/075-environments.md) | Environments | Accepted | Preview (`main`), staging (`release`), production (release tag) isolation |
| [ADR-076](../../../../handbook/docs/orbit/decisions/076-dev-stage-ci.md) | Dev-stage CI | Accepted | Local pre-push gate + release/bot PR CI + release-aware `orbit pr merge` |
| [ADR-090](../../../../handbook/docs/orbit/decisions/090-release-branch.md) | Release branch for staging and manual production | Accepted | Long-lived `release` staging branch (`orbit release staging` / `prod`) |
