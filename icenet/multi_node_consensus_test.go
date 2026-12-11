package icenet

import (
	"context"
	"crypto/mldsa"
	"sync"
	"testing"
	"time"

	"github.com/cerera/config"
	"github.com/cerera/core/block"
	"github.com/cerera/core/chain"
	"github.com/cerera/core/common"
	"github.com/cerera/core/pool"
	"github.com/cerera/core/storage"
	"github.com/cerera/core/types"
	"github.com/cerera/icenet/consensus"
	"github.com/cerera/icenet/peers"
	iceservice "github.com/cerera/icenet/service"
	"github.com/cerera/internal/coinbase"
	"github.com/cerera/internal/validator"
	"github.com/libp2p/go-libp2p/core/peer"
)

func newConsensusNode(t *testing.T, nodeKey *mldsa.PrivateKey, faucetAddr types.Address) (*validator.CoreValidator, *storage.D5Vault, *chain.Chain, types.Address) {
	t.Helper()
	addr := types.PubkeyToAddress(nodeKey.PublicKey())
	cfg := config.Config{
		IN_MEM: true,
		Chain:  config.ChainConfig{ChainID: config.ChainIDFixed, Path: "EMPTY"},
		FAUCET: config.FaucetConfig{SignerAddress: faucetAddr.Hex()},
		NetCfg: config.NetworkConfig{
			ADDR: addr,
			PRIV: types.EncodePrivateKeyToToString(nodeKey),
		},
	}
	vaultIface, err := storage.NewD5Vault(context.Background(), &cfg)
	if err != nil {
		t.Fatalf("NewD5Vault: %v", err)
	}
	vault := vaultIface.(*storage.D5Vault)
	vault.SaveBaseline()

	bc, err := chain.Mold(&cfg)
	if err != nil {
		t.Fatalf("Mold: %v", err)
	}
	t.Cleanup(bc.Stop)

	valIface, err := validator.NewValidator(context.Background(), cfg, vault, storage.NewTxTable())
	if err != nil {
		t.Fatalf("NewValidator: %v", err)
	}
	val := valIface.(*validator.CoreValidator)
	val.SetChain(bc)
	return val, vault, bc, addr
}

