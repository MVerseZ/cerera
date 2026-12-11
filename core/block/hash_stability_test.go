package block

import (
	"testing"

	"github.com/cerera/core/common"
	"github.com/cerera/internal/coinbase"
)

func TestBlockHashIgnoresConfirmations(t *testing.T) {
	head := &Header{
		Difficulty: 1,
		Height:     1,
		Index:      1,
		ChainId:    11,
		GasLimit:   750000,
	}
	b := NewBlock(head)
	b.Transactions = append(b.Transactions, coinbase.CreateCoinBaseTransation(1, head.Node, 0))
	b.Head.Size = len(b.ToBytes())
	h0, err := b.CalculateHash()
	if err != nil {
		t.Fatalf("CalculateHash: %v", err)
	}
	b.Hash = common.BytesToHash(h0)

	b.Confirmations = 7
	h7, err := b.CalculateHash()
	if err != nil {
		t.Fatalf("CalculateHash after confirmations: %v", err)
	}
	if string(h0) != string(h7) {
		t.Fatal("block hash must not depend on mutable Confirmations counter")
	}
	if ok, err := VerifyBlockHash(b); err != nil {
		t.Fatalf("VerifyBlockHash must not fail when Confirmations changes: %v", err)
	} else if !ok {
		t.Fatal("difficulty 1 block must satisfy PoW target")
	}
}

func TestFindValidNoncePreservesHashAcrossConfirmationUpdates(t *testing.T) {
	head := &Header{
		Difficulty: 1000,
		Height:     1,
		Index:      1,
		ChainId:    11,
		GasLimit:   750000,
	}
	b := NewBlock(head)
	b.Transactions = append(b.Transactions, coinbase.CreateCoinBaseTransation(1, head.Node, 0))
	if _, _, err := FindValidNonce(b, 1, 100000); err != nil {
		t.Fatalf("FindValidNonce: %v", err)
	}
	b.Hash = common.BytesToHash(mustHash(t, b))
	b.Confirmations++
	b.Confirmations++
	if ok, err := VerifyBlockHash(b); err != nil || !ok {
		t.Fatalf("mined block must remain valid after confirmations increment: ok=%v err=%v", ok, err)
	}
}

func mustHash(t *testing.T, b *Block) []byte {
	t.Helper()
	h, err := b.CalculateHash()
	if err != nil {
		t.Fatalf("CalculateHash: %v", err)
	}
	return h
}
