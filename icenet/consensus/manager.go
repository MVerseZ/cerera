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
	"github.com/libp2p/go-libp2p/core/crypto"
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

	mu                  sync.RWMutex
	ctx                 context.Context
	cancel              context.CancelFunc
	currentView         int64
	sequenceID          int64
	seedNodesSet        bool
	autoRegister        bool
	localPeerAddr       types.Address
	validatorAddrs      map[peer.ID]types.Address
	viewChangeVotes     map[int64]map[peer.ID]bool
	voteLocks           map[voteLockKey]common.Hash
	lastFinalizedHeight int
	lastFinalizedHash   common.Hash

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
		localPeerAddr:   localPeerAddr,
		blocks:          make(map[common.Hash]*block.Block),
		validatorAddrs:  make(map[peer.ID]types.Address),
		viewChangeVotes: make(map[int64]map[peer.ID]bool),
		voteLocks:       make(map[voteLockKey]common.Hash),
	}
	if serviceProvider != nil {
		m.lastFinalizedHeight = serviceProvider.GetCurrentHeight()
		m.lastFinalizedHash = serviceProvider.GetLatestHash()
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

	if !m.IsProposerForHeight(b.Head.Height) {
		return fmt.Errorf("local node is not the elected proposer for height %d view %d", b.Head.Height, m.GetCurrentView())
	}

	if m.serviceProvider != nil {
		serviceProvider := m.serviceProvider
		if err := serviceProvider.ValidateLiveBlock(b); err != nil {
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
	if err := m.recordVoteOrEquivocation(msg.VoterID, message.MTPrePrepare, msg.BlockHeight, msg.ViewID, msg.SequenceID, msg.BlockHash); err != nil {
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
		if err := m.serviceProvider.ValidateLiveBlock(msg.Block); err != nil {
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
	if err := m.recordVoteOrEquivocation(msg.VoterID, message.MTPrepare, msg.BlockHeight, msg.ViewID, msg.SequenceID, msg.BlockHash); err != nil {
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
	if err := m.recordVoteOrEquivocation(msg.VoterID, message.MTCommit, msg.BlockHeight, msg.ViewID, msg.SequenceID, msg.BlockHash); err != nil {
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

func prepareCertSignBytes(viewID, seqID int64, digest string, voterID peer.ID) []byte {
	var buf [16]byte
	binary.BigEndian.PutUint64(buf[0:8], uint64(viewID))
	binary.BigEndian.PutUint64(buf[8:16], uint64(seqID))
	payload := append([]byte("cerera-prepare-cert-v1"), buf[:]...)
	payload = append(payload, []byte(digest)...)
	payload = append(payload, 0)
	payload = append(payload, []byte(voterID)...)
	return payload
}

type voteLockKey struct {
	voter  peer.ID
	phase  message.MType
	height int
	viewID int64
	seqID  int64
}

func (m *Manager) recordVoteOrEquivocation(voter peer.ID, phase message.MType, height int, viewID, seqID int64, hash common.Hash) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := voteLockKey{voter: voter, phase: phase, height: height, viewID: viewID, seqID: seqID}
	if prev, ok := m.voteLocks[key]; ok && prev != hash {
		return fmt.Errorf("equivocation from validator %s at height %d view %d seq %d", voter, height, viewID, seqID)
	}
	if len(m.voteLocks) > 8192 {
		minHeight := m.lastFinalizedHeight - 1
		for k := range m.voteLocks {
			if k.height < minHeight {
				delete(m.voteLocks, k)
			}
		}
	}
	m.voteLocks[key] = hash
	return nil
}

func (m *Manager) verifyPrepareCertificate(vc *message.ViewChange) error {
	if len(vc.PMsg) == 0 {
		return nil
	}
	m.mu.RLock()
	lastHeight := m.lastFinalizedHeight
	lastHash := m.lastFinalizedHash
	m.mu.RUnlock()

	validators := m.voting.GetValidatorSet()
	for seqID, pt := range vc.PMsg {
		if pt == nil || pt.PPMsg == nil {
			return fmt.Errorf("malformed prepare certificate at seq %d", seqID)
		}
		if pt.PPMsg.SequenceID != seqID {
			return fmt.Errorf("prepare certificate sequence mismatch: %d != %d", pt.PPMsg.SequenceID, seqID)
		}
		if int(seqID) <= lastHeight {
			if lastHash != (common.Hash{}) && pt.PPMsg.Digest != lastHash.Hex() {
				return fmt.Errorf("prepare certificate conflicts with finalized block at height %d", seqID)
			}
			continue
		}
		if pt.PPMsg.ViewID >= vc.NewViewID {
			return fmt.Errorf("prepare certificate view %d must precede new view %d", pt.PPMsg.ViewID, vc.NewViewID)
		}
		if len(pt.PMsg) == 0 {
			return fmt.Errorf("empty prepare certificate at seq %d", seqID)
		}
		seen := make(map[peer.ID]bool)
		for _, p := range pt.PMsg {
			if p == nil || p.VoterID == "" || seen[p.VoterID] || !validators.IsValidator(p.VoterID) {
				continue
			}
			if p.ViewID != pt.PPMsg.ViewID || p.SequenceID != seqID || p.Digest != pt.PPMsg.Digest {
				return fmt.Errorf("prepare certificate vote mismatch at seq %d", seqID)
			}
			pub := m.host.Peerstore().PubKey(p.VoterID)
			if pub == nil {
				if extracted, err := p.VoterID.ExtractPublicKey(); err == nil {
					pub = extracted
				}
			}
			if pub == nil {
				return fmt.Errorf("missing public key for certificate voter %s", p.VoterID)
			}
			ok, err := pub.Verify(prepareCertSignBytes(p.ViewID, p.SequenceID, p.Digest, p.VoterID), p.Signature)
			if err != nil || !ok {
				return fmt.Errorf("invalid prepare certificate signature from %s", p.VoterID)
			}
			seen[p.VoterID] = true
		}
		if len(seen) < validators.Quorum() {
			return fmt.Errorf("prepare certificate at seq %d has %d votes, need quorum %d", seqID, len(seen), validators.Quorum())
		}
	}
	return nil
}

// handleViewChange collects signed view-change votes and advances only on quorum.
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

	m.mu.RLock()
	curView := m.currentView
	m.mu.RUnlock()
	if vcMsg.NewViewID <= curView {
		return nil
	}
	if vcMsg.NewViewID != curView+1 {
		return fmt.Errorf("invalid view jump from %d to %d", curView, vcMsg.NewViewID)
	}
	if err := m.verifyPrepareCertificate(&vcMsg); err != nil {
		if m.peerScorer != nil {
			m.peerScorer.RecordMisbehavior(from)
		}
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if vcMsg.NewViewID <= m.currentView {
		return nil
	}
	if vcMsg.NewViewID != m.currentView+1 {
		return fmt.Errorf("invalid view jump from %d to %d", m.currentView, vcMsg.NewViewID)
	}
	votes := m.viewChangeVotes[vcMsg.NewViewID]
	if votes == nil {
		votes = make(map[peer.ID]bool)
		m.viewChangeVotes[vcMsg.NewViewID] = votes
	}
	votes[vcMsg.SenderID] = true
	m.tryAdvanceViewLocked(vcMsg.NewViewID, vcMsg.SenderID)
	return nil
}

// tryAdvanceViewLocked advances currentView once a BFT quorum of validators
// has voted for newView. Caller must hold m.mu (write).
func (m *Manager) tryAdvanceViewLocked(newView int64, from peer.ID) {
	if newView <= m.currentView {
		return
	}
	votes := m.viewChangeVotes[newView]
	if len(votes) < m.GetQuorum() {
		consensusLogger().Debugw("View change vote recorded, waiting for quorum",
			"newView", newView,
			"votes", len(votes),
			"quorum", m.GetQuorum(),
			"from", from,
		)
		return
	}
	consensusLogger().Infow("View change quorum reached",
		"oldView", m.currentView,
		"newView", newView,
		"votes", len(votes),
	)
	m.currentView = newView
	for v := range m.viewChangeVotes {
		if v <= newView {
			delete(m.viewChangeVotes, v)
		}
	}
	m.voting.AbortRoundsBelowView(newView)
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
	m.mu.Lock()
	if height > m.lastFinalizedHeight {
		m.lastFinalizedHeight = height
		m.lastFinalizedHash = blockHash
	}
	m.mu.Unlock()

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
	if msg.Type == message.MTPrepare {
		certSig, err := priv.Sign(prepareCertSignBytes(msg.ViewID, msg.SequenceID, msg.BlockHash.Hex(), m.host.ID()))
		if err != nil {
			return err
		}
		msg.CertSignature = certSig
	}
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
	if msg.Type == message.MTPrepare {
		if len(msg.CertSignature) == 0 {
			return fmt.Errorf("missing prepare certificate signature")
		}
		certOK, err := pub.Verify(prepareCertSignBytes(msg.ViewID, msg.SequenceID, msg.BlockHash.Hex(), voterID), msg.CertSignature)
		if err != nil || !certOK {
			return fmt.Errorf("invalid prepare certificate signature")
		}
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

	if err := m.BindValidatorAddress(voterID, msg.VoterAddr); err != nil {
		return err
	}

	return nil
}

// BindValidatorAddress records the authenticated Cerera address of a validator.
// Once bound, a different address claimed by the same PeerID is rejected.
func (m *Manager) BindValidatorAddress(pid peer.ID, addr types.Address) error {
	if pid == "" || addr.IsEmpty() {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.validatorAddrs[pid]; ok && existing != addr {
		return fmt.Errorf("validator %s address conflict: bound %s, got %s", pid, existing.Hex(), addr.Hex())
	}
	m.validatorAddrs[pid] = addr
	return nil
}

func (m *Manager) validatorAddress(pid peer.ID) types.Address {
	if pid == m.host.ID() && !m.localPeerAddr.IsEmpty() {
		return m.localPeerAddr
	}
	m.mu.RLock()
	addr := m.validatorAddrs[pid]
	m.mu.RUnlock()
	if !addr.IsEmpty() {
		return addr
	}
	if m.peerManager != nil {
		if info := m.peerManager.GetPeer(pid); info != nil {
			return info.Address
		}
	}
	return types.Address{}
}

// ValidateBlockProposer verifies that a live-tip block was mined by the
// deterministic proposer elected for (height, currentView).
func (m *Manager) ValidateBlockProposer(b *block.Block) error {
	if b == nil || b.Head == nil {
		return fmt.Errorf("block header is nil")
	}
	if m.isSoloMode() {
		return nil
	}
	view := m.GetCurrentView()
	expected := m.ExpectedProposer(b.Head.Height, view)
	if expected == "" {
		return nil
	}
	wantAddr := m.validatorAddress(expected)
	if wantAddr.IsEmpty() {
		return fmt.Errorf("proposer address unknown for validator %s", expected)
	}
	if b.Head.Node != wantAddr {
		return fmt.Errorf("block miner %s does not match elected proposer %s (%s)", b.Head.Node.Hex(), expected, wantAddr.Hex())
	}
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

// RequestViewChange signs and broadcasts a single-step view change with the
// local checkpoint and highest prepare certificate. The view advances once a
// quorum of validators votes for it (immediately in solo mode).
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

	cmsg := make(map[int64]*message.CheckPoint)
	if m.lastFinalizedHeight > 0 {
		cmsg[int64(m.lastFinalizedHeight)] = &message.CheckPoint{
			SequenceID: int64(m.lastFinalizedHeight),
			Digest:     m.lastFinalizedHash.Hex(),
			ViewID:     m.currentView,
		}
	}
	pmsg := m.buildPrepareCertificateLocked(priv)

	vcMsg := &message.ViewChange{
		NewViewID: newView,
		LastCPSeq: int64(m.lastFinalizedHeight),
		SenderID:  m.host.ID(),
		Signature: sig,
		CMsg:      cmsg,
		PMsg:      pmsg,
	}
	votes := m.viewChangeVotes[newView]
	if votes == nil {
		votes = make(map[peer.ID]bool)
		m.viewChangeVotes[newView] = votes
	}
	votes[m.host.ID()] = true
	m.tryAdvanceViewLocked(newView, m.host.ID())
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

func (m *Manager) buildPrepareCertificateLocked(priv crypto.PrivKey) map[int64]*message.PTuple {
	pmsg := make(map[int64]*message.PTuple)
	round := m.voting.GetCurrentRound()
	if round == nil || round.GetState() != StateCommit || round.ViewID >= m.currentView+1 {
		return pmsg
	}
	seqID := round.SequenceID
	digest := round.BlockHash.Hex()
	prepares := make(message.PrepareMsg)
	round.mu.RLock()
	for voter, vote := range round.PrepareVotes {
		if vote == nil || vote.VoteType != VoteApprove {
			continue
		}
		sig := vote.CertSignature
		if voter == m.host.ID() && len(sig) == 0 && priv != nil {
			if localSig, err := priv.Sign(prepareCertSignBytes(round.ViewID, seqID, digest, voter)); err == nil {
				sig = localSig
			}
		}
		if len(sig) == 0 {
			continue
		}
		prepares[int64(len(prepares))] = &message.Prepare{
			ViewID:     round.ViewID,
			SequenceID: seqID,
			Digest:     digest,
			VoterID:    voter,
			Signature:  sig,
		}
	}
	round.mu.RUnlock()
	if len(prepares) >= m.GetQuorum() {
		pmsg[seqID] = &message.PTuple{
			PPMsg: &message.PrePrepare{ViewID: round.ViewID, SequenceID: seqID, Digest: digest},
			PMsg:  prepares,
		}
	}
	return pmsg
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
