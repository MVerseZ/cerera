package validator

import (
	"crypto/mldsa"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cerera/config"
	"github.com/cerera/core/common"
	"github.com/cerera/core/types"
	"github.com/cerera/internal/validation"
)

func writeFaucetKeyFile(t *testing.T, key *mldsa.PrivateKey) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "faucet.pem")
	if err := os.WriteFile(path, []byte(types.EncodePrivateKeyToToString(key)), 0o600); err != nil {
		t.Fatalf("write faucet key file: %v", err)
	}
	return path
}

// A node whose identity differs from FAUCET.SignerAddress can still serve
// mints when it holds the dedicated faucet key configured via FAUCET.KeyPath.
func TestFaucetDedicatedKeyMint(t *testing.T) {
	faucetKey, err := types.GenerateAccount()
	if err != nil {
		t.Fatalf("GenerateAccount: %v", err)
	}
	faucetAddr := types.PubkeyToAddress(faucetKey.PublicKey())
	keyPath := writeFaucetKeyFile(t, faucetKey)

	val, vault, _, p := newFaucetTestNodeWithConfig(t, faucetAddr, nil, func(cfg *config.Config) {
		cfg.FAUCET.KeyPath = keyPath
	})
	if val.currentAddress == faucetAddr {
		t.Fatal("test setup: node identity must differ from the faucet address")
	}

	recipientKey, err := types.GenerateAccount()
	if err != nil {
		t.Fatalf("GenerateAccount: %v", err)
	}
	recipient := types.PubkeyToAddress(recipientKey.PublicKey())

	txHash, err := val.SubmitFaucetMint(recipient, types.FloatToBigInt(10))
	if err != nil {
		t.Fatalf("SubmitFaucetMint with dedicated key: %v", err)
	}
	if txHash == (common.Hash{}) {
		t.Fatal("expected non-zero faucet tx hash")
	}

	pending := p.GetPendingTransactions()
	if len(pending) != 1 || pending[0].Type() != types.FaucetTxType {
		t.Fatalf("expected 1 pending FaucetTxType in pool, got %+v", pending)
	}
	tx := &pending[0]
	sender, err := validation.RecoverSender(val.Signer(), tx)
	if err != nil {
		t.Fatalf("RecoverSender: %v", err)
	}
	if sender != faucetAddr {
		t.Fatalf("mint must be signed by the dedicated faucet key %s, got sender %s", faucetAddr.Hex(), sender.Hex())
	}
	if err := validation.ValidateFaucetTx(val.Signer(), tx, val.faucetAddress, vault.Get(val.faucetAddress)); err != nil {
		t.Fatalf("mint rejected by network validation rules: %v", err)
	}
}

// Without a dedicated key the previous rule holds: only the node whose
// identity address equals FAUCET.SignerAddress may mint.
func TestFaucetNodeWithoutDedicatedKeyStillRejected(t *testing.T) {
	faucetKey, err := types.GenerateAccount()
	if err != nil {
		t.Fatalf("GenerateAccount: %v", err)
	}
	faucetAddr := types.PubkeyToAddress(faucetKey.PublicKey())

	// Random node identity — the node does not hold the faucet identity key.
	val, _, _, _ := newFaucetTestNode(t, faucetAddr, nil)

	recipientKey, err := types.GenerateAccount()
	if err != nil {
		t.Fatalf("GenerateAccount: %v", err)
	}
	recipient := types.PubkeyToAddress(recipientKey.PublicKey())

	if _, err := val.SubmitFaucetMint(recipient, types.FloatToBigInt(10)); err == nil ||
		!strings.Contains(err.Error(), "does not hold the faucet signer key") {
		t.Fatalf("expected 'does not hold the faucet signer key' error, got %v", err)
	}
}

func TestFaucetDedicatedKeyAddressMismatch(t *testing.T) {
	faucetKey, err := types.GenerateAccount()
	if err != nil {
		t.Fatalf("GenerateAccount: %v", err)
	}
	otherKey, err := types.GenerateAccount()
	if err != nil {
		t.Fatalf("GenerateAccount: %v", err)
	}
	faucetAddr := types.PubkeyToAddress(faucetKey.PublicKey())
	keyPath := writeFaucetKeyFile(t, otherKey) // different address than SignerAddress

	_, _, _, _, err = buildFaucetTestNode(faucetAddr, nil, func(cfg *config.Config) {
		cfg.FAUCET.KeyPath = keyPath
	})
	if err == nil || !strings.Contains(err.Error(), "does not match FAUCET.SignerAddress") {
		t.Fatalf("expected faucet key address mismatch error, got %v", err)
	}
}

func TestFaucetDedicatedKeyRequiresSignerAddress(t *testing.T) {
	faucetKey, err := types.GenerateAccount()
	if err != nil {
		t.Fatalf("GenerateAccount: %v", err)
	}
	keyPath := writeFaucetKeyFile(t, faucetKey)

	_, _, _, _, err = buildFaucetTestNode(types.PubkeyToAddress(faucetKey.PublicKey()), nil, func(cfg *config.Config) {
		cfg.FAUCET.KeyPath = keyPath
		cfg.FAUCET.SignerAddress = ""
	})
	if err == nil || !strings.Contains(err.Error(), "SignerAddress") {
		t.Fatalf("expected SignerAddress requirement error, got %v", err)
	}
}
