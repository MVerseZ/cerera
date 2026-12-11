package consensus

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cerera/core/block"
	"github.com/cerera/core/common"
	"github.com/cerera/core/events"
	"github.com/cerera/core/types"
	"github.com/cerera/icenet/metrics"
	"github.com/cerera/icenet/peers"
	"github.com/cerera/icenet/service"
	"github.com/cerera/internal/logger"
	"github.com/cerera/internal/message"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
	"go.uber.org/zap"
)

func consensusLogger() *zap.SugaredLogger {
	return logger.Named("consensus")
}

// Manager manages the hybrid consensus process
type Manager struct {
	host        host.Host
	peerManager *peers.Manager
	peerScorer  *peers.Scorer
	voting      *VotingManager

	serviceProvider *service.ServiceProvider

	blocksMu sync.RWMutex
	blocks   map[common.Hash]*block.Block

	mu           sync.RWMutex
	ctx          context.Context
	cancel       context.CancelFunc
	currentView  int64
	sequenceID   int64
	seedNodesSet bool
	autoRegister bool

	eventsPublisher events.Publisher
	broadcastMsg    func(int, []byte, []byte) error

	forkCompeting interface {
		OnCompetingBlock(local, remote *block.Block, from peer.ID)
	}
}

// NewManager creates a new consensus manager
func NewManager(
	ctx context.Context,
	h host.Host,
	peerManager *peers.Manager,
	peerScorer *peers.Scorer,
	localPeerAddr types.Address,
	serviceProvider *service.ServiceProvider,
) *Manager {
	ctx, cancel := context.WithCancel(ctx)

	voting := NewVotingManager(ctx, h.ID(), localPeerAddr)
	m := &Manager{
		host:            h,
		peerManager:     peerManager,
		peerScorer:      peerScorer,
		voting:          voting,
		serviceProvider: serviceProvider,
		ctx:             ctx,
		cancel:          cancel,
		currentView:     0,
		sequenceID:      0,
		autoRegister:    true,
		blocks:          make(map[common.Hash]*block.Block),
	}

	// Set voting callbacks
	voting.SetOnPrepareQuorum(m.handlePrepareQuorum)
	voting.SetOnCommitQuorum(m.handleCommitQuorum)
	voting.SetOnRoundTimeout(m.handleRoundTimeout)
	voting.SetBroadcastVote(m.broadcastVote)

	return m
}

// Start starts the consensus manager
func (m *Manager) Start() {
	m.voting.Start()
	if m.peerManager != nil && m.isAutoRegister() {
		m.AutoRegisterValidators()
	} else if !m.IsValidator(m.host.ID()) {
		m.AddValidator(m.host.ID())
	}
	metrics.SetConsensusStatus(1)
	m.startConsensusMetricsUpdater()
	if m.isSoloMode() {
		consensusLogger().Infow("[CONSENSUS] Solo mode: no connected peers; votes are processed locally")
	}
	consensusLogger().Infow("Consensus manager started")
}

// isSoloMode reports whether the node has no connected peers and should finalize
// consensus rounds locally (GossipSub does not deliver self-published messages).
// Disabled when SEED_NODES is set (multi-node deployment): wait for peer votes instead.
func (m *Manager) isSoloMode() bool {
	if SeedNodesConfigured() {
		return false
	}
	m.mu.RLock()
	hasConfigSeeds := m.seedNodesSet
	m.mu.RUnlock()
	if hasConfigSeeds {
		return false
	}
	if m.peerManager == nil {
		return true
	}
	return m.peerManager.GetPeerCount() == 0
}

// SetSeedNodesConfigured records whether the node has seed/bootstrap peers in config.
func (m *Manager) SetSeedNodesConfigured(v bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seedNodesSet = v
}

// SetAutoRegisterValidators controls whether all connected peers become validators.
func (m *Manager) SetAutoRegisterValidators(v bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.autoRegister = v
}

func (m *Manager) isAutoRegister() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.autoRegister
}

func SeedNodesConfigured() bool {
	v := strings.TrimSpace(os.Getenv("SEED_NODES"))
	return v != ""
}

// Stop stops the consensus manager
func (m *Manager) Stop() {
	m.cancel()
	m.voting.Stop()
	metrics.SetConsensusStatus(0)
	metrics.SetConsensusNodesTotal(0)
	metrics.SetConsensusVotersTotal(0)
	metrics.SetConsensusNonce(0)
	consensusLogger().Infow("Consensus manager stopped")
}

