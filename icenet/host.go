package icenet

import (
	"context"
	"crypto/ed25519"
	"crypto/mldsa"
	"fmt"

	"github.com/cerera/config"
	"github.com/cerera/core/types"
	"github.com/cerera/icenet/nat"
	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/p2p/host/resource-manager"
	"github.com/libp2p/go-libp2p/p2p/security/noise"
	"github.com/libp2p/go-libp2p/p2p/transport/tcp"
	"github.com/multiformats/go-multiaddr"
	"golang.org/x/crypto/blake2b"
)

// libp2pIdentityDomain tags the derivation of the libp2p identity key from the node key.
const libp2pIdentityDomain = "cerera-libp2p-identity-v1"

// HostConfig contains configuration for creating a libp2p host
type HostConfig struct {
	Port           string
	PrivateKey     *mldsa.PrivateKey
	BootstrapNodes []string
	RelayNodes     []string
	EnableRelay    bool
	EnableNAT      bool
	MaxPeers       int
}

type CereraHost interface {
	host.Host
}

// NewHost creates and configures a new libp2p host
func NewHost(ctx context.Context, cfg *config.Config, port string) (CereraHost, error) {
	iceLogger().Infow("Creating libp2p host", "port", port)

	// Derive the libp2p identity from the node key
	privKey, err := convertNodeKeyToLibp2p(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to convert private key: %w", err)
	}

	// Build listen addresses
	listenAddrs := []string{
		fmt.Sprintf("/ip4/0.0.0.0/tcp/%s", port),
		fmt.Sprintf("/ip6/::/tcp/%s", port),
	}

	// Build libp2p options
	opts := []libp2p.Option{
		libp2p.ListenAddrStrings(listenAddrs...),
		libp2p.Identity(privKey),
		libp2p.Security(noise.ID, noise.New),
		libp2p.Transport(tcp.NewTCPTransport),
		libp2p.DefaultMuxers,
		libp2p.DefaultPeerstore,
	}

	// Explicit resource manager with autoscaling limits: caps memory,
	// connections and streams per peer so a single remote peer cannot
	// exhaust node resources.
	limiter := rcmgr.NewFixedLimiter(rcmgr.DefaultLimits.AutoScale())
	rm, err := rcmgr.NewResourceManager(limiter)
	if err != nil {
		return nil, fmt.Errorf("failed to create resource manager: %w", err)
	}
	opts = append(opts, libp2p.ResourceManager(rm))

	// Add NAT traversal options
	natOpts := nat.GetNATOptions(cfg)
	opts = append(opts, natOpts...)

	// Create the host
	h, err := libp2p.New(opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to create libp2p host: %w", err)
	}

	// Log host information
	hostInfo := peer.AddrInfo{
		ID:    h.ID(),
		Addrs: h.Addrs(),
	}

	iceLogger().Infow("Host created successfully",
		"peerID", h.ID().String(),
		"addresses", hostInfo.Addrs,
	)

	return h, nil
}

// convertNodeKeyToLibp2p derives the libp2p identity from the node's ML-DSA key.
// libp2p has no post-quantum identity support yet, so a deterministic Ed25519
// key is derived from the ML-DSA private key seed: the peer ID stays stable
// across restarts and is bound to the node key.
func convertNodeKeyToLibp2p(cfg *config.Config) (crypto.PrivKey, error) {
	// If no private key in config, generate a new one
	if cfg.NetCfg.PRIV == "" {
		iceLogger().Warnw("No private key in config, generating new identity")
		privKey, _, err := crypto.GenerateKeyPair(crypto.Ed25519, -1)
		if err != nil {
			return nil, fmt.Errorf("failed to generate key pair: %w", err)
		}
		return privKey, nil
	}

	// Decode the ML-DSA private key from config (PEM)
	nodeKey, err := types.DecodePrivKey(cfg.NetCfg.PRIV)
	if err != nil {
		iceLogger().Warnw("Failed to decode node key, generating new identity", "error", err)
		privKey, _, err := crypto.GenerateKeyPair(crypto.Ed25519, -1)
		if err != nil {
			return nil, fmt.Errorf("failed to generate key pair: %w", err)
		}
		return privKey, nil
	}

	// Derive a deterministic Ed25519 identity from the node key seed
	h, err := blake2b.New256(nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create identity kdf: %w", err)
	}
	h.Write([]byte(libp2pIdentityDomain))
	h.Write(nodeKey.Bytes())
	edKey := ed25519.NewKeyFromSeed(h.Sum(nil))

	privKey, err := crypto.UnmarshalEd25519PrivateKey(edKey)
	if err != nil {
		return nil, fmt.Errorf("failed to build libp2p identity: %w", err)
	}

	return privKey, nil
}

// GetHostAddresses returns all multiaddresses for the host
func GetHostAddresses(h host.Host) []multiaddr.Multiaddr {
	return h.Addrs()
}

// GetHostPeerID returns the peer ID of the host
func GetHostPeerID(h host.Host) peer.ID {
	return h.ID()
}

// GetFullAddresses returns full multiaddresses including peer ID
func GetFullAddresses(h host.Host) []string {
	hostAddr, _ := multiaddr.NewMultiaddr(fmt.Sprintf("/p2p/%s", h.ID().String()))

	addrs := make([]string, 0, len(h.Addrs()))
	for _, addr := range h.Addrs() {
		fullAddr := addr.Encapsulate(hostAddr)
		addrs = append(addrs, fullAddr.String())
	}
	return addrs
}

// CloseHost gracefully closes the libp2p host
func CloseHost(h host.Host) error {
	if h == nil {
		return nil
	}
	return h.Close()
}
