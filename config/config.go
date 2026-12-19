package config

import (
	"crypto/mldsa"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/cerera/core/address"
	"github.com/cerera/core/common"
	"github.com/cerera/core/crypto"
	"github.com/cerera/core/params"
	"github.com/libp2p/go-libp2p/core/protocol"
)

const DefaultP2pPort = int(6116)
const DefaultRpcPort = int(1337)

// ChainIDFixed is the chain ID of the public alpha testnet. It is the single
// source of truth: config defaults, genesis and transaction signing all
// derive from it. Changing it creates a different chain.
const ChainIDFixed = int(133707331)

const (
	ChainFileName  = "chain.dat"
	VaultDirName   = "vault"
	ConfigFileName = "config.json"
)

type ChainConfig struct {
	ChainID int
	Path    string
	Type    string
}
type NetworkConfig struct {
	PID           protocol.ID
	P2P           int
	RPC           int
	ADDR          address.Address // address of running node
	PRIV          string          // private key of current running node
	PUB           []byte          // public key of current running node
	BootstrapIP   string          // bootstrap node IP address (deprecated, use SeedNodes)
	BootstrapPort string          // bootstrap node port (deprecated, use SeedNodes)
	SeedNodes     []string        // список seed nodes в формате multiaddr libp2p (например: "/ip4/192.168.1.6/tcp/31100") или "ip:port" (будет автоматически конвертирован)
	// Libp2p specific configuration
	BootstrapNodes []string // libp2p bootstrap nodes в формате multiaddr (например: "/ip4/192.168.1.6/tcp/31100/p2p/QmPeerID"). Если пусто, используется SeedNodes
	RelayNodes     []string // libp2p relay nodes в формате multiaddr для NAT traversal (опционально)
	RelayService   bool     // включить relay service: нода ретранслирует трафик для других (по умолчанию: false; не включать на публичных нодах без необходимости)
	DHTServerMode  bool     // включить DHT server mode для bootstrap узлов (по умолчанию: false, auto mode)
	EnableMDNS     bool     // включить mDNS discovery для локальной сети (по умолчанию: true)
}
type VaultConfig struct {
	MEM  bool
	PATH string
}
type PoolConfig struct {
	MaxSize int
}
type FaucetConfig struct {
	// Enabled controls the cerera.account.faucet RPC method. Unset (nil)
	// means enabled, so legacy config.json files keep the previous behavior.
	Enabled       *bool
	MinAmount     float64 // minimum amount per request (CER); 0 keeps the built-in default
	MaxAmount     float64 // maximum amount per request (CER); 0 keeps the built-in default
	CooldownHours float64 // per-address cooldown between requests, in hours; 0 keeps the built-in default
	// SignerAddress is the hex address authorized to sign on-chain faucet mint
	// transactions. Only the node holding this key serves the faucet RPC.
	SignerAddress string
	// KeyPath is the optional path to a dedicated PEM private key used to sign
	// faucet mint transactions, so any node can serve the faucet without its
	// identity key doubling as the faucet signer. The key address must equal
	// SignerAddress. Empty keeps the legacy behavior: the node identity key
	// signs mints on the node whose address equals SignerAddress. Can be set
	// via the FAUCET_KEY_PATH environment variable.
	KeyPath string
}

// IsEnabled reports whether the faucet RPC is enabled. A nil config or a nil
// Enabled flag means enabled (default), preserving legacy configs.
func (f *FaucetConfig) IsEnabled() bool {
	return f == nil || f.Enabled == nil || *f.Enabled
}

func boolPtr(b bool) *bool { return &b }

type HttpSecConfig struct {
	TLS            bool
	AllowedOrigins []string
	// AuthToken, when non-empty, requires an "Authorization: Bearer <token>"
	// header on the JSON-RPC and WebSocket endpoints. Metrics stay open for
	// Prometheus. When empty on a non-loopback listener, administrative RPC
	// methods are refused unless AllowUnsafeRPC is set.
	AuthToken string
	// BindAddr limits the HTTP listener to a specific interface
	// (e.g. "127.0.0.1" to accept only local connections, the default).
	// Empty binds all interfaces.
	BindAddr string
	// AllowUnsafeRPC explicitly permits key-bearing / wallet-admin RPC methods
	// on a non-loopback listener without AuthToken. Never enable on public nodes.
	AllowUnsafeRPC bool
	// TLSCert is the path to the PEM certificate file used when TLS is enabled.
	// Empty keeps the built-in default "./server.crt".
	TLSCert string
	// TLSKey is the path to the PEM private key file used when TLS is enabled.
	// Empty keeps the built-in default "./server.key".
	TLSKey string
	// RateLimitRPS limits requests per second per client IP on the JSON-RPC and
	// WebSocket endpoints (taken from the connection address, X-Forwarded-For is
	// not trusted). Default is 20 RPS; 0 disables rate limiting.
	// /metrics is never limited.
	RateLimitRPS float64
	// RateLimitBurst is the token bucket size for RateLimitRPS. 0 derives a
	// default from RateLimitRPS.
	RateLimitBurst int
	// TrustedProxy is the IP of a local reverse proxy (e.g. "127.0.0.1"). Only
	// when the direct peer matches this IP is X-Forwarded-For honored.
	TrustedProxy string
}
type Sec struct {
	HTTP HttpSecConfig
}