func (m *Manager) SetServiceProvider(serviceProvider *service.ServiceProvider) {
	m.serviceProvider = serviceProvider
}

// startConsensusMetricsUpdater runs a goroutine that periodically updates
// icenet_consensus_* metrics for Grafana (status, nodes_total, voters_total, nonce).
func (m *Manager) startConsensusMetricsUpdater() {
	update := func() {
		st := m.GetStatus()
		metrics.SetConsensusNodesTotal(st.ValidatorCount)
		metrics.SetConsensusVotersTotal(st.ValidatorCount)
		metrics.SetConsensusNonce(st.SequenceID)
		metrics.SetValidatorCount(st.ValidatorCount)
	}
	update() // initial update
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-m.ctx.Done():
				return
			case <-ticker.C:
				update()
			}
		}
	}()
}

// ProposeBlock proposes a new block for consensus
func (m *Manager) ProposeBlock(b *block.Block) error {
	consensusLogger().Debugw("[CONSENSUS] ProposeBlock called",
		"hash", b.Hash,
		"height", b.Head.Height,
		"validatorCount", m.voting.GetValidatorSet().Size(),
		"quorum", m.voting.GetValidatorSet().Quorum(),
	)

	// First, validate PoW if validator is set

	if m.serviceProvider != nil {
		serviceProvider := m.serviceProvider
		// serviceProvider.Exec("validateBlockPoW", []interface{}{b})
		err := serviceProvider.ValidateBlock(b)
		if err != nil {
			return fmt.Errorf("block validation failed: %v", err)
		}
		consensusLogger().Debugw("[CONSENSUS] Block validation passed",
			"hash", b.Hash,
			"height", b.Head.Height,
		)
	}

	// if m.validator != nil {
	// 	if !m.validator.ValidateBlockPoW(b) {
	// 		consensusLogger().Warnw("[CONSENSUS] Block failed PoW validation",
	// 			"hash", b.Hash,
	// 			"height", b.Head.Height,
	// 		)
	// 		return fmt.Errorf("block failed PoW validation")
	// 	}

	// 	if err := m.validator.ValidateBlock(b); err != nil {
	// 		consensusLogger().Warnw("[CONSENSUS] Block validation failed",
	// 			"hash", b.Hash,
	// 			"height", b.Head.Height,
	// 			"error", err,
	// 		)
	// 		return fmt.Errorf("block validation failed: %w", err)
	// 	}
	// 	consensusLogger().Debugw("[CONSENSUS] Block validation passed",
	// 		"hash", b.Hash,
	// 		"height", b.Head.Height,
	// 	)
	// }

	// Cache proposed block for later finalization.
	m.putBlock(b.Hash, b)

	m.mu.Lock()
	seqID := int64(b.Head.Height)
	m.sequenceID = seqID
	viewID := m.currentView
	m.mu.Unlock()

	consensusLogger().Infow("[CONSENSUS] Starting consensus round",
		"hash", b.Hash,
		"height", b.Head.Height,
		"viewID", viewID,
		"seqID", seqID,
		"validatorCount", m.voting.GetValidatorSet().Size(),
		"quorum", m.voting.GetValidatorSet().Quorum(),
	)

	// Start consensus round
	if err := m.voting.StartRound(b, viewID, seqID); err != nil {
		metrics.RecordConsensusRoundFailed()
		consensusLogger().Errorw("[CONSENSUS] Failed to start consensus round",
			"hash", b.Hash,
			"height", b.Head.Height,
			"error", err,
		)
		return fmt.Errorf("failed to start consensus round: %w", err)
	}

	metrics.RecordConsensusRoundStarted()
	consensusLogger().Infow("[CONSENSUS] Block proposed for consensus",
		"hash", b.Hash,
		"height", b.Head.Height,
		"viewID", viewID,
		"seqID", seqID,
	)

	return nil
}

// HandleConsensusMessage handles incoming consensus messages
func (m *Manager) HandleConsensusMessage(msgType int, data []byte, from peer.ID) error {
	mType := message.MType(msgType)

	switch mType {
	case message.MTPrePrepare:
		return m.handlePrePrepare(data, from)
	case message.MTPrepare:
		return m.handlePrepare(data, from)
	case message.MTCommit:
		return m.handleCommit(data, from)
	case message.MTViewChange:
		return m.handleViewChange(data, from)
	default:
		return fmt.Errorf("unknown consensus message type: %d", msgType)
	}
}

