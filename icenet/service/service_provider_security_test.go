package service

import (
	"errors"
	"testing"
	"time"

	"github.com/cerera/config"
	"github.com/cerera/core/block"
	"github.com/cerera/core/chain"
	"github.com/cerera/core/common"
	"github.com/cerera/core/types"
	"github.com/cerera/internal/coinbase"
	"github.com/cerera/internal/validation"
)

func TestServiceProviderValidateBlockEnforcesPoWAndLiveProposer(t *testing.T) {
	cfg := &config.Config{Chain: config.ChainConfig{ChainID: 11, Path: "EMPTY"}, IN_MEM: true}
	bc, err := chain.Mold(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer bc.Stop()

	miner := types.HexToAddress("0x94F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6")
	expectedDiff := uint64(1)
	bv := &validation.BlockValidator{
		ChainID:          11,
		SkipPoWAtGenesis: true,
		ExpectedDifficulty: func(height int) (uint64, error) {
			return expectedDiff, nil
		},
	}
	sp, err := NewServiceProvider(bc, nil, bv)
	if err != nil {
		t.Fatal(err)
	}

	newCandidate := func(difficulty uint64) *block.Block {
		b := block.NewBlock(&block.Header{
			Difficulty: difficulty,
			GasLimit:   750000,
			Height:     1,
			Index:      1,
			ChainId:    11,
			Node:       miner,
			PrevHash:   bc.GetLatestBlock().Hash,
			Timestamp:  uint64(time.Now().UnixMilli()),
		})
		b.Transactions = []types.GTransaction{coinbase.CreateCoinBaseTransation(1, miner, 0)}
		b.Head.Size = len(b.ToBytes())
		h, err := b.CalculateHash()
		if err != nil {
			t.Fatal(err)
		}
		b.Hash = common.BytesToHash(h)
		return b
	}

	expectedDiff = bc.GetLatestBlock().Head.Difficulty
	freeBlock := newCandidate(expectedDiff)
	if ok, err := block.VerifyBlockHash(freeBlock); err == nil && ok {
		t.Fatal("precondition: expected hash above target")
	}
	if err := sp.ValidateBlock(freeBlock); err == nil {
		t.Fatal("ServiceProvider.ValidateBlock accepted block without PoW")
	}

	expectedDiff = 1
	mined := newCandidate(1)
	if err := sp.ValidateBlock(mined); err != nil {
		t.Fatalf("valid difficulty-1 block rejected: %v", err)
	}

	sp.SetProposerValidator(func(*block.Block) error { return errors.New("not elected proposer") })
	if err := sp.ValidateBlock(mined); err != nil {
		t.Fatalf("historical ValidateBlock must not require current-view proposer: %v", err)
	}
	if err := sp.ValidateLiveBlock(mined); err == nil {
		t.Fatal("ValidateLiveBlock must enforce proposer validator")
	}
}
