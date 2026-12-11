package consensus

import (
	"testing"

	"github.com/libp2p/go-libp2p/core/peer"
)

func TestQuorumForN(t *testing.T) {
	cases := []struct {
		n, want int
	}{
		{0, 0},
		{1, 1},
		{2, 2},
		{3, 3},
		{4, 3},
		{5, 4},
		{7, 5},
	}
	for _, tc := range cases {
		if got := quorumForN(tc.n); got != tc.want {
			t.Errorf("quorumForN(%d) = %d, want %d", tc.n, got, tc.want)
		}
	}
}

func TestValidatorSetQuorumMatchesBFT(t *testing.T) {
	vs := NewValidatorSet()
	if got := vs.Quorum(); got != 0 {
		t.Fatalf("empty validator set quorum = %d, want 0", got)
	}
	vs.AddValidator(peer.ID("solo"))
	if got := vs.Quorum(); got != 1 {
		t.Fatalf("single validator quorum = %d, want 1", got)
	}
	vs.AddValidator(peer.ID("second"))
	if got := vs.Quorum(); got != 2 {
		t.Fatalf("two validators must require both votes, got quorum %d", got)
	}
}