// handlePrePrepare handles pre-prepare messages
func (m *Manager) handlePrePrepare(data []byte, from peer.ID) error {
	msg, err := UnmarshalVotingMessage(data)
	if err != nil {
		consensusLogger().Warnw("[CONSENSUS] Failed to unmarshal pre-prepare",
			"from", from,
			"error", err,
		)
		return fmt.Errorf("failed to unmarshal pre-prepare: %w", err)
	}

	consensusLogger().Debugw("[CONSENSUS] Received PrePrepare",
		"from", from,
		"blockHash", msg.BlockHash,
		"height", msg.BlockHeight,
		"viewID", msg.ViewID,
		"seqID", msg.SequenceID,
		"voterID", msg.VoterID,
	)

	if err := m.verifyVotingMessage(msg, from); err != nil {
		consensusLogger().Warnw("[CONSENSUS] PrePrepare signature verification failed",
			"from", from,
			"blockHash", msg.BlockHash,
			"height", msg.BlockHeight,
			"error", err,
		)
		if m.peerScorer != nil {
			m.peerScorer.RecordMisbehavior(from)
		}
		return err
	}
	if expected := m.ExpectedProposer(msg.BlockHeight, msg.ViewID); expected != "" && msg.VoterID != expected {
		consensusLogger().Warnw("[CONSENSUS] PrePrepare from non-elected proposer",
			"from", from,
			"voterID", msg.VoterID,
			"expected", expected,
			"height", msg.BlockHeight,
			"viewID", msg.ViewID,
		)
		if m.peerScorer != nil {
			m.peerScorer.RecordMisbehavior(from)
		}
		return fmt.Errorf("sender is not the elected proposer for height %d view %d", msg.BlockHeight, msg.ViewID)
	}

	// Ensure block is present and valid before voting.
	if msg.Block == nil {
		consensusLogger().Warnw("[CONSENSUS] PrePrepare missing block payload",
			"from", from,
			"blockHash", msg.BlockHash,
		)
		if m.peerScorer != nil {
			m.peerScorer.RecordMisbehavior(from)
		}
		return fmt.Errorf("pre-prepare missing block payload")
	}
	if msg.Block.Hash != msg.BlockHash || msg.Block.Head == nil || msg.Block.Head.Height != msg.BlockHeight {
		consensusLogger().Warnw("[CONSENSUS] PrePrepare block mismatch",
			"from", from,
			"blockHash", msg.BlockHash,
			"blockHeight", msg.BlockHeight,
			"actualHash", msg.Block.Hash,
			"actualHeight", func() int {
				if msg.Block.Head != nil {
					return msg.Block.Head.Height
				}
				return -1
			}(),
		)
		if m.peerScorer != nil {
			m.peerScorer.RecordMisbehavior(from)
		}
		return fmt.Errorf("pre-prepare block mismatch")
	}
	if m.serviceProvider != nil {
		if !m.serviceProvider.ValidateBlockPoW(msg.Block) {
			consensusLogger().Warnw("[CONSENSUS] PrePrepare block failed PoW",
				"from", from,
				"blockHash", msg.BlockHash,
			)
			if m.peerScorer != nil {
				m.peerScorer.RecordMisbehavior(from)
			}
			return fmt.Errorf("pre-prepare block failed PoW validation")
		}
		if err := m.serviceProvider.ValidateBlock(msg.Block); err != nil {
			consensusLogger().Warnw("[CONSENSUS] PrePrepare block validation failed",
				"from", from,
				"blockHash", msg.BlockHash,
				"error", err,
			)
			if m.peerScorer != nil {
				m.peerScorer.RecordMisbehavior(from)
			}
			return fmt.Errorf("pre-prepare block validation failed: %w", err)
		}
	}

	// Cache the block for later finalization.
	m.putBlock(msg.BlockHash, msg.Block)

	// Record consensus participation for scoring
	if m.peerScorer != nil {
		m.peerScorer.RecordConsensusHelp(from)
	}

	// Ensure voter address exists in vault (with 0 balance) so /account shows all nodes
	if m.serviceProvider != nil {
		m.serviceProvider.EnsureAccount(msg.VoterAddr)
	}

	consensusLogger().Infow("[CONSENSUS] Processing PrePrepare",
		"from", from,
		"blockHash", msg.BlockHash,
		"height", msg.BlockHeight,
		"viewID", msg.ViewID,
		"seqID", msg.SequenceID,
	)

	// Use the logical voter ID (origin) for consensus semantics.
	return m.voting.HandlePrePrepare(msg, msg.VoterID)
}

