package rpc

import (
	"context"
	"encoding/json"
	"math/big"
	"testing"

	"github.com/cerera/config"
	"github.com/cerera/core/common"
	"github.com/cerera/core/storage"
	"github.com/cerera/core/types"
	"github.com/cerera/internal/service"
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
	methods := VaultMethods(v, nil)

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

func TestVaultServiceBalancesAndFaucet(t *testing.T) {
	v := testVault(t)
	methods := VaultMethods(v, nil)

	created, err := call(t, methods, "create", "pass")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	addr := asJSONMap(t, created)["address"].(string)

	balance, err := call(t, methods, "getBalance", addr)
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

	faucetRes, err := call(t, methods, "faucet", addr, "10")
	if err != nil {
		t.Fatalf("faucet: %v", err)
	}
	if faucetRes.(string) != "Faucet successful" {
		t.Fatalf("faucet result = %v", faucetRes)
	}

	balance, err = call(t, methods, "getBalance", addr)
	if err != nil {
		t.Fatalf("getBalance after faucet: %v", err)
	}
	if balanceOf(t, balance).Sign() <= 0 {
		t.Fatal("expected positive balance after faucet")
	}

	// Cooldown: immediate second request for the same address is rejected.
	if _, err := call(t, methods, "faucet", addr, "10"); err == nil {
		t.Fatal("expected cooldown error on repeated faucet request")
	}

	// Non-positive amount is rejected.
	if _, err := call(t, methods, "faucet", "0x1111", float64(0)); err == nil {
		t.Fatal("expected error for zero amount")
	}
	// Unsupported amount type is rejected.
	if _, err := call(t, methods, "faucet", addr, true); err == nil {
		t.Fatal("expected error for bool amount")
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
	methods := VaultMethods(v, nil)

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
	methods := VaultMethods(v, &config.FaucetConfig{Enabled: &disabled})

	_, err := call(t, methods, "faucet", "0x0000000000000000000000000000000000000000", "10")
	if err == nil {
		t.Fatal("expected error when faucet is disabled")
	}

	// nil config keeps the previous behavior: faucet enabled.
	methods = VaultMethods(v, nil)
	if _, err := call(t, methods, "faucet", "0x0000000000000000000000000000000000000000", "10"); err != nil {
		t.Fatalf("faucet with nil config: %v", err)
	}
}

func TestVaultServiceRestoreInvalidMnemonic(t *testing.T) {
	v := testVault(t)
	methods := VaultMethods(v, nil)

	if _, err := call(t, methods, "restore", "not a real mnemonic phrase at all", "pass"); err == nil {
		t.Fatal("expected error for invalid mnemonic")
	}
}

func TestRegisterVault(t *testing.T) {
	reg, err := service.NewRegistry()
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if err := RegisterVault(reg, testVault(t), nil); err != nil {
		t.Fatalf("RegisterVault: %v", err)
	}
}
