package block

import (
	"testing"

	"github.com/cerera/config"
)

// TestGenesisDeterministicByChainID pins the public testnet genesis: every
// node with the same chain ID must derive the identical genesis block, and a
// different chain ID must produce a different one. Guards against config
// drift between participants.
func TestGenesisDeterministicByChainID(t *testing.T) {
	a := NewBlockWithHeaderAndHash(GenesisHead(config.ChainIDFixed))
	b := NewBlockWithHeaderAndHash(GenesisHead(config.ChainIDFixed))
	if a.GetHash() != b.GetHash() {
		t.Fatalf("genesis hash not deterministic for chain ID %d", config.ChainIDFixed)
	}
	other := NewBlockWithHeaderAndHash(GenesisHead(config.ChainIDFixed + 1))
	if other.GetHash() == a.GetHash() {
		t.Fatal("different chain IDs must produce different genesis hashes")
	}
	if a.Head.ChainId != config.ChainIDFixed {
		t.Fatalf("genesis ChainId = %d, want %d", a.Head.ChainId, config.ChainIDFixed)
	}
}