// handlePrepare handles prepare messages
func (m *Manager) handlePrepare(data []byte, from peer.ID) error {
	msg, err := UnmarshalVotingMessage(data)
	if err != nil {
		consensusLogger().Warnw("[CONSENSUS] Failed to unmarshal prepare",
			"from", from,
			"error", err,
		)
		return fmt.Errorf("failed to unmarshal prepare: %w", err)
	}

	consensusLogger().Debugw("[CONSENSUS] Received Prepare",
		"from", from,
		"blockHash", msg.BlockHash,
		"height", msg.BlockHeight,
		"viewID", msg.ViewID,
		"seqID", msg.SequenceID,
		"voteType", msg.VoteType,
	)

	if err := m.verifyVotingMessage(msg, from); err != nil {
		consensusLogger().Warnw("[CONSENSUS] Prepare signature verification failed",
			"from", from,
			"blockHash", msg.BlockHash,
			"error", err,
		)
		if m.peerScorer != nil {
			m.peerScorer.RecordMisbehavior(from)
		}
		return err
	}

	if m.peerScorer != nil {
		m.peerScorer.RecordConsensusHelp(from)
	}

	if m.serviceProvider != nil {
		m.serviceProvider.EnsureAccount(msg.VoterAddr)
	}

	// Use the logical voter ID (origin) for consensus semantics.
	return m.voting.HandlePrepare(msg, msg.VoterID)
}

// handleCommit handles commit messages
func (m *Manager) handleCommit(data []byte, from peer.ID) error {
	msg, err := UnmarshalVotingMessage(data)
	if err != nil {
		consensusLogger().Warnw("[CONSENSUS] Failed to unmarshal commit",
			"from", from,
			"error", err,
		)
		return fmt.Errorf("failed to unmarshal commit: %w", err)
	}

	consensusLogger().Debugw("[CONSENSUS] Received Commit",
		"from", from,
		"blockHash", msg.BlockHash,
		"height", msg.BlockHeight,
		"viewID", msg.ViewID,
		"seqID", msg.SequenceID,
		"voteType", msg.VoteType,
	)

	if err := m.verifyVotingMessage(msg, from); err != nil {
		consensusLogger().Warnw("[CONSENSUS] Commit signature verification failed",
			"from", from,
			"blockHash", msg.BlockHash,
			"error", err,
		)
		if m.peerScorer != nil {
			m.peerScorer.RecordMisbehavior(from)
		}
		return err
	}

	if m.peerScorer != nil {
		m.peerScorer.RecordConsensusHelp(from)
	}

	if m.serviceProvider != nil {
		m.serviceProvider.EnsureAccount(msg.VoterAddr)
	}

	// Use the logical voter ID (origin) for consensus semantics.
	return m.voting.HandleCommit(msg, msg.VoterID)
}

func viewChangeSignBytes(newView int64, sender peer.ID) []byte {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(newView))
	payload := append([]byte("cerera-view-change-v1"), buf[:]...)
	payload = append(payload, []byte(sender)...)
	return payload
}