// main configuration struct
type Config struct {
	Vault   VaultConfig
	Chain   ChainConfig // chain config
	TlsFlag bool
	NetCfg  NetworkConfig // network config (p2p, inner address, keys)
	POOL    PoolConfig    // pool config
	FAUCET  FaucetConfig  // faucet RPC and limits
	SEC     Sec
	AUTOGEN bool   // auto generating blocks
	VERSION string // version field
	VER     int    // other version field
	Gossip  string
	IN_MEM  bool   // storage inmem?
	DataDir string `json:"DataDir,omitempty"` // root dir for chain.dat, vault/, config.json
}

func configFilePath(cfg *Config) string {
	if cfg != nil && cfg.DataDir != "" {
		return filepath.Join(cfg.DataDir, ConfigFileName)
	}
	return ConfigFileName
}

// ResolveDataDir returns the configured data directory or empty when unset.
func (cfg *Config) ResolveDataDir() string {
	if cfg == nil {
		return ""
	}
	return cfg.DataDir
}

// ResolveChainFile returns the absolute chain storage path.
func (cfg *Config) ResolveChainFile() string {
	if cfg == nil {
		return "./" + ChainFileName
	}
	if cfg.Chain.Path != "" && cfg.Chain.Path != "EMPTY" {
		return cfg.Chain.Path
	}
	if cfg.DataDir != "" {
		return filepath.Join(cfg.DataDir, ChainFileName)
	}
	return "./" + ChainFileName
}

// ResolveVaultDir returns the absolute vault (pogreb) directory path.
func (cfg *Config) ResolveVaultDir() string {
	if cfg == nil {
		return "./" + VaultDirName
	}
	if cfg.Vault.PATH != "" && cfg.Vault.PATH != "EMPTY" {
		return cfg.Vault.PATH
	}
	if cfg.DataDir != "" {
		return filepath.Join(cfg.DataDir, VaultDirName)
	}
	return "./" + VaultDirName
}

