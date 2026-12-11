package icenet

import (
	"context"
	"testing"
	"time"

	"github.com/cerera/core/block"
	"github.com/cerera/core/common"
	"github.com/cerera/core/pool"
	"github.com/cerera/core/types"
	"github.com/cerera/icenet/consensus"
	"github.com/cerera/icenet/fork"
	"github.com/cerera/icenet/peers"
	"github.com/cerera/icenet/protocol"
	"github.com/cerera/icenet/service"
	icesync "github.com/cerera/icenet/sync"
	"github.com/cerera/internal/coinbase"
	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/peer"
)

func TestMultiBlockConsensusAndFreshNodeSync(t *testing.T) {
	const testDiff = uint64(2000)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	hA := newPubSubTestHost(t)
	hB := newPubSubTestHost(t)
	hC, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatalf("libp2p.New C: %v", err)
	}
	defer hC.Close()

	psA, err := NewPubSubManager(ctx, hA)
	if err != nil {
		t.Fatal(err)
	}
	defer psA.Stop()
	psB, err := NewPubSubManager(ctx, hB)
	if err != nil {
		t.Fatal(err)
	}
	defer psB.Stop()
	if err := psA.Start(); err != nil {
		t.Fatal(err)
	}
	if err := psB.Start(); err != nil {
		t.Fatal(err)
	}

	faucetKey, err := types.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	faucetAddr := types.PubkeyToAddress(faucetKey.PublicKey())
	nodeBKey, err := types.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	nodeCKey, err := types.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}

	valA, vaultA, bcA, addrA := newConsensusNode(t, faucetKey, faucetAddr)
	valB, vaultB, bcB, _ := newConsensusNode(t, nodeBKey, faucetAddr)
	valC, vaultC, bcC, addrC := newConsensusNode(t, nodeCKey, faucetAddr)

	mempool, err := pool.InitPool(16)
	if err != nil {
		t.Fatal(err)
	}
	defer mempool.Stop()
	p := mempool.(*pool.Pool)
	valA.SetPool(p)
	p.SetTxValidator(func(tx *types.GTransaction) bool { return valA.ValidateRawTransaction(*tx) })

	bvA := *valA.GetBlockValidator()
	bvA.ExpectedDifficulty = func(int) (uint64, error) { return testDiff, nil }
	bvB := *valB.GetBlockValidator()
	bvB.ExpectedDifficulty = func(int) (uint64, error) { return testDiff, nil }
	bvC := *valC.GetBlockValidator()
	bvC.ExpectedDifficulty = func(int) (uint64, error) { return testDiff, nil }

	spA, err := service.NewServiceProvider(bcA, vaultA, &bvA)
	if err != nil {
		t.Fatal(err)
	}
	spB, err := service.NewServiceProvider(bcB, vaultB, &bvB)
	if err != nil {
		t.Fatal(err)
	}
	spC, err := service.NewServiceProvider(bcC, vaultC, &bvC)
	if err != nil {
		t.Fatal(err)
	}

	mgrA := consensus.NewManager(ctx, hA, peers.NewManager(ctx, hA, 10), nil, addrA, spA)
	defer mgrA.Stop()
	mgrB := consensus.NewManager(ctx, hB, peers.NewManager(ctx, hB, 10), nil, types.Address{}, spB)
	defer mgrB.Stop()
	mgrA.SetBroadcastFunc(psA.BroadcastConsensus)
	mgrB.SetBroadcastFunc(psB.BroadcastConsensus)
	psA.SetOnConsensus(func(mt int, data []byte, from peer.ID) { _ = mgrA.HandleConsensusMessage(mt, data, from) })
	psB.SetOnConsensus(func(mt int, data []byte, from peer.ID) { _ = mgrB.HandleConsensusMessage(mt, data, from) })
	mgrA.Start()
	mgrB.Start()
	mgrA.AddValidator(hB.ID())
	mgrB.AddValidator(hA.ID())

	if err := hA.Connect(ctx, peer.AddrInfo{ID: hB.ID(), Addrs: hB.Addrs()}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for (len(psA.GetConsensusTopic().ListPeers()) == 0 || len(psB.GetConsensusTopic().ListPeers()) == 0) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if len(psA.GetConsensusTopic().ListPeers()) == 0 {
		t.Fatal("GossipSub consensus mesh did not form")
	}

	for height := 1; height <= 3; height++ {
		recipient := types.Address{31: byte(height)}
		if _, err := valA.SubmitFaucetMint(recipient, types.FloatToBigInt(10)); err != nil {
			t.Fatalf("SubmitFaucetMint h=%d: %v", height, err)
		}
		parent := bcA.GetLatestBlock()
		b := block.NewBlock(&block.Header{
			Difficulty: testDiff,
			GasLimit:   750000,
			Height:     height,
			Index:      uint64(height),
			ChainId:    bcA.GetChainId(),
			Node:       addrA,
			PrevHash:   parent.Hash,
			Timestamp:  uint64(time.Now().UnixMilli()),
		})
		if b.Head.Timestamp <= parent.Head.Timestamp {
			b.Head.Timestamp = parent.Head.Timestamp + 1
		}
		b.Transactions = []types.GTransaction{
			p.GetPendingTransactions()[0],
			coinbase.CreateCoinBaseTransation(parent.Head.Nonce, addrA, uint64(height-1)),
		}
		root, err := valA.ComputeBlockStateRoot(b)
		if err != nil {
			t.Fatalf("ComputeBlockStateRoot h=%d: %v", height, err)
		}
		b.Head.Root = root
		b.Head.Size = len(b.ToBytes())
		if _, _, err := block.FindValidNonce(b, 1, 10_000_000); err != nil {
			t.Fatalf("FindValidNonce h=%d: %v", height, err)
		}
		hashBytes, err := b.CalculateHash()
		if err != nil {
			t.Fatal(err)
		}
		b.Hash = common.BytesToHash(hashBytes)

		proposer := mgrA
		if mgrA.ExpectedProposer(height, 0) != hA.ID() {
			proposer = mgrB
		}
		if err := proposer.ProposeBlock(b); err != nil {
			t.Fatalf("ProposeBlock h=%d: %v", height, err)
		}
		deadline = time.Now().Add(5 * time.Second)
		for (bcA.GetLatestBlock().Hash != b.Hash || bcB.GetLatestBlock().Hash != b.Hash) && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		if bcA.GetLatestBlock().Hash != b.Hash || bcB.GetLatestBlock().Hash != b.Hash {
			t.Fatalf("height %d not finalized: A=%s B=%s want=%s", height, bcA.GetLatestBlock().Hash.Hex(), bcB.GetLatestBlock().Hash.Hex(), b.Hash.Hex())
		}
		if err := valA.ApplyFinalizedBlock(b); err != nil {
			t.Fatalf("ApplyFinalizedBlock A h=%d: %v", height, err)
		}
		if err := valB.ApplyFinalizedBlock(b); err != nil {
			t.Fatalf("ApplyFinalizedBlock B h=%d: %v", height, err)
		}
	}

	if vaultA.ComputeStateRoot() != vaultB.ComputeStateRoot() {
		t.Fatalf("validator state roots diverged: A=%s B=%s", vaultA.ComputeStateRoot().Hex(), vaultB.ComputeStateRoot().Hex())
	}

	// Fresh non-validator observer node C syncs from height 0 to 3 over P2P.
	handlerA := protocol.NewHandler(hA, spA, addrA, "test")
	handlerA.RegisterHandlers()
	pmC := peers.NewManager(ctx, hC, 10)
	handlerC := protocol.NewHandler(hC, spC, addrC, "test")
	handlerC.RegisterHandlers()
	syncC := icesync.NewManager(ctx, hC, handlerC, pmC, spC)
	defer syncC.Stop()
	forkC := fork.NewDetector(bcC, spC)
	syncC.SetForkDetector(forkC)

	if err := hC.Connect(ctx, peer.AddrInfo{ID: hA.ID(), Addrs: hA.Addrs()}); err != nil {
		t.Fatalf("Connect C->A: %v", err)
	}
	syncC.HandleNewPeer(hA.ID())

	deadline = time.Now().Add(10 * time.Second)
	for bcC.GetLatestBlock().Head.Height < 3 && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if bcC.GetLatestBlock().Head.Height != 3 || bcC.GetLatestBlock().Hash != bcA.GetLatestBlock().Hash {
		t.Fatalf("observer C failed to sync to height 3: got height=%d hash=%s want=%s",
			bcC.GetLatestBlock().Head.Height, bcC.GetLatestBlock().Hash.Hex(), bcA.GetLatestBlock().Hash.Hex())
	}
	if got := bcC.GetBlockByHeight(1).Confirmations; got != bcA.GetBlockByHeight(1).Confirmations {
		t.Fatalf("block 1 confirmations on C = %d, want %d (same as A)", got, bcA.GetBlockByHeight(1).Confirmations)
	}
	if err := valC.ReplayChain(bcC.GetData()); err != nil {
		t.Fatalf("ReplayChain C: %v", err)
	}
	if vaultC.ComputeStateRoot() != vaultA.ComputeStateRoot() {
		t.Fatalf("observer state root mismatch: C=%s A=%s", vaultC.ComputeStateRoot().Hex(), vaultA.ComputeStateRoot().Hex())
	}
}
