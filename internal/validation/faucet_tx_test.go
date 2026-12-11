package validation

import (
	"math/big"
	"testing"

	"github.com/cerera/core/account"
	"github.com/cerera/core/common"
	"github.com/cerera/core/types"
)

func TestValidateFaucetTx(t *testing.T) {
	signer := types.NewSimpleSigner(big.NewInt(133707331))
	faucetKey, err := types.GenerateAccount()
	if err != nil {
		t.Fatalf("GenerateAccount: %v", err)
	}
	faucetAddr := types.PubkeyToAddress(faucetKey.PublicKey())
	attackerKey, err := types.GenerateAccount()
	if err != nil {
		t.Fatalf("GenerateAccount: %v", err)
	}
	to := types.HexToAddress("0x2000000000000000000000000000000000000000000000000000000000000002")
	amount := types.FloatToBigInt(100)

	t.Run("valid first mint", func(t *testing.T) {
		tx, err := types.SignTx(types.NewFaucetTransaction(1, to, amount), signer, faucetKey)
		if err != nil {
			t.Fatalf("SignTx: %v", err)
		}
		if err := ValidateFaucetTx(signer, tx, faucetAddr, nil); err != nil {
			t.Fatalf("expected valid faucet tx, got %v", err)
		}
	})

	t.Run("rejects unauthorized signer", func(t *testing.T) {
		tx, err := types.SignTx(types.NewFaucetTransaction(1, to, amount), signer, attackerKey)
		if err != nil {
			t.Fatalf("SignTx: %v", err)
		}
		if err := ValidateFaucetTx(signer, tx, faucetAddr, nil); err == nil {
			t.Fatal("expected unauthorized faucet signer error")
		}
	})

	t.Run("rejects replayed nonce", func(t *testing.T) {
		tx, err := types.SignTx(types.NewFaucetTransaction(1, to, amount), signer, faucetKey)
		if err != nil {
			t.Fatalf("SignTx: %v", err)
		}
		faucetAcc := account.NewStateAccount(faucetAddr, 0, common.EmptyRootHash)
		faucetAcc.Nonce = 2
		if err := ValidateFaucetTx(signer, tx, faucetAddr, faucetAcc); err == nil {
			t.Fatal("expected nonce mismatch error on replay")
		}
	})

	t.Run("rejects amount outside limits", func(t *testing.T) {
		for _, val := range []*big.Int{types.FloatToBigInt(0.1), types.FloatToBigInt(5000)} {
			tx, err := types.SignTx(types.NewFaucetTransaction(1, to, val), signer, faucetKey)
			if err != nil {
				t.Fatalf("SignTx: %v", err)
			}
			if err := ValidateFaucetTx(signer, tx, faucetAddr, nil); err == nil {
				t.Fatalf("expected amount limit error for %s", val)
			}
		}
	})
}
