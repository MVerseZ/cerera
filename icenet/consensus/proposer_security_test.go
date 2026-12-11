package consensus

import (
	"context"
	"testing"

	"github.com/cerera/core/block"
	"github.com/cerera/core/types"
	"github.com/cerera/icenet/peers"
	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/peer"
)

func TestProposeBlockRejectsNonElectedProposer(t *testing.T) {
	t.Setenv("SEED_NODES", "/ip4/127.0.0.1/tcp/31100")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	mgr := NewManager(ctx, h, peers.NewManager(ctx, h, 10), nil, types.Address{}, nil)
	other := peer.ID("elected-proposer-other")
	mgr.AddValidator(h.ID())
	mgr.AddValidator(other)

	nonProposerHeight := 1
	if mgr.ExpectedProposer(nonProposerHeight, 0) == h.ID() {
		nonProposerHeight = 2
	}
	if mgr.IsProposerForHeight(nonProposerHeight) {
		t.Fatal("test precondition: local node must not be proposer")
	}
	b := block.NewBlock(&block.Header{Height: nonProposerHeight})
	if err := mgr.ProposeBlock(b); err == nil {
		t.Fatal("non-elected validator must not propose a block")
	}
}

func TestValidateBlockProposerChecksElectedMinerAddress(t *testing.T) {
	t.Setenv("SEED_NODES", "/ip4/127.0.0.1/tcp/31100")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	localAddr := types.HexToAddress("0x1000000000000000000000000000000000000000000000000000000000000001")
	otherAddr := types.HexToAddress("0x2000000000000000000000000000000000000000000000000000000000000002")
	attackerAddr := types.HexToAddress("0x3333333333333333333333333333333333333333333333333333333333333333")

	mgr := NewManager(ctx, h, peers.NewManager(ctx, h, 10), nil, localAddr, nil)
	other := peer.ID("remote-validator")
	mgr.AddValidator(h.ID())
	mgr.AddValidator(other)

	if err := mgr.BindValidatorAddress(other, otherAddr); err != nil {
		t.Fatalf("BindValidatorAddress: %v", err)
	}
	if err := mgr.BindValidatorAddress(other, attackerAddr); err == nil {
		t.Fatal("conflicting validator address binding must be rejected")
	}

	height := 1
	if mgr.ExpectedProposer(height, 0) != other {
		height = 2
	}
	forged := block.NewBlock(&block.Header{Height: height, Node: attackerAddr})
	if err := mgr.ValidateBlockProposer(forged); err == nil {
		t.Fatal("block with non-proposer Header.Node must be rejected")
	}
	valid := block.NewBlock(&block.Header{Height: height, Node: otherAddr})
	if err := mgr.ValidateBlockProposer(valid); err != nil {
		t.Fatalf("valid proposer block rejected: %v", err)
	}
}
