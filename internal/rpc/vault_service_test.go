package rpc

import (
	"context"
	"encoding/json"
	"math/big"
	"testing"

	"github.com/cerera/config"
	"github.com/cerera/core/common"
	"github.com/cerera/core/pool"
	"github.com/cerera/core/storage"
	"github.com/cerera/core/types"
	"github.com/cerera/internal/service"
	"github.com/cerera/internal/validator"
)

func testVault(t *testing.T) *storage.D5Vault {
	t.Helper()
	cfg := &config.Config{
		IN_MEM: true,
		NetCfg: config.NetworkConfig{
			ADDR: types.HexToAddress("0x34435Dd4078275B01D76A456FF9599fc07e61B90"),
		},
	}
	vaultIface, err := storage.NewD5Vault(context.Background(), cfg)
	if err != nil {
		t.Fatalf("NewD5Vault: %v", err)
	}
	return vaultIface.(*storage.D5Vault)
}

// asJSONMap round-trips an RPC result through JSON so tests can inspect
// unexported result structs the way a real client would see them.
func asJSONMap(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	return m
}

func TestVaultServiceCreateVerifyRestore(t *testing.T) {
	v := testVault(t)
	methods := VaultMethods(v, nil, nil)

	created, err := call(t, methods, "create", "secret-pass")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	res := asJSONMap(t, created)
	addr, _ := res["address"].(string)
	mnemonic, _ := res["mnemonic"].(string)
	if addr == "" || mnemonic == "" {
		t.Fatalf("create result missing fields: %v", res)
	}

	count, err := call(t, methods, "getCount")
	if err != nil {
		t.Fatalf("getCount: %v", err)
	}
	if count.(int) < 1 {
		t.Fatalf("getCount = %v, want >= 1", count)
	}

	ok, err := call(t, methods, "verify", addr, "secret-pass")
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !ok.(bool) {
		t.Fatal("verify with correct passphrase must return true")
	}

	bad, err := call(t, methods, "verify", addr, "wrong-pass")
	if err != nil {
		t.Fatalf("verify wrong pass: %v", err)
	}
	if bad.(bool) {
		t.Fatal("verify with wrong passphrase must return false")
	}

	restored, err := call(t, methods, "restore", mnemonic, "secret-pass")
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	restoredRes := asJSONMap(t, restored)
	if restoredRes["address"] != addr {
		t.Fatalf("restored address %v, want %v", restoredRes["address"], addr)
	}
}

// balanceOf normalizes the getBalance result: the handler returns *big.Int for
// unknown accounts but float64 (StateAccount.GetBalance) for existing ones.
func balanceOf(t *testing.T, v any) *big.Float {
	t.Helper()
	switch b := v.(type) {
	case *big.Int:
		return new(big.Float).SetInt(b)
	case float64:
		return big.NewFloat(b)
	default:
		t.Fatalf("unexpected balance type %T", v)
		return nil
	}
}

func TestVaultServiceBalances(t *testing.T) {
	v := testVault(t)
	methods := VaultMethods(v, nil, nil)

	created, err := call(t, methods, "create", "pass")
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	balance, err := call(t, methods, "getBalance", asJSONMap(t, created)["address"].(string))
	if err != nil {
		t.Fatalf("getBalance: %v", err)
	}
	if balanceOf(t, balance).Sign() != 0 {
		t.Fatalf("fresh account balance = %v, want 0", balance)
	}

	// Unknown address reports zero balance rather than an error.
	zero, err := call(t, methods, "getBalance", "0x0000000000000000000000000000000000000000")
	if err != nil || balanceOf(t, zero).Sign() != 0 {
		t.Fatalf("unknown balance = %v, err %v", zero, err)
	}

	supply, err := call(t, methods, "getTotalSupply")
	if err != nil || supply == nil {
		t.Fatalf("getTotalSupply = %v, err %v", supply, err)
	}

	all, err := call(t, methods, "getAll")
	if err != nil || all == nil {
		t.Fatalf("getAll = %v, err %v", all, err)
	}
}

