package icenet

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/cerera/config"
	"github.com/cerera/core/block"
	"github.com/cerera/core/events"
	"github.com/cerera/core/storage"
	"github.com/cerera/core/types"
	"github.com/cerera/icenet/consensus"
	"github.com/cerera/icenet/fork"
	"github.com/cerera/icenet/metrics"
	"github.com/cerera/icenet/peers"
	"github.com/cerera/icenet/protocol"
	"github.com/cerera/icenet/service"
	icesync "github.com/cerera/icenet/sync"
	"github.com/cerera/internal/logger"
	"github.com/cerera/internal/validation"
	dht "github.com/libp2p/go-libp2p-kad-dht"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
	"go.uber.org/zap"
)

func iceLogger() *zap.SugaredLogger {
	return logger.Named("icenet")
}

const (
	IceVersion = "1.0.0"
)

// IceAddress contains network address information
type IceAddress struct {
	IP       string
	Port     string
	CAddress types.Address
	PeerID   peer.ID
}

// Ice is the main P2P network component
type Ice struct {
	Host            host.Host
	DHT             *dht.IpfsDHT
	Discovery       *Discovery
	PubSub          *PubSubManager
	PeerManager     *peers.Manager
	PeerScorer      *peers.Scorer
	SyncManager     *icesync.Manager
	Consensus       *consensus.Manager
	ServiceProvider service.ServiceProvider
	Handler         *protocol.Handler
	Address         IceAddress
	cfg             *config.Config
	ctx             context.Context
	cancel          context.CancelFunc

	// Dev-mode: treat connected peers as validators.
	devValidators    bool
	staticValidators map[peer.ID]bool

	eventsPublisher events.Publisher
	txSubmitter     func(*types.GTransaction) error

	serviceProviderPtr *service.ServiceProvider
	forkDetector       *fork.Detector

	mu sync.RWMutex // guards fields read by Exec() and written during Start()/SetServiceProvider()
}

// Start initializes and starts the Ice P2P network component
func Start(cfg *config.Config, ctx context.Context, port string) (*Ice, error) {
	iceLogger().Infow("Starting Ice P2P network...", "version", IceVersion, "port", port)

	iceLogger().Infow("Retrieving keys from vault...")
	_, _, err := storage.GetKeys()
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve keys from vault: %w", err)
	}
	// iceLogger().Infow("Keys retrieved from vault", "keys", priv, pub)

	ctx, cancel := context.WithCancel(ctx)

	ice := &Ice{
		cfg:    cfg,
		ctx:    ctx,
		cancel: cancel,
	}
	ice.devValidators = envBool("ICE_DEV_VALIDATORS", false)
	ice.staticValidators = staticValidatorsFromEnv()

	// Create libp2p host
	h, err := NewHost(ctx, cfg, port)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("failed to create host: %w", err)
	}
	ice.Host = h

	// Set address info
	ice.Address = IceAddress{
		Port:     port,
		CAddress: cfg.NetCfg.ADDR,
		PeerID:   h.ID(),
	}
	if len(h.Addrs()) > 0 {
		ice.Address.IP = h.Addrs()[0].String()
	}

	// Create peer manager
	ice.PeerManager = peers.NewManager(ctx, h, peers.DefaultMaxPeers)
	ice.PeerManager.Start()

	// Create peer scorer
	ice.PeerScorer = peers.NewScorer(ice.PeerManager)

	// Create protocol handler (initially without chain/txPool - will be set later)
	ice.Handler = protocol.NewHandler(h, nil, cfg.NetCfg.ADDR, cfg.GetVersion())
	ice.Handler.RegisterHandlers()

	// Create discovery service
	discovery, err := NewDiscovery(ctx, h, cfg)
	if err != nil {
		cancel()
		h.Close()
		return nil, fmt.Errorf("failed to create discovery: %w", err)
	}
	ice.Discovery = discovery
	ice.DHT = discovery.GetDHT()

	// Start discovery
	if err := discovery.Start(); err != nil {
		cancel()
		h.Close()
		return nil, fmt.Errorf("failed to start discovery: %w", err)
	}

	// Create PubSub manager
	pubsubMgr, err := NewPubSubManager(ctx, h)
	if err != nil {
		cancel()
		discovery.Stop()
		h.Close()
		return nil, fmt.Errorf("failed to create pubsub: %w", err)
	}
	ice.PubSub = pubsubMgr
	// Install callbacks before Start launches the subscription handler goroutines.
	pubsubMgr.SetOnBlock(ice.onPubSubBlock)
	pubsubMgr.SetOnTx(ice.onPubSubTx)
	pubsubMgr.SetOnTxRejected(ice.onPubSubTxRejected)
	pubsubMgr.SetOnConsensus(ice.onPubSubConsensus)
	pubsubMgr.SetOnAccount(ice.onPubSubAccount)

	// Start PubSub
	if err := pubsubMgr.Start(); err != nil {
		cancel()
		discovery.Stop()
		h.Close()
		return nil, fmt.Errorf("failed to start pubsub: %w", err)
	}

	// Setup peer callbacks
	ice.wirePeerCallbacks()

	// NOTE: PubSub callbacks and consensus wiring are now expected to be
	// configured by higher-level node logic (e.g. gigea) via the
	// NetworkAdapter, so icenet remains a pure transport layer.

	// Log startup info
	iceLogger().Infow("Ice P2P network started",
		"peerID", h.ID().String(),
		"addresses", GetFullAddresses(h),
		"cAddr", ice.Address.CAddress.String(),
		"version", IceVersion,
	)

	// Update metrics
	metrics.SetPubSubTopicsJoined(4) // blocks, txs, consensus, accounts

	return ice, nil
}

