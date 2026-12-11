package consensus

import (
	"context"
	"crypto/rand"
	"testing"
	"time"

	"github.com/cerera/core/block"
	"github.com/cerera/core/common"
	"github.com/cerera/core/types"
	"github.com/cerera/internal/message"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

func testBlock(height int, hashSeed string) *block.Block {
	h := common.BytesToHash([]byte(hashSeed))
	return &block.Block{
		Head: &block.Header{
			Height: height,
		},
		Hash: h,
	}
}

func TestVotingMessageSignBytes_ExcludesSignature(t *testing.T) {
	h := common.BytesToHash([]byte("h1"))
	msg := &VotingMessage{
		Type:        message.MTPrepare,
		BlockHash:   h,
		BlockHeight: 1,
		ViewID:      7,
		SequenceID:  9,
		VoterID:     peer.ID("v1"),
		VoteType:    VoteApprove,
		Signature:   []byte{1, 2, 3},
		Timestamp:   123,
	}

	b1, err := msg.SignBytes()
	if err != nil {
		t.Fatalf("SignBytes: %v", err)
	}

	msg2 := *msg
	msg2.Signature = nil
	b2, err := msg2.SignBytes()
	if err != nil {
		t.Fatalf("SignBytes (nil sig): %v", err)
	}

	if string(b1) != string(b2) {
		t.Fatalf("signature must not affect SignBytes; got %q vs %q", string(b1), string(b2))
	}
}

func TestConsensusFlow_PrepareCommitQuorum(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	local := peer.ID("local")
	vm := NewVotingManager(ctx, local, types.Address{})

	// 4 validators => quorum = 3 (2f+1 with f=1).
	vals := []peer.ID{"v1", "v2", "v3", "v4", local}
	for _, v := range vals {
		vm.GetValidatorSet().AddValidator(v)
	}

	prepQuorumCh := make(chan struct{}, 1)
	commitQuorumCh := make(chan struct{}, 1)

	vm.SetOnPrepareQuorum(func(_ common.Hash, _ int) {
		prepQuorumCh <- struct{}{}
	})
	vm.SetOnCommitQuorum(func(_ common.Hash, _ int) {
		commitQuorumCh <- struct{}{}
	})

	b := testBlock(1, "block-1")
	preprepare := NewVotingMessage(message.MTPrePrepare, b.Hash, b.Head.Height, 0, 1, peer.ID("v1"), types.Address{}, VoteApprove)
	preprepare.Block = b

	if err := vm.HandlePrePrepare(preprepare, peer.ID("v1")); err != nil {
		t.Fatalf("HandlePrePrepare: %v", err)
	}

	// Prepare votes (3 approvals).
	for _, v := range []peer.ID{"v1", "v2", "v3"} {
		p := NewVotingMessage(message.MTPrepare, b.Hash, b.Head.Height, 0, 1, v, types.Address{}, VoteApprove)
		if err := vm.HandlePrepare(p, v); err != nil {
			t.Fatalf("HandlePrepare(%s): %v", v, err)
		}
	}

	select {
	case <-prepQuorumCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected prepare quorum callback")
	}

	// Commit votes (3 approvals).
	for _, v := range []peer.ID{"v1", "v2", "v3"} {
		c := NewVotingMessage(message.MTCommit, b.Hash, b.Head.Height, 0, 1, v, types.Address{}, VoteApprove)
		if err := vm.HandleCommit(c, v); err != nil {
			t.Fatalf("HandleCommit(%s): %v", v, err)
		}
	}

	select {
	case <-commitQuorumCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected commit quorum callback")
	}

	if vm.GetCurrentRound() != nil {
		t.Fatalf("expected round to be cleared after finalization")
	}
}

func TestRoundTimeout_EmitsCallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	vm := NewVotingManager(ctx, peer.ID("local"), types.Address{})
	for _, v := range []peer.ID{"v1", "v2", "v3", "v4"} {
		vm.GetValidatorSet().AddValidator(v)
	}

	timeoutCh := make(chan RoundKey, 1)
	vm.SetOnRoundTimeout(func(key RoundKey, _ common.Hash) {
		timeoutCh <- key
	})

	b := testBlock(1, "block-timeout")
	preprepare := NewVotingMessage(message.MTPrePrepare, b.Hash, b.Head.Height, 3, 42, peer.ID("v1"), types.Address{}, VoteApprove)
	preprepare.Block = b
	if err := vm.HandlePrePrepare(preprepare, peer.ID("v1")); err != nil {
		t.Fatalf("HandlePrePrepare: %v", err)
	}

	round := vm.GetCurrentRound()
	if round == nil {
		t.Fatalf("expected current round")
	}

	round.mu.Lock()
	round.Deadline = time.Now().Add(-1 * time.Second)
	round.mu.Unlock()

	vm.cleanup()

	select {
	case key := <-timeoutCh:
		if key.Height != 1 || key.ViewID != 3 || key.SequenceID != 42 {
			t.Fatalf("unexpected timeout key: %+v", key)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("expected timeout callback")
	}
}

func TestTwoValidatorsCountSelfVotes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	local := peer.ID("local")
	vm := NewVotingManager(ctx, local, types.Address{})
	for _, v := range []peer.ID{local, "v2"} {
		vm.GetValidatorSet().AddValidator(v)
	}

	prepCh := make(chan struct{}, 1)
	commitCh := make(chan struct{}, 1)
	vm.SetOnPrepareQuorum(func(common.Hash, int) { prepCh <- struct{}{} })
	vm.SetOnCommitQuorum(func(common.Hash, int) { commitCh <- struct{}{} })

	b := testBlock(1, "two-node-block")
	preprepare := NewVotingMessage(message.MTPrePrepare, b.Hash, 1, 0, 1, "v2", types.Address{}, VoteApprove)
	preprepare.Block = b
	if err := vm.HandlePrePrepare(preprepare, "v2"); err != nil {
		t.Fatalf("HandlePrePrepare: %v", err)
	}
	if got := vm.GetCurrentRound().GetPrepareVoteCount(); got != 1 {
		t.Fatalf("local prepare vote not counted: got %d, want 1", got)
	}

	if err := vm.HandlePrepare(NewVotingMessage(message.MTPrepare, b.Hash, 1, 0, 1, "v2", types.Address{}, VoteApprove), "v2"); err != nil {
		t.Fatalf("HandlePrepare: %v", err)
	}
	select {
	case <-prepCh:
	case <-time.After(time.Second):
		t.Fatal("expected prepare quorum with 2 of 2 votes")
	}

	if err := vm.HandleCommit(NewVotingMessage(message.MTCommit, b.Hash, 1, 0, 1, "v2", types.Address{}, VoteApprove), "v2"); err != nil {
		t.Fatalf("HandleCommit: %v", err)
	}
	select {
	case <-commitCh:
	case <-time.After(time.Second):
		t.Fatal("expected commit quorum with 2 of 2 votes")
	}
}

