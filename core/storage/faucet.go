package storage

import (
	"fmt"
	"math/big"
	"time"

	"github.com/cerera/core/common"
	"github.com/cerera/core/params"
	"github.com/cerera/core/types"
)

// MintFaucet applies an on-chain faucet mint transaction to the vault.
// Admission policy (signer authorization, nonce, cooldown) is enforced by the
// validator; this method only credits the deterministic state transition.
func (v *D5Vault) MintFaucet(to types.Address, cnt *big.Int, txHash common.Hash) error {
	if cnt == nil || cnt.Sign() <= 0 {
		return ErrInvalidMintAmount
	}
	if cnt.Cmp(params.MinFaucetAmount) < 0 {
		return fmt.Errorf("faucet amount %s is below minimum %s", cnt.String(), params.MinFaucetAmount.String())
	}
	if cnt.Cmp(params.MaxFaucetAmount) > 0 {
		return fmt.Errorf("faucet amount %s exceeds maximum %s", cnt.String(), params.MaxFaucetAmount.String())
	}

	acc, err := v.creditMintedAmount(to, cnt)
	if err != nil {
		return err
	}
	if acc != nil && acc.Status == 3 {
		acc.Status = 0
		v.markDirty(to)
	}
	vaultFaucetAmountTotal.Add(types.BigIntToFloat(cnt))
	return nil
}

// CheckFaucetCooldown enforces the local per-recipient cooldown policy before
// a new faucet transaction is admitted to the mempool.
func (v *D5Vault) CheckFaucetCooldown(to types.Address) error {
	v.faucetMu.RLock()
	defer v.faucetMu.RUnlock()
	lastRequest, exists := v.faucetLastRequest[to]
	if !exists {
		return nil
	}
	cooldownDuration := time.Duration(params.FaucetCooldownHours * float64(time.Hour))
	if timeSinceLastRequest := time.Since(lastRequest); timeSinceLastRequest < cooldownDuration {
		remainingTime := cooldownDuration - timeSinceLastRequest
		return fmt.Errorf("faucet cooldown period not expired: please wait %v before next request", remainingTime.Round(time.Minute))
	}
	return nil
}

// RecordFaucetRequest records that the local faucet node queued a mint for to.
func (v *D5Vault) RecordFaucetRequest(to types.Address) {
	v.faucetMu.Lock()
	defer v.faucetMu.Unlock()
	if v.faucetLastRequest == nil {
		v.faucetLastRequest = make(map[types.Address]time.Time)
	}
	v.faucetLastRequest[to] = time.Now()
}