// SetEventPublisher wires the node event bus into ICENet publishers.
func (ice *Ice) SetEventPublisher(pub events.Publisher) {
	ice.mu.Lock()
	ice.eventsPublisher = pub
	ice.mu.Unlock()
}

// SetApiProvider sets the api provider, creates sync manager and handler with it, and starts sync.
func (ice *Ice) SetServiceProvider(provider *service.ServiceProvider) {
	ice.mu.Lock()
	ice.ServiceProvider = *provider
	ice.serviceProviderPtr = provider
	pub := ice.eventsPublisher
	createConsensus := ice.Consensus == nil
	var newConsensus *consensus.Manager
	if createConsensus {
		newConsensus = consensus.NewManager(
			ice.ctx,
			ice.Host,
			ice.PeerManager,
			ice.PeerScorer,
			ice.cfg.NetCfg.ADDR,
			provider,
		)
		newConsensus.SetBroadcastFunc(ice.broadcastConsensusMsg)
		newConsensus.SetSeedNodesConfigured(len(ice.cfg.NetCfg.SeedNodes) > 0 || len(ice.cfg.NetCfg.BootstrapNodes) > 0 || consensus.SeedNodesConfigured())
		newConsensus.SetAutoRegisterValidators(ice.devValidators)
		ice.Consensus = newConsensus
		if pub != nil {
			newConsensus.SetEventPublisher(pub)
		}
	}

	if !ice.devValidators {
		if !ice.Consensus.IsValidator(ice.Host.ID()) {
			ice.Consensus.AddValidator(ice.Host.ID())
		}
		for _, pid := range ice.PeerManager.GetPeerIDs() {
			if ice.isStaticValidator(pid) {
				ice.Consensus.AddValidator(pid)
			}
		}
	}
	for _, p := range ice.PeerManager.GetPeers() {
		if p != nil && !p.Address.IsEmpty() {
			_ = ice.Consensus.BindValidatorAddress(p.ID, p.Address)
		}
	}

	if ice.Consensus != nil {
		ice.Consensus.SetServiceProvider(provider)
		provider.SetProposerValidator(ice.Consensus.ValidateBlockProposer)
		if pub != nil {
			ice.Consensus.SetEventPublisher(pub)
		}
	}

	ice.Handler = protocol.NewHandler(ice.Host, provider, ice.cfg.NetCfg.ADDR, ice.cfg.GetVersion())
	ice.SyncManager = icesync.NewManager(ice.ctx, ice.Host, ice.Handler, ice.PeerManager, provider)
	if pub != nil {
		ice.SyncManager.SetEventPublisher(pub)
	}
	ice.mu.Unlock()

	ice.Handler.RegisterHandlers()
	if createConsensus && newConsensus != nil {
		newConsensus.Start()
		go newConsensus.MonitorValidators()
	}
	ice.SyncManager.Start()

	iceLogger().Infow("API provider set, sync manager and handler started")
}

