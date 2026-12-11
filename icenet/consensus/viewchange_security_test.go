package consensus

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cerera/core/common"
	"github.com/cerera/core/types"
	"github.com/cerera/icenet/peers"
	"github.com/cerera/internal/message"
	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

func newViewChangeTestManager(t *testing.T, n int) (*Manager, []crypto.PrivKey, []peer.ID) {
	t.Helper()
	t.Setenv("SEED_NODES", "/ip4/127.0.0.1/tcp/31100")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	h, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })

	mgr := NewManager(ctx, h, peers.NewManager(ctx, h, 10), peers.NewScorer(peers.NewManager(ctx, h, 10)), types.Address{}, nil)
	privs := []crypto.PrivKey{h.Peerstore().PrivKey(h.ID())}
	ids := []peer.ID{h.ID()}
	mgr.AddValidator(h.ID())
	for i := 1; i < n; i++ {
		priv, pub, err := crypto.GenerateEd25519Key(nil)
		if err != nil {
			t.Fatal(err)
		}
		pid, _ := peer.IDFromPublicKey(pub)
		h.Peerstore().AddPubKey(pid, pub)
		privs = append(privs, priv)
		ids = append(ids, pid)
		mgr.AddValidator(pid)
	}
	return mgr, privs, ids
}

func signVC(t *testing.T, mgr *Manager, priv crypto.PrivKey, id peer.ID, view int64, pmsg map[int64]*message.PTuple) []byte {
	t.Helper()
	sig, err := priv.Sign(viewChangeSignBytes(view, id))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(message.ViewChange{
		NewViewID: view,
		SenderID:  id,
		Signature: sig,
		CMsg:      map[int64]*message.CheckPoint{},
		PMsg:      pmsg,
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestViewChangeRequiresQuorum(t *testing.T) {
	mgr, privs, ids := newViewChangeTestManager(t, 4)
	if mgr.GetQuorum() != 3 {
		t.Fatalf("quorum = %d, want 3", mgr.GetQuorum())
	}

	for i := 1; i <= 2; i++ {
		raw := signVC(t, mgr, privs[i], ids[i], 1, nil)
		if err := mgr.handleViewChange(raw, ids[i]); err != nil {
			t.Fatalf("valid view change vote %d rejected: %v", i, err)
		}
		if got := mgr.GetCurrentView(); got != 0 {
			t.Fatalf("single validator advanced view to %d without quorum", got)
		}
	}

	raw := signVC(t, mgr, privs[3], ids[3], 1, nil)
	if err := mgr.handleViewChange(raw, ids[3]); err != nil {
		t.Fatalf("quorum-reaching view change rejected: %v", err)
	}
	if got := mgr.GetCurrentView(); got != 1 {
		t.Fatalf("currentView = %d, want 1 after quorum", got)
	}
}

func TestRequestViewChangeWaitsForQuorum(t *testing.T) {
	mgr, _, ids := newViewChangeTestManager(t, 4)
	if err := mgr.RequestViewChange(1); err != nil {
		t.Fatalf("RequestViewChange: %v", err)
	}
	if got := mgr.GetCurrentView(); got != 0 {
		t.Fatalf("RequestViewChange bumped local view to %d without quorum", got)
	}
	_ = ids
}

func TestViewChangeRejectsInvalidPrepareCertificate(t *testing.T) {
	mgr, privs, ids := newViewChangeTestManager(t, 4)
	blockHash := common.HexToHash("0xdeadbeef")
	badPTuple := map[int64]*message.PTuple{
		1: {
			PPMsg: &message.PrePrepare{ViewID: 0, SequenceID: 1, Digest: blockHash.Hex()},
			PMsg: message.PrepareMsg{
				0: {ViewID: 0, SequenceID: 1, Digest: blockHash.Hex(), VoterID: ids[1]},
			},
		},
	}
	raw := signVC(t, mgr, privs[1], ids[1], 1, badPTuple)
	if err := mgr.handleViewChange(raw, ids[1]); err == nil {
		t.Fatal("view change with sub-quorum prepare certificate must be rejected")
	}
	if mgr.GetCurrentView() != 0 {
		t.Fatal("currentView must not advance on invalid certificate")
	}
}

func TestViewChangeAcceptsValidQuorumPrepareCertificate(t *testing.T) {
	mgr, privs, ids := newViewChangeTestManager(t, 4)
	blockHash := common.HexToHash("0xdeadbeef")
	ptuple := &message.PTuple{
		PPMsg: &message.PrePrepare{ViewID: 0, SequenceID: 1, Digest: blockHash.Hex()},
		PMsg:  message.PrepareMsg{},
	}
	for i := 0; i < 3; i++ {
		sig, err := privs[i].Sign(prepareCertSignBytes(0, 1, blockHash.Hex(), ids[i]))
		if err != nil {
			t.Fatal(err)
		}
		ptuple.PMsg[int64(i)] = &message.Prepare{
			ViewID:     0,
			SequenceID: 1,
			Digest:     blockHash.Hex(),
			VoterID:    ids[i],
			Signature:  sig,
		}
	}
	raw := signVC(t, mgr, privs[1], ids[1], 1, map[int64]*message.PTuple{1: ptuple})
	if err := mgr.handleViewChange(raw, ids[1]); err != nil {
		t.Fatalf("valid quorum prepare certificate rejected: %v", err)
	}
}

func TestEquivocationOnPrepareIsRejected(t *testing.T) {
	mgr, _, ids := newViewChangeTestManager(t, 2)
	h1 := common.HexToHash("0x01")
	h2 := common.HexToHash("0x02")

	if err := mgr.recordVoteOrEquivocation(ids[1], message.MTPrepare, 1, 0, 1, h1); err != nil {
		t.Fatalf("first vote must succeed: %v", err)
	}
	if err := mgr.recordVoteOrEquivocation(ids[1], message.MTPrepare, 1, 0, 1, h2); err == nil {
		t.Fatal("equivocating vote for conflicting hash must be rejected")
	}
}
