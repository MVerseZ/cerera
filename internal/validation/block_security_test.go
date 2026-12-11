package validation

import (
	"context"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/cerera/config"
	"github.com/cerera/core/block"
	"github.com/cerera/core/common"
	"github.com/cerera/core/storage"
	"github.com/cerera/core/types"
	"github.com/cerera/internal/coinbase"
	"github.com/cerera/pallada"
)

func buildSecurityTestBlock(t *testing.T, difficulty uint64) *block.Block {
	t.Helper()
	miner := types.HexToAddress("0x94F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6")
	head := &block.Header{
		Difficulty: difficulty,
		GasLimit:   750000,
		Height:     1,
		Index:      1,
		ChainId:    11,
		Node:       miner,
		Timestamp:  uint64(time.Now().UnixMilli()),
	}
	b := block.NewBlock(head)
	b.Transactions = []types.GTransaction{coinbase.CreateCoinBaseTransation(1, miner, 0)}
	b.Head.Size = len(b.ToBytes())
	h, err := b.CalculateHash()
	if err != nil {
		t.Fatalf("CalculateHash: %v", err)
	}
	b.Hash = common.BytesToHash(h)
	return b
}

func TestBlockValidatorValidateEnforcesPoW(t *testing.T) {
	b := buildSecurityTestBlock(t, 11111111)
	if ok, err := block.VerifyBlockHash(b); err == nil && ok {
		t.Fatal("test precondition: expected non-PoW hash for nonce=0")
	}
	bv := &BlockValidator{
		ChainID: 11,
		Signer:  types.NewSimpleSigner(big.NewInt(11)),
	}
	if err := bv.ValidateContent(b); err != nil {
		t.Fatalf("content should be structurally valid: %v", err)
	}
	if err := bv.Validate(b); err == nil || !strings.Contains(err.Error(), "proof of work") {
		t.Fatalf("expected proof of work rejection, got %v", err)
	}

	mined := buildSecurityTestBlock(t, 1000)
	if _, _, err := block.FindValidNonce(mined, 1, 100000); err != nil {
		t.Fatalf("FindValidNonce: %v", err)
	}
	mined.Hash = common.BytesToHash(mustCalculateHash(t, mined))
	if err := bv.Validate(mined); err != nil {
		t.Fatalf("valid PoW block rejected: %v", err)
	}
}

func TestBlockValidatorValidateEnforcesMonotonicTimestamp(t *testing.T) {
	mined := buildSecurityTestBlock(t, 1)
	parentTime := mined.Head.Timestamp
	bv := &BlockValidator{
		ChainID: 11,
		ParentTimestamp: func(height int) (uint64, error) {
			return parentTime, nil
		},
	}
	if err := bv.Validate(mined); err == nil || !strings.Contains(err.Error(), "timestamp") {
		t.Fatalf("expected non-monotonic timestamp rejection, got %v", err)
	}
}

func TestValidateLegacyTxRejectsZeroGas(t *testing.T) {
	vaultIface, err := storage.NewD5Vault(context.Background(), &config.Config{IN_MEM: true})
	if err != nil {
		t.Fatal(err)
	}
	v := vaultIface.(*storage.D5Vault)
	key, err := types.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	sender := types.PubkeyToAddress(key.PublicKey())
	v.EnsureAccount(sender)
	acc := v.Get(sender)
	acc.Status = 0
	acc.SetBalanceBI(types.FloatToBigInt(100))

	to := types.HexToAddress("0x2000000000000000000000000000000000000000000000000000000000000002")
	tx, err := types.SignTx(types.NewTransaction(1, to, big.NewInt(1), 0, types.FloatToBigInt(pallada.MinGasPrice()), nil), types.NewSimpleSigner(big.NewInt(11)), key)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateLegacyTx(v, *tx, sender, true); err == nil {
		t.Fatal("zero-gas legacy transaction must be rejected")
	}
}

func TestBlockValidatorRejectsZeroGasAndOversizedBlocks(t *testing.T) {
	miner := types.HexToAddress("0x94F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6")
	bv := &BlockValidator{ChainID: 11, Signer: types.NewSimpleSigner(big.NewInt(11))}

	key, err := types.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	zeroGas := buildSecurityTestBlock(t, 1)
	zeroGasTx, err := types.SignTx(types.NewTransaction(1, miner, big.NewInt(1), 0, big.NewInt(1), nil), bv.Signer, key)
	if err != nil {
		t.Fatal(err)
	}
	zeroGas.Transactions = []types.GTransaction{*zeroGasTx, coinbase.CreateCoinBaseTransation(1, miner, 0)}
	zeroGas.Head.GasUsed = 0
	if err := bv.ValidateContent(zeroGas); err == nil {
		t.Fatal("block with zero-gas legacy tx must be rejected")
	}

	tooMany := buildSecurityTestBlock(t, 1)
	tooMany.Transactions = make([]types.GTransaction, MaxBlockTransactions+1)
	if err := bv.ValidateContent(tooMany); err == nil || !strings.Contains(err.Error(), "too many transactions") {
		t.Fatalf("expected too many transactions error, got %v", err)
	}

	oversized := buildSecurityTestBlock(t, 1)
	bigTx := types.NewTransaction(1, miner, big.NewInt(1), 21000, big.NewInt(1), make([]byte, MaxBlockSizeBytes))
	oversized.Transactions = []types.GTransaction{*bigTx, coinbase.CreateCoinBaseTransation(1, miner, 0)}
	if err := bv.ValidateContent(oversized); err == nil || !strings.Contains(err.Error(), "block size") {
		t.Fatalf("expected block size limit error, got %v", err)
	}
}

func mustCalculateHash(t *testing.T, b *block.Block) []byte {
	t.Helper()
	h, err := b.CalculateHash()
	if err != nil {
		t.Fatal(err)
	}
	return h
}
