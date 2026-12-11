package validation

import (
	"fmt"
	"time"

	"github.com/cerera/core/block"
	"github.com/cerera/core/common"
	"github.com/cerera/core/storage"
	"github.com/cerera/core/types"
)

// MaxFaucetTxPerBlock bounds zero-fee faucet mint transactions in a single block.
const MaxFaucetTxPerBlock = 32

// MaxBlockFutureDrift bounds how far a block timestamp may lead local time.
const MaxBlockFutureDrift = 2 * time.Minute

// BlockValidator performs structural, PoW, and state-root checks on blocks.
type BlockValidator struct {
	ChainID            int
	Signer             types.Signer
	Vault              *storage.D5Vault
	TxTable            *storage.TxTable
	StateRootAfter     func(*block.Block) (common.Hash, error)
	ExpectedDifficulty func(height int) (uint64, error)
	SkipPoWAtGenesis   bool
}

// ValidatePoW verifies proof-of-work unless genesis skip is enabled.
func (bv *BlockValidator) ValidatePoW(b *block.Block) bool {
	if b == nil || b.Head == nil {
		return false
	}
	if bv.SkipPoWAtGenesis && b.Head.Height == 0 {
		return true
	}
	ok, err := block.VerifyBlockHash(b)
	return err == nil && ok
}

// ValidateContent checks header fields, transaction layout, gas accounting, and state root.
func (bv *BlockValidator) ValidateContent(b *block.Block) error {
	if b == nil || b.Head == nil {
		return fmt.Errorf("block is nil")
	}
	head := b.Head
	if head.GasUsed > head.GasLimit {
		return fmt.Errorf("gasUsed %d exceeds gasLimit %d", head.GasUsed, head.GasLimit)
	}
	if head.ChainId != bv.ChainID {
		return fmt.Errorf("chain id mismatch: got %d want %d", head.ChainId, bv.ChainID)
	}
	if head.Timestamp > uint64(time.Now().Add(MaxBlockFutureDrift).UnixMilli()) {
		return fmt.Errorf("block timestamp %d is too far in the future", head.Timestamp)
	}

	if head.Height > 0 && bv.ExpectedDifficulty != nil {
		expectedDiff, err := bv.ExpectedDifficulty(head.Height)
		if err != nil {
			return fmt.Errorf("resolve expected difficulty: %w", err)
		}
		if expectedDiff == 0 || head.Difficulty != expectedDiff {
			return fmt.Errorf("difficulty mismatch: got %d, want %d", head.Difficulty, expectedDiff)
		}
	}

	if head.Height > 0 {
		computed, err := b.CalculateHash()
		if err != nil {
			return fmt.Errorf("calculate block hash: %w", err)
		}
		if b.Hash == (common.Hash{}) {
			b.Hash = common.BytesToHash(computed)
		} else if common.BytesToHash(computed) != b.Hash {
			return fmt.Errorf("declared block hash does not match header hash")
		}
	}

	txs := b.Transactions
	if len(txs) == 0 {
		if head.Height == 0 {
			return bv.verifyStateRoot(b)
		}
		return fmt.Errorf("block has no transactions")
	}

	last := txs[len(txs)-1]
	if err := ValidateCoinbaseTx(last, head.Node, uint64(head.Height)); err != nil {
		return err
	}
	coinbaseCount := 0
	faucetCount := 0
	var gasSum uint64
	for i := range txs {
		if txs[i].Type() == types.CoinbaseTxType {
			if i != len(txs)-1 {
				return fmt.Errorf("coinbase must be the last transaction")
			}
			coinbaseCount++
			continue
		}
		switch txs[i].Type() {
		case types.LegacyTxType:
			gasSum += uint64(txs[i].Gas())
		case types.FaucetTxType:
			faucetCount++
			if faucetCount > MaxFaucetTxPerBlock {
				return fmt.Errorf("too many faucet transactions in block: %d (max %d)", faucetCount, MaxFaucetTxPerBlock)
			}
		default:
			return fmt.Errorf("unsupported transaction type %d in block", txs[i].Type())
		}
	}
	if coinbaseCount != 1 {
		return fmt.Errorf("expected exactly one coinbase transaction, got %d", coinbaseCount)
	}

	if gasSum != head.GasUsed {
		return fmt.Errorf("gasUsed mismatch: header %d sum %d", head.GasUsed, gasSum)
	}

	// State root and tx economics share one replay path (baseline → chain → block txs).
	return bv.verifyStateRoot(b)
}

func (bv *BlockValidator) verifyStateRoot(b *block.Block) error {
	if bv.StateRootAfter == nil {
		return nil
	}
	expected := b.Head.Root
	computed, err := bv.StateRootAfter(b)
	if err != nil {
		return fmt.Errorf("state root simulation: %w", err)
	}
	if computed != expected {
		return fmt.Errorf("state root mismatch: got %s want %s", computed.Hex(), expected.Hex())
	}
	return nil
}

// ValidateOrphan validates a block against an explicit parent (fork/orphan path).
func (bv *BlockValidator) ValidateOrphan(b *block.Block, parent *block.Block) error {
	if b == nil || b.Head == nil {
		return fmt.Errorf("block is nil")
	}
	if !bv.ValidatePoW(b) {
		return fmt.Errorf("invalid proof of work")
	}
	if parent == nil {
		if b.Head.Height != 0 {
			return fmt.Errorf("orphan block missing parent")
		}
	} else {
		if parent.Head == nil {
			return fmt.Errorf("parent header nil")
		}
		if b.Head.PrevHash != parent.Hash {
			return fmt.Errorf("prevHash mismatch")
		}
		if b.Head.Height != parent.Head.Height+1 {
			return fmt.Errorf("unexpected orphan height %d, want %d", b.Head.Height, parent.Head.Height+1)
		}
	}
	return bv.ValidateContent(b)
}