// handleViewChange handles signed view change messages from validators.
func (m *Manager) handleViewChange(data []byte, from peer.ID) error {
	var vcMsg message.ViewChange
	if err := json.Unmarshal(data, &vcMsg); err != nil {
		return fmt.Errorf("failed to unmarshal view change: %w", err)
	}
	if vcMsg.SenderID == "" || len(vcMsg.Signature) == 0 {
		return fmt.Errorf("unsigned view change")
	}
	if !m.IsValidator(vcMsg.SenderID) {
		return fmt.Errorf("view change sender %s is not a validator", vcMsg.SenderID)
	}
	pub := m.host.Peerstore().PubKey(vcMsg.SenderID)
	if pub == nil {
		if extracted, err := vcMsg.SenderID.ExtractPublicKey(); err == nil && extracted != nil {
			pub = extracted
		}
	}
	if pub == nil {
		return fmt.Errorf("missing public key for view change sender %s", vcMsg.SenderID)
	}
	ok, err := pub.Verify(viewChangeSignBytes(vcMsg.NewViewID, vcMsg.SenderID), vcMsg.Signature)
	if err != nil || !ok {
		return fmt.Errorf("invalid view change signature")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if vcMsg.NewViewID <= m.currentView {
		return nil
	}
	if vcMsg.NewViewID != m.currentView+1 {
		return fmt.Errorf("invalid view jump from %d to %d", m.currentView, vcMsg.NewViewID)
	}
	consensusLogger().Infow("View change",
		"oldView", m.currentView,
		"newView", vcMsg.NewViewID,
		"from", vcMsg.SenderID,
	)
	m.currentView = vcMsg.NewViewID
	return nil
}

// handlePrepareQuorum is called when prepare quorum is reached
func (m *Manager) handlePrepareQuorum(blockHash common.Hash, height int) {
	round := m.voting.GetCurrentRound()
	prepareCount := 0
	if round != nil {
		prepareCount = round.GetPrepareVoteCount()
		metrics.SetPrepareVotes(prepareCount)
	}
	consensusLogger().Infow("[CONSENSUS] Prepare quorum reached",
		"blockHash", blockHash,
		"height", height,
		"prepareVotes", prepareCount,
		"quorum", func() int {
			if round != nil {
				return round.Quorum
			}
			return m.voting.GetValidatorSet().Quorum()
		}(),
	)
}

// handleCommitQuorum is called when commit quorum is reached
func (m *Manager) handleCommitQuorum(blockHash common.Hash, height int) {
	round := m.voting.GetCurrentRound()
	commitCount := 0
	if round != nil {
		commitCount = round.GetCommitVoteCount()
		metrics.SetCommitVotes(commitCount)
	}
	consensusLogger().Infow("[CONSENSUS] Commit quorum reached - finalizing block",
		"blockHash", blockHash,
		"height", height,
		"commitVotes", commitCount,
		"quorum", func() int {
			if round != nil {
				return round.Quorum
			}
			return m.voting.GetValidatorSet().Quorum()
		}(),
	)

	// Retrieve block (prefer in-memory cache; fall back to chain lookup if present).
	b := m.getBlock(blockHash)
	if b == nil && m.serviceProvider != nil {
		consensusLogger().Debugw("[CONSENSUS] Block not in cache, fetching from chain",
			"blockHash", blockHash,
		)
		b = m.serviceProvider.GetBlockByHash(blockHash)
	}
	if b == nil {
		consensusLogger().Warnw("[CONSENSUS] Finalized block not found locally",
			"blockHash", blockHash,
			"height", height,
		)
		return
	}

	consensusLogger().Debugw("[CONSENSUS] Validating finalized block",
		"blockHash", blockHash,
		"height", height,
	)

	// Validate again before adding.
	if m.serviceProvider != nil {
		if !m.serviceProvider.ValidateBlockPoW(b) {
			consensusLogger().Warnw("[CONSENSUS] Finalized block failed PoW validation",
				"blockHash", blockHash,
				"height", height,
			)
			return
		}
		if err := m.serviceProvider.ValidateBlock(b); err != nil {
			consensusLogger().Warnw("[CONSENSUS] Finalized block failed validation",
				"error", err,
				"blockHash", blockHash,
				"height", height,
			)
			return
		}
	}

	// Add to chain if available.
	if m.serviceProvider != nil {
		if existing := m.serviceProvider.GetBlockByHeight(b.Head.Height); existing != nil && existing.Hash == b.Hash {
			// Block already applied (e.g. via pubsub/sync before commit quorum).
			m.deleteBlock(blockHash)
			metrics.SetPrepareVotes(0)
			metrics.SetCommitVotes(0)
			return
		}
		if existing := m.serviceProvider.GetBlockByHeight(b.Head.Height); existing != nil && existing.Hash != b.Hash {
			if m.forkCompeting != nil {
				m.forkCompeting.OnCompetingBlock(existing, b, peer.ID("consensus"))
			}
		}
		consensusLogger().Infow("[CONSENSUS] Adding finalized block to chain",
			"blockHash", blockHash,
			"height", height,
		)
		if err := m.serviceProvider.AddBlock(b); err != nil {
			metrics.RecordConsensusRoundFailed()
			consensusLogger().Errorw("[CONSENSUS] Failed to add finalized block to chain",
				"error", err,
				"blockHash", blockHash,
				"height", height,
			)
			return
		}
		metrics.RecordConsensusRoundCompleted()
		consensusLogger().Infow("[CONSENSUS] Block successfully added to chain",
			"blockHash", blockHash,
			"height", height,
		)
	} else {
		consensusLogger().Warnw("[CONSENSUS] Chain provider not set; cannot add block",
			"blockHash", blockHash,
			"height", height,
		)
	}

	// Notify via node event bus.
	if m.eventsPublisher != nil {
		_ = m.eventsPublisher.Publish(events.Event{
			Kind:       events.ChainHeadUpdated,
			Block:      b,
			HeadSource: events.HeadFinalized,
		})
	}

	// Cleanup cache entry and reset vote gauges for next round
	m.deleteBlock(blockHash)
	metrics.SetPrepareVotes(0)
	metrics.SetCommitVotes(0)
}

func (m *Manager) handleRoundTimeout(key RoundKey, blockHash common.Hash) {
	m.deleteBlock(blockHash)
	metrics.RecordConsensusRoundFailed()
	consensusLogger().Warnw("[CONSENSUS] Round timeout - initiating view change",
		"blockHash", blockHash,
		"height", key.Height,
		"viewID", key.ViewID,
		"seqID", key.SequenceID,
		"currentView", m.GetCurrentView(),
	)

	// Minimal view-change: bump view and broadcast.
	newView := m.GetCurrentView() + 1
	consensusLogger().Infow("[CONSENSUS] Requesting view change",
		"oldView", m.GetCurrentView(),
		"newView", newView,
	)
	if err := m.RequestViewChange(newView); err != nil {
		consensusLogger().Errorw("[CONSENSUS] Failed to request view change",
			"error", err,
			"newView", newView,
		)
	} else {
		consensusLogger().Infow("[CONSENSUS] View change requested successfully",
			"newView", newView,
		)
	}
}

// broadcastVote broadcasts a voting message
func (m *Manager) broadcastVote(msg *VotingMessage) error {
	// Ensure the message is signed before broadcasting.
	if err := m.signVotingMessage(msg); err != nil {
		return fmt.Errorf("failed to sign vote: %w", err)
	}

	data, err := msg.Marshal()
	if err != nil {
		return fmt.Errorf("failed to marshal vote: %w", err)
	}

	if m.broadcastMsg != nil {
		if err := m.broadcastMsg(int(msg.Type), data, nil); err != nil {
			return err
		}
	}

	// GossipSub never delivers own messages; loop votes back when running alone.
	// Must be async: broadcastVote is invoked while VotingManager holds its mutex.
	if m.isSoloMode() {
		msgType := int(msg.Type)
		voterID := m.host.ID()
		go func() {
			if err := m.HandleConsensusMessage(msgType, data, voterID); err != nil {
				consensusLogger().Warnw("[CONSENSUS] Solo mode local vote delivery failed",
					"type", msgType,
					"error", err,
				)
			}
		}()
	}

	return nil
}

func (m *Manager) signVotingMessage(msg *VotingMessage) error {
	if msg == nil {
		return fmt.Errorf("nil voting message")
	}
	// Force voter ID to self for outbound messages.
	msg.VoterID = m.host.ID()

	priv := m.host.Peerstore().PrivKey(m.host.ID())
	if priv == nil {
		return fmt.Errorf("missing private key for local peer")
	}

	payload, err := msg.SignBytes()
	if err != nil {
		return err
	}

	sig, err := priv.Sign(payload)
	if err != nil {
		return err
	}
	msg.Signature = sig
	return nil
}

func (m *Manager) verifyVotingMessage(msg *VotingMessage, from peer.ID) error {
	if msg == nil {
		return fmt.Errorf("nil voting message")
	}
	if msg.VoterID == "" {
		return fmt.Errorf("missing voter ID")
	}
	if len(msg.Signature) == 0 {
		return fmt.Errorf("missing signature")
	}

	// Always verify against the logical voter (message origin), not the relay peer.
	voterID := msg.VoterID

	pub := m.host.Peerstore().PubKey(voterID)
	if pub == nil {
		// Attempt extraction for inline public keys.
		if extracted, err := voterID.ExtractPublicKey(); err == nil && extracted != nil {
			pub = extracted
			m.host.Peerstore().AddPubKey(voterID, pub)
		}
	}
	if pub == nil {
		return fmt.Errorf("missing public key for peer %s", voterID)
	}

	payload, err := msg.SignBytes()
	if err != nil {
		return err
	}
	ok, err := pub.Verify(payload, msg.Signature)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("invalid signature")
	}

	// If the transport relay differs from the logical voter, log it for diagnostics
	// but do not treat it as an error (this is normal for GossipSub).
	if from != "" && from != voterID {
		consensusLogger().Debugw("[CONSENSUS] Voting message relayed by different peer",
			"voterID", voterID,
			"relayFrom", from,
		)
	}

	// Best-effort: ensure peerstore has the pubkey cached for later.
	m.host.Peerstore().AddPubKey(voterID, pub)

	return nil
}

