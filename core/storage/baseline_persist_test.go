package storage

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cerera/config"
	"github.com/cerera/core/common"
	"github.com/cerera/core/types"
)

func TestDiskVaultBaselinePersistsAcrossReopen(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		IN_MEM: false,
		Vault:  config.VaultConfig{PATH: filepath.Join(dir, "vault")},
		NetCfg: config.NetworkConfig{
			ADDR: types.HexToAddress("0x34435Dd4078275B01D76A456FF9599fc07e61B90"),
		},
	}

	v1, err := OpenNodeVault(context.Background(), cfg)
	if err != nil {
		t.Fatalf("OpenNodeVault first: %v", err)
	}
	if err := v1.RewardMiner(cfg.NetCfg.ADDR, types.FloatToBigInt(10000), common.Hash{0x1}); err != nil {
		t.Fatalf("RewardMiner: %v", err)
	}
	if err := v1.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if err := v1.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	v2, err := OpenNodeVault(context.Background(), cfg)
	if err != nil {
		t.Fatalf("OpenNodeVault second: %v", err)
	}
	defer v2.Close()

	v2.RestoreBaseline()
	acc := v2.Get(cfg.NetCfg.ADDR)
	if acc == nil {
		t.Fatal("node account missing from restored baseline")
	}
	if got := acc.GetBalanceBI(); got.Sign() != 0 {
		t.Fatalf("restored baseline includes already-applied block rewards: got %s, want 0", got)
	}
	if err := v2.RewardMiner(cfg.NetCfg.ADDR, types.FloatToBigInt(10000), common.Hash{0x2}); err != nil {
		t.Fatalf("RewardMiner after restore: %v", err)
	}
	if got := v2.Get(cfg.NetCfg.ADDR).GetBalanceBI(); got.Cmp(types.FloatToBigInt(10000)) != 0 {
		t.Fatalf("coinbase double-applied after restart: got %s, want 10000000000", got)
	}
}

func TestLegacyVaultWithoutBaselineMigratesFromGenesis(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		IN_MEM: false,
		Vault:  config.VaultConfig{PATH: filepath.Join(dir, "vault")},
		NetCfg: config.NetworkConfig{
			ADDR: types.HexToAddress("0x34435Dd4078275B01D76A456FF9599fc07e61B90"),
		},
	}

	legacy, err := NewD5Vault(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	v := legacy.(*D5Vault)
	if err := v.RewardMiner(cfg.NetCfg.ADDR, types.FloatToBigInt(10000), common.Hash{0x1}); err != nil {
		t.Fatal(err)
	}
	if err := v.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := v.Close(); err != nil {
		t.Fatal(err)
	}

	opened, err := OpenNodeVault(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	opened.RestoreBaseline()
	if got := opened.Get(cfg.NetCfg.ADDR).GetBalanceBI(); got.Sign() != 0 {
		t.Fatalf("legacy baseline captured post-block balance %s instead of genesis state", got)
	}
}
