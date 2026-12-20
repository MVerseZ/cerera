package validation

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"

	"github.com/cerera/core/account"
	"github.com/cerera/core/params"
	"github.com/cerera/core/storage"
	"github.com/cerera/core/types"
	"github.com/cerera/pallada"
	"golang.org/x/crypto/blake2b"
)

var (
	ErrTxUnsigned             = errors.New("transaction is not signed")
	ErrTxInvalidSender        = errors.New("transaction sender mismatch")
	ErrTxAlreadyInChain       = errors.New("transaction already in chain")
	ErrTxTypeNotAllowed       = errors.New("transaction type not allowed in mempool")
	ErrTxMissingRecipient     = errors.New("transaction missing recipient")
	ErrTxInsufficientBal      = errors.New("insufficient balance")
	ErrTxGasTooLow            = errors.New("gas below minimum")
	ErrTxBadNonce             = errors.New("invalid transaction nonce")
	ErrTxGasPriceTooLow       = errors.New("gas price below minimum")
	ErrTxNegativeValue        = errors.New("negative transaction value")
	ErrFaucetNotConfigured    = errors.New("faucet signer is not configured")
	ErrFaucetUnauthorized     = errors.New("unauthorized faucet signer")
	ErrFaucetAmountOutOfRange = errors.New("faucet amount out of range")
)

// ValidateLegacyTx checks balance, gas, nonce, and recipient for a legacy transfer.
func ValidateLegacyTx(vault *storage.D5Vault, tx types.GTransaction, sender types.Address, checkNonce bool) error {
	if tx.To() == nil {
		return ErrTxMissingRecipient
	}
	if tx.Value() == nil || tx.Value().Sign() < 0 {
		return ErrTxNegativeValue
	}
	minGasPrice := types.FloatToBigInt(pallada.MinGasPrice())
	if tx.GasPrice() == nil || tx.GasPrice().Sign() <= 0 || tx.GasPrice().Cmp(minGasPrice) < 0 {
		return fmt.Errorf("%w: got %s, need >= %s", ErrTxGasPriceTooLow, tx.GasPrice(), minGasPrice)
	}
	gasLimit := uint64(tx.Gas())
	if gasLimit < pallada.MinTransferGas {
		return fmt.Errorf("%w: got %d, need %d", ErrTxGasTooLow, gasLimit, pallada.MinTransferGas)
	}
	senderAcc := vault.Get(sender)
	if senderAcc == nil {
		return ErrTxInsufficientBal
	}
	if checkNonce && tx.Nonce() != senderAcc.Nonce {
		return fmt.Errorf("%w: got %d, want %d", ErrTxBadNonce, tx.Nonce(), senderAcc.Nonce)
	}
	val := tx.Value()
	gasCost := tx.Cost()
	totalDebit := new(big.Int).Add(new(big.Int).Set(val), gasCost)
	if senderAcc.GetBalanceBI().Cmp(totalDebit) < 0 {
		return ErrTxInsufficientBal
	}
	return nil
}

// RecoverSender resolves and caches the transaction sender using the given signer.
func RecoverSender(signer types.Signer, tx *types.GTransaction) (types.Address, error) {
	if !tx.IsSigned() {
		return types.Address{}, ErrTxUnsigned
	}
	return types.Sender(signer, tx)
}

// ValidateFaucetTx checks the deterministic rules for a faucet mint transaction
// against the current canonical faucet account state.
func ValidateFaucetTx(signer types.Signer, tx *types.GTransaction, authorizedFaucet types.Address, faucetAcc *account.StateAccount) error {
	if tx == nil || tx.Type() != types.FaucetTxType {
		return fmt.Errorf("expected faucet transaction")
	}
	if authorizedFaucet.IsEmpty() {
		return ErrFaucetNotConfigured
	}
	if tx.To() == nil {
		return ErrTxMissingRecipient
	}
	val := tx.Value()
	if val == nil || val.Sign() <= 0 || val.Cmp(params.MinFaucetAmount) < 0 || val.Cmp(params.MaxFaucetAmount) > 0 {
		return fmt.Errorf("%w: %s", ErrFaucetAmountOutOfRange, val)
	}
	sender, err := RecoverSender(signer, tx)
	if err != nil {
		return err
	}
	if sender != authorizedFaucet {
		return fmt.Errorf("%w: got %s, want %s", ErrFaucetUnauthorized, sender.Hex(), authorizedFaucet.Hex())
	}
	expectedNonce := uint64(1)
	if faucetAcc != nil {
		expectedNonce = faucetAcc.Nonce
	}
	if tx.Nonce() != expectedNonce {
		return fmt.Errorf("%w: got %d, want %d", ErrTxBadNonce, tx.Nonce(), expectedNonce)
	}
	return nil
}