// ServiceProviderPtr returns the live service provider used by sync/consensus.
func (ice *Ice) ServiceProviderPtr() *service.ServiceProvider {
	ice.mu.RLock()
	defer ice.mu.RUnlock()
	return ice.serviceProviderPtr
}

// AttachBlockValidator wires block PoW/content validation into the network service provider.
func (ice *Ice) AttachBlockValidator(bv *validation.BlockValidator) {
	ice.mu.Lock()
	defer ice.mu.Unlock()
	if ice.serviceProviderPtr != nil {
		ice.serviceProviderPtr.SetBlockValidator(bv)
	}
}

// SetForkDetector wires fork detection into sync and consensus.
func (ice *Ice) SetForkDetector(det *fork.Detector) {
	ice.mu.Lock()
	ice.forkDetector = det
	if ice.SyncManager != nil {
		ice.SyncManager.SetForkDetector(det)
	}
	if ice.Consensus != nil {
		ice.Consensus.SetForkCompeting(det)
	}
	ice.mu.Unlock()
}

// SetTxSubmitter wires accepted inbound P2P transactions into the node's mempool.
func (ice *Ice) SetTxSubmitter(submit func(*types.GTransaction) error) {
	ice.mu.Lock()
	ice.txSubmitter = submit
	ice.mu.Unlock()
}

// onPeerConnected handles new peer connections
func (ice *Ice) onPeerConnected(peerID peer.ID) {
	iceLogger().Infow("[ICE] Peer connected",
		"peerID", peerID,
		"devValidators", ice.devValidators,
	)
	metrics.RecordPeerConnected()

	// Request status from peer if sync manager is available
	if ice.SyncManager != nil {
		ice.SyncManager.HandleNewPeer(peerID)
	}

	if ice.Consensus == nil {
		return
	}
	if !ice.devValidators && !ice.isStaticValidator(peerID) {
		return
	}
	peerInfo := ice.PeerManager.GetPeer(peerID)
	if peerInfo != nil && peerInfo.IsReady {
		if !peerInfo.Address.IsEmpty() {
			_ = ice.Consensus.BindValidatorAddress(peerID, peerInfo.Address)
		}
		ice.Consensus.AddValidator(peerID)
		metrics.SetValidatorCount(ice.Consensus.GetValidatorCount())
		iceLogger().Infow("[ICE] Peer registered as validator (ready)",
			"peerID", peerID,
			"validatorCount", ice.Consensus.GetValidatorCount(),
			"quorum", ice.Consensus.GetQuorum(),
		)
	}
}

func (ice *Ice) wirePeerCallbacks() {
	ice.PeerManager.SetOnPeerConnected(ice.onPeerConnected)
	ice.PeerManager.SetOnPeerDisconnected(ice.onPeerDisconnected)
	ice.PeerManager.SetOnPeerReady(ice.onPeerReady)
}

func (ice *Ice) onPeerReady(peerID peer.ID, ready bool) {
	if ice.Consensus == nil {
		return
	}
	if !ice.devValidators && !ice.isStaticValidator(peerID) {
		return
	}
	if ready {
		if p := ice.PeerManager.GetPeer(peerID); p != nil && !p.Address.IsEmpty() {
			_ = ice.Consensus.BindValidatorAddress(peerID, p.Address)
		}
		ice.Consensus.AddValidator(peerID)
	} else {
		ice.Consensus.RemoveValidator(peerID)
	}
	metrics.SetValidatorCount(ice.Consensus.GetValidatorCount())
	iceLogger().Infow("[ICE] Peer validator readiness updated",
		"peerID", peerID,
		"ready", ready,
		"validatorCount", ice.Consensus.GetValidatorCount(),
		"quorum", ice.Consensus.GetQuorum(),
	)
}

// onPeerDisconnected handles peer disconnections
func (ice *Ice) onPeerDisconnected(peerID peer.ID) {
	iceLogger().Infow("[ICE] Peer disconnected",
		"peerID", peerID,
		"devValidators", ice.devValidators,
	)
	metrics.RecordPeerDisconnected()

	if ice.Consensus != nil && (ice.devValidators || ice.isStaticValidator(peerID)) {
		ice.Consensus.RemoveValidator(peerID)
		metrics.SetValidatorCount(ice.Consensus.GetValidatorCount())
		iceLogger().Infow("[ICE] Peer removed from validators",
			"peerID", peerID,
			"validatorCount", ice.Consensus.GetValidatorCount(),
			"quorum", ice.Consensus.GetQuorum(),
		)
	}
}