// AddValidator adds a validator to the set
func (m *Manager) AddValidator(peerID peer.ID) {
	m.voting.GetValidatorSet().AddValidator(peerID)
	newCount := m.voting.GetValidatorSet().Size()
	newQuorum := m.voting.GetValidatorSet().Quorum()
	consensusLogger().Infow("[CONSENSUS] Validator added",
		"peer", peerID,
		"validatorCount", newCount,
		"quorum", newQuorum,
	)
}

// RemoveValidator removes a validator from the set
func (m *Manager) RemoveValidator(peerID peer.ID) {
	m.voting.GetValidatorSet().RemoveValidator(peerID)
	newCount := m.voting.GetValidatorSet().Size()
	newQuorum := m.voting.GetValidatorSet().Quorum()
	consensusLogger().Infow("[CONSENSUS] Validator removed",
		"peer", peerID,
		"validatorCount", newCount,
		"quorum", newQuorum,
	)
}

// IsValidator checks if a peer is a validator
func (m *Manager) IsValidator(peerID peer.ID) bool {
	return m.voting.GetValidatorSet().IsValidator(peerID)
}

// GetValidatorCount returns the number of validators
func (m *Manager) GetValidatorCount() int {
	return m.voting.GetValidatorSet().Size()
}

// GetQuorum returns the required quorum size
func (m *Manager) GetQuorum() int {
	return m.voting.GetValidatorSet().Quorum()
}

