package validator

import (
	"context"
	"crypto/mldsa"
	"math/big"
	"testing"

	"github.com/cerera/config"
	"github.com/cerera/core/block"
	"github.com/cerera/core/chain"
	"github.com/cerera/core/common"
	"github.com/cerera/core/pool"
	"github.com/cerera/core/storage"
	"github.com/cerera/core/types"
	"github.com/cerera/internal/coinbase"
)

func newFaucetTestNode(t *testing.T, faucetAddr types.Address, nodeKey *mldsa.PrivateKey) (*CoreValidator, *storage.D5Vault, *chain.Chain, *pool.Pool) {
	t.Helper()
	if nodeKey == nil {
		var err error
		nodeKey, err = types.GenerateAccount()
		if err != nil {
			t.Fatalf("GenerateAccount: %v", err)
		}
	}
	cfg := &config.Config{
		IN_MEM: true,
		Chain:  config.ChainConfig{ChainID: config.ChainIDFixed, Path: "EMPTY"},
		FAUCET: config.FaucetConfig{SignerAddress: faucetAddr.Hex()},
		NetCfg: config.NetworkConfig{
			ADDR: types.PubkeyToAddress(nodeKey.PublicKey()),
			PRIV: types.EncodePrivateKeyToToString(nodeKey),
		},
	}

	vaultIface, err := storage.NewD5Vault(context.Background(), cfg)
	if err != nil {
		t.Fatalf("NewD5Vault: %v", err)
	}
	vault := vaultIface.(*storage.D5Vault)
	vault.SaveBaseline()

	bc, err := chain.Mold(cfg)
	if err != nil {
		t.Fatalf("Mold: %v", err)
	}

	valIface, err := NewValidator(context.Background(), *cfg, vault, storage.NewTxTable())
	if err != nil {
		t.Fatalf("NewValidator: %v", err)
	}
	val := valIface.(*CoreValidator)
	val.SetChain(bc)

	mempool, err := pool.InitPool(64)
	if err != nil {
		t.Fatalf("InitPool: %v", err)
	}
	p := mempool.(*pool.Pool)
	val.SetPool(p)
	p.SetTxValidator(func(tx *types.GTransaction) bool {
		return val.ValidateRawTransaction(*tx)
	})
	t.Cleanup(p.Stop)

	return val, vault, bc, p
}

func buildBlockWithTxs(t *testing.T, bc *chain.Chain, miner types.Address, gasUsed uint64, txs ...types.GTransaction) *block.Block {
	t.Helper()
	genesis := bc.GetLatestBlock()
	head := &block.Header{
		Ctx:        genesis.Head.Ctx,
		Difficulty: genesis.Head.Difficulty,
		GasLimit:   genesis.Head.GasLimit,
		GasUsed:    gasUsed,
		Height:     1,
		Index:      1,
		ChainId:    genesis.Head.ChainId,
		Node:       miner,
		PrevHash:   genesis.Hash,
		Root:       common.EmptyRootHash,
		Nonce:      genesis.Head.Nonce,
	}
	b := block.NewBlock(head)
	cb := coinbase.CreateCoinBaseTransation(genesis.Head.Nonce, miner, 0)
	b.Transactions = append(append([]types.GTransaction{}, txs...), cb)
	return b
}

func TestFaucetTxOnChainCrossNodeAndReplay(t *testing.T) {
	faucetKey, err := types.GenerateAccount()
	if err != nil {
		t.Fatalf("GenerateAccount: %v", err)
	}
	faucetAddr := types.PubkeyToAddress(faucetKey.PublicKey())

	valA, vaultA, bcA, poolA := newFaucetTestNode(t, faucetAddr, faucetKey)
	valB, vaultB, _, _ := newFaucetTestNode(t, faucetAddr, nil)

	recipientKey, err := types.GenerateAccount()
	if err != nil {
		t.Fatalf("GenerateAccount: %v", err)
	}
	recipient := types.PubkeyToAddress(recipientKey.PublicKey())
	receiver := types.HexToAddress("0x2000000000000000000000000000000000000000000000000000000000000002")

	mintAmount := types.FloatToBigInt(100)
	txHash, err := valA.SubmitFaucetMint(recipient, mintAmount)
	if err != nil {
		t.Fatalf("SubmitFaucetMint: %v", err)
	}
	if txHash == (common.Hash{}) {
		t.Fatal("expected non-zero faucet tx hash")
	}
	if acc := vaultA.Get(recipient); acc != nil && acc.GetBalanceBI().Sign() != 0 {
		t.Fatalf("faucet RPC must not credit balance off-chain before block inclusion, got %s", acc.GetBalanceBI())
	}
	pending := poolA.GetPendingTransactions()
	if len(pending) != 1 || pending[0].Type() != types.FaucetTxType {
		t.Fatalf("expected 1 pending FaucetTxType in pool, got %+v", pending)
	}

	transfer, err := types.CreateUnbroadcastTransaction(1, receiver, 30, 21000, valA.GasPrice(), "spend-from-faucet")
	if err != nil {
		t.Fatalf("CreateUnbroadcastTransaction: %v", err)
	}
	transfer, err = types.SignTx(transfer, valA.Signer(), recipientKey)
	if err != nil {
		t.Fatalf("SignTx transfer: %v", err)
	}

	b := buildBlockWithTxs(t, bcA, valA.currentAddress, 21000, pending[0], *transfer)
	rootA, err := valA.ComputeBlockStateRoot(b)
	if err != nil {
		t.Fatalf("ComputeBlockStateRoot A: %v", err)
	}
	b.Head.Root = rootA

	if err := valB.ValidateBlockContent(b); err != nil {
		t.Fatalf("node B rejected faucet block: %v", err)
	}
	for _, tx := range b.Transactions {
		if err := valA.ExecuteTransaction(tx); err != nil {
			t.Fatalf("ExecuteTransaction A: %v", err)
		}
		if err := valB.ExecuteTransaction(tx); err != nil {
			t.Fatalf("ExecuteTransaction B: %v", err)
		}
	}
	if rootB := vaultB.ComputeStateRoot(); rootB != rootA {
		t.Fatalf("state root diverged across nodes: A=%s B=%s", rootA.Hex(), rootB.Hex())
	}

	// Fresh vault replaying the canonical chain (simulates restart without in-memory mints).
	valReplay, vaultReplay, _, _ := newFaucetTestNode(t, faucetAddr, nil)
	if err := valReplay.ReplayChain([]*block.Block{bcA.GetBlockByHeight(0), b}); err != nil {
		t.Fatalf("ReplayChain: %v", err)
	}
	if replayRoot := vaultReplay.ComputeStateRoot(); replayRoot != rootA {
		t.Fatalf("state root diverged after replay: got %s want %s", replayRoot.Hex(), rootA.Hex())
	}
	if got := vaultReplay.Get(receiver).GetBalanceBI(); got.Cmp(big.NewInt(0)) <= 0 {
		t.Fatalf("receiver balance after replay = %s, want > 0", got)
	}
}