func TestProposerAdvancesFromPrepareToCommit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	local := peer.ID("local")
	vm := NewVotingManager(ctx, local, types.Address{})
	for _, v := range []peer.ID{local, "v2", "v3"} {
		vm.GetValidatorSet().AddValidator(v)
	}
	commitCh := make(chan struct{}, 1)
	vm.SetOnCommitQuorum(func(common.Hash, int) { commitCh <- struct{}{} })

	b := testBlock(1, "proposer-block")
	if err := vm.StartRound(b, 0, 1); err != nil {
		t.Fatalf("StartRound: %v", err)
	}
	round := vm.GetCurrentRound()
	if round.GetState() != StatePrepare {
		t.Fatalf("proposer round state = %s, want Prepare after StartRound", round.GetState())
	}
	if round.GetPrepareVoteCount() != 1 {
		t.Fatalf("proposer prepare votes = %d, want 1", round.GetPrepareVoteCount())
	}

	for _, v := range []peer.ID{"v2", "v3"} {
		if err := vm.HandlePrepare(NewVotingMessage(message.MTPrepare, b.Hash, 1, 0, 1, v, types.Address{}, VoteApprove), v); err != nil {
			t.Fatalf("HandlePrepare: %v", err)
		}
	}
	if round.GetState() != StateCommit {
		t.Fatalf("proposer round state = %s, want Commit after 3/3 prepare votes", round.GetState())
	}
	for _, v := range []peer.ID{"v2", "v3"} {
		if err := vm.HandleCommit(NewVotingMessage(message.MTCommit, b.Hash, 1, 0, 1, v, types.Address{}, VoteApprove), v); err != nil {
			t.Fatalf("HandleCommit: %v", err)
		}
	}
	select {
	case <-commitCh:
	case <-time.After(time.Second):
		t.Fatal("expected commit quorum on proposer")
	}
}

