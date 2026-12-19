package chain

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/cerera/config"
	"github.com/cerera/core/block"
	"github.com/cerera/core/common"
)

func indexTestConfig() *config.Config {
	return &config.Config{
		Chain:  config.ChainConfig{ChainID: 25331, Path: "EMPTY"},
		IN_MEM: true,
	}
}

// indexTestBlock builds a block with Height == Index == height and a unique hash.
func indexTestBlock(height int, prev common.Hash, difficulty uint64, seed uint64) *block.Block {
	var h common.Hash
	binary.BigEndian.PutUint64(h[24:], seed)
	return &block.Block{
		Head: &block.Header{
			Height:     height,
			Index:      uint64(height),
			PrevHash:   prev,
			Difficulty: difficulty,
			Timestamp:  uint64(time.Now().UnixMilli()),
		},
		Hash: h,
	}
}

// indexTestChain returns a chain of genesis + n appended blocks and the appended blocks.
func indexTestChain(t *testing.T, n int) (*Chain, []*block.Block) {
	t.Helper()
	bc, err := Mold(indexTestConfig())
	if err != nil {
		t.Fatalf("Mold: %v", err)
	}
	blocks := make([]*block.Block, 0, n)
	prev := bc.GetLatestBlock().Hash
	for i := 1; i <= n; i++ {
		b := indexTestBlock(i, prev, 1, uint64(i))
		if err := bc.UpdateChain(b); err != nil {
			t.Fatalf("UpdateChain height %d: %v", i, err)
		}
		blocks = append(blocks, b)
		prev = b.Hash
	}
	return bc, blocks
}

func TestIndexLookupConsistency(t *testing.T) {
	const n = 200
	bc, blocks := indexTestChain(t, n)

	cases := []int{0, 1, n / 2, n - 1, n}
	for _, h := range cases {
		byHeight := bc.GetBlockByHeight(h)
		if byHeight == nil {
			t.Fatalf("GetBlockByHeight(%d) = nil", h)
		}
		byNumber := bc.GetBlockByNumber(h)
		if byNumber == nil {
			t.Fatalf("GetBlockByNumber(%d) = nil", h)
		}
		if byHeight.Hash != byNumber.Hash {
			t.Fatalf("height=%d: GetBlockByHeight and GetBlockByNumber disagree: %s vs %s",
				h, byHeight.Hash.Hex(), byNumber.Hash.Hex())
		}
		if got := bc.GetBlockHashAtHeight(h); got != byHeight.Hash {
			t.Fatalf("GetBlockHashAtHeight(%d) = %s, want %s", h, got.Hex(), byHeight.Hash.Hex())
		}
		if h > 0 {
			want := blocks[h-1]
			if byHeight.Hash != want.Hash {
				t.Fatalf("GetBlockByHeight(%d) = %s, want %s", h, byHeight.Hash.Hex(), want.Hash.Hex())
			}
			if got := bc.GetBlock(want.Hash); got == nil || got.Hash != want.Hash {
				t.Fatalf("GetBlock(%s) did not return the canonical block", want.Hash.Hex())
			}
			if got := bc.GetBlockHash(h); got != want.Hash {
				t.Fatalf("GetBlockHash(%d) = %s, want %s", h, got.Hex(), want.Hash.Hex())
			}
		}
	}

	if got := bc.GetBlockByHeight(n + 1); got != nil {
		t.Errorf("GetBlockByHeight(%d) = %s, want nil", n+1, got.Hash.Hex())
	}
	if got := bc.GetBlockByHeight(-1); got != nil {
		t.Errorf("GetBlockByHeight(-1) = %v, want nil", got)
	}
	if got := bc.GetBlockByNumber(n + 1); got != nil {
		t.Errorf("GetBlockByNumber(%d) = %s, want nil", n+1, got.Hash.Hex())
	}
	if got := bc.GetBlock(common.BytesToHash([]byte("no such block"))); got != nil {
		t.Errorf("GetBlock(unknown) = %s, want nil", got.Hash.Hex())
	}
	if got := bc.GetBlockHashAtHeight(n + 1); got != common.EmptyHash() {
		t.Errorf("GetBlockHashAtHeight(%d) = %s, want empty", n+1, got.Hex())
	}
}

