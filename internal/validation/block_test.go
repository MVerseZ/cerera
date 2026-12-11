package validation

import (
	"math/big"
	"testing"

	"github.com/cerera/core/block"
	"github.com/cerera/core/common"
	"github.com/cerera/core/types"
	"github.com/cerera/internal/coinbase"
	"github.com/stretchr/testify/require"
)

func TestBlockValidator_ValidatePoW_GenesisSkip(t *testing.T) {
	bv := &BlockValidator{SkipPoWAtGenesis: true, ChainID: 11}
	genesis := block.NewBlock(block.GenesisHead(11))
	if !bv.ValidatePoW(genesis) {
		t.Fatal("genesis PoW should be skipped")
	}
}

func TestBlockValidator_ValidateContent_CoinbaseLayout(t *testing.T) {
	miner := types.HexToAddress("0x94F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6")
	head := &block.Header{
		Ctx:        1,
		Difficulty: 100,
		GasLimit:   750000,
		GasUsed:    0,
		Height:     1,
		Index:      1,
		ChainId:    11,
		Node:       miner,
		PrevHash:   common.EmptyHash(),
		Root:       common.EmptyRootHash,
		Nonce:      1,
	}
	cb := coinbase.CreateCoinBaseTransation(1, miner, 0)
	b := block.NewBlock(head)
	b.Transactions = []types.GTransaction{cb}

	bv := &BlockValidator{
		ChainID:          11,
		Signer:           types.NewSimpleSigner(big.NewInt(11)),
		SkipPoWAtGenesis: true,
		StateRootAfter: func(*block.Block) (common.Hash, error) {
			return common.EmptyRootHash, nil
		},
	}
	if err := bv.ValidateContent(b); err != nil {
		t.Fatalf("valid coinbase block rejected: %v", err)
	}
}

func TestBlockValidator_ValidateContent_GasUsedMismatch(t *testing.T) {
	miner := types.HexToAddress("0x94F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6")
	head := &block.Header{
		GasLimit: 750000,
		GasUsed:  999,
		Height:   1,
		ChainId:  11,
		Node:     miner,
		Root:     common.EmptyRootHash,
	}
	cb := coinbase.CreateCoinBaseTransation(1, miner, 0)
	b := block.NewBlock(head)
	b.Transactions = []types.GTransaction{cb}

	bv := &BlockValidator{ChainID: 11, Signer: types.NewSimpleSigner(big.NewInt(11))}
	if err := bv.ValidateContent(b); err == nil {
		t.Fatal("expected gasUsed mismatch error")
	}
}

func TestBlockValidator_ValidateContent_MaxFaucetTxs(t *testing.T) {
	miner := types.HexToAddress("0x94F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6")
	to := types.HexToAddress("0x2000000000000000000000000000000000000000000000000000000000000002")
	head := &block.Header{
		GasLimit: 750000,
		Height:   1,
		ChainId:  11,
		Node:     miner,
		Root:     common.EmptyRootHash,
	}
	cb := coinbase.CreateCoinBaseTransation(1, miner, 0)
	b := block.NewBlock(head)
	for i := 0; i < MaxFaucetTxPerBlock+1; i++ {
		b.Transactions = append(b.Transactions, *types.NewFaucetTransaction(uint64(i+1), to, types.FloatToBigInt(10)))
	}
	b.Transactions = append(b.Transactions, cb)

	bv := &BlockValidator{ChainID: 11, Signer: types.NewSimpleSigner(big.NewInt(11))}
	if err := bv.ValidateContent(b); err == nil {
		t.Fatal("expected error when block exceeds MaxFaucetTxPerBlock")
	}
}

func TestVerifyBlockHashRejectsForgedDeclaredHash(t *testing.T) {
	miner := types.HexToAddress("0x94F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6")
	head := &block.Header{Difficulty: 1, Height: 1, ChainId: 11, Node: miner}
	b := block.NewBlock(head)
	b.Transactions = []types.GTransaction{coinbase.CreateCoinBaseTransation(1, miner, 1)}
	b.Hash = common.HexToHash("0x0000000000000000000000000000000000000000000000000000000000000001")
	if ok, err := block.VerifyBlockHash(b); ok || err == nil {
		t.Fatalf("forged declared block hash must be rejected, ok=%v err=%v", ok, err)
	}
}

func TestBlockValidatorRejectsInflatedCoinbaseAndWrongDifficulty(t *testing.T) {
	miner := types.HexToAddress("0x94F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6")
	head := &block.Header{Difficulty: 1, GasLimit: 750000, Height: 1, Index: 1, ChainId: 11, Node: miner, Root: common.EmptyRootHash}
	b := block.NewBlock(head)
	b.Transactions = []types.GTransaction{coinbase.CreateCoinBaseTransation(1, miner, 1)}
	hashBytes, err := b.CalculateHash()
	require.NoError(t, err)
	b.Hash = common.BytesToHash(hashBytes)

	bv := &BlockValidator{
		ChainID: 11,
		Signer:  types.NewSimpleSigner(big.NewInt(11)),
		ExpectedDifficulty: func(height int) (uint64, error) {
			return 11111111, nil
		},
	}
	if err := bv.ValidateContent(b); err == nil {
		t.Fatal("expected difficulty mismatch error")
	}

	b.Head.Difficulty = 11111111
	b.Transactions[0] = *types.NewCoinBaseTransaction(1, miner, big.NewInt(1), 0, big.NewInt(0), []byte("OP_REW"))
	b.Head.Root = common.EmptyRootHash
	bv.StateRootAfter = func(*block.Block) (common.Hash, error) { return common.EmptyRootHash, nil }
	if err := bv.ValidateContent(b); err == nil {
		t.Fatal("expected inflated coinbase reward to be rejected")
	}
}
