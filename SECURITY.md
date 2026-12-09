# Security Policy

## Supported Versions

Cerera is currently in alpha. Security fixes are provided for the latest
release only. Older tags receive no backports.

| Version        | Supported          |
| -------------- | ------------------ |
| 0.1.x (alpha)  | :white_check_mark: |
| < 0.1.0        | :x:                |

## Reporting a Vulnerability

**Please do not report security vulnerabilities through public GitHub issues.**

Report them privately via GitHub's
[private vulnerability reporting](https://github.com/MVerseZ/cerera/security/advisories/new)
for this repository. If private reporting is unavailable, open a public issue
asking to be contacted privately, **without describing the vulnerability**.

Include in your report, where possible:

- Affected version or commit
- Description of the issue and its impact
- Steps to reproduce or a proof of concept
- Suggested fix or mitigation (optional)

### What to expect

- **Acknowledgement** within 72 hours of your report.
- **Initial assessment** within 7 days (severity, impact, affected components).
- **Resolution timeline** depends on severity:
  - Critical (consensus failure, key compromise, loss of funds): fix or
    mitigation as fast as possible, target within 7 days.
  - High: target within 14 days.
  - Medium/Low: scheduled into the next alpha release.

We will keep you informed of progress and credit you in the advisory and
release notes unless you ask to remain anonymous.

### Scope

In scope:

- The node software in this repository (`cerera`, `cereractl`), including
  consensus, P2P layer (ICENet), JSON-RPC API, storage, and cryptography.
- Vulnerabilities in bundled dependencies that affect the node, including
  those listed in the repository's dependency graph.

Out of scope:

- Alpha software behavior documented as not production-ready (see README).
- Attacks requiring physical access to a node operator's machine.
- Issues in third-party infrastructure (hosting, DNS, Grafana/Prometheus)
  not caused by this codebase.

## Handling of Compromised Keys

Node keys and wallet private keys must never be committed to the repository.
If you believe a key has been exposed (e.g. via git history), treat it as
compromised: generate a new key and rotate it immediately. Reports of exposed
keys in the repository itself are valid security reports — please use the
private channel above.