func (ice *Ice) isStaticValidator(peerID peer.ID) bool {
	ice.mu.RLock()
	defer ice.mu.RUnlock()
	return ice.staticValidators[peerID]
}

func staticValidatorsFromEnv() map[peer.ID]bool {
	out := make(map[peer.ID]bool)
	for _, part := range strings.Split(os.Getenv("ICE_VALIDATORS"), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		pid, err := peer.Decode(part)
		if err != nil {
			iceLogger().Warnw("Invalid peer ID in ICE_VALIDATORS", "value", part, "error", err)
			continue
		}
		out[pid] = true
	}
	return out
}

func envBool(key string, defaultValue bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return defaultValue
	}
	switch strings.ToLower(v) {
	case "1", "true", "yes", "y", "on":
		return true
	case "0", "false", "no", "n", "off":
		return false
	default:
		return defaultValue
	}
}

// onPubSubBlock handles blocks received via PubSub
func (ice *Ice) onPubSubBlock(b *block.Block, from peer.ID) {
	metrics.RecordBlockReceived()
	metrics.RecordPubSubMessageReceived(TopicBlocks)

	if ice.SyncManager != nil {
		if err := ice.SyncManager.HandleNewBlock(b, from); err != nil {
			iceLogger().Warnw("Failed to handle pubsub block", "error", err, "from", from)
			metrics.RecordBlockRejected()
			ice.PeerScorer.RecordInvalidBlock(from)
		} else {
			iceLogger().Infow("[ICE] [CONSENSUS] Block from PubSub added to chain", "height", b.Head.Height, "hash", b.Hash.Hex(), "from", from)
			metrics.RecordBlockValidated()
			ice.PeerScorer.RecordValidBlock(from)
		}
	}
}

// onPubSubTx handles transactions received via PubSub
func (ice *Ice) onPubSubTx(tx *types.GTransaction, from peer.ID) {
	metrics.RecordTxReceived()
	metrics.RecordPubSubMessageReceived(TopicTxs)
	if tx == nil {
		metrics.RecordTxRejected()
		iceLogger().Warnw("Rejected empty peer transaction", "from", from)
		return
	}

	ice.mu.RLock()
	submit := ice.txSubmitter
	ice.mu.RUnlock()
	if submit == nil {
		metrics.RecordTxRejected()
		iceLogger().Warnw("Cannot accept peer transaction: transaction pool is not connected", "from", from)
		return
	}

	if err := submit(tx); err != nil {
		metrics.RecordTxRejected()
		iceLogger().Debugw("Peer transaction was not added to the pool", "hash", tx.Hash(), "from", from, "error", err)
		return
	}

	metrics.RecordTxValidated()
	if ice.PeerScorer != nil {
		ice.PeerScorer.RecordValidTx(from)
	}
	iceLogger().Debugw("Peer transaction added to the pool", "hash", tx.Hash(), "from", from)
}

func (ice *Ice) onPubSubTxRejected(from peer.ID, reason string) {
	metrics.RecordTxReceived()
	metrics.RecordPubSubMessageReceived(TopicTxs)
	metrics.RecordTxRejected()
	if ice.PeerScorer != nil {
		ice.PeerScorer.RecordInvalidTx(from)
	}
	iceLogger().Warnw("Rejected peer transaction", "from", from, "reason", reason)
}

// onPubSubAccount ignores peer-supplied account blobs: balances and nonces are
// derived exclusively from canonical block replay, never from unsigned gossip.
func (ice *Ice) onPubSubAccount(accountBytes []byte, from peer.ID) {
	metrics.RecordPubSubMessageReceived(TopicAccounts)
	iceLogger().Debugw("Ignored account state broadcast; state is derived from canonical blocks",
		"from", from, "bytes", len(accountBytes))
}