// ApplyDataDir configures chain/vault paths under a single directory and disables in-memory mode.
func (cfg *Config) ApplyDataDir(dir string) error {
	if cfg == nil {
		return fmt.Errorf("config is nil")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolve data dir: %w", err)
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	cfg.DataDir = abs
	cfg.Chain.Path = filepath.Join(abs, ChainFileName)
	cfg.Vault.PATH = filepath.Join(abs, VaultDirName)
	cfg.Vault.MEM = false
	cfg.IN_MEM = false
	return nil
}

func newDefaultConfig(seedNodes []string) *Config {
	return &Config{
		TlsFlag: false,
		POOL: PoolConfig{
			MaxSize: 256 * 256,
		},
		FAUCET: FaucetConfig{
			Enabled:       boolPtr(false),
			MinAmount:     1,
			MaxAmount:     1000,
			CooldownHours: 1,
		},
		Vault: VaultConfig{
			MEM:  false,
			PATH: "EMPTY",
		},
		SEC: Sec{
			HTTP: HttpSecConfig{
				TLS:            false,
				BindAddr:       "127.0.0.1",
				RateLimitRPS:   20,
				RateLimitBurst: 40,
			},
		},
		NetCfg: NetworkConfig{
			PID:            "/vavilov/1.0.0",
			BootstrapIP:    "",
			BootstrapPort:  "31100",
			SeedNodes:      seedNodes,
			BootstrapNodes: seedNodes,
			EnableMDNS:     true,
		},
		Chain: ChainConfig{
			ChainID: ChainIDFixed,
			Path:    "EMPTY",
			Type:    "VAVILOV",
		},
		VERSION: "ALPHA",
		VER:     1,
		Gossip:  "127.0.0.1:8091",
		IN_MEM:  false,
	}
}

func defaultSeedNodesFromEnv() []string {
	// Public testnet bootstrap nodes are announced per release. Until then the
	// default list is intentionally empty: set SEED_NODES to join a network.
	if envSeedNodes := os.Getenv("SEED_NODES"); envSeedNodes != "" {
		seedNodesList := []string{}
		for _, seed := range splitAndTrim(envSeedNodes, ",") {
			if seed != "" {
				seedNodesList = append(seedNodesList, seed)
			}
		}
		if len(seedNodesList) > 0 {
			fmt.Printf("[CONFIG] Using seed nodes from environment: %v\n", seedNodesList)
			return seedNodesList
		}
	}
	fmt.Printf("[CONFIG] WARNING: no seed nodes configured. Set the SEED_NODES environment variable (comma-separated multiaddrs, e.g. /ip4/<host>/tcp/31100) to join a network.\n")
	return []string{}
}

// applyFaucetKeyFromEnv overrides the dedicated faucet key path from the
// FAUCET_KEY_PATH environment variable.
func applyFaucetKeyFromEnv(cfg *Config) {
	if cfg == nil {
		return
	}
	if envKeyPath := os.Getenv("FAUCET_KEY_PATH"); envKeyPath != "" {
		cfg.FAUCET.KeyPath = envKeyPath
		fmt.Printf("[CONFIG] Using faucet key path from environment: %s\n", envKeyPath)
	}
}

// applyFaucetParams pushes configured faucet limits into core params so the
// vault enforces them; zero values keep the built-in defaults.
func (cfg *Config) applyFaucetParams() {
	if cfg == nil {
		return
	}
	params.SetFaucetLimits(
		common.FloatToBigInt(cfg.FAUCET.MinAmount),
		common.FloatToBigInt(cfg.FAUCET.MaxAmount),
		cfg.FAUCET.CooldownHours,
	)
}

// OpenConfig loads config.json from path or creates a new default config file.
func OpenConfig(configPath string) (*Config, error) {
	if configPath == "" {
		configPath = ConfigFileName
	}
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		cfg := newDefaultConfig(defaultSeedNodesFromEnv())
		applyFaucetKeyFromEnv(cfg)
		cfg.applyFaucetParams()
		if err := cfg.writeToFile(configPath); err != nil {
			return nil, err
		}
		return cfg, nil
	}
	cfg, err := ReadConfig(configPath)
	if err != nil {
		return nil, err
	}
	if dir := filepath.Dir(configPath); dir != "." && dir != "" {
		if abs, err := filepath.Abs(dir); err == nil {
			cfg.DataDir = abs
		}
	}
	if cfg.Chain.ChainID == 0 {
		cfg.Chain.ChainID = ChainIDFixed
		if err := cfg.writeToFile(configPath); err != nil {
			return nil, err
		}
	} else if cfg.Chain.ChainID != ChainIDFixed {
		return nil, fmt.Errorf("config chain ID %d does not match public alpha chain ID %d (remove or update %s)", cfg.Chain.ChainID, ChainIDFixed, configPath)
	}
	cfg.applyFaucetParams()
	applyFaucetKeyFromEnv(cfg)
	if cfg.FAUCET.KeyPath != "" && os.Getenv("FAUCET_KEY_PATH") != "" {
		_ = cfg.WriteConfigToFile()
	}
	applySeedNodesFromEnv(cfg)
	return cfg, nil
}

func applySeedNodesFromEnv(cfg *Config) {
	if cfg == nil {
		return
	}
	if envSeedNodes := os.Getenv("SEED_NODES"); envSeedNodes != "" {
		seedNodesList := []string{}
		for _, seed := range splitAndTrim(envSeedNodes, ",") {
			if seed != "" {
				seedNodesList = append(seedNodesList, seed)
			}
		}
		if len(seedNodesList) > 0 {
			cfg.NetCfg.SeedNodes = seedNodesList
			cfg.NetCfg.BootstrapNodes = seedNodesList
			fmt.Printf("[CONFIG] Updated seed nodes from environment: %v\n", seedNodesList)
			_ = cfg.WriteConfigToFile()
		}
	}
}

func GenerageConfig() (*Config, error) {
	return OpenConfig(ConfigFileName)
}

