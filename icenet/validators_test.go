package icenet

import (
	"context"
	"testing"
	"time"

	"github.com/cerera/core/types"
	"github.com/cerera/icenet/consensus"
	"github.com/cerera/icenet/peers"
	"github.com/libp2p/go-libp2p/core/peer"
)

func TestPeerBecomingReadyRegistersValidator(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h := newPubSubTestHost(t)
	pm := peers.NewManager(ctx, h, 10)
	cm := consensus.NewManager(ctx, h, pm, peers.NewScorer(pm), types.Address{}, nil)
	cm.Start()
	defer cm.Stop()

	ice := &Ice{ctx: ctx, cancel: cancel, Host: h, PeerManager: pm, Consensus: cm, devValidators: true}
	ice.wirePeerCallbacks()

	h2 := newPubSubTestHost(t)
	if err := h.Connect(ctx, peer.AddrInfo{ID: h2.ID(), Addrs: h2.Addrs()}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	remote := h2.ID()
	cm.AddValidator(h.ID())

	deadline := time.Now().Add(2 * time.Second)
	for pm.GetPeer(remote) == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if pm.GetPeer(remote) == nil {
		t.Fatal("peer manager did not register connected peer")
	}
	if cm.IsValidator(remote) {
		t.Fatal("peer should not be validator before status check completes")
	}

	waitCond := func(cond func() bool, msg string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for !cond() && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if !cond() {
			t.Fatal(msg)
		}
	}

	pm.MarkPeerReady(remote, true)
	waitCond(func() bool { return cm.IsValidator(remote) }, "peer that became ready was not registered as validator")

	pm.MarkPeerReady(remote, false)
	waitCond(func() bool { return !cm.IsValidator(remote) }, "peer that lost readiness should be removed from validators")
}

func TestStaticValidatorsUsedWhenDevModeDisabled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h := newPubSubTestHost(t)
	pm := peers.NewManager(ctx, h, 10)
	cm := consensus.NewManager(ctx, h, pm, peers.NewScorer(pm), types.Address{}, nil)
	cm.Start()
	defer cm.Stop()

	allowed := peer.ID("allowed-peer")
	ice := &Ice{
		ctx:              ctx,
		cancel:           cancel,
		Host:             h,
		PeerManager:      pm,
		Consensus:        cm,
		devValidators:    false,
		staticValidators: map[peer.ID]bool{allowed: true},
	}
	ice.wirePeerCallbacks()

	ice.onPeerReady(allowed, true)
	if !cm.IsValidator(allowed) {
		t.Fatal("configured static validator was not registered")
	}
	ice.onPeerReady(peer.ID("stranger"), true)
	if cm.IsValidator(peer.ID("stranger")) {
		t.Fatal("unlisted peer must not become validator when dev mode is disabled")
	}
}

func TestShouldMineWaitsForAllPeersToJoinValidatorSet(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h := newPubSubTestHost(t)
	pm := peers.NewManager(ctx, h, 10)
	cm := consensus.NewManager(ctx, h, pm, peers.NewScorer(pm), types.Address{}, nil)
	cm.SetSeedNodesConfigured(true)
	cm.Start()
	defer cm.Stop()

	h2 := newPubSubTestHost(t)
	if err := h.Connect(ctx, peer.AddrInfo{ID: h2.ID(), Addrs: h2.Addrs()}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	remote := h2.ID()

	deadline := time.Now().Add(2 * time.Second)
	for pm.GetPeer(remote) == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cm.AddValidator(h.ID())
	ice := &Ice{ctx: ctx, cancel: cancel, Host: h, PeerManager: pm, Consensus: cm, devValidators: true}
	if ice.ShouldMine(1) {
		t.Fatal("ShouldMine must be false while a connected peer is not yet registered as validator")
	}
	cm.AddValidator(remote)
	// With 2 validators, exactly one of the two nodes should mine height 1.
	_ = ice.ShouldMine(1)
}
