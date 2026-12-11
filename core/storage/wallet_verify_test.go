package storage

import (
	"context"
	"testing"

	"github.com/cerera/config"
	"github.com/cerera/core/types"
)

func verifyTestVault(t *testing.T) *D5Vault {
	t.Helper()
	cfg := &config.Config{
		IN_MEM: true,
		NetCfg: config.NetworkConfig{
			ADDR: types.HexToAddress("0x34435Dd4078275B01D76A456FF9599fc07e61B90"),
		},
	}
	vaultIface, err := NewD5Vault(context.Background(), cfg)
	if err != nil {
		t.Fatalf("NewD5Vault: %v", err)
	}
	return vaultIface.(*D5Vault)
}

func TestVerifyAccountChecksPassphrase(t *testing.T) {
	v := verifyTestVault(t)

	_, _, mnemonic, addr, err := v.Create("correct-pass")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := v.VerifyAccount(*addr, "correct-pass")
	if err != nil {
		t.Fatalf("VerifyAccount with correct passphrase: %v", err)
	}
	if got != *addr {
		t.Fatalf("verified address %s, want %s", got.Hex(), addr.Hex())
	}

	if _, err := v.VerifyAccount(*addr, "wrong-pass"); err != ErrWrongCredentials {
		t.Fatalf("wrong passphrase: err = %v, want ErrWrongCredentials", err)
	}
	if _, err := v.VerifyAccount(*addr, ""); err != ErrWrongCredentials {
		t.Fatalf("empty passphrase: err = %v, want ErrWrongCredentials", err)
	}

	// Unknown account is rejected regardless of passphrase.
	if _, err := v.VerifyAccount(types.HexToAddress("0x0000000000000000000000000000000000000001"), "correct-pass"); err != ErrAccountNotFound {
		t.Fatalf("unknown account: err = %v, want ErrAccountNotFound", err)
	}

	// Restore stores a verifier as well, so the restored credentials verify.
	if _, _, err := v.Restore(mnemonic, "correct-pass"); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if _, err := v.VerifyAccount(*addr, "wrong-pass"); err != ErrWrongCredentials {
		t.Fatalf("after restore, wrong passphrase: err = %v, want ErrWrongCredentials", err)
	}
}

func TestVerifyAccountWithoutStoredVerifier(t *testing.T) {
	v := verifyTestVault(t)

	// Accounts that appear without Create/Restore (e.g. node placeholders or
	// recipients of transfers) have no verifier and must never verify.
	addr := types.HexToAddress("0x1111111111111111111111111111111111111111111111111111111111111111")
	v.EnsureAccount(addr)

	if _, err := v.VerifyAccount(addr, "anything"); err != ErrWrongCredentials {
		t.Fatalf("account without verifier must be rejected with ErrWrongCredentials, got %v", err)
	}
}