// splitAndTrim splits a string by separator and trims whitespace from each part
func splitAndTrim(s, sep string) []string {
	parts := []string{}
	for _, part := range strings.Split(s, sep) {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return parts
}
func (cfg *Config) SetPorts(rpc int, p2p int) {
	if rpc == -1 || rpc == 0 {
		cfg.NetCfg.RPC = DefaultRpcPort
	} else {
		cfg.NetCfg.RPC = rpc
	}
	if p2p == -1 || p2p == 0 {
		cfg.NetCfg.P2P = DefaultP2pPort
	} else {
		cfg.NetCfg.P2P = p2p
	}
	cfg.WriteConfigToFile()
}
func (cfg *Config) SetNodeKey(pemFilePath string) error {
	if pemFilePath == "" {
		// use dafault
		pemFilePath = "ddddd.nodekey.pem"
	}
	var currentNodeAddress address.Address
	var nodeK *mldsa.PrivateKey
	var ppk string
	{ // private key of node
		if _, err := os.Stat(pemFilePath); err == nil {
			keyBytes, err := os.ReadFile(pemFilePath)
			if err != nil {
				return err
			}
			ppk = string(keyBytes)
			nodeK, err = crypto.DecodePrivKey(ppk)
			if err != nil {
				return fmt.Errorf("parse node key %s: %w", pemFilePath, err)
			}
			ppk = crypto.EncodePrivateKeyToToString(nodeK)
			currentNodeAddress = crypto.PubkeyToAddress(nodeK.PublicKey())
		} else {
			nodeK, _ = crypto.GenerateAccount()
			currentNodeAddress = crypto.PubkeyToAddress(nodeK.PublicKey())
			ppk = crypto.EncodePrivateKeyToToString(nodeK)
			err := os.WriteFile(pemFilePath, []byte(ppk), 0600)
			if err != nil {
				return err
			}
		}
	}
	// Best-effort tighten permissions on pre-existing key files too, so
	// upgrades fix permissions on already deployed nodes.
	if err := os.Chmod(pemFilePath, 0600); err != nil {
		fmt.Printf("[CONFIG] warning: cannot chmod %s to 0600: %v\n", pemFilePath, err)
	}
	cfg.NetCfg.ADDR = currentNodeAddress
	cfg.NetCfg.PRIV = ppk
	cfg.NetCfg.PUB = crypto.EncodePublicKeyToByte(nodeK.PublicKey())

	cfg.WriteConfigToFile()
	return nil
}
func (cfg *Config) SetAutoGen(f bool) {
	if !cfg.AUTOGEN {
		cfg.AUTOGEN = false
	}
	cfg.AUTOGEN = f
	cfg.WriteConfigToFile()
}
func (cfg *Config) CheckVersion(version string, ver int) bool {
	return (cfg.VER == ver) && (cfg.VERSION == version)
}
func (cfg *Config) GetVersion() string {
	return fmt.Sprintf("%s-%d_VERSION", cfg.VERSION, cfg.VER)
}
func (cfg *Config) UpdateVaultPath(newPath string) {
	cfg.Vault.PATH = newPath
	cfg.WriteConfigToFile()
}
func (cfg *Config) UpdateChainPath(newPath string) {
	cfg.Chain.Path = newPath
	cfg.WriteConfigToFile()
}
func (cfg *Config) WriteConfigToFile() error {
	return cfg.writeToFile(configFilePath(cfg))
}

func (cfg *Config) writeToFile(path string) error {
	fileData, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, fileData, 0o600)
}
func (cfg *Config) SetInMem(p bool) {
	cfg.IN_MEM = p
	cfg.WriteConfigToFile()
}
func ReadConfig(filePath string) (*Config, error) {
	fileData, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read config from file: %v", err)
	}
	var cfg Config
	err = json.Unmarshal(fileData, &cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %v", err)
	}

	// Convert old format seed nodes to multiaddr format if needed
	cfg.convertSeedNodesToMultiaddr()

	return &cfg, nil
}

// convertSeedNodesToMultiaddr converts seed nodes from ip:port format to multiaddr format
func (cfg *Config) convertSeedNodesToMultiaddr() {
	// If BootstrapNodes is empty but SeedNodes has old format, convert them
	if len(cfg.NetCfg.BootstrapNodes) == 0 && len(cfg.NetCfg.SeedNodes) > 0 {
		converted := false
		newSeedNodes := make([]string, 0, len(cfg.NetCfg.SeedNodes))

		for _, seed := range cfg.NetCfg.SeedNodes {
			// Check if already in multiaddr format
			if len(seed) > 0 && seed[0] == '/' {
				// Already in multiaddr format
				newSeedNodes = append(newSeedNodes, seed)
			} else {
				// Convert ip:port to multiaddr format
				// Extract IP and port
				var ip, port string
				for i := len(seed) - 1; i >= 0; i-- {
					if seed[i] == ':' {
						ip = seed[:i]
						port = seed[i+1:]
						break
					}
				}

				if ip == "" {
					ip = seed
					port = "31100" // default port
				}

				multiaddrStr := fmt.Sprintf("/ip4/%s/tcp/%s", ip, port)
				newSeedNodes = append(newSeedNodes, multiaddrStr)
				converted = true
			}
		}

		if converted {
			cfg.NetCfg.SeedNodes = newSeedNodes
			cfg.NetCfg.BootstrapNodes = newSeedNodes
			cfg.WriteConfigToFile() // Save converted config
		}
	}
}