// IsProposerForHeight reports whether the local node is the deterministic
// block proposer for the given height in the current view.
func (m *Manager) IsProposerForHeight(height int) bool {
	if m.isSoloMode() {
		return true
	}
	validators := m.voting.GetValidatorSet().GetValidators()
	if len(validators) <= 1 {
		return true
	}
	m.mu.RLock()
	view := m.currentView
	m.mu.RUnlock()
	expected := m.ExpectedProposer(height, view)
	return expected == "" || expected == m.host.ID()
}

// ExpectedProposer returns the deterministic proposer for (height, viewID), or "" when unknown.
func (m *Manager) ExpectedProposer(height int, viewID int64) peer.ID {
	validators := m.voting.GetValidatorSet().GetValidators()
	if len(validators) == 0 {
		return ""
	}
	sort.Slice(validators, func(i, j int) bool { return validators[i] < validators[j] })
	idx := int((uint64(height) + uint64(viewID)) % uint64(len(validators)))
	return validators[idx]
}

// GetCurrentView returns the current view ID
func (m *Manager) GetCurrentView() int64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.currentView
}

// GetSequenceID returns the current sequence ID
func (m *Manager) GetSequenceID() int64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.sequenceID
}

// SetForkCompeting wires fork detection for competing finalized blocks.
func (m *Manager) SetForkCompeting(fc interface {
	OnCompetingBlock(local, remote *block.Block, from peer.ID)
}) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.forkCompeting = fc
}

// SetEventPublisher wires the node event bus for finalized blocks.
func (m *Manager) SetEventPublisher(pub events.Publisher) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.eventsPublisher = pub
}

// SetBroadcastFunc sets the function for broadcasting consensus messages
func (m *Manager) SetBroadcastFunc(broadcast func(int, []byte, []byte) error) {
	m.broadcastMsg = broadcast
}