// onPubSubConsensus handles consensus messages received via PubSub
func (ice *Ice) onPubSubConsensus(consensusType int, data []byte, from peer.ID) {
	metrics.RecordPubSubMessageReceived(TopicConsensus)

	if ice.Consensus != nil {
		if err := ice.Consensus.HandleConsensusMessage(consensusType, data, from); err != nil {
			iceLogger().Warnw("Failed to handle consensus message", "error", err, "from", from)
		}
	}
}

// broadcastConsensusMsg broadcasts a consensus message
func (ice *Ice) broadcastConsensusMsg(consensusType int, data []byte, signature []byte) error {
	if ice.PubSub != nil {
		return ice.PubSub.BroadcastConsensus(consensusType, data, signature)
	}
	return fmt.Errorf("pubsub not initialized")
}

// BroadcastBlock broadcasts a new block to the network
func (ice *Ice) BroadcastBlock(b *block.Block) error {
	if ice.PubSub != nil {
		metrics.RecordBlockBroadcast()
		metrics.RecordPubSubMessagePublished(TopicBlocks)
		return ice.PubSub.BroadcastBlock(b)
	}
	return fmt.Errorf("pubsub not initialized")
}

// BroadcastTx broadcasts a new transaction to the network
func (ice *Ice) BroadcastTx(tx *types.GTransaction) error {
	if ice.PubSub != nil {
		metrics.RecordTxBroadcast()
		metrics.RecordPubSubMessagePublished(TopicTxs)
		return ice.PubSub.BroadcastTx(tx)
	}
	return fmt.Errorf("pubsub not initialized")
}

// ProposeBlock proposes a block for consensus
func (ice *Ice) ProposeBlock(b *block.Block) error {
	if ice.Consensus != nil {
		return ice.Consensus.ProposeBlock(b)
	}
	return fmt.Errorf("consensus not initialized")
}

// ShouldMine reports whether the local node is the elected proposer for the
// given height. Connected observer peers that are not validators never block mining.
func (ice *Ice) ShouldMine(height int) bool {
	if ice.Consensus == nil {
		return true
	}
	return ice.Consensus.IsProposerForHeight(height)
}

// GetPeerCount returns the number of connected peers
func (ice *Ice) GetPeerCount() int {
	if ice.PeerManager != nil {
		return ice.PeerManager.GetPeerCount()
	}
	return 0
}

// BootstrapPhaseDone reports whether the initial bootstrap dial phase has finished.
func (ice *Ice) BootstrapPhaseDone() bool {
	if ice.Discovery != nil {
		return ice.Discovery.BootstrapPhaseDone()
	}
	return true
}

// BootstrapConnectFailed reports configured bootstrap peers could not be reached.
func (ice *Ice) BootstrapConnectFailed() bool {
	if ice.Discovery != nil {
		return ice.Discovery.BootstrapConnectFailed()
	}
	return false
}

// BootstrapDone returns a channel closed once bootstrap dial phase completes.
func (ice *Ice) BootstrapDone() <-chan struct{} {
	if ice.Discovery != nil {
		return ice.Discovery.BootstrapDone()
	}
	ch := make(chan struct{})
	close(ch)
	return ch
}

// GetPeers returns information about all connected peers
func (ice *Ice) GetPeers() []*peers.PeerInfo {
	if ice.PeerManager != nil {
		return ice.PeerManager.GetPeers()
	}
	return nil
}

// IsSyncing returns whether sync is in progress
func (ice *Ice) IsSyncing() bool {
	if ice.SyncManager != nil {
		return ice.SyncManager.IsSyncing()
	}
	return false
}

// GetSyncProgress returns the current sync progress
func (ice *Ice) GetSyncProgress() *icesync.SyncProgress {
	if ice.SyncManager != nil {
		progress := ice.SyncManager.GetProgress()
		return &progress
	}
	return nil
}

// ForceSync forces a sync with the best peer
func (ice *Ice) ForceSync() error {
	if ice.SyncManager != nil {
		return ice.SyncManager.ForceSync()
	}
	return fmt.Errorf("sync manager not initialized")
}

// GetConsensusStatus returns the current consensus status
func (ice *Ice) GetConsensusStatus() *consensus.ConsensusStatus {
	if ice.Consensus != nil {
		status := ice.Consensus.GetStatus()
		return &status
	}
	return nil
}