func TestTwoNodeConsensusFinalizesFaucetBlock(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	hA := newPubSubTestHost(t)
	hB := newPubSubTestHost(t)

	psA, err := NewPubSubManager(ctx, hA)
	if err != nil {
		t.Fatalf("NewPubSubManager A: %v", err)
	}
	defer psA.Stop()
	psB, err := NewPubSubManager(ctx, hB)
	if err != nil {
		t.Fatalf("NewPubSubManager B: %v", err)
	}
	defer psB.Stop()
	if err := psA.Start(); err != nil {
		t.Fatalf("psA.Start: %v", err)
	}
	if err := psB.Start(); err != nil {
		t.Fatalf("psB.Start: %v", err)
	}

	faucetKey, err := types.GenerateAccount()
	if err != nil {
		t.Fatalf("GenerateAccount: %v", err)
	}
	faucetAddr := types.PubkeyToAddress(faucetKey.PublicKey())
	nodeBKey, err := types.GenerateAccount()
	if err != nil {
		t.Fatalf("GenerateAccount B: %v", err)
	}

	valA, vaultA, bcA, addrA := newConsensusNode(t, faucetKey, faucetAddr)
	valB, vaultB, bcB, _ := newConsensusNode(t, nodeBKey, faucetAddr)

	mempool, err := pool.InitPool(16)
	if err != nil {
		t.Fatalf("InitPool: %v", err)
	}
	defer mempool.Stop()
	p := mempool.(*pool.Pool)
	valA.SetPool(p)
	p.SetTxValidator(func(tx *types.GTransaction) bool { return valA.ValidateRawTransaction(*tx) })

	bvA := *valA.GetBlockValidator()
	bvA.ExpectedDifficulty = nil
	bvB := *valB.GetBlockValidator()
	bvB.ExpectedDifficulty = nil
	spA, err := iceservice.NewServiceProvider(bcA, vaultA, &bvA)
	if err != nil {
		t.Fatalf("NewServiceProvider A: %v", err)
	}
	spB, err := iceservice.NewServiceProvider(bcB, vaultB, &bvB)
	if err != nil {
		t.Fatalf("NewServiceProvider B: %v", err)
	}

	mgrA := consensus.NewManager(ctx, hA, peers.NewManager(ctx, hA, 10), nil, addrA, spA)
	defer mgrA.Stop()
	mgrB := consensus.NewManager(ctx, hB, peers.NewManager(ctx, hB, 10), nil, types.Address{}, spB)
	defer mgrB.Stop()

	mgrA.SetBroadcastFunc(psA.BroadcastConsensus)
	mgrB.SetBroadcastFunc(psB.BroadcastConsensus)
	var msgErrMu sync.Mutex
	var msgErrs []error
	psA.SetOnConsensus(func(mt int, data []byte, from peer.ID) {
		if err := mgrA.HandleConsensusMessage(mt, data, from); err != nil {
			msgErrMu.Lock()
			msgErrs = append(msgErrs, err)
			msgErrMu.Unlock()
		}
	})
	psB.SetOnConsensus(func(mt int, data []byte, from peer.ID) {
		if err := mgrB.HandleConsensusMessage(mt, data, from); err != nil {
			msgErrMu.Lock()
			msgErrs = append(msgErrs, err)
			msgErrMu.Unlock()
		}
	})
	mgrA.Start()
	mgrB.Start()
	mgrA.AddValidator(hB.ID())
	mgrB.AddValidator(hA.ID())

	if err := hA.Connect(ctx, peer.AddrInfo{ID: hB.ID(), Addrs: hB.Addrs()}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for (len(psA.GetConsensusTopic().ListPeers()) == 0 || len(psB.GetConsensusTopic().ListPeers()) == 0) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if len(psA.GetConsensusTopic().ListPeers()) == 0 {
		t.Fatal("GossipSub consensus mesh did not form")
	}

	recipient := types.HexToAddress("0x1111111111111111111111111111111111111111111111111111111111111111")
	amount := types.FloatToBigInt(10)
	if _, err := valA.SubmitFaucetMint(recipient, amount); err != nil {
		t.Fatalf("SubmitFaucetMint: %v", err)
	}

	genesis := bcA.GetLatestBlock()
	b := block.NewBlock(&block.Header{
		Difficulty: 1,
		GasLimit:   750000,
		Height:     1,
		Index:      1,
		ChainId:    config.ChainIDFixed,
		Node:       addrA,
		PrevHash:   genesis.Hash,
		Root:       common.EmptyRootHash,
		Timestamp:  uint64(time.Now().UnixMilli()),
	})
	b.Transactions = []types.GTransaction{
		p.GetPendingTransactions()[0],
		coinbase.CreateCoinBaseTransation(genesis.Head.Nonce, addrA, 0),
	}
	root, err := valA.ComputeBlockStateRoot(b)
	if err != nil {
		t.Fatalf("ComputeBlockStateRoot: %v", err)
	}
	b.Head.Root = root
	hashBytes, err := b.CalculateHash()
	if err != nil {
		t.Fatalf("CalculateHash: %v", err)
	}
	b.Hash = common.BytesToHash(hashBytes)

	proposer := mgrA
	if mgrA.ExpectedProposer(1, 0) != hA.ID() {
		proposer = mgrB
	}
	if err := proposer.ProposeBlock(b); err != nil {
		t.Fatalf("ProposeBlock: %v", err)
	}

	deadline = time.Now().Add(5 * time.Second)
	for bcB.GetLatestBlock().Hash != b.Hash && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if bcA.GetLatestBlock().Hash != b.Hash || bcB.GetLatestBlock().Hash != b.Hash {
		msgErrMu.Lock()
		defer msgErrMu.Unlock()
		t.Fatalf("nodes did not finalize block: A=%s B=%s want=%s errs=%v", bcA.GetLatestBlock().Hash.Hex(), bcB.GetLatestBlock().Hash.Hex(), b.Hash.Hex(), msgErrs)
	}
	for _, tx := range b.Transactions {
		if err := valA.ExecuteTransaction(tx); err != nil {
			t.Fatalf("ExecuteTransaction A: %v", err)
		}
		if err := valB.ExecuteTransaction(tx); err != nil {
			t.Fatalf("ExecuteTransaction B: %v", err)
		}
	}
	if vaultA.ComputeStateRoot() != vaultB.ComputeStateRoot() {
		t.Fatalf("state roots diverged: A=%s B=%s", vaultA.ComputeStateRoot().Hex(), vaultB.ComputeStateRoot().Hex())
	}
	if got := vaultB.Get(recipient).GetBalanceBI(); got.Cmp(amount) != 0 {
		t.Fatalf("node B recipient balance = %s, want %s", got, amount)
	}
}
