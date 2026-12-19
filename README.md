# Cerera Blockchain

[![Go](https://github.com/MVerseZ/cerera/actions/workflows/go.yml/badge.svg)](https://github.com/MVerseZ/cerera/actions/workflows/go.yml)
[![Go Version](https://img.shields.io/badge/go-1.27-blue?logo=go)](https://golang.org/dl/)
[![License: GPL v2](https://img.shields.io/badge/license-GPL--v2-blue)](https://www.gnu.org/licenses/old-licenses/gpl-2.0.html)
[![GitHub stars](https://img.shields.io/github/stars/MVerseZ/cerera?style=flat)](https://github.com/MVerseZ/cerera/stargazers)
[![GitHub forks](https://img.shields.io/github/forks/MVerseZ/cerera?style=flat)](https://github.com/MVerseZ/cerera/network/members)
[![GitHub issues](https://img.shields.io/github/issues/MVerseZ/cerera)](https://github.com/MVerseZ/cerera/issues)
![Platform](https://img.shields.io/badge/platform-linux%20%7C%20windows%20%7C%20macos-lightgrey)

Cerera is a high-performance blockchain platform built in Go, designed for scalability, security, and developer-friendly features.

## Features

- **High Performance**: Optimized for high transaction throughput with Prometheus metrics
- **Secure Transactions**: Post-quantum ML-DSA-44 (FIPS 204) signatures and BIP32/BIP39 HD wallet support
- **ICENet Protocol**: Custom P2P networking layer built on libp2p with DHT, gossip, and block sync
- **Pallada VM**: Stack-based virtual machine for smart contract execution (EVM-compatible opcodes; not enabled in the public alpha — see [Pallada VM](#pallada-vm))
- **Faucet System**: Built-in faucet with rate limiting and security controls
- **Account Management**: Comprehensive account system with mnemonic restore support
- **Storage Layer**: Efficient storage with Merkle tries and persistent/in-memory modes

## Architecture

```
cerera/
├── cmd/
│   ├── accountlen/        # Dev utility: account serialization length checks
│   ├── cerera/            # Main blockchain node entry point
│   └── cereractl/         # Command-line management tool
├── core/                  # Core blockchain primitives
│   ├── account/           # Account model
│   ├── address/           # Address type and helpers
│   ├── backup/            # Node data backup/restore (zip-slip safe)
│   ├── block/             # Block structure, genesis, hash validation
│   ├── chain/             # Canonical chain storage, indexes, fork handling
│   ├── common/            # Shared types and math utilities
│   ├── crypto/            # Cryptographic functions (incl. ML-DSA)
│   ├── events/            # Node event bus types
│   ├── params/            # Chain parameters (rewards, faucet limits)
│   ├── pool/              # Transaction mempool
│   ├── ports/             # Internal interfaces
│   ├── storage/           # Persistent vault state (pogreb-backed)
│   └── types/             # Core data types (transactions, Merkle trie)
├── gigea/                 # Consensus engine and sync manager
├── icenet/                # ICENet P2P protocol layer
│   ├── consensus/         # BFT voting, validator set, view change
│   ├── fork/              # Fork detection, orphans, branch comparison
│   ├── metrics/           # Network-level Prometheus metrics
│   ├── nat/               # NAT traversal helpers
│   ├── peers/             # Peer manager
│   ├── protocol/          # Wire protocol and messages
│   ├── service/           # Service provider adapter
│   └── sync/              # Block synchronization
├── internal/              # Internal implementation packages
│   ├── cli/               # Node flag and config parsing
│   ├── coinbase/          # Coinbase rewards and staking economics
│   ├── logger/            # Zap-based logging with file rotation
│   ├── message/           # P2P message types
│   ├── network/           # HTTP/JSON-RPC/WebSocket server, rate limiting
│   ├── node/              # Node assembly and lifecycle
│   ├── observer/          # Event observer/bus
│   ├── rpc/               # Service handlers (account, chain, pool)
│   ├── run/               # Node runtime wiring
│   ├── service/           # Service registry and provider interface
│   ├── validation/        # Transaction and block validation rules
│   └── validator/         # State transition executor, transaction RPC
├── miner/                 # PoW mining worker and block assembly
├── pallada/               # Pallada smart contract VM
│   └── examples/          # VM usage examples
├── config/                # Node configuration
├── deployments/           # Docker Compose, Prometheus, Grafana, nginx configs
├── docs/                  # Architecture docs, transaction flow, whitepaper
├── grafana/               # Grafana provisioning
├── scripts/               # CI helper scripts (core import checks)
└── tests/                 # Integration test scripts (Python)
```

## Installation

### Prerequisites

- Go 1.27.0 or later
- Git
- GNU Make (optional; `Makefile` targets can also be run with plain `go` commands)

### Build from Source

```bash
# Clone the repository
git clone https://github.com/MVerseZ/cerera.git
cd cerera

# Build the main node
go build ./cmd/cerera

# Build the CLI tool
go build ./cmd/cereractl
```

## Quick Start

### Running a Node

```bash
# Start with default settings
./cerera

# Start with custom port and HTTP API on port 9090
./cerera -port=31001 -http=9090

# Start with TLS enabled and disk storage
./cerera -s -mem=false

# Start without mining
./cerera -miner=false
```

### Command Line Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `-port` | string | `"31000"` | P2P port for ICENet connection |
| `-key` | string | `""` | Path to PEM private key file |
| `-mode` | string | `"server"` | Operation mode: `server`, `client`, or `p2p` |
| `-http` | int | `8080` | HTTP server port for API endpoints |
| `-miner` | bool | `true` | Enable/disable block mining |
| `-mem` | bool | `false` | In-memory storage (`true`) vs disk (`false`); with `--data-dir` a persisted `IN_MEM` value is reset to disk unless `-mem` is passed |
| `-data-dir` | string | `""` | Data directory for `chain.dat`, `vault/`, and `config.json` (also `CERERA_DATA_DIR`) |
| `-s` | bool | `false` | Enable HTTPS (TLS); overrides `SEC.HTTP.TLS` only when passed explicitly |
| `-log-level` | string | `"info"` | Log level: `debug`, `info`, `warn`, `error` (also `CERERA_LOG_LEVEL`) |
| `-log-file` | string | `<data-dir>/logfile` | Path to the log file |
| `-log-max-size` | int | `100` | Maximum log file size in MiB before rotation |
| `-log-max-backups` | int | `3` | Number of rotated log files to keep (older compressed archives are removed) |

## Joining the Public Testnet

Public alpha testnet parameters: chain ID **133707331**, P2P port **31100**.

Bootstrap nodes are announced per release. To join a network, provide its seed nodes via the `SEED_NODES` environment variable (comma-separated libp2p multiaddrs **including the `/p2p/<PeerID>` suffix**):

```bash
SEED_NODES="/ip4/<seed-host>/tcp/31100/p2p/<seed-peer-id>" ./cerera --data-dir ./data --port 31100
```

Without seed nodes the node starts isolated and prints a warning — it will not connect to any network. `SEED_NODES` is written into `config.json` on first start. Node operators can copy their own full multiaddr (with `/p2p/<PeerID>`) from the `"addresses"` field in the startup log.

Regular public nodes should set `"FAUCET": {"Enabled": false, "SignerAddress": "<alpha-faucet-address>"}` in `config.json` (the operator announces the alpha faucet address). Only the node holding the faucet key enables the faucet RPC. All nodes must run the same `ChainID` (`133707331`); the node refuses to start if an existing `config.json` specifies a different chain ID.

For public validator/seed nodes, keep `ICE_DEV_VALIDATORS=0` and set `ICE_VALIDATORS` to the comma-separated libp2p peer IDs of the authorized alpha validators. In this mode only the deterministic proposer for `(height, view)` proposes blocks, `PrePrepare` and `ViewChange` messages are signature-checked, and peer account broadcasts are ignored (all balances are derived from canonical block replay, including on `--miner=false` nodes).

## Configuration

Cerera generates configuration automatically on startup. You can also provide a JSON config file. The public alpha testnet uses chain ID **133707331** — do not change it if you want to join the public network.

```json
{
  "Chain": {
    "ChainID": 133707331,
    "Path": "./chain.dat"
  },
  "NetCfg": {
    "ADDR": "0x...",
    "PRIV": "-----BEGIN PRIVATE KEY-----..."
  },
  "POOL": {
    "MaxSize": 65536
  },
  "FAUCET": {
    "Enabled": false,
    "MinAmount": 1,
    "MaxAmount": 1000,
    "CooldownHours": 1,
    "SignerAddress": ""
  },
  "IN_MEM": false,
  "AUTOGEN": true,
  "SEC": {
    "HTTP": {
      "TLS": false,
      "TLSCert": "",
      "TLSKey": "",
      "AllowedOrigins": [],
      "AuthToken": "",
      "BindAddr": "127.0.0.1",
      "AllowUnsafeRPC": false,
      "RateLimitRPS": 20,
      "RateLimitBurst": 40,
      "TrustedProxy": ""
    }
  }
}
```

## Faucet System

Cerera includes a built-in faucet for testing and development. Faucet drops are **on-chain transactions** (`FaucetTxType`): the faucet node signs a mint transaction, gossips it through the mempool, and miners include it in a block. Balances are credited only when the block is applied, so all nodes and replays converge to the same state root.

- **Signer**: `FAUCET.SignerAddress` must be set to the hex address of the key held by the designated faucet node (use a dedicated key, distinct from the node identity key). **All nodes in the network must use the same `FAUCET.SignerAddress`** in `config.json` so they can validate faucet mint transactions in blocks.
- **Dedicated key**: set `FAUCET.KeyPath` (or the `FAUCET_KEY_PATH` environment variable) to a PEM file holding the faucet private key, so the faucet node signs mints with a key separate from its identity key. The node refuses to start if the key address does not equal `FAUCET.SignerAddress`. Without `KeyPath`, the faucet node signs with its identity key (legacy behavior). Keep the key file at permissions `0600`.
- **Public nodes**: set `"FAUCET": {"Enabled": false, "SignerAddress": "<faucet-address>"}` in `config.json` on regular/public nodes — only the faucet node serves `cerera.account.faucet`.
- **Rate Limiting**: Maximum 1 request per hour per recipient address (also rejects requests already pending in the mempool).
- **Amount Limits**: 1–1000 tokens per request (at most 32 faucet transactions per block).
- **Response**: returns the signed faucet transaction hash; query `cerera.transaction.get` after mining to confirm inclusion.

```bash
curl -X POST http://localhost:8080/ \
  -H "Content-Type: application/json" \
  -d '{
    "jsonrpc": "2.0",
    "method": "cerera.account.faucet",
    "params": ["0x...", "10"],
    "id": 1
  }'
```

## JSON-RPC API

Cerera exposes a [JSON-RPC 2.0](https://www.jsonrpc.org/specification) API over HTTP. Methods are routed through an internal service registry using the namespace `cerera.<service>.<method>`.

### Endpoint

```
POST http://localhost:<http-port>/
Content-Type: application/json
```

The HTTP server listens on the port from `-http` (default `8080`). In Docker Compose stacks, node1 is usually mapped to port `1337`. Integration tests often call `http://localhost:1337/app`; the server registers a catch-all handler on `/`, so both `/` and `/app` work.

WebSocket ping/pong is available at `GET /ws`.

Prometheus metrics: `GET /metrics`.

Browser cross-origin access is configured with `SEC.HTTP.AllowedOrigins` in `config.json`. An empty list allows same-origin requests only.

**Protecting the API (production):** by default the HTTP listener binds to `127.0.0.1` with rate limiting enabled (`20` RPS, burst `40`) and the faucet disabled. For any node exposed beyond localhost, set:

- `SEC.HTTP.AuthToken` — requires an `Authorization: Bearer <token>` header on RPC and `/ws` requests (`/metrics` stays open for Prometheus). Requests without a valid token get HTTP 401. Without `AuthToken` on a non-loopback listener, administrative methods (`account.create`, `account.restore`, `account.verify`, `transaction._create`, `transaction.send`, `pool.removeFromPool`) are refused unless `SEC.HTTP.AllowUnsafeRPC` is explicitly set to `true` (not recommended).
- `SEC.HTTP.BindAddr` — defaults to `"127.0.0.1"` to accept only local connections (put nginx/Caddy with auth or TLS in front for remote access).
- `SEC.HTTP.RateLimitRPS` / `SEC.HTTP.RateLimitBurst` — per-client-IP token bucket on the JSON-RPC and WebSocket endpoints (`0` disables; default is `20` RPS / burst `40`). By default the client IP is taken from the connection address. Behind a local reverse proxy (such as nginx on the same host), set `SEC.HTTP.TrustedProxy` (e.g. `"127.0.0.1"`) to honor `X-Forwarded-For` only from that peer; untrusted peers cannot spoof it. `/metrics` is never limited.
- When running behind nginx (`deployments/nginx/cerera.conf`), you can also enforce TLS and request rate limiting (`limit_req`) at the proxy and protect `/grafana/` and `/prometheus/` with basic auth.
- `SEC.HTTP.TLS: true` with `server.crt`/`server.key` in the working directory (override the paths with `SEC.HTTP.TLSCert` / `SEC.HTTP.TLSKey`), or terminate TLS at the reverse proxy.

### Request format

```json
{
  "jsonrpc": "2.0",
  "method": "cerera.chain.height",
  "params": [],
  "id": 1
}
```

### Response format

Success:

```json
{
  "jsonrpc": "2.0",
  "result": 42,
  "id": 1
}
```

Errors are returned as JSON-RPC error objects with HTTP 200. Parse errors use `-32700`, invalid requests `-32600`, unknown methods `-32601`, invalid parameters `-32602`, and internal errors `-32603`.

### Services overview

| Namespace | Internal service | Purpose |
|-----------|------------------|---------|
| `cerera.account.*` | Vault | Wallets, balances, faucet |
| `cerera.chain.*` | Chain | Blocks, height, chain info |
| `cerera.transaction.*` | Validator | Send and query transactions |
| `cerera.pool.*` | Mempool | Pending transactions, gas limits |

**Chain vs account data:** `cerera.chain.*` reflects the canonical blockchain and should match on synced nodes. `cerera.account.*` reads the local vault (each node has its own identity address plus merged peer accounts). For multi-node checks, compare `chain.height` and head block hash; use `account.getBalance` for a specific address rather than comparing full `getAll` snapshots.

Full request/response examples: [API.md](API.md).

---

### Account service — `cerera.account.*`

Local vault operations. Amounts are in **CER** (decimal strings recommended for faucet).

| Method | Params | Returns | Description |
|--------|--------|---------|-------------|
| `getAll` | `[]` | `map[address]balance` | All accounts in the local vault |
| `getCount` | `[]` | `int` | Number of accounts |
| `getTotalSupply` | `[]` | `*big.Int` | Sum of vault balances |
| `getBalance` | `[address]` | `*big.Int` | Balance for one address (`0` if missing) |
| `create` | `[passphrase]` | `{address, priv, pub, mnemonic}` | Create a new HD wallet account |
| `restore` | `[mnemonic, passphrase]` | `{address, priv, pub}` | Restore from mnemonic |
| `verify` | `[address, passphrase]` | `bool` | Check address + passphrase |
| `faucet` | `[address, amount]` | `txHash` | Enqueue on-chain mint transaction (string `"10.5"` or number) |
| `inputs` | `[address]` | `map[hash]amount` | UTXO-style inputs for an account |

**Example — create account and check balance:**

```bash
curl -s http://localhost:8080/ -H "Content-Type: application/json" -d '{
  "jsonrpc":"2.0","method":"cerera.account.create","params":["secret"],"id":1
}'

curl -s http://localhost:8080/ -H "Content-Type: application/json" -d '{
  "jsonrpc":"2.0","method":"cerera.account.getBalance","params":["0x..."],"id":2
}'
```

---

### Chain service — `cerera.chain.*`

Read-only blockchain data (same on all synced nodes).

| Method | Params | Returns | Description |
|--------|--------|---------|-------------|
| `height` | `[]` | `int` | Current block height |
| `getCurrentHeight` | `[]` | `int` | Same as `height` |
| `getChainId` | `[]` | `int` | Chain ID |
| `getInfo` | `[]` | `BlockChainStatus` | `{total, latest, size, avgTime, txs, gas, gasPrice, difficulty, chainWork}` |
| `getLatestBlock` | `[]` | `Block` | Current head block |
| `getBlockByIndex` | `[height]` | `Block` | Block by index (0-based height) |
| `getBlockByHash` | `[hash]` | `Block` | Block by hash hex string |

**Example — get height and head block:**

```bash
curl -s http://localhost:8080/ -H "Content-Type: application/json" -d '{
  "jsonrpc":"2.0","method":"cerera.chain.height","params":[],"id":1
}'

curl -s http://localhost:8080/ -H "Content-Type: application/json" -d '{
  "jsonrpc":"2.0","method":"cerera.chain.getBlockByIndex","params":[0],"id":2
}'
```

---

### Transaction service — `cerera.transaction.*`

Handled by the validator. Transactions are signed locally and queued in the mempool.

| Method | Params | Returns | Description |
|--------|--------|---------|-------------|
| `send` | `[privKey, toHex, amount, gas, msg]` | `txHash` | Sign with PEM private key, enqueue for mining |
| `get` | `[txHash]` | `{hash, from, to, value, gas, data}` | Look up a confirmed transaction |
| `getNextNonce` | `[address]` | `int` | Next usable nonce (account nonce plus pending pool transactions) |
| `stake` | — | `null` | Reserved (not implemented) |

**`send` parameters:**

1. `privKey` — PEM-encoded private key (`priv` from `account.create` / `account.restore`)
2. `toHex` — recipient address hex string
3. `amount` — transfer amount (float, in CER)
4. `gas` — gas limit (float)
5. `msg` — optional message string; its size counts toward the block limits (at most 1024 transactions and 8 MiB of wire size per block)

Nonce is assigned automatically. Minimum gas price comes from `cerera.pool.minGas`.

**Example — send a transfer:**

```bash
curl -s http://localhost:8080/ -H "Content-Type: application/json" -d '{
  "jsonrpc":"2.0",
  "method":"cerera.transaction.send",
  "params":["-----BEGIN PRIVATE KEY-----\n...","0xRecipient...",1.0,21000,"hello"],
  "id":1
}'
```

---

### Pool service — `cerera.pool.*`

Mempool inspection and mining helpers.

| Method | Params | Returns | Description |
|--------|--------|---------|-------------|
| `getInfo` | `[]` | `MemPoolInfo` | `{size, bytes, usage, maxMempool, mempoolminfee, unbroadCastCount, hashes, txs}` |
| `minGas` | `[]` | `float64` | Minimum gas price |
| `getPendingTransactions` | `[]` | `[GTransaction, ...]` | All pending txs |
| `getTransaction` | `[txHash]` | `GTransaction` | Pending tx by hash |
| `sendRawTransaction` | `[signedTxJson]` | `txHash` | Submit a pre-signed legacy transaction |
| `getTopN` | `[n]` | `[GTransaction, ...]` | Top-N txs by fee |
| `getMiningPackage` | `[n]` | `[GTransaction, ...]` | CPFP-aware package for block assembly |
| `removeFromPool` | `[txHash]` | `bool` | Remove a pending tx |

---

### Typical workflow

```bash
# 1. Create account
cerera.account.create ["passphrase"]

# 2. Fund via faucet
cerera.account.faucet ["0x...", "100"]

# 3. Send transaction
cerera.transaction.send [privKey, "0x...", 10.0, 21000, "payment"]

# 4. Wait for mining, then verify on chain
cerera.chain.height []
cerera.transaction.get ["0xTxHash..."]

# 5. Check mempool while waiting
cerera.pool.getInfo []
```

### Error messages

| Message | Meaning |
|---------|---------|
| `service <name> not found` | Unknown namespace or service not registered |
| `method <name> not found in <service>` | Method name typo or not exposed |
| `invalid parameters for create` | Wrong number/types of params |
| `negative gas or value` | Invalid gas or amount |
| `parameter type mismatch for send` | Wrong parameter types in `transaction.send` |
| `invalid signing key` | PEM private key could not be decoded |
| `faucet signer is not configured` | Node has no `FAUCET.SignerAddress` configured |
| `faucet cooldown period not expired` | Recipient already received or requested a drop recently |

## Pallada VM

Cerera includes **Pallada** — a stack-based virtual machine for smart contract execution. It implements EVM-compatible opcodes with a custom gas model.

> **Alpha status:** the VM and its gas model are implemented and unit-tested, but contract deployment/invocation transactions (`AppTxType`) are not yet enabled in the public mempool and block validation. The public alpha currently supports account management, faucet mints, and CER transfers.

Key features:
- 256-bit stack (max depth 1024)
- Linear byte-addressable memory (up to 1 MB)
- Persistent contract storage via `SLOAD`/`SSTORE`
- Inter-contract calls via `CALL`
- Gas metering for every operation

See [pallada/README.md](pallada/README.md) for full documentation.

## ICENet Protocol

**ICENet** is the custom P2P networking layer built on libp2p. It handles:

- Peer discovery via Kademlia DHT
- Block broadcasting via gossip pubsub
- Block synchronization between nodes
- Distributed voting-based consensus

## Testing

```bash
# Run all tests
go test ./...

# Run specific package tests
go test ./core/block/...
go test ./core/pool/...
go test ./internal/coinbase/...
go test ./pallada/...
go test ./icenet/consensus/...

# Run with verbose output
go test -v ./...

# Run with coverage
go test -coverprofile=coverage.out ./...
go tool cover -html=coverage.out
```

Python integration test scripts are available in the `tests/` directory.

## Monitoring

Cerera exposes Prometheus metrics. Pre-built Grafana dashboards are available in `deployments/grafana/dashboards/`:

- Chain height and block size
- Pool size and transaction throughput
- ICENet connections, block sync, consensus rounds
- Miner hash rate and difficulty
- Validator signing success/error rates

## Security Features

- **Cryptographic Security**: Post-quantum ML-DSA-44 signatures (FIPS 204) over a canonical, length-prefixed digest binding `chainID`, `nonce`, gas price/limit, recipient, value, and payload
- **Consensus Integrity**: Recomputed PoW hash verification, parent difficulty checks, exact coinbase emission rewards, and deterministic proposer enforcement
- **Input Validation**: Nonce and minimum gas price enforced during both mempool admission and block execution
- **Rate Limiting**: Built-in protection against spam and abuse
- **HD Wallets**: BIP32/BIP39 mnemonic generation and restore

## Deployment

Docker Compose configurations for multi-node setups are available in `deployments/`.

Disk persistence and backup/restore: [deployments/PERSISTENCE.md](deployments/PERSISTENCE.md).

### Node Control Console

Run `cereractl` with no arguments to open the keyboard-driven node console. It shows node status, the latest block, and the transaction pool. Use `1`/`2`/`3` to switch views, `r` to refresh, `s` to start a local node, `x` to request a confirmed stop, and `q` to leave the console. Leaving the console keeps a node started by it running. Set the RPC port with `--http` (for example, `cereractl --http 9090`); a full `--endpoint` URL takes precedence.

Press `t` in the console to prepare a transfer from the node identity; enter the recipient and amount, review the sender/nonce, then confirm. The key is read from `ddddd.nodekey.pem` by default and never sent over RPC. Pass `--node-key` when the node uses another key file.

The console looks for a `cerera` executable beside itself. Pass `--node-bin` if it is elsewhere. `--endpoint` selects the JSON-RPC URL; local start uses its port and TLS scheme. `--data-dir`, `--node-key`, `--port`, `--http`, and `--miner` configure the process started by `s`. Process start/stop is available for local loopback endpoints and only stops a process started by this console; remote nodes are monitored over RPC.

```bash
cereractl --http 9090
cereractl tui --endpoint http://127.0.0.1:8080/
cereractl tui --refresh 1s
cereractl tui --node-bin ./cerera --data-dir ./data --port 31000 --http 8080 --miner=false
cereractl send --to 0x1234 --amount 1.25 --http 9090
```

`send` signs locally with the node key (default `ddddd.nodekey.pem`), displays the sender, recipient, amount, nonce, and chain ID, then asks for confirmation. Use `--node-key`, `--data-dir`, or `--endpoint` for non-default paths and endpoints. `--yes` skips the confirmation. Only the signed transaction is sent over RPC. If the node requires `SEC.HTTP.AuthToken`, pass `--auth-token <token>` to `send` or `tui`, or set the `CERERA_AUTH_TOKEN` environment variable. `backup`, `restore`, and `inspect` remain explicit non-interactive subcommands.

```bash
# Backup (node stopped)
cereractl backup --data-dir ./data --node-key ./ddddd.nodekey.pem --output backup.tar.gz

# Restore
cereractl restore --data-dir ./data --input backup.tar.gz --force
```

## Contributing

We welcome contributions! Please see [CONTRIBUTING.md](CONTRIBUTING.md) for guidelines.

1. Fork the repository
2. Create a feature branch
3. Make your changes with tests
4. Submit a pull request

## License

This project is licensed under the GNU General Public License v2.0 — see the [LICENSE](LICENSE) file for details.

## Support

- **Issues**: Report bugs and request features on GitHub
- **Documentation**: Check the `docs/` and `deployments/` directories

## Links

- [API reference (detailed examples)](API.md)
- [Multi-node smoke tests](deployments/CONSENSUS_SMOKE.md)
- [Pallada VM](pallada/README.md)

---

**Cerera** — Building the future of decentralized applications.
