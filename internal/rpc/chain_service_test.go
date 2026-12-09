package rpc

import (
	"context"
	"fmt"
	"testing"

	"github.com/cerera/config"
	"github.com/cerera/core/block"
	"github.com/cerera/core/chain"
	"github.com/cerera/core/common"
	"github.com/cerera/internal/service"
)

func rpcTestBlock(height int, prev common.Hash, seed string) *block.Block {
	return &block.Block{
		Head: &block.Header{Height: height, Index: uint64(height), PrevHash: prev},
		Hash: common.BytesToHash([]byte(seed)),
	}
}

// testChain builds an in-memory chain with the given number of blocks on top of genesis.
func testChain(t *testing.T, height int) *chain.Chain {
	t.Helper()
	cfg := &config.Config{
		Chain:  config.ChainConfig{ChainID: 25331, Path: "EMPTY"},
		IN_MEM: true,
	}
	bc, err := chain.Mold(cfg)
	if err != nil {
		t.Fatalf("Mold: %v", err)
	}
	gen := bc.GetLatestBlock()
	if height > 0 {
		blocks := make([]*block.Block, 0, height+1)
		blocks = append(blocks, gen)
		prev := gen.Hash
		for h := 1; h <= height; h++ {
			b := rpcTestBlock(h, prev, fmt.Sprintf("h%d", h))
			blocks = append(blocks, b)
			prev = b.Hash
		}
		if err := bc.Reorg(blocks); err != nil {
			t.Fatalf("Reorg setup: %v", err)
		}
	}
	return bc
}

func call(t *testing.T, methods map[string]service.RPCHandler, name string, params ...any) (any, error) {
	t.Helper()
	h, ok := methods[name]
	if !ok {
		t.Fatalf("method %q not registered", name)
	}
	return h(context.Background(), params)
}

func TestChainServiceReadMethods(t *testing.T) {
	bc := testChain(t, 5)
	methods := ChainMethods(bc)
	ctx := context.Background()
	_ = ctx

	latest, err := call(t, methods, "getLatestBlock")
	if err != nil {
		t.Fatalf("getLatestBlock: %v", err)
	}
	if b := latest.(*block.Block); b.Head.Height != 5 {
		t.Fatalf("latest height = %d, want 5", b.Head.Height)
	}

	byIndex, err := call(t, methods, "getBlockByIndex", float64(3))
	if err != nil {
		t.Fatalf("getBlockByIndex: %v", err)
	}
	if b := byIndex.(*block.Block); b.Head.Height != 3 {
		t.Fatalf("block by index height = %d, want 3", b.Head.Height)
	}

	want := bc.GetBlockByHeight(2)
	byHash, err := call(t, methods, "getBlockByHash", want.Hash.Hex())
	if err != nil {
		t.Fatalf("getBlockByHash: %v", err)
	}
	if b := byHash.(*block.Block); b.Hash != want.Hash {
		t.Fatalf("block by hash = %s, want %s", b.Hash, want.Hash)
	}

	height, err := call(t, methods, "height")
	if err != nil || height.(int) != 5 {
		t.Fatalf("height = %v, err %v; want 5", height, err)
	}

	curHeight, err := call(t, methods, "getCurrentHeight")
	if err != nil || curHeight.(int) != 5 {
		t.Fatalf("getCurrentHeight = %v, err %v; want 5", curHeight, err)
	}

	chainID, err := call(t, methods, "getChainId")
	if err != nil || chainID.(int) != 25331 {
		t.Fatalf("getChainId = %v, err %v; want 25331", chainID, err)
	}

	info, err := call(t, methods, "getInfo")
	if err != nil || info == nil {
		t.Fatalf("getInfo = %v, err %v", info, err)
	}
}

func TestChainServiceParamErrors(t *testing.T) {
	bc := testChain(t, 1)
	methods := ChainMethods(bc)

	if _, err := call(t, methods, "getBlockByIndex"); err == nil {
		t.Fatal("expected error for missing height")
	}
	if _, err := call(t, methods, "getBlockByIndex", "three"); err == nil {
		t.Fatal("expected error for non-numeric height")
	}
	if _, err := call(t, methods, "getBlockByHash"); err == nil {
		t.Fatal("expected error for missing hash")
	}
	if _, err := call(t, methods, "getBlockByHash", 42.0); err == nil {
		t.Fatal("expected error for non-string hash")
	}
	if _, err := call(t, methods, "updateChain"); err == nil {
		t.Fatal("expected error for missing block")
	}
	if _, err := call(t, methods, "updateChain", "not-a-block"); err == nil {
		t.Fatal("expected error for wrong block type")
	}
}

func TestChainServiceUpdateChain(t *testing.T) {
	bc := testChain(t, 2)
	methods := ChainMethods(bc)

	head := bc.GetLatestBlock()
	next := rpcTestBlock(3, head.Hash, "rpc-next-3")
	if _, err := call(t, methods, "updateChain", next); err != nil {
		t.Fatalf("updateChain: %v", err)
	}
	if got := bc.GetLatestBlock().Head.Height; got != 3 {
		t.Fatalf("height after updateChain = %d, want 3", got)
	}

	// Wrong prev hash must be rejected by the chain.
	fork := rpcTestBlock(4, common.BytesToHash([]byte("alien")), "rpc-fork-4")
	if _, err := call(t, methods, "updateChain", fork); err == nil {
		t.Fatal("expected error for block with wrong prev hash")
	}
}

func TestRegisterChain(t *testing.T) {
	reg, err := service.NewRegistry()
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if err := RegisterChain(reg, testChain(t, 0)); err != nil {
		t.Fatalf("RegisterChain: %v", err)
	}
}
