package icenet

import (
	"context"
	"math/big"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cerera/core/pool"

	"github.com/cerera/core/events"
	"github.com/cerera/core/types"
	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
)

func newPubSubTestHost(t *testing.T) host.Host {
	t.Helper()
	h, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatalf("libp2p.New: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h
}

func TestEventSubscriberBroadcastsAcceptedTx(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h1 := newPubSubTestHost(t)
	h2 := newPubSubTestHost(t)

	ps1, err := NewPubSubManager(ctx, h1)
	if err != nil {
		t.Fatalf("NewPubSubManager h1: %v", err)
	}
	defer ps1.Stop()
	ps2, err := NewPubSubManager(ctx, h2)
	if err != nil {
		t.Fatalf("NewPubSubManager h2: %v", err)
	}
	defer ps2.Stop()

	if err := ps1.Start(); err != nil {
		t.Fatalf("ps1.Start: %v", err)
	}
	if err := ps2.Start(); err != nil {
		t.Fatalf("ps2.Start: %v", err)
	}

	ice1 := &Ice{ctx: ctx, cancel: cancel, Host: h1, PubSub: ps1}
	ice2 := &Ice{ctx: ctx, cancel: cancel, Host: h2, PubSub: ps2}

	received := make(chan *types.GTransaction, 1)
	ps2.SetOnTx(ice2.onPubSubTx)
	ice2.SetTxSubmitter(func(tx *types.GTransaction) error {
		received <- tx
		return nil
	})

	if err := h1.Connect(ctx, peer.AddrInfo{ID: h2.ID(), Addrs: h2.Addrs()}); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	tx, err := types.CreateUnbroadcastTransaction(1, types.HexToAddress("0x1000000000000000000000000000000000000000000000000000000000000001"), 1, 21000, big.NewInt(1000), "broadcast-test")
	if err != nil {
		t.Fatalf("CreateUnbroadcastTransaction: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for len(ps1.ps.ListPeers(TopicTxs)) == 0 && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if len(ps1.ps.ListPeers(TopicTxs)) == 0 {
		t.Fatal("GossipSub did not discover peer subscription in time")
	}

	sub := NewEventSubscriber(ice1)
	if err := sub.Handle(events.Event{Kind: events.TxAccepted, Tx: tx}); err != nil {
		t.Fatalf("Handle: %v", err)
	}

	select {
	case got := <-received:
		if got.Hash() != tx.Hash() {
			t.Fatalf("received tx hash %s, want %s", got.Hash().Hex(), tx.Hash().Hex())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("peer did not receive broadcast transaction")
	}
}

func TestInboundPubSubTxValidatedOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h1 := newPubSubTestHost(t)
	h2 := newPubSubTestHost(t)

	ps1, err := NewPubSubManager(ctx, h1)
	if err != nil {
		t.Fatalf("NewPubSubManager h1: %v", err)
	}
	defer ps1.Stop()
	ps2, err := NewPubSubManager(ctx, h2)
	if err != nil {
		t.Fatalf("NewPubSubManager h2: %v", err)
	}
	defer ps2.Stop()

	if err := ps1.Start(); err != nil {
		t.Fatalf("ps1.Start: %v", err)
	}
	if err := ps2.Start(); err != nil {
		t.Fatalf("ps2.Start: %v", err)
	}

	ice2 := &Ice{ctx: ctx, cancel: cancel, Host: h2, PubSub: ps2}

	mempool, err := pool.InitPool(64)
	if err != nil {
		t.Fatalf("InitPool: %v", err)
	}
	defer mempool.Stop()
	p := mempool.(*pool.Pool)

	var validations atomic.Int32
	validate := func(tx *types.GTransaction) bool {
		validations.Add(1)
		return true
	}
	p.SetTxValidator(validate)
	ps2.SetOnTx(ice2.onPubSubTx)
	ice2.SetTxSubmitter(p.AddRawTransaction)

	if err := h1.Connect(ctx, peer.AddrInfo{ID: h2.ID(), Addrs: h2.Addrs()}); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	tx, err := types.CreateUnbroadcastTransaction(1, types.HexToAddress("0x1000000000000000000000000000000000000000000000000000000000000001"), 1, 21000, big.NewInt(1000), "validate-once")
	if err != nil {
		t.Fatalf("CreateUnbroadcastTransaction: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for len(ps1.ps.ListPeers(TopicTxs)) == 0 && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if err := ps1.BroadcastTx(tx); err != nil {
		t.Fatalf("BroadcastTx: %v", err)
	}

	deadline = time.Now().Add(3 * time.Second)
	for p.GetTransaction(tx.Hash()) == nil && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if p.GetTransaction(tx.Hash()) == nil {
		t.Fatal("inbound tx was not added to pool")
	}
	time.Sleep(100 * time.Millisecond)
	if got := validations.Load(); got != 1 {
		t.Fatalf("expected 1 validation per inbound tx, got %d", got)
	}
}
