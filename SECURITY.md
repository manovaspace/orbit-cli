# Security Policy

## Supported versions

Security fixes apply to the latest commit on `main` and the latest semver release tag.

## Reporting a vulnerability

Please **do not** open a public GitHub issue for security reports.

Prefer one of:

1. [GitHub private vulnerability reporting](https://docs.github.com/en/code-security/security-advisories/guidance-on-reporting-and-writing/privately-reporting-a-security-vulnerability) on `manovaspace/orbit-cli` (Security → Report a vulnerability).
2. Contact maintainers via the security contact listed on the [manovaspace organization](https://github.com/manovaspace) profile.

Include affected version/commit, impact, reproduction steps, and any suggested fix. We aim to acknowledge reports within **7 days** and follow coordinated disclosure.

## Security expectations

- **No hardcoded secrets or credential flags:** Never commit tokens, passwords, private keys, or `.env` files. Never pass secrets or OTP codes on the command line or log them to stdout/stderr. Workstation `orbit` commands must never embed LLDAP or Stalwart admin credentials.
- **File permissions (`0600`):** Sensitive local configuration and vault files (`~/.config/orbit/owner.json`, `r2.env`, generated `.env`, and `config.yaml`) must be created with mode `0600` (owner read/write only). Commands must validate permissions and fail closed if permissions are looser than `0600`.
- **HMAC & 3-strike lockout:** Staff HTTP requests use HMAC-SHA256 (`X-Orbit-Timestamp`, `X-Orbit-Signature`), and admin OTP grants enforce a 3-attempt lockout.

## Scope

This policy covers `orbit-cli` source, release binaries, `install.sh`, and the `orbit-server` container image. Misconfiguration of your own deployment (weak secrets, exposed admin ports) is out of scope unless caused by unsafe defaults in this project.
