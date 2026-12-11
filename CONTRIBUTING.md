# Contributing to Cerera

Thank you for contributing to Cerera. This guide describes the local setup, testing requirements, and pull request workflow.

## Prerequisites

- **Go 1.27.0+** (see `go.mod`)
- **Git**
- **GNU Make** (optional — every target has a plain `go` equivalent)
- **Docker** (optional — for multi-node integration checks in `deployments/`)
- **Python 3.10+** with `requests` (optional — for scripts in `tests/`)

## Build and test

```bash
# Build node and CLI into ./bin/
make build
# Equivalent: go build ./...

# Run all checks used in CI (vet, import boundaries, race-enabled tests)
make ci
# Equivalent:
#   go vet ./...
#   go run ./scripts/check_core_imports.go
#   go test -race ./...

# Cross-compile release binaries into ./dist/
make release
```

### Multi-node smoke checks

```bash
docker compose -f deployments/docker-compose-3nodes.yml up -d --build node1 node2 node3
PYTHONIOENCODING=utf-8 python tests/check_3nodes.py
```

## Development guidelines

- **Test first:** add or update a failing unit test before changing behavior. Keep tests close to the code (`*_test.go` in the same package).
- **Core boundaries:** packages under `core/` must not import `internal/service`, `internal/coinbase`, or `internal/observer` (enforced by `scripts/check_core_imports.go`). Domain logic belongs in `core/`; wiring, RPC adapters, and process lifecycle belong in `internal/`.
- **Formatting and vet:** run `go fmt ./...` and `go vet ./...` before committing. Avoid unrelated drive-by refactors in the same PR.
- **Deterministic consensus:** never use wall-clock time, local randomness, or node-local state in block validation or state-root replay. Anything that changes `stateRoot` must be reproducible from the canonical chain on every node.
- **Secrets and data:** never commit private keys (`*.pem`, `Keys/`), node databases (`chain.dat`, `vault/`), or local `config.json`.

## Commit and pull request workflow

1. Fork the repository and create a topic branch (`git checkout -b feature/...`).
2. Make one logical change per pull request, including tests and documentation updates for new flags, config fields, or RPC behavior.
3. Write commit subjects in the imperative mood, optionally prefixed with the package scope (for example, `icenet: ...`, `config: ...`, `consensus, storage: ...`).
4. Ensure `make ci` passes locally.
5. Open a pull request describing the problem, the approach, and how you verified it.

## Reporting security issues

Do **not** open public GitHub issues for security vulnerabilities. Follow the private reporting process in [SECURITY.md](SECURITY.md).

If you cannot access GitHub, contact the maintainer via Telegram: `@TPAKTOP_DVP`.
