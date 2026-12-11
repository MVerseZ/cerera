package storage

import (
	"math/big"
	"testing"

	"github.com/cerera/core/account"
	"github.com/cerera/core/common"
	"github.com/cerera/core/types"
)

func TestComputeStateRoot_IncludesFundedNodeAccount(t *testing.T) {
	v := &D5Vault{
		accounts: GetAccountsTrie(),
		rootHash: common.EmptyHash(),
	}
	addrA := types.HexToAddress("0x1000000000000000000000000000000000000000000000000000000000000001")
	addrB := types.HexToAddress("0x2000000000000000000000000000000000000000000000000000000000000002")

	accA := account.NewStateAccount(addrA, 10, common.EmptyHash())
	accB := account.NewStateAccount(addrB, 20, common.EmptyHash())
	accB.Status = 3 // OP_ACC_NODE must never hide a non-zero balance

	v.Put(addrA, accA)
	v.Put(addrB, accB)

	rootWithFundedNode := v.ComputeStateRoot()
	accB.SetBalanceBI(big.NewInt(0))
	v.Put(addrB, accB)
	rootZeroBalanceNode := v.ComputeStateRoot()

	if rootWithFundedNode == rootZeroBalanceNode {
		t.Fatal("funded account must be committed to consensus state root regardless of Status=3")
	}
	if rootZeroBalanceNode == (common.Hash{}) {
		t.Fatal("expected non-empty root with consensus account")
	}
}

func TestComputeStateRoot_Status3DirectBalanceMutationChangesRoot(t *testing.T) {
	v := &D5Vault{
		accounts: GetAccountsTrie(),
		rootHash: common.EmptyHash(),
	}
	addr := types.HexToAddress("0x3000000000000000000000000000000000000000000000000000000000000003")
	v.EnsureAccount(addr)
	rootBefore := v.ComputeStateRoot()

	v.Get(addr).SetBalanceBI(big.NewInt(777))
	rootAfter := v.ComputeStateRoot()
	if rootBefore == rootAfter {
		t.Fatal("balance mutation on Status=3 account must change consensus state root")
	}
}

func TestEnsureAccount_ExcludedFromStateRootUntilFunded(t *testing.T) {
	v := &D5Vault{
		accounts: GetAccountsTrie(),
		rootHash: common.EmptyHash(),
	}
	funder := types.HexToAddress("0x1000000000000000000000000000000000000000000000000000000000000001")
	funderAcc := account.NewStateAccount(funder, 50, common.EmptyHash())
	v.Put(funder, funderAcc)

	addr := types.HexToAddress("0x3000000000000000000000000000000000000000000000000000000000000003")

	rootBefore := v.ComputeStateRoot()
	v.EnsureAccount(addr)
	rootAfter := v.ComputeStateRoot()

	if rootBefore != rootAfter {
		t.Fatal("zero-balance EnsureAccount placeholder must not change consensus state root")
	}
	acc := v.accounts.GetAccount(addr)
	if acc == nil || acc.Status != 3 {
		t.Fatalf("EnsureAccount status = %d, want OP_ACC_NODE (3)", func() byte {
			if acc == nil {
				return 255
			}
			return acc.Status
		}())
	}

	if err := v.UpdateBalance(funder, addr, big.NewInt(5), common.Hash{0x1}); err != nil {
		t.Fatalf("UpdateBalance: %v", err)
	}
	if got := v.Get(addr).Status; got != 0 {
		t.Fatalf("recipient Status after transfer = %d, want 0", got)
	}
	if err := v.UpdateBalance(addr, funder, big.NewInt(1), common.Hash{0x2}); err != nil {
		t.Fatalf("UpdateBalance back: %v", err)
	}
	if got := v.Get(funder).Status; got != 0 {
		t.Fatalf("sender Status after transfer = %d, want 0", got)
	}
}