func TestIndexAfterReorg(t *testing.T) {
	bc, displaced := indexTestChain(t, 2) // gen -> a1 -> a2

	gen := bc.GetBlockByHeight(0)
	b1 := indexTestBlock(1, gen.Hash, 300, 101)
	b2 := indexTestBlock(2, b1.Hash, 300, 102)
	b3 := indexTestBlock(3, b2.Hash, 300, 103)

	if err := bc.Reorg([]*block.Block{gen, b1, b2, b3}); err != nil {
		t.Fatalf("Reorg: %v", err)
	}

	if got := bc.GetLatestBlock(); got.Hash != b3.Hash {
		t.Fatalf("head = %s, want %s", got.Hash.Hex(), b3.Hash.Hex())
	}
	if got := bc.GetBlockByHeight(1); got == nil || got.Hash != b1.Hash {
		t.Fatalf("GetBlockByHeight(1) did not return b1 after reorg")
	}
	if got := bc.GetBlockByHeight(3); got == nil || got.Hash != b3.Hash {
		t.Fatalf("GetBlockByHeight(3) did not return b3 after reorg")
	}
	if got := bc.GetBlockByNumber(3); got == nil || got.Hash != b3.Hash {
		t.Fatalf("GetBlockByNumber(3) did not return b3 after reorg")
	}
	if got := bc.GetBlockHashAtHeight(2); got != b2.Hash {
		t.Fatalf("GetBlockHashAtHeight(2) = %s, want %s", got.Hex(), b2.Hash.Hex())
	}

	// Blocks of the displaced branch must no longer resolve.
	for _, old := range displaced {
		if got := bc.GetBlock(old.Hash); got != nil {
			t.Errorf("GetBlock(%s) returned evicted block after reorg", got.Hash.Hex())
		}
	}
	if got := bc.GetData(); len(got) != 4 {
		t.Fatalf("len(GetData()) = %d, want 4", len(got))
	}

	// The chain must stay consistent for blocks appended on top of the new branch.
	b4 := indexTestBlock(4, b3.Hash, 1, 104)
	if err := bc.UpdateChain(b4); err != nil {
		t.Fatalf("UpdateChain after reorg: %v", err)
	}
	if got := bc.GetBlockByHeight(4); got == nil || got.Hash != b4.Hash {
		t.Fatalf("GetBlockByHeight(4) did not return b4")
	}
	if got := bc.GetBlockByHeight(1); got == nil || got.Hash != b1.Hash {
		t.Fatalf("GetBlockByHeight(1) changed after append on new branch")
	}
}

func TestConfirmationsDerivedFromHeight(t *testing.T) {
	const n = 3
	bc, _ := indexTestChain(t, n)

	for h := 0; h <= n; h++ {
		b := bc.GetBlockByHeight(h)
		if b == nil {
			t.Fatalf("GetBlockByHeight(%d) = nil", h)
		}
		if want := n - h; b.Confirmations != want {
			t.Errorf("Confirmations at height %d = %d, want %d", h, b.Confirmations, want)
		}
	}
	if got := bc.GetLatestBlock().Confirmations; got != 0 {
		t.Errorf("head Confirmations = %d, want 0", got)
	}
}

func TestTotalDifficultyTracksChain(t *testing.T) {
	bc, err := Mold(indexTestConfig())
	if err != nil {
		t.Fatalf("Mold: %v", err)
	}
	base := bc.TotalDifficulty().Int64()

	b1 := indexTestBlock(1, bc.GetLatestBlock().Hash, 5, 201)
	if err := bc.UpdateChain(b1); err != nil {
		t.Fatalf("UpdateChain: %v", err)
	}
	if got := bc.TotalDifficulty().Int64(); got != base+5 {
		t.Fatalf("TotalDifficulty after append = %d, want %d", got, base+5)
	}

	b2 := indexTestBlock(2, b1.Hash, 10, 202)
	b3 := indexTestBlock(3, b2.Hash, 20, 203)
	if err := bc.Reorg([]*block.Block{bc.GetBlockByHeight(0), b1, b2, b3}); err != nil {
		t.Fatalf("Reorg: %v", err)
	}
	if got := bc.TotalDifficulty().Int64(); got != base+35 {
		t.Fatalf("TotalDifficulty after reorg = %d, want %d", got, base+35)
	}
}

func benchmarkLongChain(b *testing.B, n int) (*Chain, []*block.Block) {
	b.Helper()
	bc, err := Mold(indexTestConfig())
	if err != nil {
		b.Fatalf("Mold: %v", err)
	}
	prev := bc.GetLatestBlock().Hash
	blocks := make([]*block.Block, 0, n)
	for i := 1; i <= n; i++ {
		blk := indexTestBlock(i, prev, 1, uint64(i))
		if err := bc.UpdateChain(blk); err != nil {
			b.Fatalf("UpdateChain height %d: %v", i, err)
		}
		blocks = append(blocks, blk)
		prev = blk.Hash
	}
	return bc, blocks
}

func BenchmarkGetBlockByHeight(b *testing.B) {
	const n = 2000
	bc, _ := benchmarkLongChain(b, n)
	b.ResetTimer()
	for b.Loop() {
		if bc.GetBlockByHeight(n) == nil {
			b.Fatal("block not found")
		}
	}
}

func BenchmarkGetBlockByNumberWorstCase(b *testing.B) {
	const n = 2000
	bc, _ := benchmarkLongChain(b, n)
	b.ResetTimer()
	for b.Loop() {
		if bc.GetBlockByNumber(n) == nil {
			b.Fatal("block not found")
		}
	}
}

func BenchmarkGetBlockByHashWorstCase(b *testing.B) {
	const n = 2000
	bc, blocks := benchmarkLongChain(b, n)
	want := blocks[n-1].Hash
	b.ResetTimer()
	for b.Loop() {
		if bc.GetBlock(want) == nil {
			b.Fatal("block not found")
		}
	}
}

func BenchmarkUpdateChainOnLongChain(b *testing.B) {
	const n = 2000
	bc, _ := benchmarkLongChain(b, n)
	next := n + 1
	prev := bc.GetLatestBlock().Hash
	b.ResetTimer()
	for b.Loop() {
		blk := indexTestBlock(next, prev, 1, uint64(next))
		if err := bc.UpdateChain(blk); err != nil {
			b.Fatalf("UpdateChain height %d: %v", next, err)
		}
		prev = blk.Hash
		next++
	}
}
