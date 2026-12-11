package consensus

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"sort"
	"testing"

	"github.com/cerera/core/types"
	"github.com/cerera/icenet/peers"
	"github.com/cerera/internal/message"
	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

func TestIsProposerForHeightRotatesDeterministically(t *testing.T) {
	t.Setenv("SEED_NODES", "/ip4/127.0.0.1/tcp/31100")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatalf("libp2p.New: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })

	pm := peers.NewManager(ctx, h, 10)
	mgr := NewManager(ctx, h, pm, peers.NewScorer(pm), types.Address{}, nil)

	vals := []peer.ID{h.ID(), peer.ID("validator-b"), peer.ID("validator-c")}
	sort.Slice(vals, func(i, j int) bool { return vals[i] < vals[j] })
	for _, v := range vals {
		mgr.AddValidator(v)
	}

	// Heights 1, 2, 3 at view 0 must map to three distinct validators.
	seen := map[int]bool{}
	for height := 1; height <= 3; height++ {
		idx := int(uint64(height) % uint64(len(vals)))
		seen[idx] = true
		want := vals[idx] == h.ID()
		if got := mgr.IsProposerForHeight(height); got != want {
			t.Fatalf("height %d: IsProposerForHeight = %v, want %v", height, got, want)
		}
	}
	if len(seen) != 3 {
		t.Fatalf("expected all 3 validators to propose across 3 heights, got %v", seen)
	}

	// View change must rotate the proposer for height 1.
	mgr.mu.Lock()
	mgr.currentView = 1
	mgr.mu.Unlock()
	idx := int(uint64(1+1) % uint64(len(vals)))
	if got := mgr.IsProposerForHeight(1); got != (vals[idx] == h.ID()) {
		t.Fatalf("view 1 height 1: IsProposerForHeight = %v, want %v", got, vals[idx] == h.ID())
	}
}

func TestManagerIsSoloModeRespectsConfigSeeds(t *testing.T) {
	t.Setenv("SEED_NODES", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatalf("libp2p.New: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })

	pm := peers.NewManager(ctx, h, 10)
	mgr := NewManager(ctx, h, pm, peers.NewScorer(pm), types.Address{}, nil)
	mgr.SetSeedNodesConfigured(true)
	if mgr.isSoloMode() {
		t.Fatal("node with seed nodes in config.json must not enter solo finalization mode")
	}
}

func TestHandleViewChangeRequiresValidSignatureAndSingleStep(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })

	privB, pubB, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	idB, _ := peer.IDFromPublicKey(pubB)
	h.Peerstore().AddPubKey(idB, pubB)

	mgr := NewManager(ctx, h, peers.NewManager(ctx, h, 10), nil, types.Address{}, nil)
	mgr.AddValidator(h.ID())
	mgr.AddValidator(idB)

	unsigned, _ := json.Marshal(message.ViewChange{NewViewID: 1})
	if err := mgr.handleViewChange(unsigned, idB); err == nil {
		t.Fatal("unsigned view change must be rejected")
	}

	jump := signTestViewChange(t, privB, idB, 100)
	if err := mgr.handleViewChange(jump, idB); err == nil {
		t.Fatal("view jump of +99 must be rejected")
	}
	if mgr.GetCurrentView() != 0 {
		t.Fatalf("currentView changed to %d on rejected messages", mgr.GetCurrentView())
	}

	valid := signTestViewChange(t, privB, idB, 1)
	if err := mgr.handleViewChange(valid, idB); err != nil {
		t.Fatalf("valid signed view change rejected: %v", err)
	}
	if mgr.GetCurrentView() != 0 {
		t.Fatalf("currentView = %d, want 0 before quorum (n=2 requires 2 votes)", mgr.GetCurrentView())
	}
	if err := mgr.RequestViewChange(1); err != nil {
		t.Fatalf("RequestViewChange: %v", err)
	}
	if mgr.GetCurrentView() != 1 {
		t.Fatalf("currentView = %d, want 1 after quorum", mgr.GetCurrentView())
	}
}

func signTestViewChange(t *testing.T, priv crypto.PrivKey, id peer.ID, newView int64) []byte {
	t.Helper()
	payload := viewChangeSignBytes(newView, id)
	sig, err := priv.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(message.ViewChange{NewViewID: newView, SenderID: id, Signature: sig})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
