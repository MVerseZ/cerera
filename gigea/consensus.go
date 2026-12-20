package gigea

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/cerera/core/block"
	"github.com/cerera/core/types"
	"github.com/cerera/internal/logger"
	"github.com/prometheus/client_golang/prometheus"
)

var consensusLogger = logger.Named("gigea")

// chainChanCapacity bounds buffered blocks between the engine funnel and the
// consensus consumer so producers never block on a slow or absent receiver.
const chainChanCapacity = 8

type Voter struct {
	V uint64
}

type ConsensusState uint32

const (
	Follower ConsensusState = iota
	Candidate
	Leader
	Validator
	Miner
	Shutdown
)

func (s ConsensusState) String() string {
	switch s {
	case Follower:
		return "Follower"
	case Candidate:
		return "Candidate"
	case Validator:
		return "Validator"
	case Miner:
		return "Miner"
	case Leader:
		return "Leader"
	case Shutdown:
		return "Shutdown"
	default:
		return "Unknown"
	}
}

type CSP struct {
	address *types.Address
	state   ConsensusState
}

type NodeInfo struct {
	Address     types.Address
	NetworkAddr string
	LastSeen    int64
	IsConnected bool
}

type Consensus struct {
	Nonce  uint64
	Status int
	Voters []types.Address
	Nodes  map[string]*NodeInfo // Map of address -> NodeInfo

	Chain chan *block.Block
	term  uint64
}

var (
	C      Consensus
	G      CSP
	Status []byte
	mu     sync.RWMutex // Mutex for protecting global variables
	engineStopOnce sync.Once
)

var (
	consensusVotersTotal = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "consensus_voters_total",
		Help: "Total number of consensus voters",
	})
	consensusNodesTotal = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "consensus_nodes_total",
		Help: "Total number of known consensus nodes",
	})
	consensusState = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "consensus_state",
		Help: "Current consensus state (0=Follower, 1=Candidate, 2=Leader, 3=Validator, 4=Miner, 5=Shutdown)",
	})
	consensusNonce = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "consensus_nonce",
		Help: "Current consensus nonce",
	})
	consensusPeriodAdvancesTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "consensus_period_advances_total",
		Help: "Total number of consensus period advances",
	})
	consensusStatus = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "consensus_status",
		Help: "Current consensus status",
	})
)

func init() {
	prometheus.MustRegister(
		consensusVotersTotal,
		consensusNodesTotal,
		consensusState,
		consensusNonce,
		consensusPeriodAdvancesTotal,
		consensusStatus,
	)
}

func Init(ctx context.Context, lAddr types.Address) error {
	C = Consensus{
		Nonce:  1337,
		Chain:  make(chan *block.Block, chainChanCapacity),
		Voters: make([]types.Address, 0),
		Nodes:  make(map[string]*NodeInfo),
		term:   0,
	}
	G = CSP{state: Follower, address: &lAddr}
	C.Voters = append(C.Voters, lAddr)
	E = Engine{Port: 32000}
	E.Start(lAddr)
	Status = []byte{0x0, 0x0, 0x0, 0x0, 0x0}

	// Update initial metrics
	updateConsensusMetrics()

	return nil
}

// StopEngine stops the gigea engine background loop.
func StopEngine() {
	engineStopOnce.Do(func() {
		if E.MaintainTicker != nil {
			E.MaintainTicker.Stop()
		}
		if E.stopCh != nil {
			close(E.stopCh)
		}
	})
}

func SetStatus(s int) {
	SetConsensusStatus(s)
}

// Notify forwards a block to the consensus chain channel when this node leads
// block production (Leader or Miner). The send never holds the consensus lock
// and never blocks: when the buffer is full the block is dropped with a
// warning instead of stalling the caller.
func (c *Consensus) Notify(b *block.Block) {
	mu.RLock()
	state := G.state
	ch := c.Chain
	mu.RUnlock()

	if state != Leader && state != Miner || ch == nil {
		return
	}
	select {
	case ch <- b:
	default:
		height := 0
		if b != nil && b.Head != nil {
			height = b.Head.Height
		}
		consensusLogger.Warnw("Consensus block channel full, dropping block", "height", height)
	}
}

// Safe methods for accessing global variables

// GetConsensusState safely returns the current consensus state
func GetConsensusState() ConsensusState {
	mu.RLock()
	defer mu.RUnlock()
	return G.state
}

// SetConsensusState safely sets the consensus state
func SetConsensusState(state ConsensusState) {
	mu.Lock()
	defer mu.Unlock()
	G.state = state
	consensusState.Set(float64(state))
}