func TestVaultServiceParamErrors(t *testing.T) {
	v := testVault(t)
	methods := VaultMethods(v, nil, nil)

	if _, err := call(t, methods, "create"); err == nil {
		t.Fatal("expected error for missing passphrase")
	}
	if _, err := call(t, methods, "create", 1.0); err == nil {
		t.Fatal("expected error for non-string passphrase")
	}
	if _, err := call(t, methods, "restore", "only-mnemonic"); err == nil {
		t.Fatal("expected error for missing passphrase")
	}
	if _, err := call(t, methods, "restore", 1.0, 2.0); err == nil {
		t.Fatal("expected error for non-string mnemonic/passphrase")
	}
	if _, err := call(t, methods, "verify", "addr-only"); err == nil {
		t.Fatal("expected error for missing passphrase")
	}
	if _, err := call(t, methods, "getBalance"); err == nil {
		t.Fatal("expected error for missing address")
	}
	if _, err := call(t, methods, "getBalance", 5.0); err == nil {
		t.Fatal("expected error for non-string address")
	}
	if _, err := call(t, methods, "faucet", "addr-only"); err == nil {
		t.Fatal("expected error for missing amount")
	}
	if _, err := call(t, methods, "faucet", 1.0, "10"); err == nil {
		t.Fatal("expected error for non-string address")
	}
	if _, err := call(t, methods, "inputs"); err == nil {
		t.Fatal("expected error for missing address")
	}

	// inputs for an unknown account returns an empty map, not an error.
	inputs, err := call(t, methods, "inputs", "0x0000000000000000000000000000000000000000")
	if err != nil {
		t.Fatalf("inputs: %v", err)
	}
	if len(inputs.(map[common.Hash]*big.Int)) != 0 {
		t.Fatal("expected empty inputs for unknown account")
	}
}

func TestVaultServiceFaucetDisabled(t *testing.T) {
	v := testVault(t)
	disabled := false
	methods := VaultMethods(v, &config.FaucetConfig{Enabled: &disabled}, nil)

	_, err := call(t, methods, "faucet", "0x0000000000000000000000000000000000000000", "10")
	if err == nil {
		t.Fatal("expected error when faucet is disabled")
	}

	methods = VaultMethods(v, nil, nil)
	if _, err := call(t, methods, "faucet", "0x0000000000000000000000000000000000000000", "10"); err == nil {
		t.Fatal("expected error when no on-chain faucet minter is configured")
	}
}

func TestVaultServiceRestoreInvalidMnemonic(t *testing.T) {
	v := testVault(t)
	methods := VaultMethods(v, nil, nil)

	if _, err := call(t, methods, "restore", "not a real mnemonic phrase at all", "pass"); err == nil {
		t.Fatal("expected error for invalid mnemonic")
	}
}

func TestRegisterVault(t *testing.T) {
	reg, err := service.NewRegistry()
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if err := RegisterVault(reg, testVault(t), nil, nil); err != nil {
		t.Fatalf("RegisterVault: %v", err)
	}
}

func TestVaultServiceFaucetEnqueuesOnChainTx(t *testing.T) {
	faucetKey, err := types.GenerateAccount()
	if err != nil {
		t.Fatalf("GenerateAccount: %v", err)
	}
	faucetAddr := types.PubkeyToAddress(faucetKey.PublicKey())
	cfg := config.Config{
		IN_MEM: true,
		Chain:  config.ChainConfig{ChainID: config.ChainIDFixed, Path: "EMPTY"},
		FAUCET: config.FaucetConfig{SignerAddress: faucetAddr.Hex()},
		NetCfg: config.NetworkConfig{
			ADDR: faucetAddr,
			PRIV: types.EncodePrivateKeyToToString(faucetKey),
		},
	}
	vaultIface, err := storage.NewD5Vault(context.Background(), &cfg)
	if err != nil {
		t.Fatalf("NewD5Vault: %v", err)
	}
	vault := vaultIface.(*storage.D5Vault)
	vault.SaveBaseline()

	valIface, err := validator.NewValidator(context.Background(), cfg, vault, storage.NewTxTable())
	if err != nil {
		t.Fatalf("NewValidator: %v", err)
	}
	val := valIface.(*validator.CoreValidator)
	mempool, err := pool.InitPool(64)
	if err != nil {
		t.Fatalf("InitPool: %v", err)
	}
	defer mempool.Stop()
	val.SetPool(mempool)

	enabled := true
	methods := VaultMethods(vault, &config.FaucetConfig{Enabled: &enabled, SignerAddress: faucetAddr.Hex()}, val)

	res, err := call(t, methods, "faucet", "0x2000000000000000000000000000000000000000000000000000000000000002", "25")
	if err != nil {
		t.Fatalf("faucet RPC: %v", err)
	}
	hashStr, ok := res.(string)
	if !ok || len(hashStr) != 66 {
		t.Fatalf("faucet RPC should return tx hash hex string, got %v", res)
	}
	if pending := mempool.GetPendingTransactions(); len(pending) != 1 || pending[0].Type() != types.FaucetTxType {
		t.Fatalf("expected 1 pending FaucetTxType, got %d", len(pending))
	}

	if _, err := call(t, methods, "faucet", "0x2000000000000000000000000000000000000000000000000000000000000002", "25"); err == nil {
		t.Fatal("expected duplicate/cooldown error on second faucet request")
	}

	unconfigured := VaultMethods(vault, &config.FaucetConfig{Enabled: &enabled}, val)
	if _, err := call(t, unconfigured, "faucet", "0x3000000000000000000000000000000000000000000000000000000000000003", "25"); err == nil {
		t.Fatal("expected error when faucet signer is not configured")
	}
}
