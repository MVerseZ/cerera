package miner

import (
	"testing"

	"github.com/cerera/core/block"
	"github.com/cerera/core/common"
	"github.com/cerera/core/params"
	"github.com/cerera/core/types"
	"github.com/cerera/internal/validation"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func coinbaseForHeight(t *testing.T, prevHeight int) types.GTransaction {
	t.Helper()
	w := NewWorker()
	prev := block.NewBlock(&block.Header{
		Height:     prevHeight,
		Index:      uint64(prevHeight),
		Difficulty: 1,
		GasLimit:   1000000,
		ChainId:    11,
		Nonce:      12345,
		PrevHash:   common.Hash{},
		Root:       common.Hash{},
	})
	newBlock := w.createNewBlock(blockTask(prev))
	require.NotNil(t, newBlock)
	require.Equal(t, prevHeight+1, newBlock.Header().Height)
	require.Greater(t, len(newBlock.Transactions), 0)
	cb := newBlock.Transactions[len(newBlock.Transactions)-1]
	require.EqualValues(t, types.CoinbaseTxType, cb.Type())
	return cb
}

// The coinbase must pay the reward of the NEW block's height: validation
// requires tx.Value == BlockReward(head.Height) (internal/validation), so a
// miner paying BlockReward(parent.Height) stalls the chain at the first
// halving boundary because every validator rejects every block.
func TestMiner_CoinbaseRewardMatchesNewBlockHeight(t *testing.T) {
	boundary := int(params.HalvingInterval)

	cb := coinbaseForHeight(t, boundary-1)
	expected := params.BlockReward(uint64(boundary))
	assert.Equal(t, 0, cb.Value().Cmp(expected),
		"coinbase at halving boundary must pay BlockReward(%d): got %s, want %s",
		boundary, cb.Value(), expected)
	require.NoError(t, validation.ValidateCoinbaseTx(cb, testMinerAddr(), uint64(boundary)))

	cb = coinbaseForHeight(t, 100)
	expected = params.BlockReward(101)
	assert.Equal(t, 0, cb.Value().Cmp(expected),
		"coinbase at height 101 must pay BlockReward(101): got %s, want %s",
		cb.Value(), expected)
	require.NoError(t, validation.ValidateCoinbaseTx(cb, testMinerAddr(), 101))
}
