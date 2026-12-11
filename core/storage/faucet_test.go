package storage

import (
	"context"
	"testing"

	"github.com/cerera/config"
	"github.com/cerera/core/common"
	"github.com/cerera/core/types"
)

func TestMintFaucetAndCooldown(t *testing.T) {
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
	v := vaultIface.(*D5Vault)
	v.SaveBaseline()

	to := types.HexToAddress("0x1000000000000000000000000000000000000000000000000000000000000001")
	amount := types.FloatToBigInt(10)
	if err := v.MintFaucet(to, amount, common.BytesToHash([]byte("faucet_test"))); err != nil {
		t.Fatalf("MintFaucet: %v", err)
	}
	if got := v.Get(to); got == nil || got.GetBalanceBI().Cmp(amount) != 0 {
		t.Fatalf("minted faucet balance missing")
	}
	if acc := v.Get(to); acc.Status == 3 {
		t.Fatal("faucet recipient must be a consensus account, not OP_ACC_NODE")
	}

	if err := v.CheckFaucetCooldown(to); err != nil {
		t.Fatalf("unexpected cooldown before request: %v", err)
	}
	v.RecordFaucetRequest(to)
	if err := v.CheckFaucetCooldown(to); err == nil {
		t.Fatal("expected cooldown error after recording request")
	}
}