// GetConsensusStatus safely returns the current consensus status
func GetConsensusStatus() int {
	mu.RLock()
	defer mu.RUnlock()
	return C.Status
}

// SetConsensusStatus safely sets the consensus status
func SetConsensusStatus(status int) {
	mu.Lock()
	defer mu.Unlock()
	C.Status = status
	consensusStatus.Set(float64(status))
}

// AddVoter safely adds a voter to the consensus
func AddVoter(addr types.Address) {
	mu.Lock()
	defer mu.Unlock()
	// Check if the voter already exists in the list
	for _, voter := range C.Voters {
		if voter == addr {
			// Voter already exists, do not add again
			return
		}
	}
	C.Voters = append(C.Voters, addr)
	consensusVotersTotal.Set(float64(len(C.Voters)))
	for _, voter := range C.Voters {
		fmt.Printf("\t\tVoter: %s\r\n", voter.String())
	}
	fmt.Printf("\tVoters: %d\r\n", len(C.Voters))
}

// GetVoters safely returns a copy of the voters list
func GetVoters() []types.Address {
	mu.RLock()
	defer mu.RUnlock()
	voters := make([]types.Address, len(C.Voters))
	copy(voters, C.Voters)
	return voters
}

// GetConsensusInfo safely returns consensus information
func GetConsensusInfo() map[string]interface{} {
	mu.RLock()
	defer mu.RUnlock()
	return map[string]interface{}{
		"status":  C.Status,
		"address": G.address.String(),
		"voters":  len(C.Voters),
		"nodes":   len(C.Nodes),
		"nonce":   C.Nonce,
	}
}

// Node management methods

// AddNode safely adds or updates a node in the network
func AddNode(address types.Address, networkAddr string) {
	mu.Lock()
	defer mu.Unlock()
	addrStr := address.String()
	C.Nodes[addrStr] = &NodeInfo{
		Address:     address,
		NetworkAddr: networkAddr,
		LastSeen:    time.Now().Unix(),
		IsConnected: true,
	}
	consensusNodesTotal.Set(float64(len(C.Nodes)))
}

// GetNodes safely returns a copy of all known nodes
func GetNodes() map[string]*NodeInfo {
	mu.RLock()
	defer mu.RUnlock()
	nodes := make(map[string]*NodeInfo)
	for addr, node := range C.Nodes {
		nodes[addr] = &NodeInfo{
			Address:     node.Address,
			NetworkAddr: node.NetworkAddr,
			LastSeen:    node.LastSeen,
			IsConnected: node.IsConnected,
		}
	}
	return nodes
}

// UpdateNodeLastSeen updates the last seen timestamp for a node
func UpdateNodeLastSeen(address types.Address) {
	mu.Lock()
	defer mu.Unlock()
	addrStr := address.String()
	if node, exists := C.Nodes[addrStr]; exists {
		node.LastSeen = time.Now().Unix()
		node.IsConnected = true
	}
}

// RemoveNode safely removes a node from the network
func RemoveNode(address types.Address) {
	mu.Lock()
	defer mu.Unlock()
	addrStr := address.String()
	if node, exists := C.Nodes[addrStr]; exists {
		node.IsConnected = false
	}
}

// GetAndIncrementNonce atomically gets the current nonce and increments it
func GetAndIncrementNonce() uint64 {
	mu.Lock()
	defer mu.Unlock()
	currentNonce := C.Nonce
	C.Nonce++
	return currentNonce
}

// GetNonce safely returns the current nonce without incrementing
func GetNonce() uint64 {
	mu.RLock()
	defer mu.RUnlock()
	return C.Nonce
}

// SetNonce safely sets the consensus nonce
func SetNonce(nonce uint64) {
	mu.Lock()
	defer mu.Unlock()
	oldNonce := C.Nonce
	C.Nonce = nonce
	consensusNonce.Set(float64(nonce))
	if nonce > oldNonce {
		consensusPeriodAdvancesTotal.Inc()
	}
}

// updateConsensusMetrics updates all consensus-related metrics
func updateConsensusMetrics() {
	mu.RLock()
	defer mu.RUnlock()
	consensusVotersTotal.Set(float64(len(C.Voters)))
	consensusNodesTotal.Set(float64(len(C.Nodes)))
	consensusState.Set(float64(G.state))
	consensusNonce.Set(float64(C.Nonce))
	consensusStatus.Set(float64(C.Status))
}