// GetCurrentRound returns the current consensus round state
func (m *Manager) GetCurrentRound() *RoundState {
	return m.voting.GetCurrentRound()
}

// RequestViewChange signs, applies locally, and broadcasts a single-step view change.
func (m *Manager) RequestViewChange(newView int64) error {
	m.mu.Lock()
	if newView <= m.currentView {
		m.mu.Unlock()
		return fmt.Errorf("new view must be greater than current view")
	}
	if newView != m.currentView+1 {
		m.mu.Unlock()
		return fmt.Errorf("view change must advance by exactly 1")
	}
	priv := m.host.Peerstore().PrivKey(m.host.ID())
	if priv == nil {
		m.mu.Unlock()
		return fmt.Errorf("missing local peer private key")
	}
	sig, err := priv.Sign(viewChangeSignBytes(newView, m.host.ID()))
	if err != nil {
		m.mu.Unlock()
		return err
	}
	vcMsg := &message.ViewChange{
		NewViewID: newView,
		SenderID:  m.host.ID(),
		Signature: sig,
		CMsg:      make(map[int64]*message.CheckPoint),
		PMsg:      make(map[int64]*message.PTuple),
	}
	m.currentView = newView
	m.mu.Unlock()

	data, err := json.Marshal(vcMsg)
	if err != nil {
		return fmt.Errorf("failed to marshal view change: %w", err)
	}
	if m.broadcastMsg != nil {
		return m.broadcastMsg(int(message.MTViewChange), data, nil)
	}
	return nil
}

// Status returns the current consensus status
type ConsensusStatus struct {
	CurrentView    int64          `json:"currentView"`
	SequenceID     int64          `json:"sequenceId"`
	ValidatorCount int            `json:"validatorCount"`
	Quorum         int            `json:"quorum"`
	IsInRound      bool           `json:"isInRound"`
	RoundState     ConsensusState `json:"roundState,omitempty"`
	RoundBlockHash string         `json:"roundBlockHash,omitempty"`
}

// GetStatus returns the current consensus status
func (m *Manager) GetStatus() ConsensusStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()

	status := ConsensusStatus{
		CurrentView:    m.currentView,
		SequenceID:     m.sequenceID,
		ValidatorCount: m.voting.GetValidatorSet().Size(),
		Quorum:         m.voting.GetValidatorSet().Quorum(),
	}

	round := m.voting.GetCurrentRound()
	if round != nil {
		status.IsInRound = true
		status.RoundState = round.GetState()
		status.RoundBlockHash = round.BlockHash.String()
	}

	return status
}

// AutoRegisterValidators automatically registers connected peers as validators
func (m *Manager) AutoRegisterValidators() {
	peers := m.peerManager.GetPeerIDs()
	for _, peerID := range peers {
		if !m.IsValidator(peerID) {
			m.AddValidator(peerID)
		}
	}

	// Also add self
	if !m.IsValidator(m.host.ID()) {
		m.AddValidator(m.host.ID())
	}
}

// MonitorValidators monitors validator status
func (m *Manager) MonitorValidators() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			if m.isAutoRegister() {
				m.AutoRegisterValidators()
			}
		}
	}
}

const MaxCachedBlocks = 256

func (m *Manager) putBlock(hash common.Hash, b *block.Block) {
	if b == nil {
		return
	}
	m.blocksMu.Lock()
	defer m.blocksMu.Unlock()
	if _, exists := m.blocks[hash]; !exists && len(m.blocks) >= MaxCachedBlocks {
		var oldestHash common.Hash
		oldestHeight := -1
		for h, blk := range m.blocks {
			if blk == nil || blk.Head == nil {
				oldestHash = h
				break
			}
			if oldestHeight == -1 || blk.Head.Height < oldestHeight {
				oldestHeight = blk.Head.Height
				oldestHash = h
			}
		}
		delete(m.blocks, oldestHash)
	}
	m.blocks[hash] = b
}

func (m *Manager) getBlock(hash common.Hash) *block.Block {
	m.blocksMu.RLock()
	b := m.blocks[hash]
	m.blocksMu.RUnlock()
	return b
}

func (m *Manager) deleteBlock(hash common.Hash) {
	m.blocksMu.Lock()
	delete(m.blocks, hash)
	m.blocksMu.Unlock()
}