// Stop gracefully shuts down the Ice component
func (ice *Ice) Stop(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	iceLogger().Infow("Stopping Ice P2P network...")

	if ice.Consensus != nil {
		ice.Consensus.Stop()
	}
	if ice.SyncManager != nil {
		ice.SyncManager.Stop()
	}
	if ice.PubSub != nil {
		ice.PubSub.Stop()
	}

	stopDiscovery := func() {
		if ice.Discovery != nil {
			ice.Discovery.Stop()
		}
		if ice.PeerManager != nil {
			ice.PeerManager.Stop()
		}
	}
	runWithCtx(ctx, stopDiscovery, "discovery/peer shutdown")

	if ice.Host != nil {
		host := ice.Host
		runWithCtx(ctx, func() {
			if err := host.Close(); err != nil {
				iceLogger().Warnw("Error closing host", "err", err)
			}
		}, "libp2p host close")
	}

	if ice.cancel != nil {
		ice.cancel()
	}

	iceLogger().Infow("Ice P2P network stopped")
}

func runWithCtx(ctx context.Context, fn func(), label string) {
	if fn == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-ctx.Done():
		iceLogger().Warnw("Ice shutdown step timed out", "step", label)
	}
}

// Status represents the current status of the Ice network component
type Status struct {
	Version      string                     `json:"version"`
	PeerID       string                     `json:"peerId"`
	Addresses    []string                   `json:"addresses"`
	PeerCount    int                        `json:"peerCount"`
	PeersReady   int                        `json:"peersReady"`
	IsSyncing    bool                       `json:"isSyncing"`
	SyncProgress *icesync.SyncProgress      `json:"syncProgress,omitempty"`
	Consensus    *consensus.ConsensusStatus `json:"consensus,omitempty"`
	DHTTableSize int                        `json:"dhtTableSize"`
}

const ICE_SERVICE_NAME = "ICE_CERERA_001_1_0"

// ServiceName returns the service name for registry
func (ice *Ice) ServiceName() string {
	return ICE_SERVICE_NAME
}

// Exec executes a method on the Ice service
func (ice *Ice) Exec(method string, params []interface{}) interface{} {
	ice.mu.RLock()
	defer ice.mu.RUnlock()

	switch method {
	case "broadcastBlock":
		if len(params) > 0 {
			if b, ok := params[0].(*block.Block); ok {
				return ice.BroadcastBlock(b)
			}
		}
		return fmt.Errorf("invalid block parameter")
	case "proposeBlock":
		if len(params) > 0 {
			if b, ok := params[0].(*block.Block); ok {
				return ice.ProposeBlock(b)
			}
		}
		return fmt.Errorf("invalid block parameter")
	case "broadcastTx":
		if len(params) > 0 {
			if tx, ok := params[0].(*types.GTransaction); ok {
				return ice.BroadcastTx(tx)
			}
		}
		return fmt.Errorf("invalid tx parameter")
	case "isBootstrapReady":
		return ice.PeerManager != nil && ice.PeerManager.GetPeerCount() > 0
	case "isConsensusStarted":
		if ice.Consensus != nil {
			// Consensus is considered started if we have validators
			return ice.Consensus.GetValidatorCount() > 0
		}
		return false
	case "getPeerCount":
		return ice.GetPeerCount()
	case "getStatus":
		return ice.GetStatus()
	case "forceSync":
		return ice.ForceSync()
	}
	return nil
}

// GetStatus returns the current status of the Ice component
func (ice *Ice) GetStatus() *Status {
	status := &Status{
		Version:    IceVersion,
		PeerID:     ice.Host.ID().String(),
		Addresses:  GetFullAddresses(ice.Host),
		PeerCount:  ice.GetPeerCount(),
		PeersReady: 0,
		IsSyncing:  ice.IsSyncing(),
	}

	if ice.IsSyncing() {
		status.SyncProgress = ice.GetSyncProgress()
	}

	status.Consensus = ice.GetConsensusStatus()

	if ice.DHT != nil {
		status.DHTTableSize = ice.DHT.RoutingTable().Size()
		metrics.SetDHTRoutingTableSize(status.DHTTableSize)
	}

	// Update metrics
	metrics.PeersConnected.Set(float64(status.PeerCount))
	metrics.PeersReady.Set(float64(status.PeersReady))

	return status
}