func TestThreeNodeExchangeReachesCommitOnVoters(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	_, pubA, _ := crypto.GenerateEd25519Key(rand.Reader)
	_, pubB, _ := crypto.GenerateEd25519Key(rand.Reader)
	_, pubC, _ := crypto.GenerateEd25519Key(rand.Reader)
	idA, _ := peer.IDFromPublicKey(pubA)
	idB, _ := peer.IDFromPublicKey(pubB)
	idC, _ := peer.IDFromPublicKey(pubC)

	var proposerBroadcasts []*VotingMessage
	mkVM := func(id peer.ID, sink *[]*VotingMessage) *VotingManager {
		vm := NewVotingManager(ctx, id, types.Address{})
		for _, v := range []peer.ID{idA, idB, idC} {
			vm.GetValidatorSet().AddValidator(v)
		}
		vm.SetBroadcastVote(func(msg *VotingMessage) error {
			if sink != nil {
				*sink = append(*sink, msg)
			}
			return nil
		})
		return vm
	}

	proposer := mkVM(idA, &proposerBroadcasts)
	voter2 := mkVM(idB, nil)
	voter3 := mkVM(idC, nil)
	var voterBroadcasts []*VotingMessage
	voter2.SetBroadcastVote(func(msg *VotingMessage) error { voterBroadcasts = append(voterBroadcasts, msg); return nil })
	voter3.SetBroadcastVote(func(msg *VotingMessage) error { voterBroadcasts = append(voterBroadcasts, msg); return nil })

	b := testBlock(1, "three-node-block")
	if err := proposer.StartRound(b, 0, 1); err != nil {
		t.Fatalf("StartRound: %v", err)
	}

	handle := func(vm *VotingManager, msg *VotingMessage) {
		data := mustMarshal(t, msg)
		decoded, err := UnmarshalVotingMessage(data)
		if err != nil {
			t.Fatalf("Unmarshal: %v", err)
		}
		switch msg.Type {
		case message.MTPrePrepare:
			_ = vm.HandlePrePrepare(decoded, msg.VoterID)
		case message.MTPrepare:
			_ = vm.HandlePrepare(decoded, msg.VoterID)
		case message.MTCommit:
			_ = vm.HandleCommit(decoded, msg.VoterID)
		}
	}
	deliver := func(msg *VotingMessage) {
		switch msg.VoterID {
		case idA:
			handle(voter2, msg)
			handle(voter3, msg)
		case idB:
			handle(proposer, msg)
			handle(voter3, msg)
		case idC:
			handle(proposer, msg)
			handle(voter2, msg)
		}
	}

	for _, msg := range proposerBroadcasts {
		deliver(msg)
	}
	for i := 0; i < len(voterBroadcasts); i++ {
		deliver(voterBroadcasts[i])
	}

	if voter2.GetCurrentRound() == nil || voter2.GetCurrentRound().GetState() != StateCommit {
		t.Fatalf("voter2 did not reach Commit phase after receiving proposer Prepare")
	}
	if voter3.GetCurrentRound() == nil || voter3.GetCurrentRound().GetState() != StateCommit {
		t.Fatalf("voter3 did not reach Commit phase after receiving proposer Prepare")
	}
}

func mustMarshal(t *testing.T, msg *VotingMessage) []byte {
	t.Helper()
	data, err := msg.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return data
}

func TestPendingVotesAreDeduplicatedAndBounded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	vm := NewVotingManager(ctx, peer.ID("local"), types.Address{})
	for _, v := range []peer.ID{"v1", "v2"} {
		vm.GetValidatorSet().AddValidator(v)
	}

	key := RoundKey{Height: 5, ViewID: 0, SequenceID: 5}
	for i := 0; i < 500; i++ {
		msg := NewVotingMessage(message.MTPrepare, common.Hash{0x1}, 5, 0, 5, "v1", types.Address{}, VoteApprove)
		_ = vm.HandlePrepare(msg, "v1")
	}
	if got := len(vm.pendingPrepareVotes[key]); got != 1 {
		t.Fatalf("duplicate pending votes from same validator not deduplicated: got %d, want 1", got)
	}

	_ = vm.HandlePrepare(NewVotingMessage(message.MTPrepare, common.Hash{0x1}, 5, 0, 5, "stranger", types.Address{}, VoteApprove), "stranger")
	if got := len(vm.pendingPrepareVotes[key]); got != 1 {
		t.Fatalf("non-validator vote must be ignored, got %d", got)
	}

	for h := 10; h < 600; h++ {
		msg := NewVotingMessage(message.MTPrepare, common.Hash{0x1}, h, 0, int64(h), "v1", types.Address{}, VoteApprove)
		_ = vm.HandlePrepare(msg, "v1")
	}
	totalKeys := len(vm.pendingPrepareVotes) + len(vm.pendingCommitVotes)
	if totalKeys > MaxPendingVoteRounds {
		t.Fatalf("pending vote rounds unbounded: got %d, max %d", totalKeys, MaxPendingVoteRounds)
	}
}