// ValidateMempoolTx applies admission rules for transactions entering the mempool or P2P.
// The transaction is passed by pointer so the recovered sender is cached on it
// (tx.From()) for downstream accounting such as the pool per-account cap.
func ValidateMempoolTx(signer types.Signer, tx *types.GTransaction, vault *storage.D5Vault, txTable *storage.TxTable, authorizedFaucet types.Address) error {
	if vault == nil {
		return errors.New("vault not initialized")
	}
	if txTable != nil && txTable.Get(tx.Hash()) != -1 {
		return ErrTxAlreadyInChain
	}

	switch tx.Type() {
	case types.FaucetTxType:
		if err := ValidateFaucetTx(signer, tx, authorizedFaucet, vault.Get(authorizedFaucet)); err != nil {
			return err
		}
		sender, err := RecoverSender(signer, tx)
		if err != nil {
			return err
		}
		tx.SetFrom(sender)
		var expected uint64 = 1
		if acc := vault.Get(authorizedFaucet); acc != nil {
			expected = acc.Nonce
		}
		if tx.Nonce() < expected {
			return fmt.Errorf("%w: got %d, want >= %d", ErrTxBadNonce, tx.Nonce(), expected)
		}
		return nil
	case types.LegacyTxType:
		// allowed
	case types.CoinbaseTxType, types.AppTxType:
		return ErrTxTypeNotAllowed
	default:
		return fmt.Errorf("unknown transaction type: %d", tx.Type())
	}

	sender, err := RecoverSender(signer, tx)
	if err != nil {
		return err
	}
	tx.SetFrom(sender)

	// Exact nonce is required when applying txs in order. Mempool admission
	// must allow acc.Nonce, acc.Nonce+1, ... so several sends can queue.
	if err := ValidateLegacyTx(vault, *tx, sender, false); err != nil {
		return err
	}
	if acc := vault.Get(sender); acc != nil && tx.Nonce() < acc.Nonce {
		return fmt.Errorf("%w: got %d, want >= %d", ErrTxBadNonce, tx.Nonce(), acc.Nonce)
	}
	return nil
}

// ValidateCoinbaseTx checks the trailing coinbase transaction and its exact emission reward.
func ValidateCoinbaseTx(tx types.GTransaction, minerAddr types.Address, height uint64) error {
	if tx.Type() != types.CoinbaseTxType {
		return fmt.Errorf("expected coinbase transaction, got type %d", tx.Type())
	}
	if tx.To() == nil || *tx.To() != minerAddr {
		return fmt.Errorf("coinbase recipient must be block miner")
	}
	expected := params.BlockReward(height)
	if tx.Value() == nil || tx.Value().Cmp(expected) != 0 {
		return fmt.Errorf("coinbase reward mismatch: got %s, want %s", tx.Value(), expected)
	}
	return nil
}

// ApplyLegacyTxSimulation updates vault balances and nonce for sequential in-block checks.
func ApplyLegacyTxSimulation(vault *storage.D5Vault, signer types.Signer, tx types.GTransaction) error {
	sender, err := RecoverSender(signer, &tx)
	if err != nil {
		return err
	}
	if err := ValidateLegacyTx(vault, tx, sender, true); err != nil {
		return err
	}
	senderAcc := vault.Get(sender)
	gasCost := tx.Cost()
	val := tx.Value()
	senderBal := senderAcc.GetBalanceBI()
	senderAcc.SetBalanceBI(new(big.Int).Sub(senderBal, gasCost))
	if err := vault.UpdateBalance(sender, *tx.To(), val, tx.Hash()); err != nil {
		return err
	}
	senderAcc.Nonce++
	return nil
}

// ValidateBlockLegacyTx validates a legacy tx inside a block (signature + economics).
func ValidateBlockLegacyTx(signer types.Signer, tx types.GTransaction, vault *storage.D5Vault) error {
	if tx.Type() != types.LegacyTxType {
		return fmt.Errorf("expected legacy transaction in block")
	}
	sender, err := RecoverSender(signer, &tx)
	if err != nil {
		return err
	}
	tx.SetFrom(sender)
	if vault == nil {
		return errors.New("vault not initialized")
	}
	return ValidateLegacyTx(vault, tx, sender, true)
}

// ConsensusAccountLeaf is blake2b-256(address || balance32 || nonce8).
func ConsensusAccountLeaf(acc *account.StateAccount) []byte {
	if acc == nil {
		return nil
	}
	var buf bytes.Buffer
	buf.Write(acc.Address.Bytes())
	buf.Write(padBigIntBytes(acc.GetBalanceBI().Bytes(), 32))
	_ = binary.Write(&buf, binary.LittleEndian, acc.Nonce)
	sum := blake2b.Sum256(buf.Bytes())
	return sum[:]
}

func padBigIntBytes(b []byte, width int) []byte {
	if len(b) >= width {
		return b[len(b)-width:]
	}
	out := make([]byte, width)
	copy(out[width-len(b):], b)
	return out
}
