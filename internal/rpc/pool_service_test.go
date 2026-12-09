package rpc

import (
	"encoding/json"
	"math/big"
	"strings"
	"testing"

	"github.com/cerera/core/address"
	"github.com/cerera/core/common"
	"github.com/cerera/core/pool"
	"github.com/cerera/core/types"
	"github.com/cerera/internal/service"
)

func testPool(t *testing.T) *pool.Pool {
	t.Helper()
	txPool, err := pool.InitPool(100)
	if err != nil {
		t.Fatalf("InitPool: %v", err)
	}
	p := txPool.(*pool.Pool)
	t.Cleanup(p.Stop)
	return p
}

func signedLegacyTx(t *testing.T, nonce uint64) *types.GTransaction {
	t.Helper()
	priv, err := types.GenerateAccount()
	if err != nil {
		t.Fatalf("GenerateAccount: %v", err)
	}
	tx := types.NewTransaction(
		nonce,
		address.HexToAddress("0x24F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
		big.NewInt(100),
		21000,
		big.NewInt(1),
		[]byte{0x1},
	)
	signed, err := types.SignTx(tx, types.NewSimpleSigner(big.NewInt(25331)), priv)
	if err != nil {
		t.Fatalf("SignTx: %v", err)
	}
	return signed
}

func TestPoolServiceReadMethods(t *testing.T) {
	p := testPool(t)
	methods := PoolMethods(p)

	info, err := call(t, methods, "getInfo")
	if err != nil || info == nil {
		t.Fatalf("getInfo = %v, err %v", info, err)
	}

	minGas, err := call(t, methods, "minGas")
	if err != nil {
		t.Fatalf("minGas: %v", err)
	}
	if minGas.(float64) <= 0 {
		t.Fatalf("minGas = %v, want > 0", minGas)
	}

	pending, err := call(t, methods, "getPendingTransactions")
	if err != nil {
		t.Fatalf("getPendingTransactions: %v", err)
	}
	if len(pending.([]types.GTransaction)) != 0 {
		t.Fatal("expected empty pending list")
	}

	tx, err := call(t, methods, "getTransaction", common.Hash{}.Hex())
	if err != nil {
		t.Fatalf("getTransaction: %v", err)
	}
	if tx.(*types.GTransaction) != nil {
		t.Fatal("expected nil for unknown tx hash")
	}
}

func TestPoolServiceParamErrors(t *testing.T) {
	p := testPool(t)
	methods := PoolMethods(p)

	if _, err := call(t, methods, "getTransaction"); err == nil {
		t.Fatal("expected error for missing hash")
	}
	if _, err := call(t, methods, "getTransaction", 1.0); err == nil {
		t.Fatal("expected error for non-string hash")
	}
	if _, err := call(t, methods, "getTopN"); err == nil {
		t.Fatal("expected error for missing n")
	}
	if _, err := call(t, methods, "getTopN", "five"); err == nil {
		t.Fatal("expected error for non-int n")
	}
	if _, err := call(t, methods, "getMiningPackage"); err == nil {
		t.Fatal("expected error for missing n")
	}
	if _, err := call(t, methods, "getMiningPackage", 1.5); err == nil {
		t.Fatal("expected error for non-int n")
	}
	if _, err := call(t, methods, "removeFromPool"); err == nil {
		t.Fatal("expected error for missing hash")
	}
	if _, err := call(t, methods, "removeFromPool", true); err == nil {
		t.Fatal("expected error for non-string hash")
	}
	if _, err := call(t, methods, "sendRawTransaction"); err == nil {
		t.Fatal("expected error for missing raw tx")
	}
	if _, err := call(t, methods, "sendRawTransaction", 42.0); err == nil {
		t.Fatal("expected error for non-string raw tx")
	}
	if _, err := call(t, methods, "sendRawTransaction", "{not json"); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestPoolServiceSendRawTransaction(t *testing.T) {
	p := testPool(t)
	methods := PoolMethods(p)

	signed := signedLegacyTx(t, 0)
	raw, err := json.Marshal(signed)
	if err != nil {
		t.Fatalf("marshal signed tx: %v", err)
	}

	// Without a tx validator configured the pool must refuse.
	if _, err := call(t, methods, "sendRawTransaction", string(raw)); err == nil ||
		!strings.Contains(err.Error(), "validator") {
		t.Fatalf("expected validator-not-configured error, got %v", err)
	}

	p.SetTxValidator(func(*types.GTransaction) bool { return true })

	hashAny, err := call(t, methods, "sendRawTransaction", string(raw))
	if err != nil {
		t.Fatalf("sendRawTransaction: %v", err)
	}
	hashStr := hashAny.(string)
	if hashStr != signed.Hash().Hex() {
		t.Fatalf("returned hash %s, want %s", hashStr, signed.Hash().Hex())
	}

	// The tx is now visible through the read methods.
	got, err := call(t, methods, "getTransaction", hashStr)
	if err != nil {
		t.Fatalf("getTransaction: %v", err)
	}
	if got.(*types.GTransaction) == nil {
		t.Fatal("expected tx in pool after sendRawTransaction")
	}

	pending, _ := call(t, methods, "getPendingTransactions")
	if len(pending.([]types.GTransaction)) != 1 {
		t.Fatalf("pending = %d, want 1", len(pending.([]types.GTransaction)))
	}

	// JSON-RPC numbers arrive as float64; both int and float64 must work.
	top, err := call(t, methods, "getTopN", float64(5))
	if err != nil {
		t.Fatalf("getTopN: %v", err)
	}
	if len(top.([]*types.GTransaction)) != 1 {
		t.Fatalf("topN = %d, want 1", len(top.([]*types.GTransaction)))
	}
	if _, err := call(t, methods, "getTopN", 5); err != nil {
		t.Fatalf("getTopN with int: %v", err)
	}

	pkg, err := call(t, methods, "getMiningPackage", float64(5))
	if err != nil {
		t.Fatalf("getMiningPackage: %v", err)
	}
	if len(pkg.([]*types.GTransaction)) != 1 {
		t.Fatalf("mining package = %d, want 1", len(pkg.([]*types.GTransaction)))
	}

	// Duplicate submission must be rejected.
	if _, err := call(t, methods, "sendRawTransaction", string(raw)); err == nil {
		t.Fatal("expected error for duplicate transaction")
	}

	removed, err := call(t, methods, "removeFromPool", hashStr)
	if err != nil {
		t.Fatalf("removeFromPool: %v", err)
	}
	if !removed.(bool) {
		t.Fatal("expected removeFromPool to report success")
	}

	pending, _ = call(t, methods, "getPendingTransactions")
	if len(pending.([]types.GTransaction)) != 0 {
		t.Fatal("expected empty pool after removal")
	}
}

func TestPoolServiceSendRawTransactionUnsigned(t *testing.T) {
	p := testPool(t)
	methods := PoolMethods(p)

	unsigned := types.NewTransaction(
		0,
		address.HexToAddress("0x24F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
		big.NewInt(100),
		21000,
		big.NewInt(1),
		nil,
	)
	raw, err := json.Marshal(unsigned)
	if err != nil {
		t.Fatalf("marshal unsigned tx: %v", err)
	}
	if _, err := call(t, methods, "sendRawTransaction", string(raw)); err == nil {
		t.Fatal("expected error for unsigned transaction")
	}
}

func TestRegisterPool(t *testing.T) {
	reg, err := service.NewRegistry()
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if err := RegisterPool(reg, testPool(t)); err != nil {
		t.Fatalf("RegisterPool: %v", err)
	}
}
