package icenet

import (
	"context"
	"testing"
	"time"

	"github.com/cerera/config"
	"github.com/cerera/core/account"
	"github.com/cerera/core/common"
	"github.com/cerera/core/storage"
	"github.com/cerera/core/types"
	"github.com/cerera/icenet/consensus"
	"github.com/cerera/icenet/peers"
	"github.com/cerera/icenet/protocol"
	iceservice "github.com/cerera/icenet/service"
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

func TestShouldMineIgnoresObserverPeersAndRotatesProposer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h := newPubSubTestHost(t)
	pm := peers.NewManager(ctx, h, 10)
	localAddr := types.HexToAddress("0x1000000000000000000000000000000000000000000000000000000000000001")
	cm := consensus.NewManager(ctx, h, pm, peers.NewScorer(pm), localAddr, nil)
	cm.SetSeedNodesConfigured(true)
	cm.Start()
	defer cm.Stop()

	validatorB := peer.ID("validator-b")
	cm.AddValidator(h.ID())
	cm.AddValidator(validatorB)

	h2 := newPubSubTestHost(t)
	if err := h.Connect(ctx, peer.AddrInfo{ID: h2.ID(), Addrs: h2.Addrs()}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	observer := h2.ID()

	deadline := time.Now().Add(2 * time.Second)
	for pm.GetPeer(observer) == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	pm.UpdatePeerInfo(observer, 0, protocol.Status{}, types.HexToAddress("0x2000000000000000000000000000000000000000000000000000000000000002"))
	pm.MarkPeerReady(observer, true)

	ice := &Ice{ctx: ctx, cancel: cancel, Host: h, PeerManager: pm, Consensus: cm, devValidators: false}
	got1 := ice.ShouldMine(1)
	got2 := ice.ShouldMine(2)
	if got1 == got2 {
		t.Fatalf("proposer must rotate across heights: height1=%v height2=%v", got1, got2)
	}
	if got1 != (cm.ExpectedProposer(1, 0) == h.ID()) {
		t.Fatal("ShouldMine must match deterministic proposer election regardless of observer peers")
	}
}

func TestPubSubAccountAndSnapshotCannotOverwriteBalances(t *testing.T) {
	vaultIface, err := storage.NewD5Vault(context.Background(), &config.Config{
		IN_MEM: true,
		NetCfg: config.NetworkConfig{ADDR: types.HexToAddress("0x34435Dd4078275B01D76A456FF9599fc07e61B90")},
	})
	if err != nil {
		t.Fatal(err)
	}
	vault := vaultIface.(*storage.D5Vault)
	addr := types.HexToAddress("0x1000000000000000000000000000000000000000000000000000000000000001")
	if err := vault.MintFaucet(addr, types.FloatToBigInt(50), common.Hash{0x1}); err != nil {
		t.Fatal(err)
	}

	forged := account.NewStateAccount(addr, 999999, common.EmptyRootHash)
	forged.Nonce = 99

	ice := &Ice{}
	ice.onPubSubAccount(forged.Bytes(), peer.ID("attacker"))
	if got := vault.Get(addr).GetBalanceBI(); got.Cmp(types.FloatToBigInt(50)) != 0 {
		t.Fatalf("pubsub account message overwrote balance: got %s, want 50 CER", got)
	}

	sp, err := iceservice.NewServiceProvider(nil, vault, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = sp.ApplyStorageAccounts([][]byte{forged.Bytes()})
	if got := vault.Get(addr).GetBalanceBI(); got.Cmp(types.FloatToBigInt(50)) != 0 {
		t.Fatalf("snapshot merge overwrote balance: got %s, want 50 CER", got)
	}
}
